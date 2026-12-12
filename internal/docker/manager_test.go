package docker

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestFormatCountdownMessage(t *testing.T) {
	cases := []struct {
		tmpl string
		rem  time.Duration
		want string
	}{
		{"Server shutdown in {minutes}", 5 * time.Minute, "Server shutdown in 5 minutes"},
		{"Server shutdown in {minutes}", 1 * time.Minute, "Server shutdown in 1 minute"},
		{"Server shutdown in {minutes}", 30 * time.Second, "Server shutdown in 30 seconds"},
		{"Server restarting in {minutes} minutes", 1 * time.Minute, "Server restarting in 1 minute"},
		{"Server restarting in {minutes} minutes", 15 * time.Second, "Server restarting in 15 seconds"},
		{"Shutdown in {seconds}s ({time})\nnow", 90 * time.Second, "Shutdown in 90s (1 minute 30 seconds) now"},
	}
	for _, tc := range cases {
		got := FormatCountdownMessage(tc.tmpl, tc.rem)
		if got != tc.want {
			t.Errorf("FormatCountdownMessage(%q, %v) = %q, want %q", tc.tmpl, tc.rem, got, tc.want)
		}
	}
}

func newTestManager(t *testing.T) (*Manager, *db.DB, *MockEngine) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir:     dir,
		HostDataDir: dir,
		JWTSecret:   []byte("0123456789abcdef0123456789abcdef"),
	}
	database, err := db.OpenPath(filepath.Join(dir, "outpost.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	eng := NewMockEngine()
	mgr := NewManager(cfg, database, eng, games.NewRegistry())
	return mgr, database, eng
}

func TestSchedulePowerAndCancel(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID:           "u1",
		Username:     "admin",
		Email:        "admin@example.test",
		PasswordHash: "hash",
		Role:         models.RoleAdmin,
		TokenVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID:       "srv-sched-1",
		ShortID:  "sched1",
		Name:     "Bedrock Test",
		Game:     "minecraft-bedrock",
		Variant:  "bedrock",
		Version:  "latest",
		Port:     19132,
		Protocol: "udp",
		MemoryMB: 1024,
		CPULimit: 1,
		OwnerID:  "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.CreateContainer(context.Background(), "outpost-sched1", srv.ID, games.ContainerSpec{Port: 19132})
	if err != nil {
		t.Fatal(err)
	}
	_ = eng.StartContainer(context.Background(), cid)

	clientPipe, serverPipe := net.Pipe()
	t.Cleanup(func() {
		_ = clientPipe.Close()
		_ = serverPipe.Close()
	})
	// Drain serverPipe writes asynchronously so SendCommand never blocks
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := serverPipe.Read(buf); err != nil {
				return
			}
		}
	}()

	rt := mgr.getOrCreateRuntime(srv)
	rt.mu.Lock()
	rt.status = "running"
	rt.containerID = cid
	rt.attachConn = clientPipe
	rt.mu.Unlock()

	pending, err := mgr.SchedulePower(srv, SchedulePowerOptions{
		Action:        "restart",
		DelaySeconds:  10,
		Message:       "Server restarting in {minutes}",
		FinalMessage:  "Restarting now!",
		CommandPrefix: "say",
	})
	if err != nil {
		t.Fatalf("SchedulePower failed: %v", err)
	}
	if pending.Action != "restart" || pending.DelaySeconds != 10 {
		t.Fatalf("unexpected pending: %+v", pending)
	}
	if mgr.GetPendingPower(srv.ID) == nil {
		t.Fatalf("expected active pending power")
	}

	if ok := mgr.CancelPendingPower(srv.ID); !ok {
		t.Fatalf("expected CancelPendingPower to return true")
	}
	if mgr.GetPendingPower(srv.ID) != nil {
		t.Fatalf("expected pending power cleared after cancel")
	}
	_, logs, _ := mgr.GetRuntimeSnapshot(srv)
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "Announcement: Server restarting in 10 seconds") {
		t.Fatalf("expected initial announcement in logs, got:\n%s", joined)
	}
	if !strings.Contains(joined, "Scheduled power action cancelled") {
		t.Fatalf("expected cancel log entry, got:\n%s", joined)
	}

	// Verify scheduled stop executes and transitions container offline
	_, err = mgr.SchedulePower(srv, SchedulePowerOptions{
		Action:        "stop",
		DelaySeconds:  1,
		Message:       "Shutdown in {seconds}s",
		FinalMessage:  "Goodbye!",
		CommandPrefix: "say",
	})
	if err != nil {
		t.Fatalf("SchedulePower stop failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.GetPendingPower(srv.ID) == nil && mgr.GetStatus(srv.ID) == "offline" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("expected scheduled stop to clear pending (%v) and transition status to offline (got %s)", mgr.GetPendingPower(srv.ID), mgr.GetStatus(srv.ID))
}
