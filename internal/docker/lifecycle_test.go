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
	mgr, database, _ := newTestManager(t)
	if err := database.CreateUser(&models.User{ID: "u", Username: "tester", Email: "t@example.test", PasswordHash: "x", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"srv", "s2"} {
		if err := database.CreateServer(&models.Server{ID: id, ShortID: id, Game: "minecraft-java", OwnerID: "u", Name: id, Port: 25565 + len(id)}); err != nil {
			t.Fatal(err)
		}
		mgr.runtimeByID(id).containerID = "cid-" + id
	}
	if err := mgr.ArmSaveResume("srv", "save-on"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ResumeSave("srv"); err == nil {
		t.Fatal("expected resume to fail while the console is detached")
	}
	if err := mgr.ResumeSave("srv"); err == nil {
		t.Fatal("failed resume cleared the latch")
	}

	if err := mgr.ArmSaveResume("s2", "save resume"); err != nil {
		t.Fatal(err)
	}
	mgr.resumeAllSaves()
	if err := mgr.ResumeSave("s2"); err == nil {
		t.Fatal("shutdown resume cleared the latch without writing the command")
	}

	// A new manager has no in-memory latch after a crash.
	mgr = NewManager(mgr.cfg, database, NewMockEngine(), games.NewRegistry())
	if err := mgr.recoverSave(&models.Server{ID: "s2", ContainerID: "replacement"}); err != nil {
		t.Fatal(err)
	}
	if cid, _, err := database.PendingSaveResume("s2"); err != nil || cid != "" {
		t.Fatalf("stale resume %q %v", cid, err)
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
	rt.containerID = "cid-srv"
	rt.mu.Unlock()
	if err := mgr.recoverSave(&models.Server{ID: "srv", ContainerID: "cid-srv"}); err != nil {
		t.Fatalf("resume write: %v", err)
	}
	if cid, _, err := database.PendingSaveResume("srv"); err != nil || cid != "" {
		t.Fatalf("resume still pending %q %v", cid, err)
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

type pausedImageCheck struct {
	Engine
	entered, resume chan struct{}
}

func (e *pausedImageCheck) ImageExists(ctx context.Context, ref string) (bool, error) {
	close(e.entered)
	<-e.resume
	return true, nil
}

func TestKillDuringPreparation(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{ID: "u", Username: "admin", Email: "admin@example.test", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{ID: "kill-prep", ShortID: "killprep", OwnerID: "u", Game: "valheim", Variant: "public", Name: "Test", Port: 2456, Protocol: "udp", MemoryMB: 1024, CPULimit: 1}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	gate := &pausedImageCheck{eng, make(chan struct{}), make(chan struct{})}
	mgr.engine = gate
	snapshot := *srv
	done := make(chan error, 1)
	go func() { done <- mgr.Start(context.Background(), srv) }()
	select {
	case <-gate.entered:
	case err := <-done:
		t.Fatalf("start: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
	err := mgr.Kill(context.Background(), &snapshot)
	close(gate.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Error("start succeeded after Kill")
	}
	if status := mgr.GetStatus(srv.ID); status != "offline" {
		t.Errorf("status after Kill: %s", status)
	}
	if running, err := mgr.ContainerRunning(context.Background(), srv); err != nil || running {
		t.Errorf("running=%v err=%v", running, err)
	}

	// A fresh operation may start again. A recovery inside an operation
	// already holding the lock when Kill arrives may not.
	mgr.engine = eng
	err = mgr.WithServerLock(srv.ID, func() error {
		if err := mgr.Kill(t.Context(), &snapshot); err != nil {
			return err
		}
		return mgr.StartLocked(t.Context(), srv)
	})
	if err != context.Canceled {
		t.Fatalf("recovery after Kill: %v", err)
	}
	if err := mgr.Start(t.Context(), srv); err != nil {
		t.Fatalf("fresh start: %v", err)
	}
}
