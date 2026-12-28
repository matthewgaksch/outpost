package config

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

var (
	Version = "1.0.0-rc.4"
	Commit  = ""
	BuildAt = ""
)

// DisplayVersion returns Version without a leading "v" so callers formatting "v" + DisplayVersion()
// never produce "vv1.0.0".
func DisplayVersion() string {
	v := strings.TrimSpace(Version)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if v == "" {
		return "0.0.0"
	}
	return v
}

type Config struct {
	Listen          string
	PublicListen    string
	LocalDockerOnly bool
	DataDir         string
	HostDataDir     string
	DataVolume      string
	DockerHost      string
	SFTPEnabled     bool
	SFTPListen      string
	SFTPHost        string
	PublicHost      string
	TrustedProxies  string
	ContainerUID    string
	ContainerGID    string
	ReleaseRepo     string
	JWTSecret       []byte
	ShowVersion     bool

	trustedCIDRs    []*net.IPNet
	trustAllProxies bool
}

func Load(args []string) (*Config, error) {
	cfg := &Config{
		PublicListen:    strings.TrimSpace(os.Getenv("OUTPOST_PUBLIC_LISTEN")),
		LocalDockerOnly: envBoolOrDefault("OUTPOST_LOCAL_DOCKER_ONLY", false),
		Listen:          envOrDefault("OUTPOST_LISTEN", "127.0.0.1:8080"),
		DataDir:         envOrDefault("OUTPOST_DATA_DIR", "./data"),
		HostDataDir:     os.Getenv("OUTPOST_HOST_DATA_DIR"),
		DataVolume:      strings.TrimSpace(os.Getenv("OUTPOST_DATA_VOLUME")),
		DockerHost:      os.Getenv("OUTPOST_DOCKER_HOST"),
		SFTPEnabled:     envBoolOrDefault("OUTPOST_SFTP_ENABLED", true),
		SFTPListen:      envOrDefault("OUTPOST_SFTP_LISTEN", "127.0.0.1:2022"),
		SFTPHost:        os.Getenv("OUTPOST_SFTP_HOST"),
		PublicHost:      os.Getenv("OUTPOST_PUBLIC_HOST"),
		TrustedProxies:  os.Getenv("OUTPOST_TRUSTED_PROXIES"),
		ContainerUID:    os.Getenv("OUTPOST_CONTAINER_UID"),
		ContainerGID:    os.Getenv("OUTPOST_CONTAINER_GID"),
		ReleaseRepo:     envOrDefault("OUTPOST_RELEASE_REPO", "matthewgaksch/outpost"),
	}

	fs := flag.NewFlagSet("outpost", flag.ContinueOnError)
	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "HTTP listen address")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Data directory path")
	fs.StringVar(&cfg.HostDataDir, "host-data-dir", cfg.HostDataDir, "Host data directory path for Docker bind mounts")
	fs.StringVar(&cfg.DockerHost, "docker-host", cfg.DockerHost, "Docker socket or TCP URL")
	fs.BoolVar(&cfg.SFTPEnabled, "sftp", cfg.SFTPEnabled, "Enable built-in SFTP server")
	fs.StringVar(&cfg.SFTPListen, "sftp-listen", cfg.SFTPListen, "SFTP listen address")
	fs.StringVar(&cfg.SFTPHost, "sftp-host", cfg.SFTPHost, "Public SFTP host displayed in UI")
	fs.StringVar(&cfg.PublicHost, "public-host", cfg.PublicHost, "Public server host displayed in UI")
	fs.StringVar(&cfg.TrustedProxies, "trusted-proxies", cfg.TrustedProxies, "Comma-separated trusted reverse proxy IPs or CIDRs")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "Print version and exit")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if cfg.ShowVersion {
		return cfg, nil
	}

	cfg.ParseTrustedProxies()
	if runtime.GOOS == "linux" && os.Getuid() > 0 {
		if strings.TrimSpace(cfg.ContainerUID) == "" {
			cfg.ContainerUID = strconv.Itoa(os.Getuid())
		}
		if strings.TrimSpace(cfg.ContainerGID) == "" {
			cfg.ContainerGID = strconv.Itoa(os.Getgid())
		}
	}

	absData, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	cfg.DataDir = absData

	if strings.TrimSpace(cfg.HostDataDir) == "" {
		cfg.HostDataDir = cfg.DataDir
	}

	if strings.TrimSpace(cfg.DockerHost) == "" {
		cfg.DockerHost = detectDockerHost()
	}

	if cfg.LocalDockerOnly && !LocalDockerSocket(cfg.DockerHost) {
		return nil, fmt.Errorf("local Docker policy requires an absolute Unix socket path")
	}
	if cfg.PublicListen != "" {
		host, port, err := net.SplitHostPort(cfg.PublicListen)
		if err != nil || host == "" || port == "" || cfg.PublicListen == cfg.Listen {
			return nil, fmt.Errorf("public listener requires a separate explicit host and port")
		}
	}
	for _, sub := range []struct {
		name string
		perm os.FileMode
	}{
		{"servers", 0o755},
		{"backups", 0o755},
		{"keys", 0o700},
	} {
		subPath := filepath.Join(cfg.DataDir, sub.name)
		if err := os.MkdirAll(subPath, sub.perm); err != nil {
			return nil, fmt.Errorf("create data subdir %s: %w", sub.name, err)
		}
		_ = os.Chmod(subPath, sub.perm)
	}

	secret, err := loadOrCreateJWTSecret(cfg.DataDir, os.Getenv("OUTPOST_JWT_SECRET"))
	if err != nil {
		return nil, err
	}
	cfg.JWTSecret = secret

	return cfg, nil
}

