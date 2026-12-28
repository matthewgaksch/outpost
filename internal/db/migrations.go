package db

import (
	"fmt"
	"strings"
)

func (d *DB) Migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE COLLATE NOCASE,
			email TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'user',
			token_version INTEGER NOT NULL DEFAULT 1,
			totp_secret TEXT NOT NULL DEFAULT '',
			totp_enabled INTEGER NOT NULL DEFAULT 0,
			totp_recovery_json TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS servers (
			id TEXT PRIMARY KEY,
			short_id TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			game TEXT NOT NULL,
			variant TEXT NOT NULL,
			version TEXT NOT NULL,
			installed_build TEXT NOT NULL DEFAULT '',
			latest_build TEXT NOT NULL DEFAULT '',
			auto_update INTEGER NOT NULL DEFAULT 0,
			auto_start INTEGER NOT NULL DEFAULT 0,
			port INTEGER NOT NULL,
			protocol TEXT NOT NULL DEFAULT 'tcp',
			extra_ports_json TEXT NOT NULL DEFAULT '[]',
			geyser_port INTEGER NOT NULL DEFAULT 0,
			proxy_id TEXT NOT NULL DEFAULT '',
			proxy_secret TEXT NOT NULL DEFAULT '',
			bind_loopback INTEGER NOT NULL DEFAULT 0,
			memory_mb INTEGER NOT NULL DEFAULT 2048,
			memory_overhead_mb INTEGER NOT NULL DEFAULT 0,
			cpu_limit REAL NOT NULL DEFAULT 2.0,
			max_backups INTEGER NOT NULL DEFAULT 0,
			java_version TEXT NOT NULL DEFAULT '',
			extra_args TEXT NOT NULL DEFAULT '',
			restart_policy TEXT NOT NULL DEFAULT '',
			env_json TEXT NOT NULL DEFAULT '{}',
			container_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'offline',
			owner_id TEXT NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS server_permissions (
			server_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			permissions_json TEXT NOT NULL DEFAULT '[]',
			PRIMARY KEY (server_id, user_id),
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS pending_save_resume (
			server_id TEXT PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
			container_id TEXT NOT NULL,
			command TEXT NOT NULL CHECK(command IN ('save-on','save resume'))
		);`,
		`CREATE TABLE IF NOT EXISTS backups (
			id TEXT PRIMARY KEY,
			server_id TEXT NOT NULL,
			name TEXT NOT NULL,
			notes TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL,
			storage TEXT NOT NULL DEFAULT 'local',
			remote_key TEXT NOT NULL DEFAULT '',
			remote_destination TEXT NOT NULL DEFAULT '',
			size_bytes INTEGER NOT NULL DEFAULT 0,
			sha256 TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'creating',
			locked INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS schedules (
			id TEXT PRIMARY KEY,
			server_id TEXT NOT NULL,
			name TEXT NOT NULL,
			cron_expr TEXT NOT NULL,
			actions_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run_at DATETIME,
			next_run_at DATETIME,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS schedule_runs (
			id TEXT PRIMARY KEY,
			schedule_id TEXT NOT NULL,
			status TEXT NOT NULL,
			output TEXT NOT NULL DEFAULT '',
			started_at DATETIME NOT NULL,
			finished_at DATETIME,
			FOREIGN KEY (schedule_id) REFERENCES schedules(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS audit_logs (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			server_id TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			details TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS ssh_keys (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			public_key TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			created_at DATETIME NOT NULL,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			key_prefix TEXT NOT NULL,
			key_hash TEXT NOT NULL UNIQUE,
			scopes_json TEXT NOT NULL DEFAULT '[]',
			last_used_at DATETIME,
			created_at DATETIME NOT NULL,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_servers_port_proto ON servers(port, protocol);`,
		`CREATE INDEX IF NOT EXISTS idx_backups_server ON backups(server_id, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_schedules_server ON schedules(server_id);`,
		`CREATE INDEX IF NOT EXISTS idx_schedule_runs_sched ON schedule_runs(schedule_id, started_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_ssh_keys_user ON ssh_keys(user_id);`,
		`CREATE INDEX IF NOT EXISTS idx_api_keys_user ON api_keys(user_id);`,
		`CREATE INDEX IF NOT EXISTS idx_api_keys_hash ON api_keys(key_hash);`,
		`CREATE INDEX IF NOT EXISTS idx_audit_time ON audit_logs(created_at DESC,id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_run_finished ON schedule_runs(finished_at) WHERE finished_at IS NOT NULL;`,
		`CREATE INDEX IF NOT EXISTS idx_permissions_user ON server_permissions(user_id,server_id);`,
		`CREATE INDEX IF NOT EXISTS idx_audit_logs_server ON audit_logs(server_id, created_at DESC);`,
		`CREATE TABLE IF NOT EXISTS server_public_pages (
			server_id TEXT PRIMARY KEY,
			enabled INTEGER NOT NULL DEFAULT 0,
			slug TEXT NOT NULL UNIQUE COLLATE NOCASE,
			title TEXT NOT NULL DEFAULT '',
			subtitle TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			announcement TEXT NOT NULL DEFAULT '',
			connect_address TEXT NOT NULL DEFAULT '',
			connect_hint TEXT NOT NULL DEFAULT '',
			accent_color TEXT NOT NULL DEFAULT '#3b82f6',
			show_address INTEGER NOT NULL DEFAULT 1,
			show_version INTEGER NOT NULL DEFAULT 1,
			show_stats INTEGER NOT NULL DEFAULT 0,
			show_motd INTEGER NOT NULL DEFAULT 1,
			show_scheduled INTEGER NOT NULL DEFAULT 1,
			allow_start INTEGER NOT NULL DEFAULT 0,
			start_button_label TEXT NOT NULL DEFAULT 'Start Server',
			start_cooldown_sec INTEGER NOT NULL DEFAULT 60,
			start_passcode_hash TEXT NOT NULL DEFAULT '',
			footer_text TEXT NOT NULL DEFAULT '',
			links_json TEXT NOT NULL DEFAULT '[]',
			updated_at DATETIME NOT NULL,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_public_pages_slug ON server_public_pages(slug);`,
		`CREATE TABLE IF NOT EXISTS minecraft_quick_cheats (
			server_id TEXT PRIMARY KEY,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS proxy_routes (
			id TEXT PRIMARY KEY,
			proxy_id TEXT NOT NULL,
			name TEXT NOT NULL,
			backend_server_id TEXT NOT NULL DEFAULT '',
			target_address TEXT NOT NULL DEFAULT '',
			domains_json TEXT NOT NULL DEFAULT '[]',
			is_default INTEGER NOT NULL DEFAULT 0,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			UNIQUE(proxy_id, name),
			FOREIGN KEY (proxy_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_proxy_routes_proxy ON proxy_routes(proxy_id, sort_order);`,
		`CREATE INDEX IF NOT EXISTS idx_proxy_routes_backend ON proxy_routes(backend_server_id);`,
		`CREATE TABLE IF NOT EXISTS pending_restarts (
			server_id TEXT PRIMARY KEY,
			reason TEXT NOT NULL DEFAULT '',
			marked_unix_nano INTEGER NOT NULL,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		);`,
		`CREATE TABLE IF NOT EXISTS revoked_sessions (
			jti TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			expires_unix INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_revoked_sessions_expiry ON revoked_sessions(expires_unix);`,
	}

	for _, stmt := range stmts {
		if _, err := d.sql.Exec(stmt); err != nil {
			return fmt.Errorf("exec migration: %w", err)
		}
	}
	// Idempotent column upgrades for existing installations
	upgrades := []string{
		`ALTER TABLE users ADD COLUMN token_version INTEGER NOT NULL DEFAULT 1;`,
		`ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE users ADD COLUMN totp_recovery_json TEXT NOT NULL DEFAULT '[]';`,
		`ALTER TABLE servers ADD COLUMN extra_ports_json TEXT NOT NULL DEFAULT '[]';`,
		`ALTER TABLE servers ADD COLUMN geyser_port INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE servers ADD COLUMN max_backups INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE backups ADD COLUMN storage TEXT NOT NULL DEFAULT 'local';`,
		`ALTER TABLE backups ADD COLUMN remote_key TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE backups ADD COLUMN remote_destination TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE servers ADD COLUMN proxy_id TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE servers ADD COLUMN proxy_secret TEXT NOT NULL DEFAULT '';`,
		`ALTER TABLE servers ADD COLUMN bind_loopback INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE servers ADD COLUMN memory_overhead_mb INTEGER NOT NULL DEFAULT 0;`,
		`ALTER TABLE servers ADD COLUMN restart_policy TEXT NOT NULL DEFAULT '';`,
	}
	for _, q := range upgrades {
		if _, err := d.sql.Exec(q); err != nil && !isDuplicateColumn(err) {
			return fmt.Errorf("migrate %s: %w", q, err)
		}
	}
	return nil
}

func isDuplicateColumn(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column")
}
