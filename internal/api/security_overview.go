package api

import (
	"crypto/sha256"
	"github.com/matthewgaksch/outpost/internal/config"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// PublicHandler is a separate allowlist, never a fallback to the panel router.
func (s *Server) PublicHandler() http.Handler {
	mux := http.NewServeMux()
	spa := s.handleSPA()
	mux.Handle("GET /p/{slug}", spa)
	mux.Handle("GET /assets/", spa)
	mux.Handle("GET /favicon.svg", spa)
	mux.HandleFunc("GET /api/public/pages/{slug}", s.handleGetPublicPage)
	mux.HandleFunc("GET /api/public/pages/{slug}/icon", s.handleGetPublicPageIcon)
	mux.HandleFunc("GET /api/public/pages/{slug}/banner", s.handleGetPublicPageBanner)
	mux.HandleFunc("POST /api/public/pages/{slug}/start", s.handlePublicStartServer)
	return recoverMiddleware(bodyDeadlineMiddleware(securityHeadersMiddleware(s.csrfOriginMiddleware(mux))))
}

type securityActivity struct {
	apiCalls atomic.Uint64
	consoles atomic.Int64
	mu       sync.Mutex
	sessions map[[32]byte]time.Time
	failures [16]struct {
		minute int64
		count  uint64
	}
	sftp func() (int, int64)
}

func (a *securityActivity) failure(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m := now.Unix() / 60
	b := &a.failures[m%16]
	if b.minute != m {
		b.minute = m
		b.count = 0
	}
	b.count++
}
func (a *securityActivity) forget(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(id)))
}
func (a *securityActivity) seen(id string, now time.Time) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		a.sessions = map[[32]byte]time.Time{}
	}
	key := sha256.Sum256([]byte(id))
	if _, ok := a.sessions[key]; !ok && len(a.sessions) >= 4096 {
		for k, t := range a.sessions {
			if now.Sub(t) >= 5*time.Minute {
				delete(a.sessions, k)
			}
		}
		if len(a.sessions) >= 4096 {
			return
		}
	}
	a.sessions[key] = now
}
func (a *securityActivity) recent(now time.Time) (int, uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var count uint64
	for _, b := range a.failures {
		if age := now.Unix()/60 - b.minute; age >= 0 && age < 15 {
			count += b.count
		}
	}
	for k, t := range a.sessions {
		if now.Sub(t) >= 5*time.Minute {
			delete(a.sessions, k)
		}
	}
	return len(a.sessions), count
}

// SetSFTPActivity wires the optional server before listeners start.
func (s *Server) SetSFTPActivity(f func() (int, int64)) { s.activity.sftp = f }
func (s *Server) securityOverview(w http.ResponseWriter, r *http.Request) {
	sessions, failed := s.activity.recent(time.Now())
	result := map[string]any{"sessions": sessions, "failed": failed, "api_calls": s.activity.apiCalls.Load(), "consoles": s.activity.consoles.Load(), "local_socket": config.LocalDockerSocket(s.cfg.DockerHost), "local_required": s.cfg.LocalDockerOnly, "public_listener": s.cfg.PublicListen != "", "checksum": "Not checked"}
	if s.activity.sftp != nil {
		result["sftp_active"], result["sftp_total"] = s.activity.sftp()
	}
	if s.updater != nil {
		result["checksum"] = s.updater.LastChecksumStatus()
	}
	if n, err := s.db.RecentAccessChanges(time.Now().UTC().Add(-24 * time.Hour)); err == nil {
		result["access_changes"] = n
	}
	writeJSON(w, http.StatusOK, result)
}
