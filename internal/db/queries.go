package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrSlugTaken          = errors.New("public page slug already in use")
	ErrBackendUnavailable = errors.New("backend server is unavailable for proxy linking")
	ErrInvalidRouteOrder  = errors.New("route order must list every route of this proxy exactly once")
)

// --- Users ---

func (d *DB) CountUsers() (int, error) {
	var count int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (d *DB) CountAdmins() (int, error) {
	var count int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count)
	return count, err
}

var ErrAlreadySetup = errors.New("setup has already been completed")

func (d *DB) CreateFirstUser(u *models.User) error { return d.insertUser(u, true) }
func (d *DB) CreateUser(u *models.User) error      { return d.insertUser(u, false) }
func (d *DB) insertUser(u *models.User, first bool) error {
	now := time.Now().UTC()
	u.CreatedAt = now
	u.UpdatedAt = now
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	if u.TOTPRecoveryJSON == "" {
		u.TOTPRecoveryJSON = "[]"
	}
	query := `INSERT INTO users (id, username, email, password_hash, role, token_version, totp_secret, totp_enabled, totp_recovery_json, totp_last_step, created_at, updated_at) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`
	if first {
		query += " WHERE NOT EXISTS (SELECT 1 FROM users)"
	}
	result, err := d.sql.Exec(query,
		u.ID, u.Username, u.Email, u.PasswordHash, string(u.Role), u.TokenVersion, u.TOTPSecret, boolToInt(u.TOTPEnabled), u.TOTPRecoveryJSON, u.TOTPLastStep, u.CreatedAt, u.UpdatedAt,
	)
	if err == nil && first {
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n == 0 {
			return ErrAlreadySetup
		}
	}
	return err
}

func (d *DB) GetUserByID(id string) (*models.User, error) {
	return d.scanUser(d.sql.QueryRow(
		`SELECT id, username, email, password_hash, role, token_version, totp_secret, totp_enabled, totp_recovery_json, totp_last_step, created_at, updated_at FROM users WHERE id = ?`, id,
	))
}

func (d *DB) GetUserByLogin(login string) (*models.User, error) {
	return d.scanUser(d.sql.QueryRow(
		`SELECT id, username, email, password_hash, role, token_version, totp_secret, totp_enabled, totp_recovery_json, totp_last_step, created_at, updated_at FROM users WHERE username = ? OR email = ?`, login, login,
	))
}

