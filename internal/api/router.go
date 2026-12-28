package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/matthewgaksch/outpost/internal/scheduler"
	"github.com/matthewgaksch/outpost/internal/updater"
)

type diskSizeEntry struct {
	scanning, invalidated bool
	bytes                 int64
	expiresAt             time.Time
}

type Server struct {
	auditFailures      atomic.Uint64
	cfg                *config.Config
	db                 *db.DB
	games              *games.Registry
	runtime            *docker.Manager
	backups            *backups.Manager
	scheduler          *scheduler.Service
	updater            *updater.Service
	csp                cspMonitor
	uiFS               fs.FS
	mux                *http.ServeMux
	loginLimiter       *auth.RateLimiter
	publicStartLimiter *auth.RateLimiter
	publicStartMu      sync.Mutex
	publicLastStart    map[string]time.Time
	activity           securityActivity
	setupMu            sync.Mutex
	usersMu            sync.Mutex // serializes role changes and deletions that affect the admin count
	portsMu            sync.Mutex
	scanSlots          chan struct{}
	diskMu             sync.Mutex
	diskCache          map[string]diskSizeEntry
}

func NewServer(
	cfg *config.Config,
	database *db.DB,
	reg *games.Registry,
	runtime *docker.Manager,
	bm *backups.Manager,
	sched *scheduler.Service,
	up *updater.Service,
	uiFS fs.FS,
) *Server {
	s := &Server{
		cfg:                cfg,
		db:                 database,
		games:              reg,
		runtime:            runtime,
		backups:            bm,
		scheduler:          sched,
		updater:            up,
		uiFS:               uiFS,
		mux:                http.NewServeMux(),
		loginLimiter:       auth.NewRateLimiter(10, 5*time.Minute),
		publicStartLimiter: auth.NewRateLimiter(10, 5*time.Minute),
		publicLastStart:    make(map[string]time.Time),
		scanSlots:          make(chan struct{}, 2),
		diskCache:          make(map[string]diskSizeEntry),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return recoverMiddleware(bodyDeadlineMiddleware(securityHeadersMiddleware(s.csrfOriginMiddleware(s.mux))))
}

const (
	requestBodyTimeout = 60 * time.Second
	uploadBodyTimeout  = 30 * time.Minute
)

// bodyDeadlineMiddleware bounds how long a client may take to send a request
// body, so slow or stalled clients cannot hold connections open indefinitely.
// The deadline is cleared as soon as the body has been read: net/http reuses
// the connection read deadline for its disconnect detection, and leaving it
// set would cancel long-running handlers. Requests without a body rely on
// ReadHeaderTimeout. File uploads get a longer allowance, and WebSocket
// connections manage their own deadlines after the upgrade.
func bodyDeadlineMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 && !strings.HasPrefix(r.URL.Path, "/ws/") {
			timeout := requestBodyTimeout
			if strings.HasSuffix(r.URL.Path, "/files/upload") {
				timeout = uploadBodyTimeout
			}
			rc := http.NewResponseController(w)
			if rc.SetReadDeadline(time.Now().Add(timeout)) == nil {
				r.Body = &deadlineBody{ReadCloser: r.Body, clear: func() { _ = rc.SetReadDeadline(time.Time{}) }}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type deadlineBody struct {
	io.ReadCloser
	once  sync.Once
	clear func()
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.once.Do(b.clear)
	}
	return n, err
}

func (b *deadlineBody) Close() error {
	b.once.Do(b.clear)
	return b.ReadCloser.Close()
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("POST /api/system/csp-report", s.csp.receive)
	s.mux.HandleFunc("GET /api/system/csp-summary", s.requireAdmin(s.csp.summary))
	// Health & System
	s.mux.HandleFunc("GET /api/system/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/system/info", s.requireAuth(s.handleSystemInfo))
	s.mux.HandleFunc("GET /api/system/update", s.requireAdmin(s.handleCheckSelfUpdate))
	s.mux.HandleFunc("POST /api/system/update/apply", s.requireAdmin(s.handleApplySelfUpdate))
	s.mux.HandleFunc("GET /api/system/audit-logs", s.requireAdmin(s.handleListAuditLogs))
	s.mux.HandleFunc("GET /api/system/backup-storage", s.requireAdmin(s.handleGetBackupStorage))
	s.mux.HandleFunc("PUT /api/system/backup-storage", s.requireAdmin(s.handleUpdateBackupStorage))
	s.mux.HandleFunc("POST /api/system/backup-storage/test", s.requireAdmin(s.handleTestBackupStorage))

	// Auth & Initial Setup
	s.mux.HandleFunc("GET /api/auth/setup-status", s.handleSetupStatus)
	s.mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe))
	s.mux.HandleFunc("PUT /api/auth/password", s.requireInteractiveAuth(s.handleChangePassword))
	s.mux.HandleFunc("POST /api/auth/2fa/setup", s.requireInteractiveAuth(s.handle2FASetup))
	s.mux.HandleFunc("POST /api/auth/2fa/enable", s.requireInteractiveAuth(s.handle2FAEnable))
	s.mux.HandleFunc("POST /api/auth/2fa/disable", s.requireInteractiveAuth(s.handle2FADisable))
	s.mux.HandleFunc("GET /api/auth/ssh-keys", s.requireInteractiveAuth(s.handleListSSHKeys))
	s.mux.HandleFunc("POST /api/auth/ssh-keys", s.requireInteractiveAuth(s.handleAddSSHKey))
	s.mux.HandleFunc("DELETE /api/auth/ssh-keys/{id}", s.requireInteractiveAuth(s.handleDeleteSSHKey))
	s.mux.HandleFunc("GET /api/auth/api-keys", s.requireInteractiveAuth(s.handleListAPIKeys))
	s.mux.HandleFunc("POST /api/auth/api-keys", s.requireInteractiveAuth(s.handleCreateAPIKey))
	s.mux.HandleFunc("DELETE /api/auth/api-keys/{id}", s.requireInteractiveAuth(s.handleDeleteAPIKey))

	// Games catalog
	s.mux.HandleFunc("GET /api/games", s.requireAuth(s.handleListGames))
	s.mux.HandleFunc("GET /api/games/{game}/versions", s.requireAuth(s.handleGameVersions))
	s.mux.HandleFunc("GET /api/modrinth/search", s.requireAuth(s.handleModrinthCatalogSearch))

	// Users (Admin only)
	s.mux.HandleFunc("GET /api/users", s.requireAdmin(s.handleListUsers))
	s.mux.HandleFunc("POST /api/users", s.requireAdmin(s.handleCreateUser))
	s.mux.HandleFunc("PUT /api/users/{id}", s.requireAdmin(s.handleUpdateUser))
	s.mux.HandleFunc("DELETE /api/users/{id}", s.requireAdmin(s.handleDeleteUser))

	// Servers
	s.mux.HandleFunc("GET /api/workspace/events", s.requireAuth(s.workspaceEvents))
	s.mux.HandleFunc("GET /api/servers", s.requireAuth(s.handleListServers))
	s.mux.HandleFunc("POST /api/servers", s.requireAdmin(s.handleCreateServer))
	s.mux.HandleFunc("GET /api/servers/{id}", s.requireAuth(s.handleGetServer))
	s.mux.HandleFunc("PUT /api/servers/{id}", s.requireAuth(s.handleUpdateServer))
	s.mux.HandleFunc("DELETE /api/servers/{id}", s.requireAuth(s.handleDeleteServer))

	// Power, Console, Updates, Software, Activity & Reinstall
	s.mux.HandleFunc("POST /api/servers/{id}/power", s.requireAuth(s.handleServerPower))
	s.mux.HandleFunc("POST /api/servers/{id}/command", s.requireAuth(s.handleServerCommand))
	s.mux.HandleFunc("POST /api/servers/{id}/update/check", s.requireAuth(s.handleCheckUpdate))
	s.mux.HandleFunc("POST /api/servers/{id}/update/apply", s.requireAuth(s.handleApplyUpdate))
	s.mux.HandleFunc("POST /api/servers/{id}/crossplay/check", s.requireAuth(s.handleCheckCrossplayPlugins))
	s.mux.HandleFunc("POST /api/servers/{id}/crossplay/apply", s.requireAuth(s.handleApplyCrossplayPlugins))
	s.mux.HandleFunc("POST /api/servers/{id}/crossplay/preview", s.requireAuth(s.handlePreviewCrossplayEnable))
	s.mux.HandleFunc("POST /api/servers/{id}/crossplay/enable", s.requireAuth(s.handleEnableCrossplay))
	s.mux.HandleFunc("GET /api/servers/{id}/proxy/network", s.requireAuth(s.handleGetProxyNetwork))
	s.mux.HandleFunc("POST /api/servers/{id}/proxy/routes", s.requireAuth(s.handleCreateProxyRoute))
	s.mux.HandleFunc("PUT /api/servers/{id}/proxy/routes/{rid}", s.requireAuth(s.handleUpdateProxyRoute))
	s.mux.HandleFunc("PUT /api/servers/{id}/proxy/route-order", s.requireAuth(s.handleReorderProxyRoutes))
	s.mux.HandleFunc("DELETE /api/servers/{id}/proxy/routes/{rid}", s.requireAuth(s.handleDeleteProxyRoute))
	s.mux.HandleFunc("POST /api/servers/{id}/proxy/sync-floodgate", s.requireAuth(s.handleSyncProxyFloodgate))
	s.mux.HandleFunc("POST /api/servers/{id}/software", s.requireAuth(s.handleSwitchSoftware))
	s.mux.HandleFunc("GET /api/servers/{id}/activity", s.requireAuth(s.handleServerActivity))
	s.mux.HandleFunc("POST /api/servers/{id}/reinstall", s.requireAuth(s.handleReinstallServer))

	// Visual Config
	s.mux.HandleFunc("GET /api/servers/{id}/config", s.requireAuth(s.handleGetConfig))
	s.mux.HandleFunc("PUT /api/servers/{id}/config", s.requireAuth(s.handleUpdateConfig))

	// Minecraft Tools (Server Icon, Player Lists & Modrinth Plugins/Mods)
	s.mux.HandleFunc("GET /api/servers/{id}/icon", s.requireAuth(s.handleGetServerIcon))
	s.mux.HandleFunc("PUT /api/servers/{id}/icon", s.requireAuth(s.handleUploadServerIcon))
	s.mux.HandleFunc("DELETE /api/servers/{id}/icon", s.requireAuth(s.handleDeleteServerIcon))
	s.mux.HandleFunc("GET /api/servers/{id}/minecraft/players", s.requireAuth(s.handleGetMinecraftPlayers))
	s.mux.HandleFunc("POST /api/servers/{id}/minecraft/players", s.requireAuth(s.handleMinecraftPlayerAction))
	s.mux.HandleFunc("GET /api/servers/{id}/players", s.requireAuth(s.handleGetPlayersOverview))
	s.mux.HandleFunc("GET /api/servers/{id}/pregen", s.requireAuth(s.handleGetPregen))
	s.mux.HandleFunc("POST /api/servers/{id}/pregen/start", s.requireAuth(s.handleStartPregen))
	s.mux.HandleFunc("POST /api/servers/{id}/pregen/control", s.requireAuth(s.handleControlPregen))
	s.mux.HandleFunc("GET /api/servers/{id}/minecraft/quick-controls", s.requireAuth(s.handleGetMinecraftQuickControls))
	s.mux.HandleFunc("PUT /api/servers/{id}/minecraft/quick-controls", s.requireAuth(s.handleSetMinecraftQuickControls))
	s.mux.HandleFunc("POST /api/servers/{id}/minecraft/quick-controls", s.requireAuth(s.handleMinecraftQuickCommand))
	s.mux.HandleFunc("GET /api/servers/{id}/minecraft/game-rules", s.requireAuth(s.handleMinecraftGameRules))
	s.mux.HandleFunc("GET /api/servers/{id}/modrinth/search", s.requireAuth(s.handleModrinthSearch))
	s.mux.HandleFunc("GET /api/servers/{id}/modrinth/installed", s.requireAuth(s.handleModrinthListInstalled))
	s.mux.HandleFunc("POST /api/servers/{id}/modrinth/install", s.requireAuth(s.handleModrinthInstall))
	s.mux.HandleFunc("DELETE /api/servers/{id}/modrinth/installed", s.requireAuth(s.handleModrinthRemoveInstalled))

	// Files
	s.mux.HandleFunc("GET /api/servers/{id}/files", s.requireAuth(s.handleListFiles))
	s.mux.HandleFunc("GET /api/servers/{id}/files/content", s.requireAuth(s.handleReadFile))
	s.mux.HandleFunc("PUT /api/servers/{id}/files/content", s.requireAuth(s.handleWriteFile))
	s.mux.HandleFunc("POST /api/servers/{id}/files/upload", s.requireAuth(s.handleUploadFiles))
	s.mux.HandleFunc("POST /api/servers/{id}/files/pull", s.requireAuth(s.handlePullFile))
	s.mux.HandleFunc("GET /api/servers/{id}/files/download", s.requireAuth(s.handleDownloadFile))
	s.mux.HandleFunc("POST /api/servers/{id}/files/mkdir", s.requireAuth(s.handleMkdir))
	s.mux.HandleFunc("POST /api/servers/{id}/files/rename", s.requireAuth(s.handleRenameFile))
	s.mux.HandleFunc("POST /api/servers/{id}/files/delete", s.requireAuth(s.handleDeleteFile))
	s.mux.HandleFunc("POST /api/servers/{id}/files/compress", s.requireAuth(s.handleCompressFiles))
	s.mux.HandleFunc("POST /api/servers/{id}/files/extract", s.requireAuth(s.handleExtractArchive))

	// Backups
	s.mux.HandleFunc("GET /api/servers/{id}/backups", s.requireAuth(s.handleListBackups))
	s.mux.HandleFunc("POST /api/servers/{id}/backups", s.requireAuth(s.handleCreateBackup))
	s.mux.HandleFunc("POST /api/servers/{id}/backups/{bid}/restore", s.requireAuth(s.handleRestoreBackup))
	s.mux.HandleFunc("POST /api/servers/{id}/backups/{bid}/lock", s.requireAuth(s.handleLockBackup))
	s.mux.HandleFunc("GET /api/servers/{id}/backups/{bid}/download", s.requireAuth(s.handleDownloadBackup))
	s.mux.HandleFunc("DELETE /api/servers/{id}/backups/{bid}", s.requireAuth(s.handleDeleteBackup))

	// Schedules
	s.mux.HandleFunc("GET /api/servers/{id}/schedules", s.requireAuth(s.handleListSchedules))
	s.mux.HandleFunc("POST /api/servers/{id}/schedules", s.requireAuth(s.handleCreateSchedule))
	s.mux.HandleFunc("PUT /api/servers/{id}/schedules/{sid}", s.requireAuth(s.handleUpdateSchedule))
	s.mux.HandleFunc("DELETE /api/servers/{id}/schedules/{sid}", s.requireAuth(s.handleDeleteSchedule))
	s.mux.HandleFunc("POST /api/servers/{id}/schedules/{sid}/run", s.requireAuth(s.handleRunSchedule))
	s.mux.HandleFunc("GET /api/servers/{id}/schedules/{sid}/runs", s.requireAuth(s.handleListScheduleRuns))

	s.mux.HandleFunc("GET /api/system/security", s.requireAdmin(s.securityOverview))
	// Sub-users
	s.mux.HandleFunc("GET /api/servers/{id}/subusers", s.requireAuth(s.handleListSubusers))
	s.mux.HandleFunc("POST /api/servers/{id}/subusers", s.requireAuth(s.handleAddSubuser))
	s.mux.HandleFunc("PUT /api/servers/{id}/subusers/{uid}", s.requireAuth(s.handleUpdateSubuser))
	s.mux.HandleFunc("DELETE /api/servers/{id}/subusers/{uid}", s.requireAuth(s.handleDeleteSubuser))

	// Public Landing Page configuration & zero-auth endpoints
	s.mux.HandleFunc("GET /api/servers/{id}/public-page", s.requireAuth(s.handleGetPublicPageConfig))
	s.mux.HandleFunc("PUT /api/servers/{id}/public-page", s.requireAuth(s.handleUpdatePublicPageConfig))
	s.mux.HandleFunc("PUT /api/servers/{id}/public-page/banner", s.requireAuth(s.handleUploadPublicBanner))
	s.mux.HandleFunc("DELETE /api/servers/{id}/public-page/banner", s.requireAuth(s.handleDeletePublicBanner))
	s.mux.HandleFunc("GET /api/public/pages/{slug}", s.handleGetPublicPage)
	s.mux.HandleFunc("GET /api/public/pages/{slug}/icon", s.handleGetPublicPageIcon)
	s.mux.HandleFunc("GET /api/public/pages/{slug}/banner", s.handleGetPublicPageBanner)
	s.mux.HandleFunc("POST /api/public/pages/{slug}/start", s.handlePublicStartServer)

	// WebSocket
	s.mux.HandleFunc("GET /ws/servers/{id}", s.requireAuth(s.handleServerWS))

	// Model Context Protocol for agents (bearer API keys only; see mcp.go)
	s.mux.HandleFunc("/api/mcp", s.handleMCP)

	// SPA static handler
	s.mux.Handle("/", s.handleSPA())
}