func (c *Config) ServerDataDir(serverID string) string {
	return filepath.Join(c.DataDir, "servers", serverID)
}

func (c *Config) HostServerDataDir(serverID string) string {
	base := strings.TrimRight(c.HostDataDir, "/\\")
	return base + "/servers/" + serverID
}

func (c *Config) BackupsDir(serverID string) string {
	return filepath.Join(c.DataDir, "backups", serverID)
}

func (c *Config) ServerBannerPath(serverID string) string {
	return filepath.Join(c.DataDir, "banners", serverID+".png")
}

func (c *Config) SFTPKeyPath() string {
	return filepath.Join(c.DataDir, "keys", "sftp_ed25519")
}

func (c *Config) SFTPPort() int {
	idx := strings.LastIndex(c.SFTPListen, ":")
	if idx == -1 {
		return 2022
	}
	p, err := strconv.Atoi(c.SFTPListen[idx+1:])
	if err != nil || p <= 0 {
		return 2022
	}
	return p
}

func (c *Config) ParseTrustedProxies() {
	c.trustedCIDRs = nil
	c.trustAllProxies = false
	for _, item := range strings.Split(c.TrustedProxies, ",") {
		p := strings.TrimSpace(item)
		if p == "" {
			continue
		}
		if p == "*" {
			c.trustAllProxies = true
			return
		}
		if strings.Contains(p, "/") {
			if _, cidr, err := net.ParseCIDR(p); err == nil {
				c.trustedCIDRs = append(c.trustedCIDRs, cidr)
			}
			continue
		}
		if ip := net.ParseIP(p); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			c.trustedCIDRs = append(c.trustedCIDRs, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
}

func (c *Config) IsTrustedProxy(ipStr string) bool {
	if c == nil {
		return false
	}
	if c.trustAllProxies {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	for _, cidr := range c.trustedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

func (c *Config) ContainerUser() string {
	uid := strings.TrimSpace(c.ContainerUID)
	gid := strings.TrimSpace(c.ContainerGID)
	if uid == "" || gid == "" {
		return ""
	}
	return uid + ":" + gid
}

// DetectInstallMode identifies whether Outpost is running inside Docker, as a native binary
// install, or from a manual/development build.
func DetectInstallMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("OUTPOST_INSTALL_MODE"))) {
	case "docker":
		return "docker"
	case "binary":
		return "binary"
	case "manual":
		return "manual"
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	if os.Getenv("INVOCATION_ID") != "" {
		return "binary"
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
		if exe == "/usr/local/bin/outpost" {
			return "binary"
		}
	}
	return "manual"
}

func detectDockerHost() string {
	if dh := strings.TrimSpace(os.Getenv("DOCKER_HOST")); dh != "" {
		return dh
	}
	candidates := []string{
		"/var/run/docker.sock",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".orbstack", "run", "docker.sock"),
			filepath.Join(home, ".docker", "run", "docker.sock"),
			filepath.Join(home, ".colima", "default", "docker.sock"),
		)
	}
	for _, sock := range candidates {
		if _, err := os.Stat(sock); err == nil {
			return "unix://" + sock
		}
	}
	return "unix:///var/run/docker.sock"
}

func loadOrCreateJWTSecret(dataDir, envSecret string) ([]byte, error) {
	if strings.TrimSpace(envSecret) != "" {
		return []byte(envSecret), nil
	}
	secretPath := filepath.Join(dataDir, "jwt.secret")
	if b, err := os.ReadFile(secretPath); err == nil {
		trimmed := strings.TrimSpace(string(b))
		if len(trimmed) >= 32 {
			return []byte(trimmed), nil
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate jwt secret: %w", err)
	}
	hexSecret := hex.EncodeToString(raw)
	if err := os.WriteFile(secretPath, []byte(hexSecret), 0o600); err != nil {
		return nil, fmt.Errorf("persist jwt secret: %w", err)
	}
	return []byte(hexSecret), nil
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBoolOrDefault(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func LocalDockerSocket(host string) bool {
	return strings.HasPrefix(strings.TrimPrefix(host, "unix://"), "/")
}
