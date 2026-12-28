package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

// proxyLoopbackError explains why a Velocity proxy cannot be bound to 127.0.0.1:
// it is the public entry point, so players would be unable to reach it.
const proxyLoopbackError = "a Velocity proxy is the public entry point for players and cannot be bound to 127.0.0.1; bind its backend servers instead"

type ServerView struct {
	HasReadyBackup *bool `json:"has_ready_backup,omitempty"`
	models.Server
	ProxyName string `json:"proxy_name,omitempty"`
	// RestartReason is set when a configuration change only takes effect
	// after the server next starts (Velocity routes, links, cross-play).
	RestartReason string                     `json:"restart_reason,omitempty"`
	Stats         *docker.ContainerStats     `json:"stats,omitempty"`
	DiskPending   bool                       `json:"disk_pending,omitempty"`
	DiskBytes     int64                      `json:"disk_bytes"`
	Permissions   []string                   `json:"permissions"`
	PendingPower  *docker.PendingPowerAction `json:"pending_power,omitempty"`
}

func (s *Server) toServerView(u *models.User, srv models.Server) ServerView {
	proxyName := ""
	if srv.ProxyID != "" {
		if proxy, err := s.db.GetServer(srv.ProxyID); err == nil && proxy != nil {
			proxyName = proxy.Name
		}
	}
	view := s.toServerViewWithProxyName(u, srv, proxyName)
	view.DiskBytes, view.DiskPending = s.diskUsage(srv.ID)
	return view
}

func (s *Server) toServerViewWithProxyName(u *models.User, srv models.Server, proxyName string) ServerView {
	perms, _ := auth.EffectivePermissions(s.db, u, &srv)
	return s.renderServerView(srv, proxyName, perms, s.restartReason(srv.ID))
}

func (s *Server) renderServerView(srv models.Server, proxyName string, perms []string, restart string) ServerView {
	if s.runtime != nil {
		srv.Status = s.runtime.GetStatus(srv.ID)
	}
	var stats *docker.ContainerStats
	if s.runtime != nil {
		stats = s.runtime.GetStats(srv.ID)
	}
	var pendingPower *docker.PendingPowerAction
	if s.runtime != nil {
		pendingPower = s.runtime.GetPendingPower(srv.ID)
	}
	diskBytes := s.getCachedDiskSize(srv.ID)
	return ServerView{
		Server:        srv,
		ProxyName:     proxyName,
		Stats:         stats,
		DiskBytes:     diskBytes,
		Permissions:   perms,
		PendingPower:  pendingPower,
		RestartReason: restart,
	}
}

// restartReason returns why the server needs a restart, or "" if it does not.
func (s *Server) restartReason(serverID string) string {
	p, err := s.db.GetRestartPending(serverID)
	if err != nil || p == nil {
		return ""
	}
	if p.Reason == "" {
		return "Configuration changed"
	}
	return p.Reason
}

// markRestart flags servers whose generated configuration changed. Failing to
// record the reminder must not fail the change itself, so errors are logged.
func (s *Server) markRestart(reason string, serverIDs ...string) {
	if err := s.db.MarkRestartPending(reason, serverIDs...); err != nil {
		log.Printf("mark pending restart (%s): %v", reason, err)
	}
}

func (s *Server) handleListGames(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"games":       s.games.ListMeta(),
		"permissions": auth.AllPermissions,
	})
}