// --- Context & Auth Helpers ---

type ctxKey string

const (
	userCtxKey      ctxKey = "outpost_user"
	apiScopesCtxKey ctxKey = "outpost_api_scopes"
	apiKeyIDCtxKey  ctxKey = "outpost_api_key_id"
	sessionIDCtxKey ctxKey = "outpost_session_id"
)

func userFromCtx(ctx context.Context) *models.User {
	u, _ := ctx.Value(userCtxKey).(*models.User)
	return u
}

func apiScopesFromCtx(ctx context.Context) ([]string, bool) {
	sc, ok := ctx.Value(apiScopesCtxKey).([]string)
	return sc, ok
}

// requestToken returns the bearer token, or the session cookie when there is none.
func requestToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")); token != "" {
			return token
		}
	}
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) authenticateRequest(r *http.Request) (*models.User, []string, string, error) {
	u, scopes, apiKeyID, _, err := s.authenticateRequestSession(r)
	return u, scopes, apiKeyID, err
}

// authenticateRequestSession also returns the session token ID (JWT jti), which
// is empty for API keys and for tokens issued before sessions carried one.
func (s *Server) authenticateRequestSession(r *http.Request) (*models.User, []string, string, string, error) {
	token := requestToken(r)
	if token == "" {
		return nil, nil, "", "", errors.New("missing authentication")
	}

	if strings.HasPrefix(token, "opk_") {
		keyHash := auth.HashAPIKey(token)
		ak, err := s.db.GetAPIKeyByHash(keyHash)
		if err != nil {
			return nil, nil, "", "", errors.New("invalid API key")
		}
		u, err := s.db.GetUserByID(ak.UserID)
		if err != nil {
			return nil, nil, "", "", err
		}
		scopes := auth.SanitizeAPIScopes(ak.Scopes, u.Role == models.RoleAdmin)
		// A nil scope slice denotes an interactive login. Never let a key
		// with no remaining grants acquire session privileges.
		if len(ak.Scopes) == 0 || len(scopes) == 0 {
			return nil, nil, "", "", errors.New("API key has no valid scopes")
		}
		s.activity.apiCalls.Add(1)
		go func(id string) { _ = s.db.TouchAPIKeyLastUsed(id) }(ak.ID)
		return u, scopes, ak.ID, "", nil
	}

	claims, err := auth.ParseToken(s.cfg.JWTSecret, token)
	if err != nil {
		return nil, nil, "", "", err
	}
	u, err := s.db.GetUserByID(claims.UserID)
	if err != nil {
		return nil, nil, "", "", err
	}
	tv := u.TokenVersion
	if tv <= 0 {
		tv = 1
	}
	if claims.TokenVersion != tv {
		return nil, nil, "", "", errors.New("session revoked")
	}
	if claims.ID != "" {
		revoked, err := s.db.IsSessionRevoked(claims.ID)
		if err != nil {
			return nil, nil, "", "", err
		}
		if revoked {
			return nil, nil, "", "", errors.New("session signed out")
		}
	}
	s.activity.seen(claims.ID, time.Now())
	return u, nil, "", claims.ID, nil
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, scopes, apiKeyID, sessionID, err := s.authenticateRequestSession(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if scopes != nil {
			reqScope := auth.ScopeRead
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				reqScope = auth.ScopeWrite
			}
			if !auth.HasScope(scopes, reqScope) {
				writeError(w, http.StatusForbidden, "insufficient API key scope")
				return
			}
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		if scopes != nil {
			ctx = context.WithValue(ctx, apiScopesCtxKey, scopes)
		}
		if apiKeyID != "" {
			ctx = context.WithValue(ctx, apiKeyIDCtxKey, apiKeyID)
		}
		if sessionID != "" {
			ctx = context.WithValue(ctx, sessionIDCtxKey, sessionID)
		}
		next(w, r.WithContext(ctx))
	}
}