func (d *DB) ListUsers() ([]models.User, error) {
	rows, err := d.sql.Query(`SELECT id, username, email, password_hash, role, token_version, totp_secret, totp_enabled, totp_recovery_json, totp_last_step, created_at, updated_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []models.User
	for rows.Next() {
		var u models.User
		var role string
		var totpEnabled int
		if err := rows.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &role, &u.TokenVersion, &u.TOTPSecret, &totpEnabled, &u.TOTPRecoveryJSON, &u.TOTPLastStep, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		u.Role = models.UserRole(role)
		u.TOTPEnabled = totpEnabled != 0
		users = append(users, u)
	}
	return users, rows.Err()
}

func (d *DB) UpdateUser(u *models.User) error {
	u.UpdatedAt = time.Now().UTC()
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	if u.TOTPRecoveryJSON == "" {
		u.TOTPRecoveryJSON = "[]"
	}
	res, err := d.sql.Exec(
		`UPDATE users SET username = ?, email = ?, password_hash = ?, role = ?, token_version = ?, totp_secret = ?, totp_enabled = ?, totp_recovery_json = ?, updated_at = ? WHERE id = ?`,
		u.Username, u.Email, u.PasswordHash, string(u.Role), u.TokenVersion, u.TOTPSecret, boolToInt(u.TOTPEnabled), u.TOTPRecoveryJSON, u.UpdatedAt, u.ID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) AcceptTOTPStep(id string, step int64) (bool, error) {
	res, err := d.sql.Exec(`UPDATE users SET totp_last_step = ?, updated_at = ? WHERE id = ? AND totp_last_step < ?`, step, time.Now().UTC(), id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (d *DB) ConsumeRecoveryJSON(id, previous, next string) (bool, error) {
	res, err := d.sql.Exec(`UPDATE users SET totp_recovery_json = ?, updated_at = ? WHERE id = ? AND totp_recovery_json = ?`, next, time.Now().UTC(), id, previous)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (d *DB) DeleteUser(id string) error {
	res, err := d.sql.Exec(`DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) scanUser(row *sql.Row) (*models.User, error) {
	var u models.User
	var role string
	var totpEnabled int
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &role, &u.TokenVersion, &u.TOTPSecret, &totpEnabled, &u.TOTPRecoveryJSON, &u.TOTPLastStep, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Role = models.UserRole(role)
	u.TOTPEnabled = totpEnabled != 0
	return &u, nil
}

// --- Servers ---

func (d *DB) CreateServer(s *models.Server) error {
	now := time.Now().UTC()
	s.CreatedAt = now
	s.UpdatedAt = now
	if s.ExtraPorts == nil {
		s.ExtraPorts = []models.PortAllocation{}
	}
	extraJSON, err := json.Marshal(s.ExtraPorts)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO servers (
			id, short_id, name, game, variant, version, installed_build, latest_build,
			auto_update, auto_start, port, protocol, extra_ports_json, geyser_port,
			proxy_id, proxy_secret, bind_loopback, memory_mb, memory_overhead_mb, cpu_limit, max_backups,
			java_version, extra_args, restart_policy, env_json, container_id, status, owner_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.ShortID, s.Name, s.Game, s.Variant, s.Version, s.InstalledBuild, s.LatestBuild,
		boolToInt(s.AutoUpdate), boolToInt(s.AutoStart), s.Port, s.Protocol, string(extraJSON), s.GeyserPort,
		s.ProxyID, s.ProxySecret, boolToInt(s.BindLoopback), s.MemoryMB, s.MemoryOverheadMB, s.CPULimit, s.MaxBackups,
		s.JavaVersion, s.ExtraArgs, s.RestartPolicy, s.EnvJSON, s.ContainerID, s.Status, s.OwnerID, s.CreatedAt, s.UpdatedAt,
	)
	return err
}

const serverColumns = `id, short_id, name, game, variant, version, installed_build, latest_build,
	auto_update, auto_start, port, protocol, extra_ports_json, geyser_port,
	proxy_id, proxy_secret, bind_loopback, memory_mb, memory_overhead_mb, cpu_limit, max_backups,
	java_version, extra_args, restart_policy, env_json, container_id, status, owner_id, created_at, updated_at`

func (d *DB) GetServer(id string) (*models.Server, error) {
	return d.scanServer(d.sql.QueryRow(
		`SELECT `+serverColumns+` FROM servers WHERE id = ?`, id,
	))
}

func (d *DB) GetServerByShortID(shortID string) (*models.Server, error) {
	return d.scanServer(d.sql.QueryRow(
		`SELECT `+serverColumns+` FROM servers WHERE short_id = ?`, shortID,
	))
}

func (d *DB) ListServers() ([]models.Server, error) {
	rows, err := d.sql.Query(
		`SELECT ` + serverColumns + ` FROM servers ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return d.scanServers(rows)
}

func (d *DB) ListServersForUser(userID string) ([]models.Server, error) {
	rows, err := d.sql.Query(
		`SELECT DISTINCT s.id, s.short_id, s.name, s.game, s.variant, s.version, s.installed_build, s.latest_build,
		        s.auto_update, s.auto_start, s.port, s.protocol, s.extra_ports_json, s.geyser_port,
		        s.proxy_id, s.proxy_secret, s.bind_loopback, s.memory_mb, s.memory_overhead_mb, s.cpu_limit, s.max_backups,
		        s.java_version, s.extra_args, s.restart_policy, s.env_json, s.container_id, s.status, s.owner_id, s.created_at, s.updated_at
		 FROM servers s
		 LEFT JOIN server_permissions sp ON sp.server_id = s.id AND sp.user_id = ?
		 WHERE s.owner_id = ? OR sp.user_id IS NOT NULL
		 ORDER BY s.created_at DESC`, userID, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return d.scanServers(rows)
}

// EnableCrossplay only changes the allocation. Never write an earlier
// snapshot of unrelated settings back after network compatibility checks.
func (d *DB) EnableCrossplay(s *models.Server, allocation models.PortAllocation) error {
	previous, err := json.Marshal(s.ExtraPorts)
	if err != nil {
		return err
	}
	ports := append(s.ExtraPorts, allocation)
	data, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	result, err := d.sql.Exec(`UPDATE servers SET geyser_port=?,extra_ports_json=?,updated_at=?
      WHERE id=? AND game=? AND variant=? AND version=? AND port=? AND geyser_port=0 AND proxy_id='' AND extra_ports_json=?`,
		allocation.Port, string(data), now, s.ID, s.Game, s.Variant, s.Version, s.Port, string(previous))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	s.GeyserPort, s.ExtraPorts, s.UpdatedAt = allocation.Port, ports, now
	return nil
}

func (d *DB) UpdateServer(s *models.Server) error {
	s.UpdatedAt = time.Now().UTC()
	if s.ExtraPorts == nil {
		s.ExtraPorts = []models.PortAllocation{}
	}
	extraJSON, err := json.Marshal(s.ExtraPorts)
	if err != nil {
		return err
	}
	res, err := d.sql.Exec(
		`UPDATE servers SET
			name = ?, game = ?, variant = ?, version = ?, installed_build = ?, latest_build = ?,
			auto_update = ?, auto_start = ?, port = ?, protocol = ?, extra_ports_json = ?, geyser_port = ?,
			proxy_id = ?, proxy_secret = ?, bind_loopback = ?, memory_mb = ?, memory_overhead_mb = ?, cpu_limit = ?, max_backups = ?,
			java_version = ?, extra_args = ?, restart_policy = ?, env_json = ?, updated_at = ?
		 WHERE id = ?`,
		s.Name, s.Game, s.Variant, s.Version, s.InstalledBuild, s.LatestBuild,
		boolToInt(s.AutoUpdate), boolToInt(s.AutoStart), s.Port, s.Protocol, string(extraJSON), s.GeyserPort,
		s.ProxyID, s.ProxySecret, boolToInt(s.BindLoopback), s.MemoryMB, s.MemoryOverheadMB, s.CPULimit, s.MaxBackups,
		s.JavaVersion, s.ExtraArgs, s.RestartPolicy, s.EnvJSON, s.UpdatedAt, s.ID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) UpdateServerExtraPorts(id string, ports []models.PortAllocation) error {
	if ports == nil {
		ports = []models.PortAllocation{}
	}
	extraJSON, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(`UPDATE servers SET extra_ports_json = ?, updated_at = ? WHERE id = ?`, string(extraJSON), time.Now().UTC(), id)
	return err
}

func (d *DB) UpdateServerState(id, status, containerID string) error {
	_, err := d.sql.Exec(
		`UPDATE servers SET status = ?, container_id = ?, updated_at = ? WHERE id = ?`,
		status, containerID, time.Now().UTC(), id,
	)
	return err
}

func (d *DB) UpdateServerBuilds(id, installedBuild, latestBuild string) error {
	_, err := d.sql.Exec(
		`UPDATE servers SET installed_build = ?, latest_build = ?, updated_at = ? WHERE id = ?`,
		installedBuild, latestBuild, time.Now().UTC(), id,
	)
	return err
}

func (d *DB) UpdateServerLatestBuild(id, build string) error {
	_, err := d.sql.Exec(
		`UPDATE servers SET latest_build = ?, updated_at = ? WHERE id = ?`,
		build, time.Now().UTC(), id,
	)
	return err
}

func (d *DB) DeleteServer(id string) error {
	res, err := d.sql.Exec(`DELETE FROM servers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func protocolsOverlap(a, b string) bool {
	if a == "" {
		a = "tcp"
	}
	if b == "" {
		b = "tcp"
	}
	return a == b || a == "both" || b == "both"
}

func (d *DB) NextAvailablePort(defaultPort int, protocol string) (int, error) {
	servers, err := d.ListServers()
	if err != nil {
		return defaultPort, err
	}
	used := map[int]bool{}
	for _, s := range servers {
		if protocolsOverlap(protocol, s.Protocol) {
			used[s.Port] = true
		}
		for _, ep := range s.ExtraPorts {
			if protocolsOverlap(protocol, ep.Protocol) {
				used[ep.Port] = true
			}
		}
	}
	p := defaultPort
	for used[p] {
		p++
	}
	return p, nil
}

func (d *DB) IsPortInUse(port int, protocol, excludeServerID string) (bool, error) {
	servers, err := d.ListServers()
	if err != nil {
		return false, err
	}
	for _, s := range servers {
		if s.ID == excludeServerID {
			continue
		}
		if s.Port == port && protocolsOverlap(protocol, s.Protocol) {
			return true, nil
		}
		for _, ep := range s.ExtraPorts {
			if ep.Port == port && protocolsOverlap(protocol, ep.Protocol) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (d *DB) scanServer(row *sql.Row) (*models.Server, error) {
	var s models.Server
	var autoUpdate, autoStart, bindLoopback int
	var extraJSON string
	err := row.Scan(
		&s.ID, &s.ShortID, &s.Name, &s.Game, &s.Variant, &s.Version, &s.InstalledBuild, &s.LatestBuild,
		&autoUpdate, &autoStart, &s.Port, &s.Protocol, &extraJSON, &s.GeyserPort,
		&s.ProxyID, &s.ProxySecret, &bindLoopback, &s.MemoryMB, &s.MemoryOverheadMB, &s.CPULimit, &s.MaxBackups,
		&s.JavaVersion, &s.ExtraArgs, &s.RestartPolicy, &s.EnvJSON, &s.ContainerID, &s.Status, &s.OwnerID, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.AutoUpdate = autoUpdate != 0
	s.AutoStart = autoStart != 0
	s.BindLoopback = bindLoopback != 0
	s.ExtraPorts = []models.PortAllocation{}
	if extraJSON != "" {
		_ = json.Unmarshal([]byte(extraJSON), &s.ExtraPorts)
	}
	return &s, nil
}

func (d *DB) scanServers(rows *sql.Rows) ([]models.Server, error) {
	var out []models.Server
	for rows.Next() {
		var s models.Server
		var autoUpdate, autoStart, bindLoopback int
		var extraJSON string
		if err := rows.Scan(
			&s.ID, &s.ShortID, &s.Name, &s.Game, &s.Variant, &s.Version, &s.InstalledBuild, &s.LatestBuild,
			&autoUpdate, &autoStart, &s.Port, &s.Protocol, &extraJSON, &s.GeyserPort,
			&s.ProxyID, &s.ProxySecret, &bindLoopback, &s.MemoryMB, &s.MemoryOverheadMB, &s.CPULimit, &s.MaxBackups,
			&s.JavaVersion, &s.ExtraArgs, &s.RestartPolicy, &s.EnvJSON, &s.ContainerID, &s.Status, &s.OwnerID, &s.CreatedAt, &s.UpdatedAt,
		); err != nil {
			return nil, err
		}
		s.AutoUpdate = autoUpdate != 0
		s.AutoStart = autoStart != 0
		s.BindLoopback = bindLoopback != 0
		s.ExtraPorts = []models.PortAllocation{}
		if extraJSON != "" {
			_ = json.Unmarshal([]byte(extraJSON), &s.ExtraPorts)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- Proxy Routes & Linking ---

func (d *DB) EnsureProxySecret(serverID, candidate string) (string, error) {
	if candidate == "" {
		return "", fmt.Errorf("proxy secret candidate cannot be empty")
	}
	now := time.Now().UTC()
	_, err := d.sql.Exec(
		`UPDATE servers SET proxy_secret = ?, updated_at = ? WHERE id = ? AND proxy_secret = ''`,
		candidate, now, serverID,
	)
	if err != nil {
		return "", err
	}
	var current string
	if err := d.sql.QueryRow(`SELECT proxy_secret FROM servers WHERE id = ?`, serverID).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	return current, nil
}

func (d *DB) SetServerProxyLink(serverID, proxyID string, bindLoopback bool) error {
	res, err := d.sql.Exec(
		`UPDATE servers SET proxy_id = ?, bind_loopback = ?, updated_at = ? WHERE id = ?`,
		proxyID, boolToInt(bindLoopback), time.Now().UTC(), serverID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) ClearProxyLinksForProxy(proxyID string) error {
	_, err := d.sql.Exec(
		`UPDATE servers SET proxy_id = '', bind_loopback = 0, updated_at = ? WHERE proxy_id = ?`,
		time.Now().UTC(), proxyID,
	)
	return err
}

func (d *DB) ListServersByProxy(proxyID string) ([]models.Server, error) {
	rows, err := d.sql.Query(
		`SELECT `+serverColumns+` FROM servers WHERE proxy_id = ? ORDER BY name ASC`,
		proxyID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return d.scanServers(rows)
}

func (d *DB) ListProxyRoutes(proxyID string) ([]models.ProxyRoute, error) {
	rows, err := d.sql.Query(
		`SELECT id, proxy_id, name, backend_server_id, target_address, domains_json, is_default, sort_order, created_at, updated_at
		 FROM proxy_routes WHERE proxy_id = ? ORDER BY sort_order ASC, created_at ASC`,
		proxyID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProxyRoutes(rows)
}

func (d *DB) GetProxyRoute(id string) (*models.ProxyRoute, error) {
	var r models.ProxyRoute
	var domainsJSON string
	var isDefault int
	err := d.sql.QueryRow(
		`SELECT id, proxy_id, name, backend_server_id, target_address, domains_json, is_default, sort_order, created_at, updated_at
		 FROM proxy_routes WHERE id = ?`,
		id,
	).Scan(&r.ID, &r.ProxyID, &r.Name, &r.BackendServerID, &r.TargetAddress, &domainsJSON, &isDefault, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.IsDefault = isDefault != 0
	r.Domains = []string{}
	if domainsJSON != "" {
		_ = json.Unmarshal([]byte(domainsJSON), &r.Domains)
	}
	return &r, nil
}

func (d *DB) CreateProxyRoute(r *models.ProxyRoute) error {
	now := time.Now().UTC()
	r.CreatedAt = now
	r.UpdatedAt = now
	if r.Domains == nil {
		r.Domains = []string{}
	}
	domainsJSON, err := json.Marshal(r.Domains)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO proxy_routes (id, proxy_id, name, backend_server_id, target_address, domains_json, is_default, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ProxyID, r.Name, r.BackendServerID, r.TargetAddress, string(domainsJSON), boolToInt(r.IsDefault), r.SortOrder, r.CreatedAt, r.UpdatedAt,
	)
	return err
}

func (d *DB) UpdateProxyRoute(r *models.ProxyRoute) error {
	r.UpdatedAt = time.Now().UTC()
	if r.Domains == nil {
		r.Domains = []string{}
	}
	domainsJSON, err := json.Marshal(r.Domains)
	if err != nil {
		return err
	}
	res, err := d.sql.Exec(
		`UPDATE proxy_routes SET name = ?, backend_server_id = ?, target_address = ?, domains_json = ?, is_default = ?, sort_order = ?, updated_at = ?
		 WHERE id = ?`,
		r.Name, r.BackendServerID, r.TargetAddress, string(domainsJSON), boolToInt(r.IsDefault), r.SortOrder, r.UpdatedAt, r.ID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteProxyRoute(id string) error {
	res, err := d.sql.Exec(`DELETE FROM proxy_routes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteProxyRoutesForBackend(backendServerID string) error {
	_, err := d.sql.Exec(`DELETE FROM proxy_routes WHERE backend_server_id = ?`, backendServerID)
	return err
}

// CreateProxyRouteTx atomically clears previous default routes (if r.IsDefault),
// claims an eligible Minecraft Java backend server (if r.BackendServerID != ""),
// and inserts the new proxy route row.
func (d *DB) CreateProxyRouteTx(r *models.ProxyRoute, bindLoopback bool) error {
	now := time.Now().UTC()
	r.CreatedAt = now
	r.UpdatedAt = now
	if r.Domains == nil {
		r.Domains = []string{}
	}
	domainsJSON, err := json.Marshal(r.Domains)
	if err != nil {
		return err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if r.IsDefault {
		if _, err := tx.Exec(
			`UPDATE proxy_routes SET is_default = 0, updated_at = ? WHERE proxy_id = ? AND is_default != 0`,
			now, r.ProxyID,
		); err != nil {
			return err
		}
	}
	if r.BackendServerID != "" {
		res, err := tx.Exec(
			`UPDATE servers SET proxy_id = ?, bind_loopback = ?, updated_at = ?
			 WHERE id = ? AND game = 'minecraft-java' AND proxy_id = '' AND geyser_port = 0`,
			r.ProxyID, boolToInt(bindLoopback), now, r.BackendServerID,
		)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return ErrBackendUnavailable
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO proxy_routes (id, proxy_id, name, backend_server_id, target_address, domains_json, is_default, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ProxyID, r.Name, r.BackendServerID, r.TargetAddress, string(domainsJSON), boolToInt(r.IsDefault), r.SortOrder, r.CreatedAt, r.UpdatedAt,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateProxyRouteTx atomically clears sibling default flags when r.IsDefault is set
// and updates the target proxy route row.
func (d *DB) UpdateProxyRouteTx(r *models.ProxyRoute) error {
	now := time.Now().UTC()
	r.UpdatedAt = now
	if r.Domains == nil {
		r.Domains = []string{}
	}
	domainsJSON, err := json.Marshal(r.Domains)
	if err != nil {
		return err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if r.IsDefault {
		if _, err := tx.Exec(
			`UPDATE proxy_routes SET is_default = 0, updated_at = ? WHERE proxy_id = ? AND id != ? AND is_default != 0`,
			now, r.ProxyID, r.ID,
		); err != nil {
			return err
		}
	}
	res, err := tx.Exec(
		`UPDATE proxy_routes SET name = ?, backend_server_id = ?, target_address = ?, domains_json = ?, is_default = ?, sort_order = ?, updated_at = ?
		 WHERE id = ? AND proxy_id = ?`,
		r.Name, r.BackendServerID, r.TargetAddress, string(domainsJSON), boolToInt(r.IsDefault), r.SortOrder, r.UpdatedAt, r.ID, r.ProxyID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// ReorderProxyRoutes sets sort_order to each route's position in routeIDs,
// which must list every route of the proxy exactly once.
func (d *DB) ReorderProxyRoutes(proxyID string, routeIDs []string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM proxy_routes WHERE proxy_id = ?`, proxyID).Scan(&count); err != nil {
		return err
	}
	seen := make(map[string]bool, len(routeIDs))
	for _, id := range routeIDs {
		if seen[id] {
			return ErrInvalidRouteOrder
		}
		seen[id] = true
	}
	if count != len(routeIDs) {
		return ErrInvalidRouteOrder
	}
	now := time.Now().UTC()
	for i, id := range routeIDs {
		res, err := tx.Exec(`UPDATE proxy_routes SET sort_order = ?, updated_at = ? WHERE id = ? AND proxy_id = ?`, i, now, id, proxyID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInvalidRouteOrder
		}
	}
	return tx.Commit()
}

// DeleteProxyRouteTx atomically deletes a proxy route belonging to proxyID and clears
// any linked backend server's proxy_id and bind_loopback columns.
func (d *DB) DeleteProxyRouteTx(routeID, proxyID string) (*models.ProxyRoute, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var r models.ProxyRoute
	var domainsJSON string
	var isDefault int
	err = tx.QueryRow(
		`SELECT id, proxy_id, name, backend_server_id, target_address, domains_json, is_default, sort_order, created_at, updated_at
		 FROM proxy_routes WHERE id = ? AND proxy_id = ?`,
		routeID, proxyID,
	).Scan(&r.ID, &r.ProxyID, &r.Name, &r.BackendServerID, &r.TargetAddress, &domainsJSON, &isDefault, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.IsDefault = isDefault != 0
	r.Domains = []string{}
	if domainsJSON != "" {
		_ = json.Unmarshal([]byte(domainsJSON), &r.Domains)
	}
	res, err := tx.Exec(`DELETE FROM proxy_routes WHERE id = ? AND proxy_id = ?`, routeID, proxyID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if r.BackendServerID != "" {
		if _, err := tx.Exec(
			`UPDATE servers SET proxy_id = '', bind_loopback = 0, updated_at = ? WHERE id = ? AND proxy_id = ?`,
			time.Now().UTC(), r.BackendServerID, proxyID,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &r, nil
}

func scanProxyRoutes(rows *sql.Rows) ([]models.ProxyRoute, error) {
	out := []models.ProxyRoute{}
	for rows.Next() {
		var r models.ProxyRoute
		var domainsJSON string
		var isDefault int
		if err := rows.Scan(&r.ID, &r.ProxyID, &r.Name, &r.BackendServerID, &r.TargetAddress, &domainsJSON, &isDefault, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.IsDefault = isDefault != 0
		r.Domains = []string{}
		if domainsJSON != "" {
			_ = json.Unmarshal([]byte(domainsJSON), &r.Domains)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Server Permissions ---

func (d *DB) UpdateExistingServerPermissions(serverID, userID string, perms []string) error {
	b, err := json.Marshal(perms)
	if err != nil {
		return err
	}
	res, err := d.sql.Exec(
		`UPDATE server_permissions SET permissions_json = ? WHERE server_id = ? AND user_id = ?`,
		string(b), serverID, userID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) SetServerPermissions(serverID, userID string, perms []string) error {
	b, err := json.Marshal(perms)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO server_permissions (server_id, user_id, permissions_json) VALUES (?, ?, ?)
		 ON CONFLICT(server_id, user_id) DO UPDATE SET permissions_json = excluded.permissions_json`,
		serverID, userID, string(b),
	)
	return err
}

func (d *DB) GetServerPermissions(serverID, userID string) ([]string, error) {
	var raw string
	err := d.sql.QueryRow(
		`SELECT permissions_json FROM server_permissions WHERE server_id = ? AND user_id = ?`,
		serverID, userID,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var perms []string
	if err := json.Unmarshal([]byte(raw), &perms); err != nil {
		return nil, err
	}
	return perms, nil
}

func (d *DB) ListServerSubusers(serverID string) ([]models.ServerPermission, error) {
	rows, err := d.sql.Query(
		`SELECT sp.server_id, sp.user_id, u.username, u.email, sp.permissions_json
		 FROM server_permissions sp
		 JOIN users u ON u.id = sp.user_id
		 WHERE sp.server_id = ?
		 ORDER BY u.username ASC`, serverID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.ServerPermission
	for rows.Next() {
		var sp models.ServerPermission
		var raw string
		if err := rows.Scan(&sp.ServerID, &sp.UserID, &sp.Username, &sp.Email, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &sp.Permissions)
		list = append(list, sp)
	}
	return list, rows.Err()
}

func (d *DB) DeleteServerPermission(serverID, userID string) error {
	res, err := d.sql.Exec(`DELETE FROM server_permissions WHERE server_id = ? AND user_id = ?`, serverID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Backups ---

func (d *DB) CreateBackup(b *models.Backup) error {
	b.CreatedAt = time.Now().UTC()
	if b.Storage == "" {
		b.Storage = "local"
	}
	_, err := d.sql.Exec(
		`INSERT INTO backups (id, server_id, name, notes, file_path, storage, remote_key, remote_destination, size_bytes, sha256, status, locked, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.ServerID, b.Name, b.Notes, b.FilePath, b.Storage, b.RemoteKey, b.RemoteDestination, b.SizeBytes, b.SHA256, b.Status, boolToInt(b.Locked), b.CreatedAt,
	)
	return err
}

func (d *DB) GetBackup(id string) (*models.Backup, error) {
	var b models.Backup
	var locked int
	err := d.sql.QueryRow(
		`SELECT id, server_id, name, notes, file_path, storage, remote_key, remote_destination, size_bytes, sha256, status, locked, created_at FROM backups WHERE id = ?`, id,
	).Scan(&b.ID, &b.ServerID, &b.Name, &b.Notes, &b.FilePath, &b.Storage, &b.RemoteKey, &b.RemoteDestination, &b.SizeBytes, &b.SHA256, &b.Status, &locked, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.Locked = locked != 0
	return &b, nil
}

// ServersWithReadyBackups supplies dashboard coverage in one query.
func (d *DB) ServersWithReadyBackups() (map[string]bool, error) {
	rows, err := d.sql.Query("SELECT DISTINCT server_id FROM backups WHERE status = 'ready'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ready := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ready[id] = true
	}
	return ready, rows.Err()
}

func (d *DB) ListBackups(serverID string) ([]models.Backup, error) {
	rows, err := d.sql.Query(
		`SELECT id, server_id, name, notes, file_path, storage, remote_key, remote_destination, size_bytes, sha256, status, locked, created_at
		 FROM backups WHERE server_id = ? ORDER BY created_at DESC`, serverID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.Backup
	for rows.Next() {
		var b models.Backup
		var locked int
		if err := rows.Scan(&b.ID, &b.ServerID, &b.Name, &b.Notes, &b.FilePath, &b.Storage, &b.RemoteKey, &b.RemoteDestination, &b.SizeBytes, &b.SHA256, &b.Status, &locked, &b.CreatedAt); err != nil {
			return nil, err
		}
		b.Locked = locked != 0
		list = append(list, b)
	}
	return list, rows.Err()
}

func (d *DB) UpdateBackupResult(id, status string, sizeBytes int64, sha256 string) error {
	_, err := d.sql.Exec(
		`UPDATE backups SET status = ?, size_bytes = ?, sha256 = ? WHERE id = ?`,
		status, sizeBytes, sha256, id,
	)
	return err
}

func (d *DB) UpdateBackupNotes(id, notes string) error {
	_, err := d.sql.Exec(`UPDATE backups SET notes = ? WHERE id = ?`, notes, id)
	return err
}

func (d *DB) UpdateBackupStorage(id, storage, remoteKey, filePath string) error {
	_, err := d.sql.Exec(
		`UPDATE backups SET storage = ?, remote_key = ?, file_path = ? WHERE id = ?`,
		storage, remoteKey, filePath, id,
	)
	return err
}

// UpdateBackupPublished commits the complete archive location and metadata in one statement.
func (d *DB) UpdateBackupPublished(id, status, storage, remoteKey, destination, filePath, sha256 string, sizeBytes int64) error {
	res, err := d.sql.Exec(
		`UPDATE backups SET status = ?, storage = ?, remote_key = ?, remote_destination = ?, file_path = ?, size_bytes = ?, sha256 = ? WHERE id = ?`,
		status, storage, remoteKey, destination, filePath, sizeBytes, sha256, id,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) SetBackupLocked(id string, locked bool) error {
	res, err := d.sql.Exec(`UPDATE backups SET locked = ? WHERE id = ?`, boolToInt(locked), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteBackupIfUnlocked(id string) error {
	res, err := d.sql.Exec(`DELETE FROM backups WHERE id = ? AND locked = 0`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteBackup(id string) error {
	res, err := d.sql.Exec(`DELETE FROM backups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Schedules ---

func (d *DB) CreateSchedule(s *models.Schedule) error {
	now := time.Now().UTC()
	s.CreatedAt = now
	s.UpdatedAt = now
	actionsJSON, err := json.Marshal(s.Actions)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO schedules (id, server_id, name, cron_expr, actions_json, enabled, last_run_at, next_run_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.ServerID, s.Name, s.CronExpr, string(actionsJSON), boolToInt(s.Enabled), s.LastRunAt, s.NextRunAt, s.CreatedAt, s.UpdatedAt,
	)
	return err
}

func (d *DB) GetSchedule(id string) (*models.Schedule, error) {
	var s models.Schedule
	var rawActions string
	var enabled int
	var lastRun, nextRun sql.NullTime
	err := d.sql.QueryRow(
		`SELECT id, server_id, name, cron_expr, actions_json, enabled, last_run_at, next_run_at, created_at, updated_at
		 FROM schedules WHERE id = ?`, id,
	).Scan(&s.ID, &s.ServerID, &s.Name, &s.CronExpr, &rawActions, &enabled, &lastRun, &nextRun, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.Enabled = enabled != 0
	if lastRun.Valid {
		t := lastRun.Time
		s.LastRunAt = &t
	}
	if nextRun.Valid {
		t := nextRun.Time
		s.NextRunAt = &t
	}
	_ = json.Unmarshal([]byte(rawActions), &s.Actions)
	return &s, nil
}

func (d *DB) ListSchedules(serverID string) ([]models.Schedule, error) {
	query := `SELECT id, server_id, name, cron_expr, actions_json, enabled, last_run_at, next_run_at, created_at, updated_at FROM schedules`
	var rows *sql.Rows
	var err error
	if serverID != "" {
		rows, err = d.sql.Query(query+` WHERE server_id = ? ORDER BY created_at DESC`, serverID)
	} else {
		rows, err = d.sql.Query(query + ` ORDER BY created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.Schedule
	for rows.Next() {
		var s models.Schedule
		var rawActions string
		var enabled int
		var lastRun, nextRun sql.NullTime
		if err := rows.Scan(&s.ID, &s.ServerID, &s.Name, &s.CronExpr, &rawActions, &enabled, &lastRun, &nextRun, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.Enabled = enabled != 0
		if lastRun.Valid {
			t := lastRun.Time
			s.LastRunAt = &t
		}
		if nextRun.Valid {
			t := nextRun.Time
			s.NextRunAt = &t
		}
		_ = json.Unmarshal([]byte(rawActions), &s.Actions)
		list = append(list, s)
	}
	return list, rows.Err()
}

func (d *DB) UpdateSchedule(s *models.Schedule) error {
	s.UpdatedAt = time.Now().UTC()
	actionsJSON, err := json.Marshal(s.Actions)
	if err != nil {
		return err
	}
	res, err := d.sql.Exec(
		`UPDATE schedules SET name = ?, cron_expr = ?, actions_json = ?, enabled = ?, next_run_at = ?, updated_at = ? WHERE id = ?`,
		s.Name, s.CronExpr, string(actionsJSON), boolToInt(s.Enabled), s.NextRunAt, s.UpdatedAt, s.ID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateScheduleTimes only updates the revision that started the run.
// updated_at identifies configuration edits, not bookkeeping by the scheduler.
func (d *DB) UpdateScheduleTimes(s *models.Schedule, lastRun, nextRun *time.Time) error {
	_, err := d.sql.Exec(`UPDATE schedules SET last_run_at = COALESCE(?,last_run_at), next_run_at = ?
        WHERE id = ? AND updated_at = ?`, lastRun, nextRun, s.ID, s.UpdatedAt)
	return err
}

func (d *DB) DeleteSchedule(id string) error {
	res, err := d.sql.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CreateScheduleRun(r *models.ScheduleRun) error {
	_, err := d.sql.Exec(
		`INSERT INTO schedule_runs (id, schedule_id, status, output, started_at, finished_at) VALUES (?, ?, ?, ?, ?, ?)`,
		r.ID, r.ScheduleID, r.Status, r.Output, r.StartedAt, r.FinishedAt,
	)
	return err
}

func (d *DB) FailUnfinishedScheduleRuns() error {
	_, err := d.sql.Exec(
		`UPDATE schedule_runs SET status = 'failed', output = CASE WHEN output = '' THEN 'interrupted by shutdown' ELSE output END, finished_at = ? WHERE finished_at IS NULL OR status = 'running'`,
		time.Now().UTC(),
	)
	return err
}

func (d *DB) FinishScheduleRun(id, status, output string) error {
	now := time.Now().UTC()
	_, err := d.sql.Exec(`UPDATE schedule_runs SET status = ?, output = ?, finished_at = ? WHERE id = ?`,
		status, output, now, id)
	return err
}

func (d *DB) ListScheduleRuns(scheduleID string, limit int) ([]models.ScheduleRun, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(
		`SELECT id, schedule_id, status, output, started_at, finished_at FROM schedule_runs WHERE schedule_id = ? ORDER BY started_at DESC LIMIT ?`,
		scheduleID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.ScheduleRun
	for rows.Next() {
		var r models.ScheduleRun
		var fin sql.NullTime
		if err := rows.Scan(&r.ID, &r.ScheduleID, &r.Status, &r.Output, &r.StartedAt, &fin); err != nil {
			return nil, err
		}
		if fin.Valid {
			t := fin.Time
			r.FinishedAt = &t
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// --- Audit Logs ---

func (d *DB) AddAuditLog(l *models.AuditLog) error {
	l.CreatedAt = time.Now().UTC()
	_, err := d.sql.Exec(
		`INSERT INTO audit_logs (id, user_id, server_id, action, details, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		l.ID, l.UserID, l.ServerID, l.Action, l.Details, l.CreatedAt,
	)
	return err
}

func (d *DB) ListAuditLogs(limit, offset int) ([]models.AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := d.sql.Query(
		`SELECT a.id, a.user_id, COALESCE(u.username, ''), a.server_id, COALESCE(s.name, ''), a.action, a.details, a.created_at
		 FROM audit_logs a
		 LEFT JOIN users u ON u.id = a.user_id
		 LEFT JOIN servers s ON s.id = a.server_id
		 ORDER BY a.created_at DESC,a.id DESC
		 LIMIT ? OFFSET ?`, limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.AuditLog
	for rows.Next() {
		var l models.AuditLog
		if err := rows.Scan(&l.ID, &l.UserID, &l.Username, &l.ServerID, &l.ServerName, &l.Action, &l.Details, &l.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

func (d *DB) ListServerAuditLogs(serverID string, limit, offset int) ([]models.AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := d.sql.Query(
		`SELECT a.id, a.user_id, COALESCE(u.username, ''), a.server_id, COALESCE(s.name, ''), a.action, a.details, a.created_at
		 FROM audit_logs a
		 LEFT JOIN users u ON u.id = a.user_id
		 LEFT JOIN servers s ON s.id = a.server_id
		 WHERE a.server_id = ?
		 ORDER BY a.created_at DESC
		 LIMIT ? OFFSET ?`, serverID, limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.AuditLog
	for rows.Next() {
		var l models.AuditLog
		if err := rows.Scan(&l.ID, &l.UserID, &l.Username, &l.ServerID, &l.ServerName, &l.Action, &l.Details, &l.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// --- Settings ---

func (d *DB) GetSetting(key string) (string, error) {
	var val string
	err := d.sql.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

const upsertSetting = `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
	ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`

func (d *DB) SetSetting(key, value string) error {
	_, err := d.sql.Exec(upsertSetting, key, value, time.Now().UTC())
	return err
}

// SaveBackupStorageSettings associates legacy archives with the previous
// destination in the same transaction that publishes the new settings.
func (d *DB) SaveBackupStorageSettings(settings map[string]string, previousDestination string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if previousDestination != "" {
		if _, err := tx.Exec(`UPDATE backups SET remote_destination = ? WHERE remote_key <> '' AND remote_destination = ''`, previousDestination); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	for key, value := range settings {
		if _, err := tx.Exec(upsertSetting, key, value, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) GetSettingsByPrefix(prefix string) (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT key, value FROM settings WHERE key LIKE ?`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// --- SSH Keys ---

func (d *DB) CreateSSHKey(k *models.SSHKey) error {
	k.CreatedAt = time.Now().UTC()
	_, err := d.sql.Exec(
		`INSERT INTO ssh_keys (id, user_id, name, public_key, fingerprint, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		k.ID, k.UserID, k.Name, k.PublicKey, k.Fingerprint, k.CreatedAt,
	)
	return err
}

func (d *DB) ListSSHKeys(userID string) ([]models.SSHKey, error) {
	rows, err := d.sql.Query(
		`SELECT id, user_id, name, public_key, fingerprint, created_at FROM ssh_keys WHERE user_id = ? ORDER BY created_at DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.SSHKey
	for rows.Next() {
		var k models.SSHKey
		if err := rows.Scan(&k.ID, &k.UserID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, k)
	}
	return list, rows.Err()
}

func (d *DB) DeleteSSHKey(userID, id string) error {
	res, err := d.sql.Exec(`DELETE FROM ssh_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- API Keys ---

func (d *DB) CreateAPIKey(k *models.APIKey) error {
	k.CreatedAt = time.Now().UTC()
	scopesJSON, err := json.Marshal(k.Scopes)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO api_keys (id, user_id, name, key_prefix, key_hash, scopes_json, last_used_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.UserID, k.Name, k.KeyPrefix, k.KeyHash, string(scopesJSON), k.LastUsedAt, k.CreatedAt,
	)
	return err
}

func (d *DB) ListAPIKeys(userID string) ([]models.APIKey, error) {
	rows, err := d.sql.Query(
		`SELECT id, user_id, name, key_prefix, scopes_json, last_used_at, created_at FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []models.APIKey
	for rows.Next() {
		var k models.APIKey
		var scopesRaw string
		var lastUsed sql.NullTime
		if err := rows.Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &scopesRaw, &lastUsed, &k.CreatedAt); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			t := lastUsed.Time
			k.LastUsedAt = &t
		}
		_ = json.Unmarshal([]byte(scopesRaw), &k.Scopes)
		list = append(list, k)
	}
	return list, rows.Err()
}

func (d *DB) GetAPIKeyByID(id string) (*models.APIKey, error) {
	var k models.APIKey
	var scopesRaw string
	var lastUsed sql.NullTime
	err := d.sql.QueryRow(
		`SELECT id, user_id, name, key_prefix, key_hash, scopes_json, last_used_at, created_at FROM api_keys WHERE id = ?`,
		id,
	).Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &scopesRaw, &lastUsed, &k.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopesRaw), &k.Scopes); err != nil {
		return nil, err
	}
	return &k, nil
}

func (d *DB) GetAPIKeyByHash(hash string) (*models.APIKey, error) {
	var k models.APIKey
	var scopesRaw string
	var lastUsed sql.NullTime
	err := d.sql.QueryRow(
		`SELECT id, user_id, name, key_prefix, key_hash, scopes_json, last_used_at, created_at FROM api_keys WHERE key_hash = ?`,
		hash,
	).Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &scopesRaw, &lastUsed, &k.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if lastUsed.Valid {
		t := lastUsed.Time
		k.LastUsedAt = &t
	}
	if err := json.Unmarshal([]byte(scopesRaw), &k.Scopes); err != nil {
		return nil, err
	}
	return &k, nil
}

func (d *DB) TouchAPIKeyLastUsed(id string) error {
	_, err := d.sql.Exec(`UPDATE api_keys SET last_used_at = ? WHERE id = ?`, time.Now().UTC(), id)
	return err
}

func (d *DB) DeleteAPIKey(userID, id string) error {
	res, err := d.sql.Exec(`DELETE FROM api_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// --- Public Landing Pages ---

func (d *DB) GetPublicPage(serverID string) (*models.PublicPageConfig, error) {
	return d.scanPublicPage(d.sql.QueryRow(
		`SELECT server_id, enabled, slug, title, subtitle, description, announcement,
		        connect_address, connect_hint, accent_color,
		        show_address, show_version, show_stats, show_motd, show_scheduled,
		        allow_start, start_button_label, start_cooldown_sec, start_passcode_hash,
		        footer_text, links_json, updated_at
		 FROM server_public_pages WHERE server_id = ?`, serverID,
	))
}

func (d *DB) GetPublicPageBySlug(slug string) (*models.PublicPageConfig, error) {
	return d.scanPublicPage(d.sql.QueryRow(
		`SELECT server_id, enabled, slug, title, subtitle, description, announcement,
		        connect_address, connect_hint, accent_color,
		        show_address, show_version, show_stats, show_motd, show_scheduled,
		        allow_start, start_button_label, start_cooldown_sec, start_passcode_hash,
		        footer_text, links_json, updated_at
		 FROM server_public_pages WHERE slug = ?`, slug,
	))
}

func (d *DB) scanPublicPage(row *sql.Row) (*models.PublicPageConfig, error) {
	var p models.PublicPageConfig
	var enabled, showAddr, showVer, showStats, showMOTD, showSched, allowStart int
	var linksRaw string
	err := row.Scan(
		&p.ServerID, &enabled, &p.Slug, &p.Title, &p.Subtitle, &p.Description, &p.Announcement,
		&p.ConnectAddress, &p.ConnectHint, &p.AccentColor,
		&showAddr, &showVer, &showStats, &showMOTD, &showSched,
		&allowStart, &p.StartButtonLabel, &p.StartCooldownSec, &p.StartPasscodeHash,
		&p.FooterText, &linksRaw, &p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled == 1
	p.ShowAddress = showAddr == 1
	p.ShowVersion = showVer == 1
	p.ShowStats = showStats == 1
	p.ShowMOTD = showMOTD == 1
	p.ShowScheduled = showSched == 1
	p.AllowStart = allowStart == 1
	p.HasStartPasscode = p.StartPasscodeHash != ""
	_ = json.Unmarshal([]byte(linksRaw), &p.Links)
	if p.Links == nil {
		p.Links = []models.PublicPageLink{}
	}
	return &p, nil
}

func (d *DB) UpsertPublicPage(p *models.PublicPageConfig) error {
	p.UpdatedAt = time.Now().UTC()
	if p.Links == nil {
		p.Links = []models.PublicPageLink{}
	}
	linksJSON, err := json.Marshal(p.Links)
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(
		`INSERT INTO server_public_pages (
			server_id, enabled, slug, title, subtitle, description, announcement,
			connect_address, connect_hint, accent_color,
			show_address, show_version, show_stats, show_motd, show_scheduled,
			allow_start, start_button_label, start_cooldown_sec, start_passcode_hash,
			footer_text, links_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET
			enabled = excluded.enabled,
			slug = excluded.slug,
			title = excluded.title,
			subtitle = excluded.subtitle,
			description = excluded.description,
			announcement = excluded.announcement,
			connect_address = excluded.connect_address,
			connect_hint = excluded.connect_hint,
			accent_color = excluded.accent_color,
			show_address = excluded.show_address,
			show_version = excluded.show_version,
			show_stats = excluded.show_stats,
			show_motd = excluded.show_motd,
			show_scheduled = excluded.show_scheduled,
			allow_start = excluded.allow_start,
			start_button_label = excluded.start_button_label,
			start_cooldown_sec = excluded.start_cooldown_sec,
			start_passcode_hash = excluded.start_passcode_hash,
			footer_text = excluded.footer_text,
			links_json = excluded.links_json,
			updated_at = excluded.updated_at`,
		p.ServerID, boolToInt(p.Enabled), p.Slug, p.Title, p.Subtitle, p.Description, p.Announcement,
		p.ConnectAddress, p.ConnectHint, p.AccentColor,
		boolToInt(p.ShowAddress), boolToInt(p.ShowVersion), boolToInt(p.ShowStats), boolToInt(p.ShowMOTD), boolToInt(p.ShowScheduled),
		boolToInt(p.AllowStart), p.StartButtonLabel, p.StartCooldownSec, p.StartPasscodeHash,
		p.FooterText, string(linksJSON), p.UpdatedAt,
	)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrSlugTaken
	}
	return err
}

// RecordSaveResume durably arms the matching command before stopping saves.
func (d *DB) RecordSaveResume(serverID, cid, cmd string) error {
	_, err := d.sql.Exec(`INSERT INTO pending_save_resume(server_id,container_id,command) VALUES (?,?,?)
 ON CONFLICT(server_id) DO UPDATE SET container_id=excluded.container_id,command=excluded.command`, serverID, cid, cmd)
	return err
}

func (d *DB) PendingSaveResume(serverID string) (cid, cmd string, err error) {
	err = d.sql.QueryRow("SELECT container_id,command FROM pending_save_resume WHERE server_id=?", serverID).Scan(&cid, &cmd)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func (d *DB) ClearSaveResume(serverID, cid string) error {
	_, err := d.sql.Exec("DELETE FROM pending_save_resume WHERE server_id=? AND container_id=?", serverID, cid)
	return err
}

// RecentAccessChanges counts completed account and server access events.
func (d *DB) RecentAccessChanges(since time.Time) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT count(*) FROM audit_logs WHERE created_at >= ? AND action IN ('subuser.add','subuser.update','subuser.delete','user.create','user.update','user.delete')`, since).Scan(&n)
	return n, err
}
