package api

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

var (
	validRouteName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	validRouteDomain = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// reservedRouteNames are keys Velocity itself uses inside [servers]; a route
// with one of these names would produce a duplicate TOML key and the proxy
// would refuse to start.
var reservedRouteNames = map[string]bool{"try": true}

const routeNameRule = "route name must be 1-32 lowercase letters, digits, hyphens, or underscores, and cannot be \"try\""

func validProxyRouteName(name string) bool {
	return validRouteName.MatchString(name) && !reservedRouteNames[name]
}

type proxyRouteView struct {
	models.ProxyRoute
	BackendName    string `json:"backend_name,omitempty"`
	BackendVariant string `json:"backend_variant,omitempty"`
	BackendVersion string `json:"backend_version,omitempty"`
	BackendPort    int    `json:"backend_port,omitempty"`
	BackendStatus  string `json:"backend_status,omitempty"`
	BindLoopback   bool   `json:"bind_loopback,omitempty"`
	// BackendRestartReason is set while the linked backend still runs with
	// configuration from before a proxy change.
	BackendRestartReason string `json:"backend_restart_reason,omitempty"`
}

type eligibleBackendView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Variant string `json:"variant"`
	Version string `json:"version"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
}

func isEligibleProxyBackend(s models.Server) bool {
	if s.Game != "minecraft-java" || s.ProxyID != "" || s.GeyserPort != 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(s.Variant)) {
	case "paper", "purpur", "fabric":
		return true
	default:
		return false
	}
}

func validateProxyDomains(domains []string, existing []models.ProxyRoute, excludeRouteID string) ([]string, error) {
	used := make(map[string]string)
	for _, r := range existing {
		if r.ID == excludeRouteID {
			continue
		}
		for _, d := range r.Domains {
			used[strings.ToLower(strings.TrimSpace(d))] = r.Name
		}
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(domains))
	for _, raw := range domains {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d == "" {
			continue
		}
		if len(d) > 253 || !validRouteDomain.MatchString(d) {
			return nil, &validationError{msg: "invalid forced-host domain: " + raw}
		}
		if seen[d] {
			continue
		}
		if owner, dup := used[d]; dup {
			return nil, &validationError{msg: "domain " + d + " is already assigned to route " + owner}
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, nil
}

func validateExternalTarget(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" || strings.ContainsAny(addr, " \t\r\n\"'\\") {
		return "", &validationError{msg: "invalid target address"}
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(host) == "" {
		return "", &validationError{msg: "target address must be host:port"}
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return "", &validationError{msg: "target port must be between 1 and 65535"}
	}
	return net.JoinHostPort(strings.TrimSpace(host), portStr), nil
}

type validationError struct {
	msg string
}

func (e *validationError) Error() string { return e.msg }

func (s *Server) buildProxyRouteView(r models.ProxyRoute, byID map[string]models.Server) proxyRouteView {
	v := proxyRouteView{ProxyRoute: r}
	if r.BackendServerID != "" {
		if b, ok := byID[r.BackendServerID]; ok {
			status := b.Status
			if s.runtime != nil {
				status = s.runtime.GetStatus(b.ID)
			}
			v.BackendName = b.Name
			v.BackendVariant = b.Variant
			v.BackendVersion = b.Version
			v.BackendPort = b.Port
			v.BackendStatus = status
			v.BindLoopback = b.BindLoopback
			v.BackendRestartReason = s.restartReason(b.ID)
		}
	}
	return v
}

func (s *Server) handleGetProxyNetwork(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "proxy networking is only available on Velocity servers")
		return
	}
	routes, err := s.db.ListProxyRoutes(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byID := make(map[string]models.Server)
	eligible := make([]eligibleBackendView, 0)
	if u.Role == models.RoleAdmin {
		allServers, err := s.db.ListServers()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		byID = make(map[string]models.Server, len(allServers))
		for _, item := range allServers {
			byID[item.ID] = item
			if isEligibleProxyBackend(item) {
				status := item.Status
				if s.runtime != nil {
					status = s.runtime.GetStatus(item.ID)
				}
				eligible = append(eligible, eligibleBackendView{
					ID:      item.ID,
					Name:    item.Name,
					Variant: item.Variant,
					Version: item.Version,
					Port:    item.Port,
					Status:  status,
				})
			}
		}
	} else {
		linked, err := s.db.ListServersByProxy(srv.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		byID = make(map[string]models.Server, len(linked))
		for _, item := range linked {
			byID[item.ID] = item
		}
	}
	routeViews := make([]proxyRouteView, 0, len(routes))
	for _, rt := range routes {
		routeViews = append(routeViews, s.buildProxyRouteView(rt, byID))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"routes":            routeViews,
		"eligible_backends": eligible,
		"geyser_port":       srv.GeyserPort,
		"has_floodgate_key": games.HasFloodgateKey(s.cfg.ServerDataDir(srv.ID)),
		"network_name":      games.ProxyBackendNetworkName(srv.ShortID, "<backend>"),
		"restart_reason":    s.restartReason(srv.ID),
	})
}

func (s *Server) handleCreateProxyRoute(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if u.Role != models.RoleAdmin {
		writeError(w, http.StatusForbidden, "only administrators can link servers to a proxy")
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "proxy routes can only be added to Velocity servers")
		return
	}
	var req struct {
		Name            string   `json:"name"`
		BackendServerID string   `json:"backend_server_id"`
		TargetAddress   string   `json:"target_address"`
		Domains         []string `json:"domains"`
		IsDefault       bool     `json:"is_default"`
		BindLoopback    *bool    `json:"bind_loopback"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if !validProxyRouteName(name) {
		writeError(w, http.StatusBadRequest, routeNameRule)
		return
	}
	backendID := strings.TrimSpace(req.BackendServerID)
	targetAddr := strings.TrimSpace(req.TargetAddress)
	if (backendID == "" && targetAddr == "") || (backendID != "" && targetAddr != "") {
		writeError(w, http.StatusBadRequest, "specify either a local Outpost server or an external host:port address")
		return
	}

	s.portsMu.Lock()
	defer s.portsMu.Unlock()

	existing, err := s.db.ListProxyRoutes(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, ex := range existing {
		if ex.Name == name {
			writeError(w, http.StatusConflict, "route name "+name+" already exists on this proxy")
			return
		}
	}
	domains, err := validateProxyDomains(req.Domains, existing, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var linkedBackend *models.Server
	bindLoopback := true
	if backendID != "" {
		b, err := s.db.GetServer(backendID)
		if err != nil {
			writeError(w, http.StatusNotFound, "backend server not found")
			return
		}
		if b.Game != "minecraft-java" {
			writeError(w, http.StatusBadRequest, "only Minecraft Java servers can be Velocity backends")
			return
		}
		if b.GeyserPort != 0 {
			writeError(w, http.StatusConflict, "this server has standalone Bedrock cross-play enabled; disable it or use Geyser on the Velocity proxy instead")
			return
		}
		if b.ProxyID != "" {
			writeError(w, http.StatusConflict, "this server is already linked to a Velocity proxy")
			return
		}
		switch strings.ToLower(strings.TrimSpace(b.Variant)) {
		case "paper", "purpur", "fabric":
		default:
			writeError(w, http.StatusBadRequest, "backend server must run Paper, Purpur, or Fabric")
			return
		}
		if req.BindLoopback != nil {
			bindLoopback = *req.BindLoopback
		}
		b.ProxyID = srv.ID
		b.BindLoopback = bindLoopback
		linkedBackend = b
	} else {
		validAddr, err := validateExternalTarget(targetAddr)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		targetAddr = validAddr
	}

	route := &models.ProxyRoute{
		ID:              uuid.NewString(),
		ProxyID:         srv.ID,
		Name:            name,
		BackendServerID: backendID,
		TargetAddress:   targetAddr,
		Domains:         domains,
		IsDefault:       req.IsDefault,
		SortOrder:       len(existing),
	}
	if err := s.db.CreateProxyRouteTx(route, bindLoopback); err != nil {
		if err == db.ErrBackendUnavailable {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.markRestart("Proxy routes changed", srv.ID)
	if backendID != "" {
		s.markRestart("Linked to Velocity proxy "+srv.Name, backendID)
	}
	s.recordAudit(u, srv.ID, "proxy.route_add", name)
	byID := map[string]models.Server{}
	if linkedBackend != nil {
		byID[linkedBackend.ID] = *linkedBackend
	}
	writeJSON(w, http.StatusCreated, s.buildProxyRouteView(*route, byID))
}

func (s *Server) handleUpdateProxyRoute(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if u.Role != models.RoleAdmin {
		writeError(w, http.StatusForbidden, "only administrators can modify proxy routes")
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "proxy routes belong to Velocity servers")
		return
	}
	var req struct {
		Name          *string   `json:"name"`
		TargetAddress *string   `json:"target_address"`
		Domains       *[]string `json:"domains"`
		IsDefault     *bool     `json:"is_default"`
		SortOrder     *int      `json:"sort_order"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	s.portsMu.Lock()
	defer s.portsMu.Unlock()

	route, err := s.db.GetProxyRoute(r.PathValue("rid"))
	if err != nil || route.ProxyID != srv.ID {
		writeError(w, http.StatusNotFound, "proxy route not found")
		return
	}
	existing, err := s.db.ListProxyRoutes(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Name != nil {
		name := strings.ToLower(strings.TrimSpace(*req.Name))
		if !validProxyRouteName(name) {
			writeError(w, http.StatusBadRequest, routeNameRule)
			return
		}
		for _, ex := range existing {
			if ex.ID != route.ID && ex.Name == name {
				writeError(w, http.StatusConflict, "route name "+name+" already exists on this proxy")
				return
			}
		}
		route.Name = name
	}
	if req.TargetAddress != nil && route.BackendServerID == "" {
		validAddr, err := validateExternalTarget(*req.TargetAddress)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		route.TargetAddress = validAddr
	}
	if req.Domains != nil {
		domains, err := validateProxyDomains(*req.Domains, existing, route.ID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		route.Domains = domains
	}
	if req.SortOrder != nil {
		route.SortOrder = *req.SortOrder
	}
	if req.IsDefault != nil {
		route.IsDefault = *req.IsDefault
	}
	if err := s.db.UpdateProxyRouteTx(route); err != nil {
		if err == db.ErrNotFound {
			writeError(w, http.StatusNotFound, "proxy route not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.markRestart("Proxy routes changed", srv.ID)
	s.recordAudit(u, srv.ID, "proxy.route_update", route.Name)
	byID := map[string]models.Server{}
	if route.BackendServerID != "" {
		if b, err := s.db.GetServer(route.BackendServerID); err == nil {
			byID[b.ID] = *b
		}
	}
	writeJSON(w, http.StatusOK, s.buildProxyRouteView(*route, byID))
}

// handleReorderProxyRoutes saves the order routes appear in velocity.toml and
// on the Network tab. When no route is the default, the first one is where
// players land, so the order can change behaviour and needs a proxy restart.
func (s *Server) handleReorderProxyRoutes(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if u.Role != models.RoleAdmin {
		writeError(w, http.StatusForbidden, "only administrators can reorder proxy routes")
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "proxy routes belong to Velocity servers")
		return
	}
	var req struct {
		RouteIDs []string `json:"route_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.portsMu.Lock()
	err := s.db.ReorderProxyRoutes(srv.ID, req.RouteIDs)
	s.portsMu.Unlock()
	if err == db.ErrInvalidRouteOrder {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.markRestart("Proxy routes changed", srv.ID)
	s.recordAudit(u, srv.ID, "proxy.route_reorder", srv.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) withBackendLock(serverID string, fn func() error) error {
	if s.runtime != nil {
		return s.runtime.WithServerLock(serverID, fn)
	}
	return fn()
}

func (s *Server) handleDeleteProxyRoute(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if u.Role != models.RoleAdmin {
		writeError(w, http.StatusForbidden, "only administrators can remove proxy routes")
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "proxy routes belong to Velocity servers")
		return
	}

	s.portsMu.Lock()
	route, err := s.db.DeleteProxyRouteTx(r.PathValue("rid"), srv.ID)
	s.portsMu.Unlock()
	if err != nil {
		if err == db.ErrNotFound {
			writeError(w, http.StatusNotFound, "proxy route not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if route.BackendServerID != "" {
		if b, err := s.db.GetServer(route.BackendServerID); err == nil {
			backendDir := s.cfg.ServerDataDir(b.ID)
			_ = s.withBackendLock(b.ID, func() error {
				if uerr := games.UnconfigureBackendProxy(backendDir, b.Variant); uerr != nil {
					return uerr
				}
				return s.cfg.SetContainerDataOwner(backendDir)
			})
			if s.runtime != nil {
				s.runtime.RemoveBackendNetwork(context.Background(), srv.ShortID, b.ShortID)
			}
		}
	}
	s.markRestart("Proxy routes changed", srv.ID)
	if route.BackendServerID != "" {
		s.markRestart("Unlinked from Velocity proxy "+srv.Name, route.BackendServerID)
	}
	s.recordAudit(u, srv.ID, "proxy.route_remove", route.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSyncProxyFloodgate(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	if u.Role != models.RoleAdmin {
		writeError(w, http.StatusForbidden, "only administrators can sync Floodgate keys")
		return
	}
	if srv.Game != "velocity" {
		writeError(w, http.StatusBadRequest, "Floodgate key sync is only available on Velocity servers")
		return
	}
	proxyDataDir := s.cfg.ServerDataDir(srv.ID)
	backends, err := s.db.ListServersByProxy(srv.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	synced := make([]string, 0)
	missingKey := !games.HasFloodgateKey(proxyDataDir)
	if !missingKey {
		for _, b := range backends {
			v := strings.ToLower(strings.TrimSpace(b.Variant))
			if v != "paper" && v != "purpur" {
				continue
			}
			backendDir := s.cfg.ServerDataDir(b.ID)
			var didSync bool
			if err := s.withBackendLock(b.ID, func() error {
				var serr error
				didSync, serr = games.SyncFloodgateKey(proxyDataDir, backendDir)
				if serr != nil || !didSync {
					return serr
				}
				return s.cfg.SetContainerDataOwner(backendDir)
			}); err != nil {
				writeError(w, http.StatusInternalServerError, "sync "+b.Name+": "+err.Error())
				return
			}
			if !didSync {
				missingKey = true
				break
			}
			synced = append(synced, b.Name)
			s.markRestart("Floodgate key updated from Velocity proxy "+srv.Name, b.ID)
		}
	}
	s.recordAudit(u, srv.ID, "proxy.floodgate_sync", strings.Join(synced, ", "))
	writeJSON(w, http.StatusOK, map[string]any{
		"synced":      synced,
		"missing_key": missingKey,
	})
}
