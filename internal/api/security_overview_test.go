package api

import (
	"context"
	"github.com/matthewgaksch/outpost/internal/models"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPublicListenerAllowlist(t *testing.T) {
	s, _, _ := newTestAPI(t)
	h := s.PublicHandler()
	for path, status := range map[string]int{"/p/fixture": 200, "/api/system/security": 404, "/api/auth/me": 404, "/api/servers": 404, "/settings": 404, "/ws/console": 404} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Errorf("%s got %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/system/security", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
}
func TestSecurityOverviewCounters(t *testing.T) {
	s, _, _ := newTestAPI(t)
	now := time.Now()
	s.activity.failure(now.Add(-18 * time.Minute))
	s.activity.failure(now)
	s.activity.seen("old", now.Add(-6*time.Minute))
	s.activity.seen("fixture", now)
	s.activity.seen("fixture", now)
	if n, f := s.activity.recent(now); n != 1 || f != 1 {
		t.Fatalf("sessions %d failures %d", n, f)
	}
	s.SetSFTPActivity(func() (int, int64) { return 1, 3 })
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	s.securityOverview(w, r.WithContext(context.WithValue(r.Context(), userCtxKey, &models.User{Role: models.RoleAdmin})))
	if !strings.Contains(w.Body.String(), `"sftp_total":3`) || strings.Contains(w.Body.String(), "fixture") {
		t.Fatal("unexpected telemetry")
	}
	s.activity.forget("fixture")
	if n, _ := s.activity.recent(now); n != 0 {
		t.Fatal("signed-out session counted")
	}
}
