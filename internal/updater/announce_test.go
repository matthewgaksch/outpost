package updater

import (
	"context"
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
