package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/models"
)

func (s *Server) wsUpgrader() *websocket.Upgrader {
	return &websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin == "" {
				return strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "same-origin")
			}
			return originMatchesRequest(s.cfg, r, origin)
		},
	}
}

func (s *Server) handleServerWS(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermConsoleRead)
	if !ok {
		return
	}

	conn, err := s.wsUpgrader().Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	s.activity.consoles.Add(1)
	defer s.activity.consoles.Add(-1)
	const wsReadWait = 70 * time.Second
	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(wsReadWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsReadWait))
	})
	connectedUserID := u.ID
	connectedTokenVersion := u.TokenVersion
	apiKeyID := ""
	if id, ok := r.Context().Value(apiKeyIDCtxKey).(string); ok {
		apiKeyID = id
	}
	sessionID, _ := r.Context().Value(sessionIDCtxKey).(string)

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(v)
	}

	status, logs, stats := s.runtime.GetRuntimeSnapshot(srv)
	pending := s.runtime.GetPendingPower(srv.ID)
	if err := sendJSON(map[string]any{
		"type":    "init",
		"status":  status,
		"logs":    logs,
		"stats":   stats,
		"pending": pending,
	}); err != nil {
		return
	}

	sub, unsub := s.runtime.Subscribe(srv)
	defer unsub()

	scopes, isAPIKey := apiScopesFromCtx(r.Context())
	canWriteByScope := !isAPIKey || auth.HasScope(scopes, auth.ScopeWrite)

	// The auth tick below refreshes the user while the reader goroutine checks
	// permissions, so share it through an atomic pointer.
	var current atomic.Pointer[models.User]
	current.Store(u)

	done := make(chan struct{})
	// Reader loop (commands & client ping/close)
	go func() {
		defer close(done)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				continue
			}
			if msg.Type == "command" && msg.Command != "" {
				if canWriteByScope && auth.HasPermission(s.db, current.Load(), srv, auth.PermConsoleWrite) {
					_ = s.runtime.SendCommand(srv.ID, msg.Command)
				}
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()
	authTicker := time.NewTicker(30 * time.Second)
	defer authTicker.Stop()

	for {
		select {
		case <-done:
			return
		case <-authTicker.C:
			fresh, ferr := s.db.GetUserByID(connectedUserID)
			if ferr != nil || fresh.TokenVersion != connectedTokenVersion || !auth.HasPermission(s.db, fresh, srv, auth.PermConsoleRead) {
				return
			}
			if apiKeyID != "" {
				if _, kerr := s.db.GetAPIKeyByID(apiKeyID); kerr != nil {
					return
				}
			}
			if sessionID != "" {
				if revoked, rerr := s.db.IsSessionRevoked(sessionID); rerr != nil || revoked {
					return
				}
			}
			current.Store(fresh)
		case ev, open := <-sub.Ch:
			if !open {
				return
			}
			var err error
			if ev.Type == "pending_power" {
				err = sendJSON(map[string]any{
					"type":    "pending_power",
					"pending": ev.Pending,
				})
			} else {
				err = sendJSON(ev)
			}
			if err != nil {
				return
			}
		case <-pingTicker.C:
			writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err := conn.WriteMessage(websocket.PingMessage, nil)
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}