// Mixed-access routes must check both role and key scope for admin-only fields.
func hasAdminAccess(r *http.Request) bool {
	u := userFromCtx(r.Context())
	scopes, key := apiScopesFromCtx(r.Context())
	return u != nil && u.Role == models.RoleAdmin && (!key || auth.HasScope(scopes, auth.ScopeAdmin))
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !hasAdminAccess(r) {
			writeError(w, http.StatusForbidden, "admin access required")
			return
		}
		next(w, r)
	})
}

// isAPIKeyRequest reports whether the request was authenticated with an API key.
func isAPIKeyRequest(r *http.Request) bool {
	_, ok := apiScopesFromCtx(r.Context())
	return ok
}

func (s *Server) requireInteractiveAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if _, isAPIKey := apiScopesFromCtx(r.Context()); isAPIKey {
			writeError(w, http.StatusForbidden, "interactive session required for account security changes")
			return
		}
		next(w, r)
	})
}

func (s *Server) loadServerWithPerm(w http.ResponseWriter, r *http.Request, perm string) (*models.User, *models.Server, bool) {
	u := userFromCtx(r.Context())
	id := r.PathValue("id")
	srv, err := s.db.GetServer(id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "server not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return nil, nil, false
	}
	if perm == "" {
		if _, ok := auth.EffectivePermissions(s.db, u, srv); !ok {
			writeError(w, http.StatusForbidden, "you do not have access to this server")
			return nil, nil, false
		}
	} else if !auth.HasPermission(s.db, u, srv, perm) {
		writeError(w, http.StatusForbidden, "missing permission: "+perm)
		return nil, nil, false
	}
	return u, srv, true
}

