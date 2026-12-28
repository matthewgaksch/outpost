package api

import (
	"encoding/json"
	"errors"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/models"
	"golang.org/x/crypto/ssh"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dockerOK := false
	if s.runtime != nil {
		dockerOK = s.runtime.Engine().Ping(r.Context()) == nil
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"version":          config.DisplayVersion(),
		"docker_connected": dockerOK,
	})
}

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	dockerConnected := false
	var dockerVersion, dockerOS, dockerArch string
	var dockerCPUs int
	var dockerMemBytes int64
	if s.runtime != nil {
		if info, err := s.runtime.Engine().Info(r.Context()); err == nil {
			dockerConnected = true
			dockerVersion = info.ServerVersion
			dockerOS = info.OperatingSys
			dockerArch = info.Architecture
			dockerCPUs = info.NCPU
			dockerMemBytes = info.MemTotal
		}
	}

	var servers []models.Server
	if u != nil && u.Role == models.RoleAdmin {
		servers, _ = s.db.ListServers()
	} else if u != nil {
		servers, _ = s.db.ListServersForUser(u.ID)
	}
	runningCount := 0
	allocatedMemoryMB := 0
	runningAllocatedMemoryMB := 0
	allocatedCPUs := 0.0
	for _, srv := range servers {
		limit := docker.ContainerMemoryMB(srv.MemoryMB, srv.MemoryOverheadMB)
		allocatedMemoryMB += limit
		allocatedCPUs += srv.CPULimit
		if s.runtime != nil {
			st := s.runtime.GetStatus(srv.ID)
			if st == "running" {
				runningCount++
			}
			if st == "running" || st == "starting" {
				if stats := s.runtime.GetStats(srv.ID); stats != nil && stats.MemoryLimit > 0 {
					limit = int(stats.MemoryLimit >> 20)
				}
				runningAllocatedMemoryMB += limit
			}
		}
	}

	sftpHost := s.cfg.SFTPHost
	if sftpHost == "" {
		sftpHost = s.cfg.PublicHost
	}
	if sftpHost == "" {
		sftpHost = stripHostPort(r.Host)
	}

	publicHost := s.cfg.PublicHost
	if publicHost == "" {
		publicHost = stripHostPort(r.Host)
	}

	hostCPUs := dockerCPUs
	if hostCPUs <= 0 {
		hostCPUs = runtime.NumCPU()
	}
	hostMemoryMB := int(dockerMemBytes / (1024 * 1024))

	resp := map[string]any{
		"version":          config.DisplayVersion(),
		"public_host":      publicHost,
		"docker_connected": dockerConnected,
		"sftp_enabled":     s.cfg.SFTPEnabled,
		"sftp_host":        sftpHost,
		"sftp_port":        s.cfg.SFTPPort(),
		"total_servers":    len(servers),
		"running_servers":  runningCount,
	}
	if hasAdminAccess(r) {
		hostname, _ := os.Hostname()
		resp["audit_write_failures"] = s.auditFailures.Load()
		resp["hostname"] = hostname
		resp["commit"] = config.Commit
		resp["install_mode"] = config.DetectInstallMode()
		resp["os"] = runtime.GOOS
		resp["arch"] = runtime.GOARCH
		resp["cpus"] = hostCPUs
		resp["host_cpus"] = hostCPUs
		resp["host_memory_bytes"] = dockerMemBytes
		resp["host_memory_mb"] = hostMemoryMB
		resp["allocated_memory_mb"] = allocatedMemoryMB
		resp["running_allocated_memory_mb"] = runningAllocatedMemoryMB
		resp["allocated_cpus"] = math.Round(allocatedCPUs*100) / 100
		resp["data_dir"] = s.cfg.DataDir
		resp["docker_host"] = s.cfg.DockerHost
		resp["docker_version"] = dockerVersion
		resp["docker_os"] = dockerOS
		resp["docker_arch"] = dockerArch
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCheckSelfUpdate(w http.ResponseWriter, r *http.Request) {
	if s.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater service not initialized")
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	info, err := s.updater.CheckSelfUpdate(r.Context(), force)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleApplySelfUpdate(w http.ResponseWriter, r *http.Request) {
	if _, isAPIKey := apiScopesFromCtx(r.Context()); isAPIKey {
		writeError(w, http.StatusForbidden, "interactive session required for self-update")
		return
	}
	if s.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater service not initialized")
		return
	}
	u := userFromCtx(r.Context())
	newVer, err := s.updater.ApplySelfUpdate(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(u, "", "system.self_update", "updated to v"+newVer)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    newVer,
		"restarting": true,
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}()
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, _ *http.Request) {
	count, err := s.db.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"needs_setup": count == 0,
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()

	count, err := s.db.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, "setup has already been completed")
		return
	}

	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	if req.Username == "" || req.Email == "" || len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "username, email, and password (min 8 chars) are required")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	u := &models.User{
		ID:           uuid.NewString(),
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: hash,
		Role:         models.RoleAdmin,
		TokenVersion: 1,
	}
	if err := s.db.CreateFirstUser(u); err != nil {
		if errors.Is(err, db.ErrAlreadySetup) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(u, "", "auth.setup", "initial admin account created")
	s.setSessionCookieAndRespond(w, r, u, http.StatusCreated)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r, s.cfg)
	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	login := strings.ToLower(strings.TrimSpace(req.Login))
	ipKey := "ip:" + ip
	acctKey := "acct:" + login
	if !s.loginLimiter.Allow(ipKey) || (login != "" && !s.loginLimiter.Allow(acctKey)) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts; please wait a few minutes")
		return
	}
	failAuth := func() {
		s.activity.failure(time.Now())
		s.loginLimiter.RecordFailure(ipKey)
		if login != "" {
			s.loginLimiter.RecordFailure(acctKey)
		}
		writeError(w, http.StatusUnauthorized, "invalid username or password")
	}
	u, err := s.db.GetUserByLogin(strings.TrimSpace(req.Login))
	hash := auth.DummyPasswordHash()
	if err == nil && u != nil {
		hash = u.PasswordHash
	}
	if err != nil || u == nil || !auth.VerifyPassword(hash, req.Password) {
		failAuth()
		return
	}
	if u.TOTPEnabled {
		code := strings.TrimSpace(req.TOTPCode)
		if code == "" {
			writeJSON(w, http.StatusOK, map[string]any{"requires_2fa": true})
			return
		}
		totpSecret, derr := auth.DecryptSecret(s.cfg.JWTSecret, u.TOTPSecret)
		if derr != nil {
			writeError(w, http.StatusInternalServerError, "failed to verify 2FA secret")
			return
		}
		now := time.Now().UTC()
		if step, ok := auth.VerifyTOTP(totpSecret, code, now); ok {
			accepted, aerr := s.db.AcceptTOTPStep(u.ID, step)
			if aerr != nil || !accepted {
				s.activity.failure(time.Now())
				s.loginLimiter.RecordFailure(ipKey)
				s.loginLimiter.RecordFailure(acctKey)
				writeError(w, http.StatusUnauthorized, "invalid 2FA code")
				return
			}
		} else {
			var hashes []string
			_ = json.Unmarshal([]byte(u.TOTPRecoveryJSON), &hashes)
			rem, matched := auth.ConsumeRecoveryCode(hashes, code, s.cfg.JWTSecret)
			if !matched {
				s.activity.failure(time.Now())
				s.loginLimiter.RecordFailure(ipKey)
				s.loginLimiter.RecordFailure(acctKey)
				writeError(w, http.StatusUnauthorized, "invalid 2FA code")
				return
			}
			b, _ := json.Marshal(rem)
			ok, uerr := s.db.ConsumeRecoveryJSON(u.ID, u.TOTPRecoveryJSON, string(b))
			if uerr != nil || !ok {
				s.activity.failure(time.Now())
				s.loginLimiter.RecordFailure(ipKey)
				s.loginLimiter.RecordFailure(acctKey)
				writeError(w, http.StatusUnauthorized, "invalid 2FA code")
				return
			}
			u.TOTPRecoveryJSON = string(b)
		}
	}
	s.loginLimiter.Reset(acctKey)
	s.recordAudit(u, "", "auth.login", "ip="+ip)
	s.setSessionCookieAndRespond(w, r, u, http.StatusOK)
}

