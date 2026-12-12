package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/games"
)

type pregenStatus struct {
	Supported     bool              `json:"supported"`
	Reason        string            `json:"reason,omitempty"`
	Installed     bool              `json:"installed"`
	ServerRunning bool              `json:"server_running"`
	Task          *games.PregenTask `json:"task,omitempty"`
}

func (s *Server) pregenSupported(srvGame, variant string) (string, bool) {
	if srvGame != "minecraft-java" {
		return "Chunk pre-generation is available for Minecraft Java servers.", false
	}
	if _, ok := games.ChunkyPlatformDir(variant); !ok {
		return "Chunky needs a plugin or mod platform. Vanilla servers cannot run it — switch to Paper, Purpur, Fabric, or Forge first.", false
	}
	return "", true
}

func (s *Server) handleGetPregen(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermConsoleRead)
	if !ok {
		return
	}
	status := pregenStatus{ServerRunning: srv.Status == "running"}
	if reason, supported := s.pregenSupported(srv.Game, srv.Variant); !supported {
		status.Reason = reason
		writeJSON(w, http.StatusOK, status)
		return
	}
	status.Supported = true
	dataDir := s.cfg.ServerDataDir(srv.ID)
	status.Installed = games.DetectChunky(dataDir, srv.Variant)
	task := games.LoadPregenTask(dataDir)
	if status.Installed && status.ServerRunning && s.runtime != nil {
		mark := s.runtime.ConsoleMark(srv.ID)
		if err := s.runtime.SendConsoleQuery(srv.ID, "chunky progress"); err == nil {
			var latest *games.PregenTask
			_ = s.runtime.WaitForConsoleMatch(r.Context(), srv.ID, mark, func(line string) bool {
				percent, processed, eta, rate, finished, parsed := games.ParseChunkyProgress(line)
				if !parsed {
					return false
				}
				if task == nil {
					task = &games.PregenTask{World: "world", Shape: "square"}
				}
				latest = task
				latest.Percent, latest.Processed, latest.ETA, latest.Rate = percent, processed, eta, rate
				if finished {
					latest.State = "finished"
				} else {
					latest.State = "running"
				}
				return finished
			}, 2500*time.Millisecond)
			if latest != nil {
				_ = games.SavePregenTask(dataDir, latest)
				task = latest
			} else if task != nil && task.State == "running" {
				// Chunky keeps saved tasks across restarts but does not run
				// them until told to continue.
				task.State = "paused"
			}
		}
	}
	status.Task = task
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleStartPregen(w http.ResponseWriter, r *http.Request) {
	user, srv, ok := s.loadServerWithPerm(w, r, auth.PermConsoleWrite)
	if !ok {
		return
	}
	var req struct {
		World   string `json:"world"`
		Shape   string `json:"shape"`
		CenterX int    `json:"center_x"`
		CenterZ int    `json:"center_z"`
		Radius  int    `json:"radius"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.World == "" {
		req.World = "world"
	}
	if req.Shape == "" {
		req.Shape = "square"
	}
	command, err := games.PregenStartCommand(req.World, req.Shape, req.CenterX, req.CenterZ, req.Radius)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var status int
	err = s.runtime.WithServerLock(srv.ID, func() error {
		current, err := s.db.GetServer(srv.ID)
		if err != nil {
			status = http.StatusNotFound
			return errors.New("server is unavailable")
		}
		if reason, supported := s.pregenSupported(current.Game, current.Variant); !supported {
			status = http.StatusBadRequest
			return errors.New(reason)
		}
		if current.Status != "running" {
			status = http.StatusBadRequest
			return errors.New("start the server before pre-generating chunks")
		}
		dataDir := s.cfg.ServerDataDir(srv.ID)
		if !games.DetectChunky(dataDir, current.Variant) {
			status = http.StatusBadRequest
			return errors.New("Chunky is not installed on this server")
		}
		if err := s.runtime.SendCommand(srv.ID, command); err != nil {
			status = http.StatusBadRequest
			return err
		}
		task := &games.PregenTask{
			State: "running", World: req.World, Shape: req.Shape,
			CenterX: req.CenterX, CenterZ: req.CenterZ, Radius: req.Radius,
		}
		if err := games.SavePregenTask(dataDir, task); err != nil {
			status = http.StatusInternalServerError
			return err
		}
		s.recordAudit(user, srv.ID, "minecraft.pregen_start", req.World)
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

func (s *Server) handleControlPregen(w http.ResponseWriter, r *http.Request) {
	user, srv, ok := s.loadServerWithPerm(w, r, auth.PermConsoleWrite)
	if !ok {
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	command, err := games.PregenControlCommand(req.Action)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var status int
	err = s.runtime.WithServerLock(srv.ID, func() error {
		current, err := s.db.GetServer(srv.ID)
		if err != nil {
			status = http.StatusNotFound
			return errors.New("server is unavailable")
		}
		if current.Status != "running" {
			status = http.StatusBadRequest
			return errors.New("start the server before controlling pre-generation")
		}
		if err := s.runtime.SendCommand(srv.ID, command); err != nil {
			status = http.StatusBadRequest
			return err
		}
		dataDir := s.cfg.ServerDataDir(srv.ID)
		if task := games.LoadPregenTask(dataDir); task != nil {
			switch req.Action {
			case "pause":
				task.State = "paused"
			case "continue":
				task.State = "running"
			case "cancel":
				task.State = "cancelled"
				task.Percent = 0
			}
			_ = games.SavePregenTask(dataDir, task)
		}
		s.recordAudit(user, srv.ID, "minecraft.pregen_"+req.Action, "")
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
