package games

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

var (
	ErrUnknownGame    = errors.New("unknown game")
	ErrUnknownVariant = errors.New("unknown variant")
)

type VariantInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended,omitempty"`
}

type SelectOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type ConfigField struct {
	Key         string         `json:"key"`
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	Type        string         `json:"type"` // text | number | bool | select | password
	Default     string         `json:"default"`
	Options     []SelectOption `json:"options,omitempty"`
}

type GameMetadata struct {
	ID                string                  `json:"id"`
	Name              string                  `json:"name"`
	ShortName         string                  `json:"short_name"`
	Description       string                  `json:"description"`
	DefaultPort       int                     `json:"default_port"`
	DefaultMemoryMB   int                     `json:"default_memory_mb,omitempty"`
	DefaultExtraPorts []models.PortAllocation `json:"default_extra_ports,omitempty"`
	Protocol          string                  `json:"protocol"`
	ConfigFile        string                  `json:"config_file"`
	SupportsJava      bool                    `json:"supports_java,omitempty"`
	CrossplayVersion  string                  `json:"crossplay_version,omitempty"`
	EarlyAccess       bool                    `json:"early_access,omitempty"`
	EarlyAccessNote   string                  `json:"early_access_note,omitempty"`
	Variants          []VariantInfo           `json:"variants"`
	ConfigSchema      []ConfigField           `json:"config_schema"`
}

type VersionInfo struct {
	Version string `json:"version"`
	Type    string `json:"type,omitempty"` // release | snapshot | latest
}

type ResolvedBuild struct {
	Version     string
	BuildID     string
	DownloadURL string
	SHA256      string
	SHA1        string
	Extra       map[string]string
}

type ContainerSpec struct {
	Image       string
	Entrypoint  []string
	Cmd         []string
	Env         []string
	WorkingDir  string
	User        string
	StopSignal  string
	Port        int
	Protocol    string // tcp | udp | both
	ExtraPorts  []models.PortAllocation
	BindAddress string
	NetworkName string
	// ExtraNetworks are joined after the container is created, in addition to
	// NetworkName (Docker allows only one network at create time).
	ExtraNetworks    []string
	MemoryMB         int
	MemoryOverheadMB int
	CPULimit         float64
	RestartPolicy    string
	HostDataDir      string
}

type ContainerRunner interface {
	RunEphemeral(ctx context.Context, spec ContainerSpec, emit func(string)) error
}

type Driver interface {
	ID() string
	Meta() GameMetadata
	ListVersions(ctx context.Context, variant string) ([]VersionInfo, error)
	ResolveLatest(ctx context.Context, variant, version string) (*ResolvedBuild, error)
	Prepare(ctx context.Context, srv *models.Server, dataDir, hostDataDir string, runner ContainerRunner, emit func(string)) (*ContainerSpec, error)
	StopCommand() string
	ReadConfig(dataDir string) (map[string]string, error)
	WriteConfig(dataDir string, values map[string]string) error
	IsReadyLine(line string) bool
}

type Registry struct {
	drivers map[string]Driver
	order   []string
}

func NewRegistry() *Registry {
	r := &Registry{
		drivers: make(map[string]Driver),
	}
	for _, d := range []Driver{
		NewMinecraftJavaDriver(),
		NewMinecraftBedrockDriver(),
		NewVelocityDriver(),
		NewTerrariaDriver(),
		NewPalworldDriver(),
		NewValheimDriver(),
		NewSatisfactoryDriver(),
		NewCS2Driver(),
	} {
		r.drivers[d.ID()] = d
		r.order = append(r.order, d.ID())
	}
	return r
}

func (r *Registry) Get(gameID string) (Driver, error) {
	d, ok := r.drivers[gameID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownGame, gameID)
	}
	return d, nil
}

func (r *Registry) ListMeta() []GameMetadata {
	out := make([]GameMetadata, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.drivers[id].Meta())
	}
	return out
}

// --- Shared HTTP & Cache Helpers ---

var sharedHTTP = &http.Client{
	Timeout: 20 * time.Second,
}

var downloadHTTP = &http.Client{
	Timeout: 10 * time.Minute,
}

type versionCache struct {
	mu      sync.RWMutex
	entries map[string]cachedVersions
}

type cachedVersions struct {
	versions  []VersionInfo
	expiresAt time.Time
}

func newVersionCache() *versionCache {
	return &versionCache{entries: make(map[string]cachedVersions)}
}

func (c *versionCache) get(key string) ([]VersionInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.entries[key]
	if !ok || time.Now().After(e.expiresAt) {
		return nil, false
	}
	return e.versions, true
}

func (c *versionCache) set(key string, list []VersionInfo, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cachedVersions{
		versions:  list,
		expiresAt: time.Now().Add(ttl),
	}
}

func fetchJSON(ctx context.Context, url string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "GakschOutpost/1.0 (https://outpost.gaksch.net)")
	req.Header.Set("Accept", "application/json")
	resp, err := sharedHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return json.NewDecoder(resp.Body).Decode(target)
}

func mergeConfigDefaults(schema []ConfigField, existing map[string]string) map[string]string {
	out := make(map[string]string, len(schema)+len(existing))
	for _, f := range schema {
		out[f.Key] = f.Default
	}
	for k, v := range existing {
		out[k] = v
	}
	return out
}
