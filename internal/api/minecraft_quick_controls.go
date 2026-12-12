package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func (s *Server) handleMinecraftGameRules(w http.ResponseWriter, r *http.Request) {
	_, server, ok := s.loadServerWithPerm(w, r, auth.PermConsoleRead)
	if !ok {
		return
	}
	if server.Game != "minecraft-java" && server.Game != "minecraft-bedrock" {
		writeError(w, http.StatusBadRequest, "game rules are available for Minecraft servers")
		return
	}
	result := make(map[string]bool)
	if server.Status == "running" {
		rules := games.MinecraftQuickRules(server)
		mark := s.runtime.ConsoleMark(server.ID)
		for _, name := range rules {
			if err := r.Context().Err(); err != nil {
				return
			}
			if err := s.runtime.SendConsoleQuery(server.ID, "gamerule "+name); err != nil {
				writeError(w, http.StatusServiceUnavailable, "the Minecraft console is unavailable")
				return
			}
		}
		_ = s.runtime.WaitForConsoleMatch(r.Context(), server.ID, mark, func(line string) bool {
			if id, enabled, parsed := games.ParseMinecraftQuickRule(server.Game, line, rules); parsed {
				result[id] = enabled
			}
			return len(result) == len(rules)
		}, 2500*time.Millisecond)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"rules": result})
}

func (s *Server) loadMinecraftQuickControls(w http.ResponseWriter, r *http.Request) (*models.User, *models.Server, bool) {
	user, server, ok := s.loadServerWithPerm(w, r, auth.PermConsoleWrite)
	if ok && server.Game != "minecraft-java" && server.Game != "minecraft-bedrock" {
		writeError(w, http.StatusBadRequest, "quick controls are available for Minecraft servers")
		return nil, nil, false
	}
	return user, server, ok
}

func (s *Server) handleGetMinecraftQuickControls(w http.ResponseWriter, r *http.Request) {
	_, server, ok := s.loadMinecraftQuickControls(w, r)
	if !ok {
		return
	}
	enabled, err := s.db.MinecraftQuickCheatsEnabled(server.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load quick controls")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cheats_enabled": enabled})
}

func (s *Server) handleSetMinecraftQuickControls(w http.ResponseWriter, r *http.Request) {
	user, server, ok := s.loadMinecraftQuickControls(w, r)
	if !ok {
		return
	}
	if !auth.HasPermission(s.db, user, server, auth.PermSettings) {
		writeError(w, http.StatusForbidden, "missing permission: "+auth.PermSettings)
		return
	}
	var req struct {
		CheatsEnabled *bool `json:"cheats_enabled"`
	}
	if err := decodeJSON(r, &req); err != nil || req.CheatsEnabled == nil {
		writeError(w, http.StatusBadRequest, "cheats_enabled must be true or false")
		return
	}
	enabled := *req.CheatsEnabled
	err := s.runtime.WithServerLock(server.ID, func() error {
		return s.db.SetMinecraftQuickCheats(server.ID, enabled)
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not update quick controls")
		return
	}
	s.recordAudit(user, server.ID, "minecraft.quick_cheats", strconv.FormatBool(enabled))
	writeJSON(w, http.StatusOK, map[string]bool{"cheats_enabled": enabled})
}

func (s *Server) handleMinecraftQuickCommand(w http.ResponseWriter, r *http.Request) {
	user, server, ok := s.loadMinecraftQuickControls(w, r)
	if !ok {
		return
	}
	var req struct {
		Action    string `json:"action"`
		Value     string `json:"value"`
		Confirmed bool   `json:"confirmed"`
	}
	if err := decodeJSON(r, &req); err != nil || !req.Confirmed {
		writeError(w, http.StatusBadRequest, "confirm the quick action before sending it")
		return
	}
	var status int
	err := s.runtime.WithServerLock(server.ID, func() error {
		current, err := s.db.GetServer(server.ID)
		if err != nil {
			status = http.StatusNotFound
			return errors.New("server is unavailable")
		}
		command, cheats, err := games.MinecraftQuickCommand(current, req.Action, req.Value)
		if err != nil {
			status = http.StatusBadRequest
			return err
		}
		if cheats {
			enabled, err := s.db.MinecraftQuickCheatsEnabled(server.ID)
			if err != nil {
				status = http.StatusInternalServerError
				return errors.New("could not load quick controls")
			}
			if !enabled {
				status = http.StatusConflict
				return errors.New("cheats are disabled in Quick Server Controls")
			}
		}
		if current.Status != "running" {
			status = http.StatusBadRequest
			return errors.New("wait until the server is online")
		}
		if err := s.runtime.SendCommand(server.ID, command); err != nil {
			status = http.StatusBadRequest
			return err
		}
		s.recordAudit(user, server.ID, "minecraft.quick_command", req.Action)
		return nil
	})
	if err != nil {
		if status == 0 {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
