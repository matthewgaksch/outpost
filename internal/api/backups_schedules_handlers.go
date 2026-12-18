package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/matthewgaksch/outpost/internal/scheduler"
)

// --- Backups ---

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	list, err := s.db.ListBackups(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []models.Backup{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	var req struct {
		Name  string `json:"name"`
		Notes string `json:"notes"`
	}
	_ = decodeJSON(r, &req)
	b, err := s.backups.Create(r.Context(), srv, req.Name, req.Notes)
	if err != nil {
		if errors.Is(err, backups.ErrBackupSuperseded) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		// A finished local archive is usable even when the remote upload or
		// S3 configuration failed. Tell the panel so it can warn and reload.
		if b != nil && b.Status == "ready" && b.Storage != "s3" {
			s.recordAudit(u, srv.ID, "backup.create", b.Name)
			writeJSON(w, http.StatusCreated, struct {
				models.Backup
				Warning string `json:"warning,omitempty"`
			}{Backup: *b, Warning: err.Error()})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, srv.ID, "backup.create", b.Name)
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	bid := r.PathValue("bid")
	if err := s.backups.Restore(r.Context(), srv, bid); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "backup not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "backup.restore", bid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLockBackup(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	bid := r.PathValue("bid")
	var req struct {
		Locked bool `json:"locked"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	b, err := s.backups.SetLocked(srv.ID, bid, req.Locked)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	bid := r.PathValue("bid")
	b, rc, sizeBytes, err := s.backups.OpenDownload(r.Context(), srv.ID, bid)
	if err != nil {
		if errors.Is(err, backups.ErrBackupNotReady) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "backup not found")
			return
		}
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	defer rc.Close()

	cd := mime.FormatMediaType("attachment", map[string]string{"filename": b.Name + ".tar.gz"})
	if cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Content-Type", "application/gzip")
	if sizeBytes > 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", sizeBytes))
	}
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermBackups)
	if !ok {
		return
	}
	bid := r.PathValue("bid")
	if err := s.backups.Delete(r.Context(), srv.ID, bid); err != nil {
		if errors.Is(err, backups.ErrBackupLocked) || errors.Is(err, backups.ErrBackupPublishing) {
			writeError(w, http.StatusConflict, err.Error())
		} else if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "backup not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(u, srv.ID, "backup.delete", bid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Schedules ---

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	list, err := s.db.ListSchedules(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []models.Schedule{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	var req struct {
		Name     string                  `json:"name"`
		CronExpr string                  `json:"cron_expr"`
		Actions  []models.ScheduleAction `json:"actions"`
		Enabled  bool                    `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.CronExpr = strings.TrimSpace(req.CronExpr)
	if req.Name == "" || req.CronExpr == "" || len(req.Actions) == 0 {
		writeError(w, http.StatusBadRequest, "name, cron_expr, and at least one action are required")
		return
	}
	if err := validateScheduleActions(s.db, u, srv, req.Actions); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	nextRun, err := s.scheduler.ValidateCron(req.CronExpr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid cron expression: "+err.Error())
		return
	}

	sched := &models.Schedule{
		ID:        uuid.NewString(),
		ServerID:  srv.ID,
		Name:      req.Name,
		CronExpr:  req.CronExpr,
		Actions:   req.Actions,
		Enabled:   req.Enabled,
		NextRunAt: nextRun,
	}
	if err := s.db.CreateSchedule(sched); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.scheduler.SyncSchedule(sched)
	writeJSON(w, http.StatusCreated, sched)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	sched, err := s.db.GetSchedule(sid)
	if err != nil || sched.ServerID != srv.ID {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	var req struct {
		Name     *string                  `json:"name"`
		CronExpr *string                  `json:"cron_expr"`
		Actions  *[]models.ScheduleAction `json:"actions"`
		Enabled  *bool                    `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		sched.Name = strings.TrimSpace(*req.Name)
	}
	if req.CronExpr != nil && strings.TrimSpace(*req.CronExpr) != "" {
		next, err := s.scheduler.ValidateCron(strings.TrimSpace(*req.CronExpr))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid cron expression: "+err.Error())
			return
		}
		sched.CronExpr = strings.TrimSpace(*req.CronExpr)
		sched.NextRunAt = next
	}
	if req.Actions != nil {
		sched.Actions = *req.Actions
	}
	if req.Enabled != nil {
		sched.Enabled = *req.Enabled
	}
	// Every update, including an enable-only toggle, rechecks the stored actions.
	if err := validateScheduleActions(s.db, u, srv, sched.Actions); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.UpdateSchedule(sched); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.scheduler.SyncSchedule(sched)
	writeJSON(w, http.StatusOK, sched)
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	sched, err := s.db.GetSchedule(sid)
	if err != nil || sched.ServerID != srv.ID {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	s.scheduler.RemoveSchedule(sid)
	if err := s.db.DeleteSchedule(sid); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRunSchedule(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	sched, err := s.db.GetSchedule(sid)
	if err != nil || sched.ServerID != srv.ID {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	u := userFromCtx(r.Context())
	if err := validateScheduleActions(s.db, u, srv, sched.Actions); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	runCtx := context.Background()
	if s.runtime != nil {
		runCtx = s.runtime.DetachedContext()
	}
	run, err := s.scheduler.RunNow(runCtx, sid)
	if errors.Is(err, scheduler.ErrScheduleRunning) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil && run == nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleListScheduleRuns(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSchedules)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	sched, err := s.db.GetSchedule(sid)
	if err != nil || sched.ServerID != srv.ID {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	runs, err := s.db.ListScheduleRuns(sid, 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if runs == nil {
		runs = []models.ScheduleRun{}
	}
	writeJSON(w, http.StatusOK, runs)
}

func validateScheduleActions(database *db.DB, u *models.User, srv *models.Server, actions []models.ScheduleAction) error {
	if u == nil {
		return errors.New("authentication required")
	}
	for i := range actions {
		perm, err := auth.ScheduleActionPermission(actions[i].Type)
		if err != nil {
			return err
		}
		if actions[i].Type == "command" {
			actions[i].Payload = strings.ReplaceAll(strings.ReplaceAll(actions[i].Payload, "\r", ""), "\n", "")
		}
		if actions[i].DelaySeconds < 0 || actions[i].DelaySeconds > 86400 {
			return errors.New("delay_seconds must be between 0 and 86400")
		}
		if !auth.HasPermission(database, u, srv, perm) {
			return fmt.Errorf("missing permission for action %s", actions[i].Type)
		}
	}
	return nil
}
