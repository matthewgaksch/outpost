package updater

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

type Service struct {
	cfg     *config.Config
	db      *db.DB
	games   *games.Registry
	runtime *docker.Manager

	stopCh chan struct{}
	once   sync.Once

	selfMu         sync.Mutex
	applyMu        sync.Mutex
	selfCache      *SelfUpdateInfo
	selfChecked    time.Time
	releaseAPIBase string
}

func NewService(cfg *config.Config, database *db.DB, reg *games.Registry, runtime *docker.Manager) *Service {
	return &Service{
		cfg:            cfg,
		db:             database,
		games:          reg,
		runtime:        runtime,
		stopCh:         make(chan struct{}),
		releaseAPIBase: "https://api.github.com",
	}
}

func (s *Service) Start() {
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.CheckAll(context.Background())
			}
		}
	}()
}

func (s *Service) Stop() {
	s.once.Do(func() {
		close(s.stopCh)
	})
}

func (s *Service) CheckAll(ctx context.Context) {
	servers, err := s.db.ListServers()
	if err != nil {
		return
	}
	for i := range servers {
		srv := &servers[i]
		_, updateAvailable, err := s.CheckServer(ctx, srv)
		if err != nil {
			continue
		}
		if updateAvailable && srv.AutoUpdate {
			if err := s.ApplyUpdate(ctx, srv); err != nil {
				log.Printf("auto-update failed for %s: %v", srv.Name, err)
			}
		}
	}
}

func (s *Service) CheckServer(ctx context.Context, srv *models.Server) (*games.ResolvedBuild, bool, error) {
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		return nil, false, err
	}
	resolved, err := games.ResolveServerBuild(ctx, drv, srv)
	if err != nil {
		return nil, false, err
	}
	srv.LatestBuild = resolved.BuildID
	if err := s.db.UpdateServerLatestBuild(srv.ID, resolved.BuildID); err != nil {
		return nil, false, err
	}
	updateAvailable := (srv.InstalledBuild != "" || srv.GeyserPort != 0) && resolved.BuildID != "" && srv.InstalledBuild != resolved.BuildID
	return resolved, updateAvailable, nil
}

func (s *Service) ApplyUpdate(_ context.Context, srv *models.Server) error {
	if s.runtime == nil {
		return s.ApplyUpdateUnderLock(context.Background(), srv)
	}
	return s.runtime.WithServerLock(srv.ID, func() error {
		return s.ApplyUpdateUnderLock(s.runtime.DetachedContext(), srv)
	})
}

// ApplyUpdateUnderLock applies an update. The caller must hold the server operation lock when a runtime is configured.
func (s *Service) ApplyUpdateUnderLock(ctx context.Context, srv *models.Server) error {
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		return err
	}
	resolved, err := games.ResolveServerBuild(ctx, drv, srv)
	if err != nil {
		return err
	}
	if resolved.Version != "" && !strings.EqualFold(resolved.Version, "latest") && !strings.EqualFold(srv.Version, "latest") && !strings.EqualFold(srv.Version, "LATEST") {
		// Keep an explicit pin. Latest-track servers adopt the resolved version.
	}
	if strings.EqualFold(srv.Version, "latest") || strings.EqualFold(srv.Version, "LATEST") || srv.Version == "" {
		if resolved.Version != "" && !strings.EqualFold(resolved.Version, "latest") && !strings.EqualFold(resolved.Version, "LATEST") {
			srv.Version = resolved.Version
			_ = s.db.UpdateServer(srv)
		}
	}

	wasRunning := false
	prevBuild := srv.InstalledBuild
	if s.runtime != nil {
		running, err := s.runtime.ContainerRunning(ctx, srv)
		if err != nil {
			return fmt.Errorf("inspect container before update: %w", err)
		}
		if running {
			wasRunning = true
			if err := s.runtime.StopLocked(ctx, srv); err != nil {
				return err
			}
			if running, err := s.runtime.ContainerRunning(ctx, srv); err != nil {
				return fmt.Errorf("inspect container after stopping for update: %w", err)
			} else if running {
				return fmt.Errorf("server container is still running")
			}
		}
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	if err := files.RecoverServerDataDir(dataDir); err != nil {
		return err
	}
	if srv.GeyserPort != 0 {
		if err := games.RecoverCrossplayPlugins(dataDir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := s.cfg.SetContainerDataOwner(dataDir); err != nil {
		return fmt.Errorf("set game data ownership: %w", err)
	}
	hostDataDir := s.cfg.HostServerDataDir(srv.ID)
	if games.IsSteamCMDGame(srv.Game) {
		_ = os.WriteFile(filepath.Join(dataDir, games.SteamForceUpdateSentinel), []byte("1"), 0o644)
	}
	srv.InstalledBuild = ""

	var engine games.ContainerRunner
	if s.runtime != nil {
		engine = s.runtime.Engine()
	}
	_, err = drv.Prepare(games.WithContainerUser(ctx, s.cfg.ContainerUser()), srv, dataDir, hostDataDir, engine, func(string) {})
	if err == nil {
		err = s.cfg.SetContainerDataOwner(dataDir)
	}
	if err != nil {
		srv.InstalledBuild = prevBuild
		if wasRunning && s.runtime != nil {
			_ = s.runtime.StartLocked(ctx, srv)
		}
		return err
	}
	if srv.InstalledBuild == "" {
		srv.InstalledBuild = resolved.BuildID
	}
	srv.LatestBuild = resolved.BuildID
	if err := s.db.UpdateServerBuilds(srv.ID, srv.InstalledBuild, srv.LatestBuild); err != nil {
		return err
	}
	if wasRunning && s.runtime != nil {
		return s.runtime.StartLocked(ctx, srv)
	}
	return nil
}
