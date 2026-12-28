package api

import (
	"fmt"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/models"
	"net/http"
	"time"
)

// Readers never wait for a filesystem walk. Slots bound concurrent walks and
// the next request retries when both are busy.
func (s *Server) diskUsage(id string) (int64, bool) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	entry := s.diskCache[id]
	if time.Now().Before(entry.expiresAt) {
		return entry.bytes, false
	}
	if !entry.scanning {
		select {
		case s.scanSlots <- struct{}{}:
			entry.scanning = true
			s.diskCache[id] = entry
			go func() {
				size := files.DirSize(s.cfg.ServerDataDir(id))
				s.diskMu.Lock()
				defer s.diskMu.Unlock()
				<-s.scanSlots
				if s.diskCache[id].invalidated {
					s.diskCache[id] = diskSizeEntry{bytes: entry.bytes}
					return
				}
				s.diskCache[id] = diskSizeEntry{bytes: size, expiresAt: time.Now().Add(time.Minute)}
			}()
		default:
		}
	}
	return entry.bytes, true
}

// Send only an invalidation, never server data. The normal listing request
// rechecks authorization. Reconnect periodically to refresh the visible set.
func (s *Server) workspaceEvents(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var servers []models.Server
	var err error
	if u.Role == models.RoleAdmin {
		servers, err = s.db.ListServers()
	} else {
		servers, err = s.db.ListServersForUser(u.ID)
	}
	if err != nil || s.runtime == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ids := make(map[string]bool, len(servers))
	for _, srv := range servers {
		ids[srv.ID] = true
	}
	changed, stop := s.runtime.WatchStatus(ids)
	defer stop()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	rc := http.NewResponseController(w)
	if rc.Flush() != nil {
		return
	}
	timeout := time.NewTimer(30 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-timeout.C:
			return
		case <-changed:
			if _, err = fmt.Fprint(w, "data: refresh\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}