// --- JSON & SPA Helpers ---

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024))
	return dec.Decode(dst)
}

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'")
		if !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/ws/") {
			w.Header().Set("Content-Security-Policy-Report-Only", browserPolicy)
		}
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func requestScheme(cfg *config.Config, r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if cfg != nil && cfg.IsTrustedProxy(stripHostPort(r.RemoteAddr)) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return "https"
	}
	return "http"
}

func originMatchesRequest(cfg *config.Config, r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, requestScheme(cfg, r)) {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if cfg != nil && cfg.IsTrustedProxy(stripHostPort(r.RemoteAddr)) {
		if xfh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); xfh != "" && strings.EqualFold(u.Host, xfh) {
			return true
		}
	}
	return false
}

func hasBearerAuth(r *http.Request) bool {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	return strings.HasPrefix(h, "Bearer ") && strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")) != ""
}

func (s *Server) csrfOriginMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if hasBearerAuth(r) {
				break
			}
			c, err := r.Cookie(auth.SessionCookieName)
			if err != nil || c.Value == "" {
				// Reject cross-site browser submissions even before the first session exists.
				if r.URL.Path == "/api/auth/setup" || r.URL.Path == "/api/auth/login" {
					if origin := r.Header.Get("Origin"); (origin != "" && !originMatchesRequest(s.cfg, r, origin)) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
						writeError(w, http.StatusForbidden, "cross-origin request blocked")
						return
					}
				}
				break
			}
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin == "" {
				origin = strings.TrimSpace(r.Header.Get("Referer"))
			}
			if origin == "" {
				if !strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "same-origin") {
					writeError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
				break
			}
			if !originMatchesRequest(s.cfg, r, origin) {
				writeError(w, http.StatusForbidden, "cross-origin request blocked")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Summary responses only read existing values. They never schedule a walk.
func (s *Server) getCachedDiskSize(serverID string) int64 {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	return s.diskCache[serverID].bytes
}

func (s *Server) invalidateDiskCache(id string) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if e, ok := s.diskCache[id]; ok {
		e.expiresAt = time.Time{}
		e.invalidated = e.scanning
		s.diskCache[id] = e
	}
}

// Completed operations must not be retried just because their audit write
// failed. Account changes additionally require an intent before mutation.
func (s *Server) recordAudit(u *models.User, serverID, action, details string) bool {
	uid := ""
	if u != nil {
		uid = u.ID
	}
	// Omit free-form commands, storage configuration and credential labels.
	switch action {
	case "server.mc_player", "system.backup_storage", "api_key.create", "ssh_key.add", "file.pull", "auth.login":
		details = "[redacted]"
	}
	err := s.db.AddAuditLog(&models.AuditLog{
		ID:       uuid.NewString(),
		UserID:   uid,
		ServerID: serverID,
		Action:   action,
		Details:  details,
	})
	if err != nil {
		count := s.auditFailures.Add(1)
		// Database errors may include private details. Never log the payload.
		slog.Error("audit write failed", "action", action, "failures_since_start", count)
		return false
	}
	return true
}

func (s *Server) handleSPA() http.Handler {
	if s.uiFS == nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(s.uiFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.uiFS.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for client-side routes
		b, err := fs.ReadFile(s.uiFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	})
}
