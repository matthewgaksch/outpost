package docker

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestCleanupFailedStartKeepsIDWhileRunning(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-clean", ShortID: "shortcln", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.CreateContainer(context.Background(), containerName(srv.ID), srv.ID, games.ContainerSpec{Port: 7777})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(context.Background(), cid); err != nil {
		t.Fatal(err)
	}
	eng.StopLeavesRunning = true
	rt := mgr.getOrCreateRuntime(srv)
	rt.mu.Lock()
	rt.containerID = cid
	rt.mu.Unlock()
	srv.ContainerID = cid

	mgr.cleanupFailedStart(rt, cid)
	rt.mu.Lock()
	got := rt.containerID
	rt.mu.Unlock()
	if got != cid {
		t.Fatalf("cleared container id while it was still running: %q", got)
	}
	mgr.updateStatus(srv, rt, "error")
	fresh, err := database.GetServer(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ContainerID != cid {
		t.Fatalf("database lost container id: %q", fresh.ContainerID)
	}
	info, err := eng.InspectContainer(context.Background(), containerName(srv.ID))
	if err != nil || info == nil || !info.Running {
		t.Fatalf("named container should still be running: %+v %v", info, err)
	}

	eng.StopLeavesRunning = false
	mgr.cleanupFailedStart(rt, cid)
	rt.mu.Lock()
	got = rt.containerID
	rt.mu.Unlock()
	if got != "" {
		t.Fatalf("expected id cleared once the container stopped, got %q", got)
	}
}

func TestContainerRunningFindsNamedAndStoredContainers(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-run", ShortID: "legacy01", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cid, err := eng.CreateContainer(ctx, containerName(srv.ID), srv.ID, games.ContainerSpec{Port: 7777})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	srv.ContainerID = ""
	running, err := mgr.ContainerRunning(ctx, srv)
	if err != nil || !running {
		t.Fatalf("deterministic name: running=%v err=%v", running, err)
	}
	_ = eng.StopContainer(ctx, cid, 1)
	_ = eng.RemoveContainer(ctx, cid, true)

	legacy := legacyContainerName(srv.ShortID)
	cid2, err := eng.CreateContainer(ctx, legacy, srv.ID, games.ContainerSpec{Port: 7777})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(ctx, cid2); err != nil {
		t.Fatal(err)
	}
	srv.ContainerID = cid2
	rt := mgr.getOrCreateRuntime(srv)
	rt.mu.Lock()
	rt.containerID = ""
	rt.mu.Unlock()
	running, err = mgr.ContainerRunning(ctx, srv)
	if err != nil || !running {
		t.Fatalf("stored legacy id: running=%v err=%v", running, err)
	}
}

func TestResumeSaveKeepsLatchUntilWriteSucceeds(t *testing.T) {
	mgr, _, _ := newTestManager(t)
	mgr.ArmSaveResume("srv", "save-on")
	if err := mgr.ResumeSave("srv"); err == nil {
		t.Fatal("expected resume to fail while the console is detached")
	}
	if err := mgr.ResumeSave("srv"); err == nil {
		t.Fatal("failed resume cleared the latch")
	}

	mgr.ArmSaveResume("s2", "save resume")
	mgr.resumeAllSaves()
	if err := mgr.ResumeSave("s2"); err == nil {
		t.Fatal("shutdown resume cleared the latch without writing the command")
	}

	client, server := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	go func() {
		buf := make([]byte, 64)
		_, _ = server.Read(buf)
	}()
	rt := mgr.runtimeByID("srv")
	rt.mu.Lock()
	rt.attachConn = client
	rt.mu.Unlock()
	if err := mgr.ResumeSave("srv"); err != nil {
		t.Fatalf("resume write: %v", err)
	}
	if err := mgr.ResumeSave("srv"); err != nil {
		t.Fatalf("empty latch should be a no-op, got %v", err)
	}
}

// Kill must not wait behind a long operation that holds the server lock.
func TestKillDoesNotWaitForServerLock(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-kill", ShortID: "shortkil", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cid, err := eng.CreateContainer(ctx, containerName(srv.ID), srv.ID, games.ContainerSpec{Port: 7777})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	rt := mgr.getOrCreateRuntime(srv)
	rt.mu.Lock()
	rt.containerID = cid
	rt.mu.Unlock()
	srv.ContainerID = cid
	mgr.updateStatus(srv, rt, "running")

	holding := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = mgr.WithServerLock(srv.ID, func() error {
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	defer close(release)

	killed := make(chan error, 1)
	go func() { killed <- mgr.Kill(ctx, srv) }()
	select {
	case err := <-killed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Kill waited for the server lock")
	}
	info, err := eng.InspectContainer(ctx, cid)
	if err != nil || info == nil || info.Running {
		t.Fatalf("container should be stopped after Kill: %+v %v", info, err)
	}
	if got := mgr.GetStatus(srv.ID); got != "offline" {
		t.Fatalf("status after Kill = %q, want offline", got)
	}
}
