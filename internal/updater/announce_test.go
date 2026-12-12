package updater

import (
	"context"
	"github.com/matthewgaksch/outpost/internal/db"
	"path/filepath"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestAutoUpdateWarningMessage(t *testing.T) {
	if got := autoUpdateWarningMessage(5 * time.Minute); got != "Server restarting for an update in 5 minutes. Please wrap up and log off." {
		t.Fatalf("unexpected 5m message: %q", got)
	}
	if got := autoUpdateWarningMessage(time.Minute); got != "Server restarting for an update in 1 minute. Please wrap up and log off." {
		t.Fatalf("unexpected 1m message: %q", got)
	}
	if got := autoUpdateWarningMessage(10 * time.Second); got != "Server restarting for an update in 10 seconds. Please wrap up and log off." {
		t.Fatalf("unexpected 10s message: %q", got)
	}
}

func TestAnnounceAutoUpdateWithoutRuntimeIsNoop(t *testing.T) {
	svc := &Service{stopCh: make(chan struct{})}
	// Must return immediately for every game when no runtime is attached,
	// instead of sleeping through the countdown.
	done := make(chan struct{})
	go func() {
		svc.announceAutoUpdate(context.Background(), &models.Server{Game: "minecraft-bedrock"})
		svc.announceAutoUpdate(context.Background(), &models.Server{Game: "terraria"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("announcement without a runtime blocked")
	}
}

func TestAutoUpdateWarningStepsCountdown(t *testing.T) {
	var total time.Duration
	for _, step := range autoUpdateWarningSteps {
		total += step.wait
	}
	if total < 4*time.Minute || total > 6*time.Minute {
		t.Fatalf("warning countdown should total about five minutes, got %v", total)
	}
	if autoUpdateWarningSteps[0].remaining != 5*time.Minute {
		t.Fatal("first warning should be at five minutes")
	}
}

func TestAutoUpdateRechecksAfterCountdown(t *testing.T) {
	database, err := db.OpenPath(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	user := &models.User{ID: "owner", Username: "owner", Email: "owner@example.test", PasswordHash: "unused", Role: models.RoleAdmin}
	if err := database.CreateUser(user); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{ID: "world", ShortID: "abc12345", Name: "World", Game: "minecraft-java", Variant: "paper", Version: "26.3", InstalledBuild: "a", LatestBuild: "b", OwnerID: user.ID, AutoUpdate: true, Port: 25565}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	old := *srv
	svc := NewService(nil, database, nil, nil)
	for _, change := range []func(*models.Server){
		func(s *models.Server) { s.AutoUpdate = false },
		func(s *models.Server) { s.InstalledBuild = "b" },
		func(s *models.Server) { s.Variant = "fabric" },
	} {
		current := old
		change(&current)
		if err := database.UpdateServer(&current); err != nil {
			t.Fatal(err)
		}
		if err := svc.applyAutomatic(context.Background(), &old, true); err != nil {
			t.Fatal(err)
		}
	}
	svc.Stop()
	if err := svc.applyAutomatic(context.Background(), &old, true); err != nil {
		t.Fatal(err)
	}
}
