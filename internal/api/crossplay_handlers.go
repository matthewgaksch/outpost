package api

import (
	"net/http"
	"strings"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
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
	platform, ok := games.CrossplayPlatform(srv.Variant)
	if !ok {
		writeError(w, http.StatusBadRequest, "Bedrock cross-play requires Paper, Purpur, Fabric, or Velocity")
		return
	}
	releases, err := games.ResolveCrossplayPlugins(r.Context(), platform, srv.Version)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	items, available := releases.Status(s.cfg.ServerDataDir(srv.ID))
	writeJSON(w, http.StatusOK, crossplayStatus{Plugins: items, UpdateAvailable: available})
}

type crossplayPreview struct {
	Eligible bool                  `json:"eligible"`
	Reason   string                `json:"reason,omitempty"`
	Platform string                `json:"platform,omitempty"`
	Content  []games.ServerContent `json:"content"`
}

// handlePreviewCrossplayEnable validates that a server can gain managed
// Bedrock cross-play and reports any installed mods/plugins Bedrock players
// may not be able to use properly.
func (s *Server) handlePreviewCrossplayEnable(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	preview := crossplayPreview{Content: []games.ServerContent{}}
	switch {
	case srv.GeyserPort != 0:
		preview.Reason = "Bedrock cross-play is already enabled for this server."
	case srv.ProxyID != "":
		preview.Reason = "This server is linked to a Velocity proxy. Enable Bedrock cross-play on the Velocity proxy instead."
	case srv.Game != "minecraft-java" && srv.Game != "velocity":
		preview.Reason = "Bedrock cross-play is only available for Minecraft Java and Velocity servers."
	default:
		platform, supported := games.CrossplayPlatform(srv.Variant)
		switch {
		case !supported:
			preview.Reason = "Geyser needs a plugin or mod platform. Switch this server to Paper, Purpur, or Fabric first — Vanilla and Forge servers cannot run Geyser."
		default:
			preview.Platform = platform
			if _, err := games.ResolveCrossplayPlugins(r.Context(), platform, srv.Version); err != nil {
				preview.Reason = "No verified Geyser and Floodgate builds are available for " + srv.Variant + " " + srv.Version + "."
			} else {
				preview.Eligible = true
				preview.Content = games.DetectServerContent(s.cfg.ServerDataDir(srv.ID))
				if preview.Content == nil {
					preview.Content = []games.ServerContent{}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleEnableCrossplay(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	var req struct {
		AcknowledgeContentWarning bool `json:"acknowledge_content_warning"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if srv.GeyserPort != 0 {
		writeError(w, http.StatusBadRequest, "Bedrock cross-play is already enabled for this server")
		return
	}
	if srv.ProxyID != "" {
		writeError(w, http.StatusConflict, "this server is linked to a Velocity proxy; enable Bedrock cross-play on the Velocity proxy instead")
		return
	}
	if srv.Game != "minecraft-java" && srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "Bedrock cross-play is only available for Minecraft Java and Velocity servers")
		return
	}
	platform, supported := games.CrossplayPlatform(srv.Variant)
	if !supported {
		writeError(w, http.StatusBadRequest, "Geyser needs a plugin or mod platform. Switch this server to Paper, Purpur, or Fabric first — Vanilla and Forge servers cannot run Geyser.")
		return
	}
	content := games.DetectServerContent(s.cfg.ServerDataDir(srv.ID))
	if len(content) > 0 && !req.AcknowledgeContentWarning {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "This server has mods or plugins installed. Bedrock players may not be able to use modded content properly. Review them and confirm to continue.",
			"content": content,
		})
		return
	}
	if _, err := games.ResolveCrossplayPlugins(r.Context(), platform, srv.Version); err != nil {
		writeError(w, http.StatusBadGateway, "no verified Geyser and Floodgate builds for "+srv.Variant+" "+srv.Version)
		return
	}
	s.portsMu.Lock()
	current, err := s.db.GetServer(srv.ID)
	if err != nil || current.GeyserPort != 0 || current.ProxyID != "" || current.Game != srv.Game || current.Variant != srv.Variant || current.Version != srv.Version {
		s.portsMu.Unlock()
		writeError(w, http.StatusConflict, "server changed during compatibility checks, review and retry")
		return
	}
	srv = current
	geyserPort, err := s.allocateGeyserPort(srv.Port, srv.ExtraPorts)
	if err != nil {
		s.portsMu.Unlock()
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	err = s.db.EnableCrossplay(srv, models.PortAllocation{Port: geyserPort, Protocol: "both", Label: "Bedrock (Geyser)"})
	s.portsMu.Unlock()
	if err == db.ErrNotFound {
		writeError(w, http.StatusConflict, "server changed, review and retry")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if srv.Game == "velocity" {
		// Geyser runs on the proxy; Paper/Purpur backends need Floodgate too.
		s.markRestart("Bedrock cross-play enabled", srv.ID)
		if linked, lerr := s.db.ListServersByProxy(srv.ID); lerr == nil {
			for _, b := range linked {
				if v := strings.ToLower(b.Variant); v == "paper" || v == "purpur" {
					s.markRestart("Bedrock cross-play enabled on Velocity proxy "+srv.Name, b.ID)
				}
			}
		}
	}
	s.recordAudit(u, srv.ID, "server.crossplay_enable", srv.Name)
	writeJSON(w, http.StatusOK, s.toServerView(u, *srv))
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
