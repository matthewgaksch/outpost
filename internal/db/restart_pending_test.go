package db

import (
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestRestartPendingClearsOnlyOlderMarks(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.CreateFirstUser(&models.User{ID: "u1", Username: "admin", Email: "admin@example.test", Role: models.RoleAdmin, PasswordHash: "fixture"}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{ID: "s1", ShortID: "s1short", Name: "Proxy", Game: "velocity", Variant: "velocity", Version: "3.5.1", Port: 25577, Protocol: "tcp", MemoryMB: 512, CPULimit: 1, EnvJSON: "{}", Status: "offline", OwnerID: "u1"}
	if err := d.CreateServer(srv); err != nil {
		t.Fatal(err)
	}

	// Unknown servers are ignored rather than creating orphan rows.
	if err := d.MarkRestartPending("x", "missing", ""); err != nil {
		t.Fatal(err)
	}
	if all, _ := d.ListRestartPending(); len(all) != 0 {
		t.Fatalf("orphan marks: %v", all)
	}

	startedBefore := time.Now()
	time.Sleep(2 * time.Millisecond)
	if err := d.MarkRestartPending("Proxy routes changed", "s1"); err != nil {
		t.Fatal(err)
	}
	// A start that began before the change must not clear it.
	if err := d.ClearRestartPending("s1", startedBefore); err != nil {
		t.Fatal(err)
	}
	if p, _ := d.GetRestartPending("s1"); p == nil || p.Reason != "Proxy routes changed" {
		t.Fatalf("mark cleared by an older start: %+v", p)
	}
	if err := d.ClearRestartPending("s1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if p, _ := d.GetRestartPending("s1"); p != nil {
		t.Fatalf("mark not cleared by a newer start: %+v", p)
	}

	// Deleting the server removes its mark.
	if err := d.MarkRestartPending("again", "s1"); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteServer("s1"); err != nil {
		t.Fatal(err)
	}
	if all, _ := d.ListRestartPending(); len(all) != 0 {
		t.Fatalf("mark survived server deletion: %v", all)
	}
}
