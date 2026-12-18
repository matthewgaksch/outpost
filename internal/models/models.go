package models

import "time"

type UserRole string

const (
	RoleAdmin UserRole = "admin"
	RoleUser  UserRole = "user"
)

type PortAllocation struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"` // tcp | udp | both
	Label    string `json:"label,omitempty"`
}

type User struct {
	ID               string    `json:"id"`
	Username         string    `json:"username"`
	Email            string    `json:"email"`
	PasswordHash     string    `json:"-"`
	Role             UserRole  `json:"role"`
	TokenVersion     int       `json:"-"`
	TOTPSecret       string    `json:"-"`
	TOTPEnabled      bool      `json:"totp_enabled"`
	TOTPRecoveryJSON string    `json:"-"`
	TOTPLastStep     int64     `json:"-"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Server struct {
	ID               string           `json:"id"`
	ShortID          string           `json:"short_id"`
	Name             string           `json:"name"`
	Game             string           `json:"game"`
	Variant          string           `json:"variant"`
	Version          string           `json:"version"`
	InstalledBuild   string           `json:"installed_build"`
	LatestBuild      string           `json:"latest_build"`
	AutoUpdate       bool             `json:"auto_update"`
	AutoStart        bool             `json:"auto_start"`
	Port             int              `json:"port"`
	Protocol         string           `json:"protocol"`
	ExtraPorts       []PortAllocation `json:"extra_ports"`
	GeyserPort       int              `json:"geyser_port,omitempty"`
	ProxyID          string           `json:"proxy_id,omitempty"`
	ProxySecret      string           `json:"-"`
	BindLoopback     bool             `json:"bind_loopback,omitempty"`
	MemoryMB         int              `json:"memory_mb"`
	MemoryOverheadMB int              `json:"memory_overhead_mb,omitempty"`
	CPULimit         float64          `json:"cpu_limit"`
	MaxBackups       int              `json:"max_backups"`
	JavaVersion      string           `json:"java_version"`
	ExtraArgs        string           `json:"extra_args"`
	RestartPolicy    string           `json:"restart_policy,omitempty"`
	EnvJSON          string           `json:"env_json"`
	ContainerID      string           `json:"container_id"`
	Status           string           `json:"status"`
	OwnerID          string           `json:"owner_id"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
}

type ProxyRoute struct {
	ID              string    `json:"id"`
	ProxyID         string    `json:"proxy_id"`
	Name            string    `json:"name"`
	BackendServerID string    `json:"backend_server_id,omitempty"`
	TargetAddress   string    `json:"target_address,omitempty"`
	Domains         []string  `json:"domains"`
	IsDefault       bool      `json:"is_default"`
	SortOrder       int       `json:"sort_order"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type ServerPermission struct {
	ServerID    string   `json:"server_id"`
	UserID      string   `json:"user_id"`
	Username    string   `json:"username,omitempty"`
	Email       string   `json:"email,omitempty"`
	Permissions []string `json:"permissions"`
}

type Backup struct {
	ID                string    `json:"id"`
	ServerID          string    `json:"server_id"`
	Name              string    `json:"name"`
	Notes             string    `json:"notes"`
	FilePath          string    `json:"-"`
	Storage           string    `json:"storage"` // local | s3 | both
	RemoteKey         string    `json:"remote_key,omitempty"`
	RemoteDestination string    `json:"-"`
	SizeBytes         int64     `json:"size_bytes"`
	SHA256            string    `json:"sha256"`
	Status            string    `json:"status"`
	Locked            bool      `json:"locked"`
	CreatedAt         time.Time `json:"created_at"`
}

type SSHKey struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Name        string    `json:"name"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

type APIKey struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	KeyHash    string     `json:"-"`
	Scopes     []string   `json:"scopes"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type BackupStorageConfig struct {
	Enabled      bool   `json:"enabled"`
	Endpoint     string `json:"endpoint"`
	Region       string `json:"region"`
	Bucket       string `json:"bucket"`
	Prefix       string `json:"prefix"`
	AccessKey    string `json:"access_key"`
	SecretKey    string `json:"secret_key,omitempty"`
	HasSecretKey bool   `json:"has_secret_key"`
	KeepLocal    bool   `json:"keep_local"`
}

type ScheduleAction struct {
	Type         string `json:"type"` // command | backup | restart | start | stop | update
	Payload      string `json:"payload"`
	DelaySeconds int    `json:"delay_seconds"`
}

type Schedule struct {
	ID        string           `json:"id"`
	ServerID  string           `json:"server_id"`
	Name      string           `json:"name"`
	CronExpr  string           `json:"cron_expr"`
	Actions   []ScheduleAction `json:"actions"`
	Enabled   bool             `json:"enabled"`
	LastRunAt *time.Time       `json:"last_run_at,omitempty"`
	NextRunAt *time.Time       `json:"next_run_at,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

type ScheduleRun struct {
	ID         string     `json:"id"`
	ScheduleID string     `json:"schedule_id"`
	Status     string     `json:"status"` // running | success | skipped | failed
	Output     string     `json:"output"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type AuditLog struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	Username   string    `json:"username,omitempty"`
	ServerID   string    `json:"server_id"`
	ServerName string    `json:"server_name,omitempty"`
	Action     string    `json:"action"`
	Details    string    `json:"details"`
	CreatedAt  time.Time `json:"created_at"`
}

type PublicPageLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type PublicPageConfig struct {
	ServerID          string           `json:"server_id"`
	Enabled           bool             `json:"enabled"`
	Slug              string           `json:"slug"`
	Title             string           `json:"title"`
	Subtitle          string           `json:"subtitle"`
	Description       string           `json:"description"`
	Announcement      string           `json:"announcement"`
	ConnectAddress    string           `json:"connect_address"`
	ConnectHint       string           `json:"connect_hint"`
	AccentColor       string           `json:"accent_color"`
	ShowAddress       bool             `json:"show_address"`
	ShowVersion       bool             `json:"show_version"`
	ShowStats         bool             `json:"show_stats"`
	ShowMOTD          bool             `json:"show_motd"`
	ShowScheduled     bool             `json:"show_scheduled"`
	AllowStart        bool             `json:"allow_start"`
	StartButtonLabel  string           `json:"start_button_label"`
	StartCooldownSec  int              `json:"start_cooldown_sec"`
	StartPasscodeHash string           `json:"-"`
	HasStartPasscode  bool             `json:"has_start_passcode"`
	HasBanner         bool             `json:"has_banner"`
	FooterText        string           `json:"footer_text"`
	Links             []PublicPageLink `json:"links"`
	UpdatedAt         time.Time        `json:"updated_at"`
}
