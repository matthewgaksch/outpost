package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestDashboardBackupCoverage(t *testing.T) {
	s, _, _ := newTestAPI(t)
	owner := &models.User{ID: "owner", Username: "owner", Email: "owner@example.test", Role: models.RoleUser}
	viewer := &models.User{ID: "viewer", Username: "viewer", Email: "viewer@example.test", Role: models.RoleUser}
	for _, u := range []*models.User{owner, viewer} {
		if err := s.db.CreateUser(u); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.CreateServer(&models.Server{ID: "srv", ShortID: "12345678", OwnerID: owner.ID}); err != nil {
		t.Fatal(err)
	}
	check := func(user *models.User, want any) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/servers", nil)
		w := httptest.NewRecorder()
		s.handleListServers(w, r.WithContext(context.WithValue(r.Context(), userCtxKey, user)))
		var views []map[string]any
		if json.Unmarshal(w.Body.Bytes(), &views) != nil || len(views) != 1 || views[0]["has_ready_backup"] != want {
			t.Fatalf("want %v, got %s", want, w.Body.String())
		}
	}
	check(owner, false)
	for _, status := range []string{"failed", "creating", "ready"} {
		if err := s.db.CreateBackup(&models.Backup{ID: status, ServerID: "srv", Status: status}); err != nil {
			t.Fatal(err)
		}
		check(owner, status == "ready")
	}
	if err := s.db.SetServerPermissions("srv", viewer.ID, []string{auth.PermConsoleRead}); err != nil {
		t.Fatal(err)
	}
	check(viewer, nil)
	if err := s.db.SetServerPermissions("srv", viewer.ID, []string{auth.PermBackups}); err != nil {
		t.Fatal(err)
	}
	check(viewer, true)
	if err := s.db.DeleteBackup("ready"); err != nil {
		t.Fatal(err)
	}
	check(owner, false)
}
