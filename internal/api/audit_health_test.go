package api

import (
	"context"
	"encoding/json"
	"github.com/matthewgaksch/outpost/internal/models"
	"net/http/httptest"
	"testing"
)

func TestAuditFailureHealthAndRedaction(t *testing.T) {
	s, _, _ := newTestAPI(t)
	u := &models.User{ID: "admin", Role: models.RoleAdmin}
	if !s.recordAudit(u, "", "api_key.create", "fixture label") {
		t.Fatal("audit failed")
	}
	rows, err := s.db.ListAuditLogs(1, 0)
	if err != nil || len(rows) != 1 || rows[0].Details != "[redacted]" {
		t.Fatal("expected redaction")
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if s.recordAudit(u, "", "user.update_requested", "fixture") || s.auditFailures.Load() != 1 {
		t.Fatal("missing failure")
	}
	for _, role := range []models.UserRole{models.RoleAdmin, models.RoleUser} {
		req := httptest.NewRequest("GET", "/api/system/info", nil)
		req = req.WithContext(context.WithValue(req.Context(), userCtxKey, &models.User{Role: role}))
		w := httptest.NewRecorder()
		s.handleSystemInfo(w, req)
		var data map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		v, ok := data["audit_write_failures"]
		if ok != (role == models.RoleAdmin) || ok && v != float64(1) {
			t.Fatalf("unexpected health value: %v", v)
		}
	}
}
