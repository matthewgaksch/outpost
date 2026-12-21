package api

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
)

// mcpServerConsole returns recent console output. The web panel streams the
// console over a WebSocket, which agents cannot use, so this reads the same
// buffer directly with the same console.read permission check.
func mcpServerConsole(s *Server, _ context.Context, caller *mcpCaller, args map[string]any) (string, error) {
	srv, err := s.db.GetServer(argString(args["server_id"]))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", errors.New("server not found")
		}
		return "", err
	}
	if !auth.HasPermission(s.db, caller.user, srv, auth.PermConsoleRead) {
		return "", errors.New("missing permission: " + auth.PermConsoleRead)
	}
	lines := 200
	if raw := argString(args["lines"]); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			return "", errors.New("lines must be between 1 and 1000")
		}
		lines = n
	}
	status := srv.Status
	var logs []string
	var stats any
	if s.runtime != nil {
		st, l, cs := s.runtime.GetRuntimeSnapshot(srv)
		status, logs = st, l
		if cs != nil {
			stats = cs
		}
	}
	if len(logs) > lines {
		logs = logs[len(logs)-lines:]
	}
	if logs == nil {
		logs = []string{}
	}
	out, err := json.Marshal(map[string]any{
		"server_id": srv.ID,
		"name":      srv.Name,
		"status":    status,
		"stats":     stats,
		"lines":     logs,
	})
	if err != nil {
		return "", err
	}
	return string(out), nil
}
