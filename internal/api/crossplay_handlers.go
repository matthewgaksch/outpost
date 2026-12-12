package api

import (
	"net/http"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/games"
)

type crossplayStatus struct {
	Plugins         []games.CrossplayPluginStatus `json:"plugins"`
	UpdateAvailable bool                          `json:"update_available"`
}

func (s *Server) handleCheckCrossplayPlugins(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if srv.GeyserPort == 0 {
		writeError(w, http.StatusBadRequest, "this server has no managed cross-play plugins")
		return
	}
	releases, err := games.ResolveCrossplayPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	items, available := releases.Status(s.cfg.ServerDataDir(srv.ID))
	writeJSON(w, http.StatusOK, crossplayStatus{Plugins: items, UpdateAvailable: available})
}

func (s *Server) handleApplyCrossplayPlugins(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if srv.GeyserPort == 0 {
		writeError(w, http.StatusBadRequest, "this server has no managed cross-play plugins")
		return
	}
	releases, err := s.updater.UpdateCrossplayPlugins(srv)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.crossplay_update", srv.Name)
	items, available := releases.Status(s.cfg.ServerDataDir(srv.ID))
	writeJSON(w, http.StatusOK, crossplayStatus{Plugins: items, UpdateAvailable: available})
}