func (s *Server) setSessionCookieAndRespond(w http.ResponseWriter, r *http.Request, u *models.User, status int) {
	tok, err := auth.GenerateToken(s.cfg.JWTSecret, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r, s.cfg),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(auth.TokenTTL.Seconds()),
	})
	writeJSON(w, status, map[string]any{
		"user":  u,
		"token": tok,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Revoke the presented session so a copied token stops working too, not
	// only the browser cookie. API keys are revoked by deleting the key.
	if token := requestToken(r); token != "" && !strings.HasPrefix(token, "opk_") {
		if claims, err := auth.ParseToken(s.cfg.JWTSecret, token); err == nil && claims.ID != "" && claims.ExpiresAt != nil {
			s.activity.forget(claims.ID)
			if err := s.db.RevokeSession(claims.ID, claims.UserID, claims.ExpiresAt.Time); err != nil {
				writeError(w, http.StatusInternalServerError, "failed to sign out session")
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r, s.cfg),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userFromCtx(r.Context()))
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !auth.VerifyPassword(u.PasswordHash, req.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u.PasswordHash = hash
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	u.TokenVersion++
	if err := s.db.UpdateUser(u); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, "", "auth.password_change", "password updated")
	s.setSessionCookieAndRespond(w, r, u, http.StatusOK)
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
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
	logs, err := s.db.ListAuditLogs(limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if logs == nil {
		logs = []models.AuditLog{}
	}
	writeJSON(w, http.StatusOK, logs)
}

// --- Admin Users CRUD ---

func (s *Server) handleListUsers(w http.ResponseWriter, _ *http.Request) {
	users, err := s.db.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if users == nil {
		users = []models.User{}
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string          `json:"username"`
		Email    string          `json:"email"`
		Password string          `json:"password"`
		Role     models.UserRole `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	if req.Username == "" || req.Email == "" || len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "username, email, and password (min 8 chars) are required")
		return
	}
	if req.Role != models.RoleAdmin && req.Role != models.RoleUser {
		req.Role = models.RoleUser
	}
	if req.Role == models.RoleAdmin && isAPIKeyRequest(r) {
		writeError(w, http.StatusForbidden, "creating an administrator requires a signed-in session, not an API key")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u := &models.User{
		ID:           uuid.NewString(),
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: hash,
		Role:         req.Role,
		TokenVersion: 1,
	}
	if err := s.db.CreateUser(u); err != nil {
		writeError(w, http.StatusConflict, "username or email already exists")
		return
	}
	s.recordAudit(userFromCtx(r.Context()), "", "user.create", u.Username+" ("+string(u.Role)+")")
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Username string          `json:"username"`
		Email    string          `json:"email"`
		Password string          `json:"password"`
		Role     models.UserRole `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	u, err := s.db.GetUserByID(id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if isAPIKeyRequest(r) && u.Role == models.RoleAdmin {
		writeError(w, http.StatusForbidden, "editing an administrator requires a signed-in session")
		return
	}
	// A leaked API key must not be able to take over accounts: password and
	// role changes need a signed-in session, like the user's own password page.
	if isAPIKeyRequest(r) && (req.Password != "" || ((req.Role == models.RoleAdmin || req.Role == models.RoleUser) && req.Role != u.Role)) {
		writeError(w, http.StatusForbidden, "changing a password or role requires a signed-in session, not an API key")
		return
	}
	if strings.TrimSpace(req.Username) != "" {
		u.Username = strings.TrimSpace(req.Username)
	}
	if strings.TrimSpace(req.Email) != "" {
		u.Email = strings.TrimSpace(req.Email)
	}
	if req.Role == models.RoleAdmin || req.Role == models.RoleUser {
		if u.Role != req.Role {
			if u.Role == models.RoleAdmin {
				admins, err := s.db.CountAdmins()
				if err != nil {
					writeError(w, http.StatusInternalServerError, err.Error())
					return
				}
				if admins <= 1 {
					writeError(w, http.StatusBadRequest, "cannot remove the last administrator")
					return
				}
			}
			u.Role = req.Role
			u.TokenVersion++
		}
	}
	if req.Password != "" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		u.PasswordHash = hash
		u.TokenVersion++
	}
	if !s.recordAudit(userFromCtx(r.Context()), "", "user.update_requested", u.ID+" role="+string(u.Role)) {
		writeError(w, http.StatusServiceUnavailable, "Cannot record account change. No changes applied.")
		return
	}
	if err := s.db.UpdateUser(u); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.recordAudit(userFromCtx(r.Context()), "", "user.update", u.Username)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	current := userFromCtx(r.Context())
	id := r.PathValue("id")
	if current.ID == id {
		writeError(w, http.StatusBadRequest, "cannot delete your own account")
		return
	}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	target, err := s.db.GetUserByID(id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
		} else {
			writeError(w, http.StatusInternalServerError, "cannot verify account role")
		}
		return
	}
	if target.Role == models.RoleAdmin {
		if isAPIKeyRequest(r) {
			writeError(w, http.StatusForbidden, "deleting an administrator requires a signed-in session")
			return
		}
		if admins, err := s.db.CountAdmins(); err != nil || admins <= 1 {
			writeError(w, http.StatusBadRequest, "cannot remove the last administrator")
			return
		}
	}
	if !s.recordAudit(current, "", "user.delete_requested", id) {
		writeError(w, http.StatusServiceUnavailable, "Cannot record account deletion. No changes applied.")
		return
	}
	if err := s.db.DeleteUser(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(current, "", "user.delete", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- 2FA (TOTP) ---

func (s *Server) handle2FASetup(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "2FA is already enabled")
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	encSecret, err := auth.EncryptSecret(s.cfg.JWTSecret, secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u.TOTPSecret = encSecret
	if err := s.db.UpdateUser(u); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"secret":      secret,
		"otpauth_url": auth.BuildTOTPURI("Gaksch Outpost", u.Username, secret),
	})
}

func (s *Server) handle2FAEnable(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "2FA is already enabled")
		return
	}
	if u.TOTPSecret == "" {
		writeError(w, http.StatusBadRequest, "call 2FA setup first")
		return
	}
	ip := clientIP(r, s.cfg)
	if !s.loginLimiter.Allow(ip) {
		writeError(w, http.StatusTooManyRequests, "too many attempts; please wait a few minutes")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	totpSecret, err := auth.DecryptSecret(s.cfg.JWTSecret, u.TOTPSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, ok := auth.VerifyTOTP(totpSecret, req.Code, time.Now().UTC()); !ok {
		s.loginLimiter.RecordFailure(ip)
		writeError(w, http.StatusBadRequest, "invalid verification code")
		return
	}
	s.loginLimiter.Reset(ip)
	plain, hashed, err := auth.GenerateRecoveryCodes(8, s.cfg.JWTSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	hb, _ := json.Marshal(hashed)
	u.TOTPEnabled = true
	u.TOTPRecoveryJSON = string(hb)
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	u.TokenVersion++
	if err := s.db.UpdateUser(u); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tok, terr := auth.GenerateToken(s.cfg.JWTSecret, u); terr == nil {
		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    tok,
			Path:     "/",
			HttpOnly: true,
			Secure:   isHTTPS(r, s.cfg),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(auth.TokenTTL.Seconds()),
		})
	}
	s.recordAudit(u, "", "auth.2fa_enable", "totp enabled")
	writeJSON(w, http.StatusOK, map[string]any{
		"user":           u,
		"recovery_codes": plain,
	})
}

func (s *Server) handle2FADisable(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if !u.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "2FA is not enabled")
		return
	}
	ip := clientIP(r, s.cfg)
	if !s.loginLimiter.Allow(ip) {
		writeError(w, http.StatusTooManyRequests, "too many attempts; please wait a few minutes")
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !auth.VerifyPassword(u.PasswordHash, req.Password) {
		s.loginLimiter.RecordFailure(ip)
		writeError(w, http.StatusUnauthorized, "password is incorrect")
		return
	}
	totpSecret, err := auth.DecryptSecret(s.cfg.JWTSecret, u.TOTPSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now().UTC()
	if _, ok := auth.VerifyTOTP(totpSecret, req.Code, now); !ok {
		var hashes []string
		_ = json.Unmarshal([]byte(u.TOTPRecoveryJSON), &hashes)
		if _, ok := auth.ConsumeRecoveryCode(hashes, req.Code, s.cfg.JWTSecret); !ok {
			s.loginLimiter.RecordFailure(ip)
			writeError(w, http.StatusBadRequest, "invalid 2FA or recovery code")
			return
		}
	}
	s.loginLimiter.Reset(ip)
	u.TOTPEnabled = false
	u.TOTPSecret = ""
	u.TOTPRecoveryJSON = "[]"
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	u.TokenVersion++
	if err := s.db.UpdateUser(u); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, "", "auth.2fa_disable", "totp disabled")
	s.setSessionCookieAndRespond(w, r, u, http.StatusOK)
}

// --- SSH Keys (SFTP) ---

func (s *Server) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	keys, err := s.db.ListSSHKeys(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if keys == nil {
		keys = []models.SSHKey{}
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) handleAddSSHKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var req struct {
		Name      string `json:"name"`
		PublicKey string `json:"public_key"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.PublicKey = strings.TrimSpace(req.PublicKey)
	if req.Name == "" || req.PublicKey == "" {
		writeError(w, http.StatusBadRequest, "name and public_key are required")
		return
	}
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(req.PublicKey))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid SSH public key")
		return
	}
	fp := ssh.FingerprintSHA256(pubKey)
	existing, _ := s.db.ListSSHKeys(u.ID)
	for _, ex := range existing {
		if ex.Fingerprint == fp {
			writeError(w, http.StatusConflict, "SSH key already added")
			return
		}
	}
	k := &models.SSHKey{
		ID:          uuid.NewString(),
		UserID:      u.ID,
		Name:        req.Name,
		PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pubKey))),
		Fingerprint: fp,
	}
	if err := s.db.CreateSSHKey(k); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, "", "ssh_key.add", k.Name+" ("+k.Fingerprint+")")
	writeJSON(w, http.StatusCreated, k)
}

func (s *Server) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	id := r.PathValue("id")
	if err := s.db.DeleteSSHKey(u.ID, id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "SSH key not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(u, "", "ssh_key.delete", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Scoped API Keys ---

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	keys, err := s.db.ListAPIKeys(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if keys == nil {
		keys = []models.APIKey{}
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var req struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "API key name is required")
		return
	}
	scopes := auth.SanitizeAPIScopes(req.Scopes, u.Role == models.RoleAdmin)
	if len(scopes) == 0 {
		writeError(w, http.StatusBadRequest, "no permitted API key scopes")
		return
	}
	raw, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	k := &models.APIKey{
		ID:        uuid.NewString(),
		UserID:    u.ID,
		Name:      req.Name,
		KeyPrefix: prefix,
		KeyHash:   hash,
		Scopes:    scopes,
	}
	if err := s.db.CreateAPIKey(k); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, "", "api_key.create", k.Name+" ["+strings.Join(scopes, ",")+"]")
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":   k,
		"token": raw,
	})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	id := r.PathValue("id")
	if err := s.db.DeleteAPIKey(u.ID, id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "API key not found")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.recordAudit(u, "", "api_key.delete", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- S3 / R2 Backup Storage Settings ---

func (s *Server) handleGetBackupStorage(w http.ResponseWriter, _ *http.Request) {
	cfg := backups.LoadS3ConfigWithKey(s.db, s.cfg.JWTSecret)
	cfg.SecretKey = "" // never send stored secret back to browser
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateBackupStorage(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	var req models.BackupStorageConfig
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Enabled {
		if strings.TrimSpace(req.Endpoint) == "" || strings.TrimSpace(req.Bucket) == "" || strings.TrimSpace(req.AccessKey) == "" {
			writeError(w, http.StatusBadRequest, "endpoint, bucket, and access_key are required when enabled")
			return
		}
		existing := backups.LoadS3ConfigWithKey(s.db, s.cfg.JWTSecret)
		if strings.TrimSpace(req.SecretKey) == "" && !existing.HasSecretKey {
			writeError(w, http.StatusBadRequest, "secret_key is required when enabling backup storage")
			return
		}
	}
	if err := backups.SaveS3ConfigWithKey(s.db, s.cfg.JWTSecret, req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(u, "", "system.backup_storage", "enabled="+strconv.FormatBool(req.Enabled)+" bucket="+req.Bucket)
	saved := backups.LoadS3ConfigWithKey(s.db, s.cfg.JWTSecret)
	saved.SecretKey = ""
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleTestBackupStorage(w http.ResponseWriter, r *http.Request) {
	var req models.BackupStorageConfig
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	existing := backups.LoadS3ConfigWithKey(s.db, s.cfg.JWTSecret)
	reqEP := strings.TrimRight(strings.TrimSpace(req.Endpoint), "/")
	existingEP := strings.TrimRight(strings.TrimSpace(existing.Endpoint), "/")
	sameEndpoint := reqEP == "" || strings.EqualFold(reqEP, existingEP)

	if reqEP == "" {
		req.Endpoint = existing.Endpoint
	}
	if strings.TrimSpace(req.Region) == "" {
		req.Region = existing.Region
	}
	if strings.TrimSpace(req.Bucket) == "" {
		req.Bucket = existing.Bucket
	}
	if strings.TrimSpace(req.AccessKey) == "" {
		req.AccessKey = existing.AccessKey
	}
	if strings.TrimSpace(req.SecretKey) == "" {
		if !sameEndpoint {
			writeError(w, http.StatusBadRequest, "secret_key is required when testing a new endpoint")
			return
		}
		req.SecretKey = existing.SecretKey
	}
	cli, err := backups.NewS3Client(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := cli.HeadBucket(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func clientIP(r *http.Request, cfg *config.Config) string {
	remote := stripHostPort(r.RemoteAddr)
	if cfg != nil && cfg.IsTrustedProxy(remote) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.TrimSpace(parts[i])
				if net.ParseIP(cand) != nil && !cfg.IsTrustedProxy(cand) {
					return cand
				}
			}
		}
	}
	return remote
}

func stripHostPort(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Split(hostport, ":")[0]
}

func isHTTPS(r *http.Request, cfg *config.Config) bool {
	return requestScheme(cfg, r) == "https"
}
