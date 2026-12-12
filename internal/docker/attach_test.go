package docker

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestAttachExitDoesNotOfflineRunningContainer(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin, TokenVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-attach", ShortID: "attach1", Name: "Attach", Game: "minecraft-java", Variant: "paper",
		Version: "1.21.4", Port: 25565, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: "u1", Status: "running",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.CreateContainer(context.Background(), containerName(srv.ID), srv.ID, games.ContainerSpec{Image: "eclipse-temurin:21-jre", Port: 25565})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(context.Background(), cid); err != nil {
		t.Fatal(err)
	}
	clientPipe, serverPipe := net.Pipe()
	t.Cleanup(func() {
		_ = clientPipe.Close()
		_ = serverPipe.Close()
	})
	rt := mgr.getOrCreateRuntime(srv)
	exitCh := make(chan struct{})
	rt.mu.Lock()
	rt.status = "running"
	rt.containerID = cid
	rt.attachConn = clientPipe
	rt.attachGen = 7
	rt.exitCh = exitCh
	rt.mu.Unlock()

	drv, err := mgr.games.Get(srv.Game)
	if err != nil {
		t.Fatal(err)
	}
	// A reader that no longer owns the socket must not change status.
	mgr.finishAttach(srv, rt, drv, cid, clientPipe, 1, exitCh)
	if mgr.GetStatus(srv.ID) != "running" {
		t.Fatalf("stale reader changed status to %s", mgr.GetStatus(srv.ID))
	}

	mgr.finishAttach(srv, rt, drv, cid, clientPipe, 7, exitCh)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.GetStatus(srv.ID) == "offline" {
			t.Fatal("running container was marked offline after the log stream ended")
		}
		info, ierr := eng.InspectContainer(context.Background(), cid)
		if ierr != nil || !info.Running {
			t.Fatalf("live container was removed: info=%v err=%v", info, ierr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAttachExitOfflinesStoppedContainer(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin, TokenVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-down", ShortID: "down1", Name: "Down", Game: "minecraft-java", Variant: "paper",
		Version: "1.21.4", Port: 25566, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.CreateContainer(context.Background(), containerName(srv.ID), srv.ID, games.ContainerSpec{Port: 25566})
	if err != nil {
		t.Fatal(err)
	}
	clientPipe, serverPipe := net.Pipe()
	t.Cleanup(func() {
		_ = clientPipe.Close()
		_ = serverPipe.Close()
	})
	rt := mgr.getOrCreateRuntime(srv)
	exitCh := make(chan struct{})
	rt.mu.Lock()
	rt.status = "running"
	rt.containerID = cid
	rt.attachConn = clientPipe
	rt.attachGen = 3
	rt.exitCh = exitCh
	rt.mu.Unlock()
	mgr.finishAttach(srv, rt, nil, cid, clientPipe, 3, exitCh)
	if mgr.GetStatus(srv.ID) != "offline" {
		t.Fatalf("stopped container status = %s, want offline", mgr.GetStatus(srv.ID))
	}
	select {
	case <-exitCh:
	default:
		t.Fatal("exit channel was not closed")
	}
}
