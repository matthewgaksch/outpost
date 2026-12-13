package games

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

type MinecraftBedrockDriver struct {
	cache *versionCache
}

func NewMinecraftBedrockDriver() *MinecraftBedrockDriver {
	return &MinecraftBedrockDriver{cache: newVersionCache()}
}

func (d *MinecraftBedrockDriver) ID() string { return "minecraft-bedrock" }

func (d *MinecraftBedrockDriver) Meta() GameMetadata {
	return GameMetadata{
		ID:              "minecraft-bedrock",
		Name:            "Minecraft: Bedrock Edition",
		ShortName:       "Minecraft Bedrock",
		Description:     "Official Mojang Bedrock Dedicated Server for mobile, console, and Windows cross-play.",
		DefaultPort:     19132,
		DefaultMemoryMB: 2048,
		Protocol:        "both",
		ConfigFile:      "server.properties",
		Variants: []VariantInfo{
			{ID: "bds", Name: "Bedrock Dedicated Server", Description: "Official Mojang BDS runtime", Recommended: true},
		},
		ConfigSchema: []ConfigField{
			{Key: "server-name", Label: "Server Name", Type: "text", Default: "Gaksch Outpost Bedrock"},
			{Key: "server-public-ip", Label: "Public IP for NetherNet (optional, no port)", Type: "text", Default: ""},
			{Key: "gamemode", Label: "Default Gamemode", Type: "select", Default: "survival", Options: []SelectOption{
				{Value: "survival", Label: "Survival"},
				{Value: "creative", Label: "Creative"},
				{Value: "adventure", Label: "Adventure"},
			}},
			{Key: "difficulty", Label: "Difficulty", Type: "select", Default: "normal", Options: []SelectOption{
				{Value: "peaceful", Label: "Peaceful"},
				{Value: "easy", Label: "Easy"},
				{Value: "normal", Label: "Normal"},
				{Value: "hard", Label: "Hard"},
			}},
			{Key: "max-players", Label: "Max Players", Type: "number", Default: "10"},
			{Key: "allow-cheats", Label: "Allow Cheats", Type: "bool", Default: "false"},
			{Key: "online-mode", Label: "Xbox Live Auth (Online Mode)", Type: "bool", Default: "true"},
			{Key: "allow-list", Label: "Allow List (Whitelist)", Type: "bool", Default: "false"},
			{Key: "view-distance", Label: "View Distance (chunks)", Type: "number", Default: "32"},
			{Key: "tick-distance", Label: "Tick Distance", Type: "number", Default: "4"},
			{Key: "level-name", Label: "World Name", Type: "text", Default: "Bedrock level"},
			{Key: "level-seed", Label: "World Seed", Type: "text", Default: ""},
			{Key: "default-player-permission-level", Label: "Default Player Permission", Type: "select", Default: "member", Options: []SelectOption{
				{Value: "visitor", Label: "Visitor"},
				{Value: "member", Label: "Member"},
				{Value: "operator", Label: "Operator"},
			}},
		},
	}
}

var bedrockVerRegex = regexp.MustCompile(`bedrock-server-([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)\.zip`)

func (d *MinecraftBedrockDriver) ListVersions(ctx context.Context, variant string) ([]VersionInfo, error) {
	if variant != "" && variant != "bds" {
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}
	if cached, ok := d.cache.get("mc-bedrock"); ok {
		return cached, nil
	}

	versions := []VersionInfo{{Version: "LATEST", Type: "latest"}}
	var resp struct {
		Result struct {
			Links []struct {
				DownloadType string `json:"downloadType"`
				DownloadURL  string `json:"downloadUrl"`
			} `json:"links"`
		} `json:"result"`
	}
	if err := fetchJSON(ctx, "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", &resp); err == nil {
		for _, l := range resp.Result.Links {
			if l.DownloadType == "serverBedrockLinux" {
				if m := bedrockVerRegex.FindStringSubmatch(l.DownloadURL); len(m) == 2 {
					versions = append(versions, VersionInfo{Version: m[1], Type: "release"})
				}
			}
		}
	}
	d.cache.set("mc-bedrock", versions, 15*time.Minute)
	return versions, nil
}

func (d *MinecraftBedrockDriver) ResolveLatest(ctx context.Context, variant, version string) (*ResolvedBuild, error) {
	if variant != "" && variant != "bds" {
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}
	if err := ValidateGameVersion(version); err != nil {
		return nil, err
	}
	if version != "" && !strings.EqualFold(version, "LATEST") {
		return &ResolvedBuild{Version: version, BuildID: "bds-" + version}, nil
	}
	var resp struct {
		Result struct {
			Links []struct {
				DownloadType string `json:"downloadType"`
				DownloadURL  string `json:"downloadUrl"`
			} `json:"links"`
		} `json:"result"`
	}
	if err := fetchJSON(ctx, "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", &resp); err != nil {
		ver := version
		if ver == "" {
			ver = "LATEST"
		}
		return &ResolvedBuild{Version: ver, BuildID: "bds-" + ver}, nil
	}
	for _, l := range resp.Result.Links {
		if l.DownloadType == "serverBedrockLinux" {
			if m := bedrockVerRegex.FindStringSubmatch(l.DownloadURL); len(m) == 2 {
				return &ResolvedBuild{
					Version:     m[1],
					BuildID:     "bds-" + m[1],
					DownloadURL: l.DownloadURL,
				}, nil
			}
		}
	}
	ver := version
	if ver == "" {
		ver = "LATEST"
	}
	return &ResolvedBuild{Version: ver, BuildID: "bds-" + ver}, nil
}