func (s *Server) handleGameVersions(w http.ResponseWriter, r *http.Request) {
	gameID := r.PathValue("game")
	variant := r.URL.Query().Get("variant")
	drv, err := s.games.Get(gameID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	versions, err := drv.ListVersions(r.Context(), variant)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var list []models.Server
	var err error
	if u.Role == models.RoleAdmin {
		list, err = s.db.ListServers()
	} else {
		list, err = s.db.ListServersForUser(u.ID)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pending, err := s.db.ListRestartPending()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot list pending restarts")
		return
	}
	var grants map[string][]string
	if u.Role != models.RoleAdmin {
		grants, err = s.db.ListUserGrants(u.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot list server permissions")
			return
		}
	}
	proxyNames := make(map[string]string, len(list))
	for _, srv := range list {
		proxyNames[srv.ID] = srv.Name
	}
	ready, coverageErr := s.db.ServersWithReadyBackups()
	if coverageErr != nil {
		log.Printf("dashboard backup coverage: %v", coverageErr)
	}
	views := make([]ServerView, 0, len(list))
	for _, srv := range list {
		proxyName := proxyNames[srv.ProxyID]
		if _, ok := proxyNames[srv.ProxyID]; !ok && srv.ProxyID != "" {
			if proxy, err := s.db.GetServer(srv.ProxyID); err == nil && proxy != nil {
				proxyName = proxy.Name
			}
			proxyNames[srv.ProxyID] = proxyName
		}
		perms := auth.AllPermissions
		if u.Role != models.RoleAdmin && srv.OwnerID != u.ID {
			raw, ok := grants[srv.ID]
			if !ok {
				continue
			}
			perms = auth.SanitizePermissions(raw)
		}
		restart := ""
		if mark, ok := pending[srv.ID]; ok {
			restart = mark.Reason
			if restart == "" {
				restart = "Configuration changed"
			}
		}
		view := s.renderServerView(srv, proxyName, perms, restart)
		if coverageErr == nil && slices.Contains(view.Permissions, auth.PermBackups) {
			hasBackup := ready[srv.ID]
			view.HasReadyBackup = &hasBackup
		}
		if r.URL.Query().Get("summary") != "1" {
			view.DiskBytes, view.DiskPending = s.diskUsage(srv.ID)
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var req struct {
		Name             string                  `json:"name"`
		Game             string                  `json:"game"`
		Variant          string                  `json:"variant"`
		Version          string                  `json:"version"`
		Port             int                     `json:"port"`
		ExtraPorts       []models.PortAllocation `json:"extra_ports"`
		Crossplay        bool                    `json:"crossplay"`
		BindLoopback     bool                    `json:"bind_loopback"`
		MemoryMB         int                     `json:"memory_mb"`
		MemoryOverheadMB int                     `json:"memory_overhead_mb"`
		CPULimit         float64                 `json:"cpu_limit"`
		MaxBackups       int                     `json:"max_backups"`
		JavaVersion      string                  `json:"java_version"`
		ExtraArgs        string                  `json:"extra_args"`
		RestartPolicy    string                  `json:"restart_policy"`
		AutoUpdate       bool                    `json:"auto_update"`
		AutoStart        bool                    `json:"auto_start"`
		StartNow         bool                    `json:"start_now"`
		AcceptEULA       bool                    `json:"accept_eula"`
		Config           map[string]string       `json:"config"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	if req.Crossplay {
		if req.Game == "velocity" {
			if req.Variant == "" {
				req.Variant = "velocity"
			}
		} else {
			if req.Variant == "" {
				req.Variant = "paper"
			}
			if (req.Game != "" && req.Game != "minecraft-java") ||
				(req.Variant != "paper" && req.Variant != "fabric") ||
				(req.Version != "" && req.Version != games.CrossplayVersion) ||
				(req.JavaVersion != "" && req.JavaVersion != "25") {
				writeError(w, http.StatusBadRequest, "managed cross-play requires Paper or Fabric "+games.CrossplayVersion+" with Java 25")
				return
			}
			req.Game, req.Version = "minecraft-java", games.CrossplayVersion
			if req.Config == nil {
				req.Config = make(map[string]string)
			}
			req.Config["online-mode"] = "true"
			req.Config["enforce-secure-profile"] = "false"
		}
	}
	if (req.Game == "minecraft-java" || req.Game == "minecraft-bedrock") && !req.AcceptEULA {
		writeError(w, http.StatusBadRequest, "you must accept the Minecraft EULA to create a Minecraft server")
		return
	}
	drv, err := s.games.Get(req.Game)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	meta := drv.Meta()
	if req.Game == "minecraft-bedrock" {
		if err := games.ValidateBedrockIP(req.Config); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Variant == "" && len(meta.Variants) > 0 {
		req.Variant = meta.Variants[0].ID
	}
	if req.Version == "" {
		vers, _ := drv.ListVersions(r.Context(), req.Variant)
		if len(vers) > 0 {
			req.Version = vers[0].Version
		}
	}
	if req.Game == "velocity" {
		if err := games.ValidateVelocityVersion(req.Version); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.portsMu.Lock()
	defer s.portsMu.Unlock()
	port := req.Port
	if port <= 0 {
		port, err = s.db.NextAvailablePort(meta.DefaultPort, meta.Protocol)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to allocate game port")
			return
		}
	}
	if err := s.validatePort(port, meta.Protocol, ""); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	memMB := req.MemoryMB
	if memMB == 0 {
		if meta.DefaultMemoryMB > 0 {
			memMB = meta.DefaultMemoryMB
		} else {
			memMB = 2048
		}
	}
	if memMB < 512 || memMB > 262144 {
		writeError(w, http.StatusBadRequest, "memory_mb must be between 512 and 262144")
		return
	}
	cpuLimit := req.CPULimit
	if cpuLimit == 0 {
		cpuLimit = 2.0
	}
	if cpuLimit < 0.25 || cpuLimit > 128 {
		writeError(w, http.StatusBadRequest, "cpu_limit must be between 0.25 and 128")
		return
	}
	if req.MaxBackups < 0 || req.MaxBackups > 1000 {
		writeError(w, http.StatusBadRequest, "max_backups must be between 0 and 1000")
		return
	}
	if req.MemoryOverheadMB != 0 && (req.MemoryOverheadMB < 256 || req.MemoryOverheadMB > 8192) {
		writeError(w, http.StatusBadRequest, "memory_overhead_mb must be 0 (auto) or between 256 and 8192")
		return
	}
	if req.MemoryOverheadMB == 0 && req.Game == "minecraft-java" && (req.Variant == "fabric" || req.Variant == "forge") {
		// Modded servers need more native memory than the JVM heap shows; new
		// ones start with a visible 1 GiB allowance that admins can change.
		req.MemoryOverheadMB = 1024
	}
	req.RestartPolicy = strings.TrimSpace(req.RestartPolicy)
	if req.RestartPolicy != "" && req.RestartPolicy != "on-failure" && req.RestartPolicy != "unless-stopped" {
		writeError(w, http.StatusBadRequest, "restart_policy must be empty, on-failure, or unless-stopped")
		return
	}

	extraPorts := req.ExtraPorts
	if extraPorts == nil && len(meta.DefaultExtraPorts) > 0 {
		extraPorts = make([]models.PortAllocation, 0, len(meta.DefaultExtraPorts))
		usedLocal := map[string]bool{fmt.Sprintf("%d/%s", port, meta.Protocol): true}
		for _, dp := range meta.DefaultExtraPorts {
			proto := dp.Protocol
			if proto == "" {
				proto = "tcp"
			}
			p, _ := s.db.NextAvailablePort(dp.Port, proto)
			for p == port || usedLocal[fmt.Sprintf("%d/%s", p, proto)] {
				p++
			}
			usedLocal[fmt.Sprintf("%d/%s", p, proto)] = true
			extraPorts = append(extraPorts, models.PortAllocation{
				Port:     p,
				Protocol: proto,
				Label:    dp.Label,
			})
		}
	}
	validatedExtra, err := s.validateExtraPorts(extraPorts, port, meta.Protocol, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	geyserPort := 0
	if req.Crossplay {
		geyserPort, err = s.allocateGeyserPort(port, validatedExtra)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		validatedExtra = append(validatedExtra, models.PortAllocation{Port: geyserPort, Protocol: "both", Label: "Bedrock (Geyser)"})
	}

	shortID, err := auth.NewShortID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to allocate server id")
		return
	}
	if err := games.ValidateGameVersion(req.Version); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := games.ValidateGameVersion(req.Variant); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Game == "velocity" && req.BindLoopback {
		writeError(w, http.StatusBadRequest, proxyLoopbackError)
		return
	}
	proxySecret := ""
	if req.Game == "velocity" {
		sec, serr := games.GenerateProxySecret()
		if serr != nil {
			writeError(w, http.StatusInternalServerError, "failed to generate proxy secret")
			return
		}
		proxySecret = sec
	}
	srv := &models.Server{
		ID:               uuid.NewString(),
		ShortID:          shortID,
		Name:             req.Name,
		Game:             req.Game,
		Variant:          req.Variant,
		Version:          req.Version,
		AutoUpdate:       req.AutoUpdate,
		AutoStart:        req.AutoStart,
		Port:             port,
		Protocol:         meta.Protocol,
		ExtraPorts:       validatedExtra,
		GeyserPort:       geyserPort,
		ProxySecret:      proxySecret,
		BindLoopback:     req.BindLoopback,
		MemoryMB:         memMB,
		MemoryOverheadMB: req.MemoryOverheadMB,
		CPULimit:         cpuLimit,
		MaxBackups:       req.MaxBackups,
		JavaVersion:      req.JavaVersion,
		ExtraArgs:        req.ExtraArgs,
		RestartPolicy:    req.RestartPolicy,
		EnvJSON:          "{}",
		Status:           "offline",
		OwnerID:          u.ID,
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(req.Config) > 0 {
		if err := drv.WriteConfig(dataDir, req.Config); err != nil {
			_ = os.RemoveAll(dataDir)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.cfg.SetContainerDataOwner(dataDir); err != nil {
		_ = os.RemoveAll(dataDir)
		writeError(w, http.StatusInternalServerError, "set game data ownership: "+err.Error())
		return
	}

	if err := s.db.CreateServer(srv); err != nil {
		_ = os.RemoveAll(dataDir)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, srv.ID, "server.create", srv.Game+"/"+srv.Variant+" "+srv.Version)

	if req.StartNow && s.runtime != nil {
		s.runtime.QueueStart(*srv, false)
	}

	writeJSON(w, http.StatusCreated, s.toServerView(u, *srv))
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, "")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.toServerView(u, *srv))
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	var req struct {
		Name             *string                  `json:"name"`
		Port             *int                     `json:"port"`
		EnableNetherNet  bool                     `json:"enable_nethernet"`
		ExtraPorts       *[]models.PortAllocation `json:"extra_ports"`
		BindLoopback     *bool                    `json:"bind_loopback"`
		MemoryMB         *int                     `json:"memory_mb"`
		MemoryOverheadMB *int                     `json:"memory_overhead_mb"`
		CPULimit         *float64                 `json:"cpu_limit"`
		MaxBackups       *int                     `json:"max_backups"`
		JavaVersion      *string                  `json:"java_version"`
		ExtraArgs        *string                  `json:"extra_args"`
		RestartPolicy    *string                  `json:"restart_policy"`
		AutoUpdate       *bool                    `json:"auto_update"`
		AutoStart        *bool                    `json:"auto_start"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	isAdmin := hasAdminAccess(r)
	if !isAdmin && (req.EnableNetherNet || req.Port != nil || req.ExtraPorts != nil || req.BindLoopback != nil || req.MemoryMB != nil || req.MemoryOverheadMB != nil || req.CPULimit != nil || req.MaxBackups != nil || req.JavaVersion != nil || req.ExtraArgs != nil || req.RestartPolicy != nil) {
		writeError(w, http.StatusForbidden, "only administrators can modify server resources, ports, retention, or JVM flags")
		return
	}
	s.portsMu.Lock()
	defer s.portsMu.Unlock()
	srv, err := s.db.GetServer(srv.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		srv.Name = strings.TrimSpace(*req.Name)
	}
	portChanged := false
	if req.EnableNetherNet {
		if srv.Game != "minecraft-bedrock" || srv.Protocol != "udp" {
			writeError(w, http.StatusBadRequest, "NetherNet migration requires a UDP-only Bedrock server")
			return
		}
		if srv.Status != "offline" || (s.runtime != nil && s.runtime.GetStatus(srv.ID) != "offline") {
			writeError(w, http.StatusConflict, "stop the Bedrock server before enabling NetherNet")
			return
		}
		srv.Protocol = "both"
	}
	if req.Port != nil && *req.Port != srv.Port {
		srv.Port = *req.Port
		portChanged = true
	}
	if portChanged || req.EnableNetherNet {
		if err := s.validatePort(srv.Port, srv.Protocol, srv.ID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.ExtraPorts != nil {
		validatedExtra, err := s.validateExtraPorts(*req.ExtraPorts, srv.Port, srv.Protocol, srv.ID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		srv.ExtraPorts = validatedExtra
	} else if (portChanged || req.EnableNetherNet) && len(srv.ExtraPorts) > 0 {
		validatedExtra, err := s.validateExtraPorts(srv.ExtraPorts, srv.Port, srv.Protocol, srv.ID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		srv.ExtraPorts = validatedExtra
	}
	if srv.GeyserPort != 0 {
		managedPort := false
		for _, ep := range srv.ExtraPorts {
			if ep.Port == srv.GeyserPort && ep.Protocol == "both" {
				managedPort = true
				break
			}
		}
		if !managedPort {
			writeError(w, http.StatusBadRequest, "the managed Bedrock port must use both TCP and UDP")
			return
		}
		if srv.Game != "velocity" && req.JavaVersion != nil && *req.JavaVersion != "" && *req.JavaVersion != "25" {
			writeError(w, http.StatusBadRequest, "managed cross-play requires Java 25")
			return
		}
	}
	if req.BindLoopback != nil {
		if *req.BindLoopback && srv.Game == "velocity" {
			writeError(w, http.StatusBadRequest, proxyLoopbackError)
			return
		}
		srv.BindLoopback = *req.BindLoopback
	}
	if req.MemoryMB != nil {
		if *req.MemoryMB < 512 || *req.MemoryMB > 262144 {
			writeError(w, http.StatusBadRequest, "memory_mb must be between 512 and 262144")
			return
		}
		srv.MemoryMB = *req.MemoryMB
	}
	if req.MemoryOverheadMB != nil {
		if *req.MemoryOverheadMB != 0 && (*req.MemoryOverheadMB < 256 || *req.MemoryOverheadMB > 8192) {
			writeError(w, http.StatusBadRequest, "memory_overhead_mb must be 0 (auto) or between 256 and 8192")
			return
		}
		srv.MemoryOverheadMB = *req.MemoryOverheadMB
	}
	if req.RestartPolicy != nil {
		rp := strings.TrimSpace(*req.RestartPolicy)
		if rp != "" && rp != "on-failure" && rp != "unless-stopped" {
			writeError(w, http.StatusBadRequest, "restart_policy must be empty, on-failure, or unless-stopped")
			return
		}
		srv.RestartPolicy = rp
	}
	if req.CPULimit != nil {
		if *req.CPULimit < 0.25 || *req.CPULimit > 128 {
			writeError(w, http.StatusBadRequest, "cpu_limit must be between 0.25 and 128")
			return
		}
		srv.CPULimit = *req.CPULimit
	}
	if req.MaxBackups != nil {
		if *req.MaxBackups < 0 || *req.MaxBackups > 1000 {
			writeError(w, http.StatusBadRequest, "max_backups must be between 0 and 1000")
			return
		}
		srv.MaxBackups = *req.MaxBackups
	}
	if req.JavaVersion != nil {
		srv.JavaVersion = *req.JavaVersion
	}
	if req.ExtraArgs != nil {
		srv.ExtraArgs = *req.ExtraArgs
	}
	if req.AutoUpdate != nil {
		srv.AutoUpdate = *req.AutoUpdate
	}
	if req.AutoStart != nil {
		srv.AutoStart = *req.AutoStart
	}

	if err := s.db.UpdateServer(srv); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if portChanged {
		s.syncServerPortToConfig(srv)
		if srv.ProxyID != "" {
			s.markRestart("A linked backend's port changed", srv.ProxyID)
		}
	}
	s.recordAudit(u, srv.ID, "server.update", srv.Name)
	writeJSON(w, http.StatusOK, s.toServerView(u, *srv))
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if !hasAdminAccess(r) && srv.OwnerID != u.ID {
		writeError(w, http.StatusForbidden, "only the owner or an admin can delete a server")
		return
	}
	if s.runtime != nil {
		if err := s.runtime.RemoveServerContainer(s.runtime.DetachedContext(), srv); err != nil {
			writeError(w, http.StatusConflict, "failed to remove the server container: "+err.Error())
			return
		}
	}
	if list, err := s.db.ListSchedules(srv.ID); err == nil && s.scheduler != nil {
		for _, sc := range list {
			s.scheduler.RemoveSchedule(sc.ID)
		}
	}
	if s.backups != nil {
		s.backups.DeleteAllForServer(context.WithoutCancel(r.Context()), srv.ID)
	}
	_ = os.RemoveAll(s.cfg.ServerDataDir(srv.ID))
	_ = os.RemoveAll(s.cfg.BackupsDir(srv.ID))
	_ = os.Remove(s.cfg.ServerBannerPath(srv.ID))

	if srv.Game == "velocity" {
		if linked, err := s.db.ListServersByProxy(srv.ID); err == nil {
			for _, b := range linked {
				backendDir := s.cfg.ServerDataDir(b.ID)
				_ = s.withBackendLock(b.ID, func() error {
					if uerr := games.UnconfigureBackendProxy(backendDir, b.Variant); uerr != nil {
						return uerr
					}
					return s.cfg.SetContainerDataOwner(backendDir)
				})
				s.markRestart("Its Velocity proxy was deleted", b.ID)
			}
		}
		_ = s.db.ClearProxyLinksForProxy(srv.ID)
		if s.runtime != nil {
			_ = s.runtime.RemoveProxyNetwork(context.Background(), srv.ShortID)
		}
	}
	if srv.ProxyID != "" {
		_ = s.db.DeleteProxyRoutesForBackend(srv.ID)
	}
	if err := s.db.DeleteServer(srv.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, "", "server.delete", srv.Name+" ("+srv.ID+")")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleServerPower(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermPower)
	if !ok {
		return
	}
	var req struct {
		Action            string `json:"action"` // start | stop | restart | kill | cancel
		DelaySeconds      int    `json:"delay_seconds"`
		Message           string `json:"message"`
		FinalMessage      string `json:"final_message"`
		CommandPrefix     string `json:"command_prefix"`
		AnnounceIntervals []int  `json:"announce_intervals"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime not initialized")
		return
	}
	req.CommandPrefix = strings.ReplaceAll(strings.ReplaceAll(req.CommandPrefix, "\r", ""), "\n", "")
	if strings.TrimSpace(req.CommandPrefix) != "" && !auth.HasPermission(s.db, u, srv, auth.PermConsoleWrite) {
		writeError(w, http.StatusForbidden, "missing permission: console.write")
		return
	}
	if req.DelaySeconds < 0 || req.DelaySeconds > 86400 {
		writeError(w, http.StatusBadRequest, "delay_seconds must be between 0 and 86400")
		return
	}

	srvCopy := *srv
	switch req.Action {
	case "start":
		s.runtime.QueueStart(srvCopy, false)
	case "stop", "restart":
		if req.DelaySeconds > 0 {
			pending, err := s.runtime.SchedulePower(&srvCopy, docker.SchedulePowerOptions{
				Action:            req.Action,
				DelaySeconds:      req.DelaySeconds,
				Message:           req.Message,
				FinalMessage:      req.FinalMessage,
				CommandPrefix:     req.CommandPrefix,
				AnnounceIntervals: req.AnnounceIntervals,
			})
			if err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			s.recordAudit(u, srv.ID, "server.power", fmt.Sprintf("%s (delay=%ds)", req.Action, req.DelaySeconds))
			writeJSON(w, http.StatusAccepted, map[string]any{
				"action":  req.Action,
				"pending": pending,
			})
			return
		}
		if req.Action == "stop" {
			go func() { _ = s.runtime.Stop(context.Background(), &srvCopy) }()
		} else {
			s.runtime.QueueStart(srvCopy, true)
		}
	case "cancel":
		cancelled := s.runtime.CancelPendingPower(srv.ID)
		s.recordAudit(u, srv.ID, "server.power", "cancel")
		writeJSON(w, http.StatusOK, map[string]any{
			"action":    "cancel",
			"cancelled": cancelled,
		})
		return
	case "kill":
		if err := s.runtime.Kill(r.Context(), &srvCopy); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "invalid power action")
		return
	}
	s.recordAudit(u, srv.ID, "server.power", req.Action)
	writeJSON(w, http.StatusAccepted, map[string]string{"action": req.Action})
}

func (s *Server) handleServerCommand(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermConsoleWrite)
	if !ok {
		return
	}
	var req struct {
		Command string `json:"command"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.runtime.SendCommand(srv.ID, req.Command); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	resolved, avail, err := s.updater.CheckServer(r.Context(), srv)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed_build":  srv.InstalledBuild,
		"latest_build":     resolved.BuildID,
		"update_available": avail,
	})
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if err := s.updater.ApplyUpdate(r.Context(), srv); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	updated, _ := s.db.GetServer(srv.ID)
	if updated == nil {
		updated = srv
	}
	s.recordAudit(u, srv.ID, "server.update_apply", updated.InstalledBuild)
	writeJSON(w, http.StatusOK, s.toServerView(u, *updated))
}

func (s *Server) handleSwitchSoftware(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	var req struct {
		Variant string `json:"variant"`
		Version string `json:"version"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := games.ValidateGameVersion(req.Version); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := games.ValidateGameVersion(req.Variant); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if srv.Game == "velocity" {
		if err := games.ValidateVelocityVersion(req.Version); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if srv.GeyserPort != 0 && srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "managed cross-play keeps its "+srv.Variant+" "+games.CrossplayVersion+" setup; use Updates to install newer builds")
		return
	}
	work := context.Background()
	if s.runtime != nil {
		work = s.runtime.DetachedContext()
	}
	applySwitch := func() error {
		wasRunning := false
		if s.runtime != nil {
			st := s.runtime.GetStatus(srv.ID)
			wasRunning = st == "running" || st == "starting"
			if wasRunning {
				if err := s.runtime.StopLocked(work, srv); err != nil {
					return err
				}
			}
		}
		if req.Variant != "" {
			srv.Variant = req.Variant
		}
		if req.Version != "" {
			srv.Version = req.Version
		}
		prevBuild := srv.InstalledBuild
		srv.InstalledBuild = ""
		srv.LatestBuild = ""
		if games.IsSteamCMDGame(srv.Game) {
			_ = os.MkdirAll(s.cfg.ServerDataDir(srv.ID), 0o755)
			_ = games.WriteSteamForceUpdateSentinel(s.cfg.ServerDataDir(srv.ID))
		}
		if err := s.db.UpdateServer(srv); err != nil {
			return err
		}
		if wasRunning && s.runtime != nil {
			if err := s.runtime.StartLocked(work, srv); err != nil {
				srv.InstalledBuild = prevBuild
				_ = s.db.UpdateServerBuilds(srv.ID, prevBuild, srv.LatestBuild)
				_ = s.runtime.StartLocked(work, srv)
				return err
			}
		}
		return nil
	}
	var switchErr error
	if s.runtime != nil {
		switchErr = s.runtime.WithServerLock(srv.ID, applySwitch)
	} else {
		switchErr = applySwitch()
	}
	if switchErr != nil {
		writeError(w, http.StatusConflict, switchErr.Error())
		return
	}
	if err := s.db.UpdateServer(srv); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, srv.ID, "server.software_switch", srv.Variant+" "+srv.Version)
	writeJSON(w, http.StatusOK, s.toServerView(u, *srv))
}

func (s *Server) handleServerActivity(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, "")
	if !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}
	logs, err := s.db.ListServerAuditLogs(srv.ID, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if logs == nil {
		logs = []models.AuditLog{}
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleReinstallServer(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	var req struct {
		WipeFiles bool `json:"wipe_files"`
		StartNow  bool `json:"start_now"`
	}
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.WipeFiles && !hasAdminAccess(r) && srv.OwnerID != u.ID {
		writeError(w, http.StatusForbidden, "only the server owner or an admin can wipe server files during reinstall")
		return
	}
	work := context.Background()
	if s.runtime != nil {
		work = s.runtime.DetachedContext()
	}
	reinstall := func() error {
		if s.runtime != nil {
			st := s.runtime.GetStatus(srv.ID)
			if st == "running" || st == "starting" {
				if err := s.runtime.StopLocked(work, srv); err != nil {
					return err
				}
			}
			running, rerr := s.runtime.ContainerRunning(work, srv)
			if rerr != nil {
				return rerr
			}
			if running {
				return errors.New("server container is still running")
			}
			if err := s.runtime.ReleaseContainerLocked(work, srv); err != nil {
				return err
			}
		}
		dataDir := s.cfg.ServerDataDir(srv.ID)
		if err := files.RecoverServerDataDir(dataDir); err != nil {
			return err
		}
		if req.WipeFiles {
			staging, err := os.MkdirTemp(filepath.Dir(dataDir), ".wipe-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(staging)
			if err := os.Chmod(staging, 0o755); err != nil {
				return err
			}
			if err := s.cfg.SetContainerDataOwner(staging); err != nil {
				return err
			}
			srv.InstalledBuild = ""
			srv.LatestBuild = ""
			srv.ContainerID = ""
			if req.StartNow && s.runtime != nil {
				return s.runtime.StartWithStagedDataLocked(work, srv, staging)
			}
			return files.ReplaceServerDataDir(staging, dataDir, func() error { return s.db.UpdateServer(srv) })
		}
		if games.IsSteamCMDGame(srv.Game) {
			_ = os.MkdirAll(dataDir, 0o755)
			_ = games.WriteSteamForceUpdateSentinel(dataDir)
		}
		srv.InstalledBuild = ""
		srv.LatestBuild = ""
		srv.ContainerID = ""
		if err := s.db.UpdateServer(srv); err != nil {
			return err
		}
		if req.StartNow && s.runtime != nil {
			s.runtime.QueueStartLocked(*srv)
		}
		return nil
	}
	var reinstallErr error
	if s.runtime != nil {
		reinstallErr = s.runtime.WithServerLock(srv.ID, reinstall)
	} else {
		reinstallErr = reinstall()
	}
	if reinstallErr != nil {
		writeError(w, http.StatusConflict, reinstallErr.Error())
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.reinstall", fmt.Sprintf("wipe=%t", req.WipeFiles))

	writeJSON(w, http.StatusOK, s.toServerView(u, *srv))
}

func (s *Server) validatePort(port int, protocol, excludeID string) error {
	if port < 1024 || port > 65535 {
		return errors.New("port must be between 1024 and 65535")
	}
	if s.cfg.SFTPEnabled && port == s.cfg.SFTPPort() && (protocol == "tcp" || protocol == "both") {
		return errors.New("port conflicts with SFTP server port")
	}
	inUse, err := s.db.IsPortInUse(port, protocol, excludeID)
	if err != nil {
		return fmt.Errorf("check whether port is in use: %w", err)
	}
	if inUse {
		return errors.New("port is already in use by another server")
	}
	return nil
}

func (s *Server) allocateGeyserPort(javaPort int, extra []models.PortAllocation) (int, error) {
	if len(extra) >= 20 {
		return 0, errors.New("leave one extra port available for Geyser")
	}
	reserved := map[int]bool{javaPort: true}
	for _, ep := range extra {
		reserved[ep.Port] = true
	}
	if s.cfg.SFTPEnabled {
		reserved[s.cfg.SFTPPort()] = true
	}
	for start := games.CrossplayDefaultPort; start <= 65535; {
		port, err := s.db.NextAvailablePort(start, "both")
		if err != nil {
			return 0, fmt.Errorf("allocate Bedrock port: %w", err)
		}
		if port > 65535 {
			break
		}
		if !reserved[port] {
			return port, nil
		}
		start = port + 1
	}
	return 0, errors.New("no available Bedrock port")
}

func (s *Server) validateExtraPorts(extra []models.PortAllocation, primaryPort int, primaryProto, excludeID string) ([]models.PortAllocation, error) {
	if len(extra) > 20 {
		return nil, errors.New("maximum 20 extra ports allowed per server")
	}
	out := make([]models.PortAllocation, 0, len(extra))
	seen := map[int]string{primaryPort: primaryProto}
	for _, ep := range extra {
		proto := strings.ToLower(strings.TrimSpace(ep.Protocol))
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" && proto != "both" {
			return nil, fmt.Errorf("invalid protocol %q for port %d", ep.Protocol, ep.Port)
		}
		if err := s.validatePort(ep.Port, proto, excludeID); err != nil {
			return nil, fmt.Errorf("extra port %d: %w", ep.Port, err)
		}
		if prevProto, dup := seen[ep.Port]; dup && (prevProto == proto || prevProto == "both" || proto == "both") {
			return nil, fmt.Errorf("extra port %d/%s conflicts with another port on this server", ep.Port, proto)
		}
		seen[ep.Port] = proto
		out = append(out, models.PortAllocation{
			Port:     ep.Port,
			Protocol: proto,
			Label:    strings.TrimSpace(ep.Label),
		})
	}
	return out, nil
}

func (s *Server) syncServerPortToConfig(srv *models.Server) {
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		return
	}
	dataDir := s.cfg.ServerDataDir(srv.ID)
	pStr := strconv.Itoa(srv.Port)
	switch srv.Game {
	case "minecraft-java":
		_ = drv.WriteConfig(dataDir, map[string]string{"server-port": pStr, "query.port": pStr})
	case "minecraft-bedrock":
		_ = drv.WriteConfig(dataDir, map[string]string{"server-port": pStr})
	case "terraria":
		_ = drv.WriteConfig(dataDir, map[string]string{"port": pStr})
	case "velocity":
		if err := games.UpdateVelocityPort(dataDir, srv.Port); err == nil {
			_ = s.cfg.SetContainerDataOwner(dataDir)
		}
	}
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	vals, err := drv.ReadConfig(s.cfg.ServerDataDir(srv.ID))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	schema := drv.Meta().ConfigSchema
	if srv.GeyserPort != 0 {
		visible := make([]games.ConfigField, 0, len(schema))
		for _, field := range schema {
			if field.Key == "online-mode" || (srv.Game != "velocity" && field.Key == "enforce-secure-profile") {
				continue
			}
			visible = append(visible, field)
		}
		schema = visible
	} else if srv.ProxyID != "" {
		visible := make([]games.ConfigField, 0, len(schema))
		for _, field := range schema {
			if field.Key != "online-mode" {
				visible = append(visible, field)
			}
		}
		schema = visible
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema": schema,
		"values": vals,
	})
}

func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Values map[string]string `json:"values"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if srv.Game == "minecraft-bedrock" {
		if err := games.ValidateBedrockIP(req.Values); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if srv.GeyserPort != 0 {
		if req.Values == nil {
			req.Values = make(map[string]string)
		}
		req.Values["online-mode"] = "true"
		if srv.Game != "velocity" {
			req.Values["enforce-secure-profile"] = "false"
		}
	} else if srv.ProxyID != "" {
		if req.Values == nil {
			req.Values = make(map[string]string)
		}
		req.Values["online-mode"] = "false"
	}
	if err := drv.WriteConfig(s.cfg.ServerDataDir(srv.ID), req.Values); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	vals, _ := drv.ReadConfig(s.cfg.ServerDataDir(srv.ID))
	writeJSON(w, http.StatusOK, map[string]any{"values": vals})
}

// --- Sub-users ---

func (s *Server) handleListSubusers(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSubusers)
	if !ok {
		return
	}
	list, err := s.db.ListServerSubusers(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []models.ServerPermission{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAddSubuser(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSubusers)
	if !ok {
		return
	}
	var req struct {
		Login       string   `json:"login"`
		Permissions []string `json:"permissions"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	targetUser, err := s.db.GetUserByLogin(strings.TrimSpace(req.Login))
	if err != nil || targetUser == nil || targetUser.ID == u.ID || targetUser.ID == srv.OwnerID {
		writeError(w, http.StatusBadRequest, "cannot update that sub-user")
		return
	}
	if _, err := s.db.GetServerPermissions(srv.ID, targetUser.ID); err == nil {
		writeError(w, http.StatusBadRequest, "cannot update that sub-user")
		return
	}
	perms := auth.SanitizePermissions(req.Permissions)
	if err := permissionsWithinCaller(s.db, u, srv, perms); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.db.SetServerPermissions(srv.ID, targetUser.ID, perms); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, srv.ID, "subuser.add", targetUser.ID)
	writeJSON(w, http.StatusCreated, models.ServerPermission{
		ServerID:    srv.ID,
		UserID:      targetUser.ID,
		Permissions: perms,
	})
}

// canManageSubuser stops a sub-user with the subusers permission from
// downgrading or removing a peer who holds permissions the caller lacks.
// Admins and the owner hold every permission, so they pass.
func (s *Server) canManageSubuser(caller *models.User, srv *models.Server, targetID string) error {
	existing, err := s.db.GetServerPermissions(srv.ID, targetID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil // the update/delete reports the missing sub-user
		}
		return err
	}
	if err := permissionsWithinCaller(s.db, caller, srv, auth.SanitizePermissions(existing)); err != nil {
		return errors.New("cannot manage a sub-user who has permissions you do not have")
	}
	return nil
}

func permissionsWithinCaller(database *db.DB, caller *models.User, srv *models.Server, perms []string) error {
	have, _ := auth.EffectivePermissions(database, caller, srv)
	for _, p := range perms {
		ok := false
		for _, h := range have {
			if h == p {
				ok = true
				break
			}
		}
		if !ok {
			return errors.New("cannot grant permissions you do not have")
		}
	}
	return nil
}

func (s *Server) handleUpdateSubuser(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSubusers)
	if !ok {
		return
	}
	uid := r.PathValue("uid")
	var req struct {
		Permissions []string `json:"permissions"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if uid == u.ID || uid == srv.OwnerID {
		writeError(w, http.StatusBadRequest, "cannot update that sub-user")
		return
	}
	if err := s.canManageSubuser(u, srv, uid); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	perms := auth.SanitizePermissions(req.Permissions)
	if err := permissionsWithinCaller(s.db, u, srv, perms); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.db.UpdateExistingServerPermissions(srv.ID, uid, perms); err != nil {
		writeError(w, http.StatusBadRequest, "cannot update that sub-user")
		return
	}
	s.recordAudit(u, srv.ID, "subuser.update", uid)
	writeJSON(w, http.StatusOK, map[string]any{"permissions": perms})
}

func (s *Server) handleDeleteSubuser(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSubusers)
	if !ok {
		return
	}
	uid := r.PathValue("uid")
	// Anyone may leave a server; removing someone else needs at least their access.
	if uid != u.ID {
		if err := s.canManageSubuser(u, srv, uid); err != nil {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
	}
	if err := s.db.DeleteServerPermission(srv.ID, uid); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "sub-user not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(u, srv.ID, "subuser.delete", uid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
