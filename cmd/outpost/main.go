package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/matthewgaksch/outpost/internal/api"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/scheduler"
	"github.com/matthewgaksch/outpost/internal/sftp"
	"github.com/matthewgaksch/outpost/internal/updater"
	"github.com/matthewgaksch/outpost/web"
)

func main() {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Fatalf("config error: %v", err)
	}
	if cfg.ShowVersion {
		fmt.Printf("Gaksch Outpost v%s\n", config.DisplayVersion())
		os.Exit(0)
	}

	database, err := db.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("database error: %v", err)
	}
	defer database.Close()

	reg := games.NewRegistry()
	dockerClient := docker.NewHTTPClient(cfg.DockerHost)
	dockerClient.ConfigureDataMount(cfg.DataVolume, cfg.HostDataDir)
	runtimeMgr := docker.NewManager(cfg, database, dockerClient, reg)
	backupMgr := backups.NewManager(cfg, database, runtimeMgr)
	updaterSvc := updater.NewService(cfg, database, reg, runtimeMgr)
	schedSvc := scheduler.NewService(database, runtimeMgr, backupMgr, updaterSvc)

	if err := backupMgr.RecoverInterrupted(); err != nil {
		log.Printf("warning: interrupted backup recovery: %v", err)
	}
	runtimeMgr.Reconcile(context.Background())
	updaterSvc.Start()
	if err := schedSvc.Start(); err != nil {
		log.Printf("warning: scheduler start error: %v", err)
	}

	var sftpSrv *sftp.Server
	if cfg.SFTPEnabled {
		sftpSrv, err = sftp.NewServer(cfg, database)
		if err != nil {
			log.Printf("warning: failed to initialize SFTP server: %v", err)
		} else if err := sftpSrv.Start(); err != nil {
			log.Printf("warning: failed to start SFTP server on %s: %v", cfg.SFTPListen, err)
			sftpSrv = nil
		}
	}

	uiFS, err := web.DistFS()
	if err != nil {
		log.Fatalf("embedded UI error: %v", err)
	}

	apiSrv := api.NewServer(cfg, database, reg, runtimeMgr, backupMgr, schedSvc, updaterSvc, uiFS)
	if sftpSrv != nil {
		apiSrv.SetSFTPActivity(sftpSrv.Activity)
	}
	var public *http.Server
	if cfg.PublicListen != "" {
		ln, err := net.Listen("tcp", cfg.PublicListen)
		if err != nil {
			log.Fatalf("public listener: %v", err)
		}
		public = &http.Server{Handler: apiSrv.PublicHandler(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
		go func() {
			if err := public.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("public listener: %v", err)
			}
		}()
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		// Close idle keep-alive connections; per-request body deadlines are set
		// by the API handler so large uploads and WebSockets are not cut off.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
	}

	go func() {
		fmt.Printf("\n  Gaksch Outpost v%s\n", config.DisplayVersion())
		fmt.Printf("  Web:    http://localhost%s (%s)\n", formatLocalAddr(cfg.Listen), cfg.Listen)
		if sftpSrv != nil {
			fmt.Printf("  SFTP:       %s\n", cfg.SFTPListen)
		}
		fmt.Printf("  Data Dir:   %s\n", cfg.DataDir)
		fmt.Printf("  Local Docker socket: %t\n\n", config.LocalDockerSocket(cfg.DockerHost))

		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down Gaksch Outpost...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if public != nil {
		_ = public.Shutdown(ctx)
	}
	_ = httpSrv.Shutdown(ctx)
	schedSvc.Stop()
	updaterSvc.Stop()
	runtimeMgr.Shutdown()
	if sftpSrv != nil {
		_ = sftpSrv.Close()
	}
}

// formatLocalAddr returns ":port" when the panel is reachable on localhost.
func formatLocalAddr(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	switch host {
	case "", "127.0.0.1", "localhost", "::1", "0.0.0.0", "::":
		return ":" + port
	}
	return ""
}