func (d *MinecraftBedrockDriver) Prepare(ctx context.Context, srv *models.Server, dataDir, hostDataDir string, _ ContainerRunner, emit func(string)) (*ContainerSpec, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	propsPath := filepath.Join(dataDir, "server.properties")
	previous, err := ParseKeyValueFile(propsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	port := strconv.Itoa(srv.Port)
	updates := map[string]string{"server-port": port}
	if os.IsNotExist(err) {
		updates = mergeConfigDefaults(d.Meta().ConfigSchema, updates)
	}
	// Legacy UDP servers may have a TCP relay on the same host port.
	// Only publish TCP after an administrator explicitly adopts dual protocol.
	protocol := srv.Protocol
	if protocol == "" {
		protocol = d.Meta().Protocol
	}
	env := []string{"EULA=TRUE", "SERVER_PORT=" + port}
	if protocol == "both" {
		updates["transport"] = "nethernet"
		updates["server-portv6"] = port
		updates["enable-lan-visibility"] = "false"
		mapping := bedrockMapping(previous, port)
		if mapping == "" {
			mapping = port
		}
		updates["server-udp-ports"] = mapping
		env = append(env, "TRANSPORT=nethernet", "SERVER_PORT_V6="+port, "SERVER_UDP_PORTS="+mapping, "ENABLE_LAN_VISIBILITY=false")
	}
	if err := d.WriteConfig(dataDir, updates); err != nil {
		return nil, err
	}

	ver := strings.TrimSpace(srv.Version)
	if ver == "" {
		ver = "LATEST"
	}
	if srv.InstalledBuild == "" {
		if resolved, err := d.ResolveLatest(ctx, "bds", ver); err == nil {
			srv.InstalledBuild = resolved.BuildID
			srv.LatestBuild = resolved.BuildID
		}
	}

	emit(fmt.Sprintf("[Outpost] Preparing Minecraft Bedrock (%s) container...", ver))
	memMB := srv.MemoryMB
	if memMB < 512 {
		memMB = 1024
	}

	return &ContainerSpec{
		Image:       "itzg/minecraft-bedrock-server:latest",
		Env:         append(env, "VERSION="+ver),
		WorkingDir:  "/data",
		Port:        srv.Port,
		Protocol:    protocol,
		MemoryMB:    memMB,
		CPULimit:    srv.CPULimit,
		HostDataDir: hostDataDir,
	}, nil
}

func (d *MinecraftBedrockDriver) StopCommand() string { return "stop" }

func (d *MinecraftBedrockDriver) ReadConfig(dataDir string) (map[string]string, error) {
	propsPath := filepath.Join(dataDir, "server.properties")
	existing, err := ParseKeyValueFile(propsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return mergeConfigDefaults(d.Meta().ConfigSchema, existing), nil
}

func ValidateBedrockIP(values map[string]string) error {
	if ip := values["server-public-ip"]; ip != "" {
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" || !addr.IsGlobalUnicast() {
			return fmt.Errorf("enter an IPv4 or IPv6 address without a port, or leave the public IP blank")
		}
	}
	return nil
}

// Keep one-to-one mappings aligned with the primary port, including the
// older IP-prefixed syntax. Leave custom NAT translations and ranges alone.
func bedrockMapping(old map[string]string, port string) string {
	mapping := strings.TrimSpace(old["server-udp-ports"])
	prior := old["server-port"]
	if prior == "" || prior == port {
		return mapping
	}
	if mapping == prior || mapping == prior+":"+prior {
		return port
	}
	if prefix, ok := strings.CutSuffix(mapping, ":"+prior+":"+prior); ok {
		if _, err := netip.ParseAddr(strings.Trim(prefix, "[]")); err == nil {
			return prefix + ":" + port + ":" + port
		}
	}
	return mapping
}

func (d *MinecraftBedrockDriver) WriteConfig(dataDir string, values map[string]string) error {
	propsPath := filepath.Join(dataDir, "server.properties")
	if err := ValidateBedrockIP(values); err != nil {
		return err
	}
	if port := values["server-port"]; port != "" && values["server-udp-ports"] == "" {
		old, err := ParseKeyValueFile(propsPath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if mapping := bedrockMapping(old, port); mapping != old["server-udp-ports"] {
			values["server-udp-ports"] = mapping
		}
	}
	return WriteKeyValueFile(propsPath, values, "Minecraft Bedrock server.properties - managed by Gaksch Outpost")
}

func (d *MinecraftBedrockDriver) IsReadyLine(line string) bool {
	return strings.Contains(line, "Server started.")
}
