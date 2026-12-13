package games

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

var paperAPIBase = "https://fill.papermc.io/v3"

type MinecraftJavaDriver struct {
	cache *versionCache
}

func NewMinecraftJavaDriver() *MinecraftJavaDriver {
	return &MinecraftJavaDriver{cache: newVersionCache()}
}

func (d *MinecraftJavaDriver) ID() string { return "minecraft-java" }

func (d *MinecraftJavaDriver) Meta() GameMetadata {
	return GameMetadata{
		ID:               "minecraft-java",
		Name:             "Minecraft: Java Edition",
		ShortName:        "Minecraft Java",
		Description:      "Automatic Java runtime selection, direct server JAR management, and visual server.properties.",
		DefaultPort:      25565,
		DefaultMemoryMB:  2048,
		Protocol:         "tcp",
		ConfigFile:       "server.properties",
		SupportsJava:     true,
		CrossplayVersion: CrossplayPaperVersion,
		Variants: []VariantInfo{
			{ID: "paper", Name: "Paper", Description: "High-performance Bukkit/Spigot fork for plugins", Recommended: true},
			{ID: "purpur", Name: "Purpur", Description: "Paper fork with extra gameplay customization"},
			{ID: "vanilla", Name: "Vanilla", Description: "Official Mojang Minecraft server"},
			{ID: "fabric", Name: "Fabric", Description: "Lightweight, fast-updating modding platform"},
			{ID: "forge", Name: "Forge", Description: "Classic modpack & Forge mod loader"},
		},
		ConfigSchema: []ConfigField{
			{Key: "motd", Label: "MOTD", Description: "Message displayed in the multiplayer server list", Type: "text", Default: "A Gaksch Outpost Minecraft Server"},
			{Key: "gamemode", Label: "Default Gamemode", Type: "select", Default: "survival", Options: []SelectOption{
				{Value: "survival", Label: "Survival"},
				{Value: "creative", Label: "Creative"},
				{Value: "adventure", Label: "Adventure"},
				{Value: "spectator", Label: "Spectator"},
			}},
			{Key: "difficulty", Label: "Difficulty", Type: "select", Default: "normal", Options: []SelectOption{
				{Value: "peaceful", Label: "Peaceful"},
				{Value: "easy", Label: "Easy"},
				{Value: "normal", Label: "Normal"},
				{Value: "hard", Label: "Hard"},
			}},
			{Key: "max-players", Label: "Max Players", Type: "number", Default: "20"},
			{Key: "pvp", Label: "PvP Enabled", Type: "bool", Default: "true"},
			{Key: "online-mode", Label: "Online Mode (Mojang Auth)", Description: "Verify player accounts with Mojang", Type: "bool", Default: "true"},
			{Key: "white-list", Label: "Whitelist", Type: "bool", Default: "false"},
			{Key: "allow-flight", Label: "Allow Flight", Type: "bool", Default: "false"},
			{Key: "hardcore", Label: "Hardcore Mode", Type: "bool", Default: "false"},
			{Key: "enable-command-block", Label: "Command Blocks", Type: "bool", Default: "false"},
			{Key: "spawn-protection", Label: "Spawn Protection Radius", Type: "number", Default: "16"},
			{Key: "view-distance", Label: "View Distance (chunks)", Type: "number", Default: "10"},
			{Key: "simulation-distance", Label: "Simulation Distance (chunks)", Type: "number", Default: "10"},
			{Key: "level-name", Label: "World Folder Name", Type: "text", Default: "world"},
			{Key: "level-seed", Label: "World Seed", Type: "text", Default: ""},
			{Key: "level-type", Label: "Level Type", Type: "select", Default: "minecraft:normal", Options: []SelectOption{
				{Value: "minecraft:normal", Label: "Normal"},
				{Value: "minecraft:flat", Label: "Superflat"},
				{Value: "minecraft:large_biomes", Label: "Large Biomes"},
				{Value: "minecraft:amplified", Label: "Amplified"},
			}},
		},
	}
}

func (d *MinecraftJavaDriver) ListVersions(ctx context.Context, variant string) ([]VersionInfo, error) {
	if variant == "" {
		variant = "paper"
	}
	if cached, ok := d.cache.get("mc-java:" + variant); ok {
		return cached, nil
	}

	var versions []VersionInfo
	var err error
	switch variant {
	case "paper":
		versions, err = d.listPaperVersions(ctx)
	case "purpur":
		versions, err = d.listPurpurVersions(ctx)
	case "vanilla":
		versions, err = d.listVanillaVersions(ctx)
	case "fabric":
		versions, err = d.listFabricVersions(ctx)
	case "forge":
		versions, err = d.listForgeVersions(ctx)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}

	if err != nil || len(versions) == 0 {
		fallback := []VersionInfo{
			{Version: "26.4", Type: "release"},
			{Version: "26.3", Type: "release"},
			{Version: "26.2", Type: "release"},
			{Version: "26.1.2", Type: "release"},
			{Version: "1.21.11", Type: "release"},
			{Version: "1.21.4", Type: "release"},
			{Version: "1.21.1", Type: "release"},
			{Version: "1.20.6", Type: "release"},
			{Version: "1.20.4", Type: "release"},
			{Version: "1.20.1", Type: "release"},
			{Version: "1.19.4", Type: "release"},
			{Version: "1.18.2", Type: "release"},
			{Version: "1.16.5", Type: "release"},
			{Version: "1.12.2", Type: "release"},
		}
		return fallback, nil
	}
	d.cache.set("mc-java:"+variant, versions, 15*time.Minute)
	return versions, nil
}

func (d *MinecraftJavaDriver) listPaperVersions(ctx context.Context) ([]VersionInfo, error) {
	var resp struct {
		Versions map[string][]string `json:"versions"`
	}
	if err := fetchJSON(ctx, strings.TrimRight(paperAPIBase, "/")+"/projects/paper", &resp); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var clean []string
	for _, group := range resp.Versions {
		for _, v := range group {
			if !strings.Contains(v, "-") && !seen[v] {
				seen[v] = true
				clean = append(clean, v)
			}
		}
	}
	sort.Slice(clean, func(i, j int) bool {
		return compareMCVersions(clean[i], clean[j]) > 0
	})
	out := make([]VersionInfo, 0, len(clean))
	for _, v := range clean {
		out = append(out, VersionInfo{Version: v, Type: "release"})
	}
	return out, nil
}

func (d *MinecraftJavaDriver) listPurpurVersions(ctx context.Context) ([]VersionInfo, error) {
	var resp struct {
		Versions []string `json:"versions"`
	}
	if err := fetchJSON(ctx, "https://api.purpurmc.org/v2/purpur", &resp); err != nil {
		return nil, err
	}
	out := make([]VersionInfo, 0, len(resp.Versions))
	for i := len(resp.Versions) - 1; i >= 0; i-- {
		out = append(out, VersionInfo{Version: resp.Versions[i], Type: "release"})
	}
	return out, nil
}

func (d *MinecraftJavaDriver) listVanillaVersions(ctx context.Context) ([]VersionInfo, error) {
	var resp struct {
		Versions []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"versions"`
	}
	if err := fetchJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &resp); err != nil {
		return nil, err
	}
	var out []VersionInfo
	for _, v := range resp.Versions {
		if v.Type == "release" {
			out = append(out, VersionInfo{Version: v.ID, Type: v.Type})
		}
		if len(out) >= 40 {
			break
		}
	}
	return out, nil
}

func (d *MinecraftJavaDriver) listFabricVersions(ctx context.Context) ([]VersionInfo, error) {
	var resp []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := fetchJSON(ctx, "https://meta.fabricmc.net/v2/versions/game", &resp); err != nil {
		return nil, err
	}
	var out []VersionInfo
	for _, v := range resp {
		if v.Stable {
			out = append(out, VersionInfo{Version: v.Version, Type: "release"})
		}
		if len(out) >= 40 {
			break
		}
	}
	return out, nil
}

func (d *MinecraftJavaDriver) listForgeVersions(ctx context.Context) ([]VersionInfo, error) {
	var resp struct {
		Promos map[string]string `json:"promos"`
	}
	if err := fetchJSON(ctx, "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json", &resp); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var vers []string
	for k := range resp.Promos {
		mcVer := strings.TrimSuffix(strings.TrimSuffix(k, "-latest"), "-recommended")
		if mcVer != "" && !seen[mcVer] {
			seen[mcVer] = true
			vers = append(vers, mcVer)
		}
	}
	sort.Slice(vers, func(i, j int) bool {
		return compareMCVersions(vers[i], vers[j]) > 0
	})
	var out []VersionInfo
	for _, v := range vers {
		out = append(out, VersionInfo{Version: v, Type: "release"})
	}
	return out, nil
}

func (d *MinecraftJavaDriver) ResolveLatest(ctx context.Context, variant, version string) (*ResolvedBuild, error) {
	if err := ValidateGameVersion(version); err != nil {
		return nil, err
	}
	if err := ValidateGameVersion(variant); err != nil {
		return nil, err
	}
	switch variant {
	case "paper":
		return resolvePaperBuild(ctx, version, false)

	case "purpur":
		var resp struct {
			Builds struct {
				Latest string `json:"latest"`
			} `json:"builds"`
		}
		u := fmt.Sprintf("https://api.purpurmc.org/v2/purpur/%s", url.PathEscape(version))
		if err := fetchJSON(ctx, u, &resp); err != nil {
			return nil, err
		}
		if resp.Builds.Latest == "" {
			return nil, fmt.Errorf("no Purpur builds found for %s", version)
		}
		return &ResolvedBuild{
			Version:     version,
			BuildID:     fmt.Sprintf("purpur-%s-%s", version, resp.Builds.Latest),
			DownloadURL: fmt.Sprintf("https://api.purpurmc.org/v2/purpur/%s/%s/download", url.PathEscape(version), url.PathEscape(resp.Builds.Latest)),
		}, nil

	case "vanilla":
		var manifest struct {
			Versions []struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			} `json:"versions"`
		}
		if err := fetchJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &manifest); err != nil {
			return nil, err
		}
		var verURL string
		for _, v := range manifest.Versions {
			if v.ID == version {
				verURL = v.URL
				break
			}
		}
		if verURL == "" {
			return nil, fmt.Errorf("vanilla version %s not found", version)
		}
		var detail struct {
			Downloads struct {
				Server struct {
					SHA1 string `json:"sha1"`
					URL  string `json:"url"`
				} `json:"server"`
			} `json:"downloads"`
		}
		if err := fetchJSON(ctx, verURL, &detail); err != nil {
			return nil, err
		}
		if detail.Downloads.Server.URL == "" {
			return nil, fmt.Errorf("no server download for vanilla %s", version)
		}
		return &ResolvedBuild{
			Version:     version,
			BuildID:     fmt.Sprintf("vanilla-%s-%s", version, detail.Downloads.Server.SHA1),
			DownloadURL: detail.Downloads.Server.URL,
			SHA1:        detail.Downloads.Server.SHA1,
		}, nil

	case "fabric":
		var loaders []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := fetchJSON(ctx, "https://meta.fabricmc.net/v2/versions/loader", &loaders); err != nil {
			return nil, err
		}
		var installers []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := fetchJSON(ctx, "https://meta.fabricmc.net/v2/versions/installer", &installers); err != nil {
			return nil, err
		}
		if len(loaders) == 0 || len(installers) == 0 {
			return nil, fmt.Errorf("fabric loader/installer list empty")
		}
		loaderVer := loaders[0].Version
		for _, l := range loaders {
			if l.Stable {
				loaderVer = l.Version
				break
			}
		}
		instVer := installers[0].Version
		for _, in := range installers {
			if in.Stable {
				instVer = in.Version
				break
			}
		}
		return &ResolvedBuild{
			Version:     version,
			BuildID:     fmt.Sprintf("fabric-%s-%s-%s", version, loaderVer, instVer),
			DownloadURL: fmt.Sprintf("https://meta.fabricmc.net/v2/versions/loader/%s/%s/%s/server/jar", url.PathEscape(version), url.PathEscape(loaderVer), url.PathEscape(instVer)),
		}, nil

	case "forge":
		var promos struct {
			Promos map[string]string `json:"promos"`
		}
		if err := fetchJSON(ctx, "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json", &promos); err != nil {
			return nil, err
		}
		forgeVer := promos.Promos[version+"-recommended"]
		if forgeVer == "" {
			forgeVer = promos.Promos[version+"-latest"]
		}
		if forgeVer == "" {
			return nil, fmt.Errorf("no Forge build found for Minecraft %s", version)
		}
		fullVer := version + "-" + forgeVer
		return &ResolvedBuild{
			Version:     version,
			BuildID:     "forge-" + fullVer,
			DownloadURL: fmt.Sprintf("https://maven.minecraftforge.net/net/minecraftforge/forge/%s/forge-%s-installer.jar", url.PathEscape(fullVer), url.PathEscape(fullVer)),
			Extra:       map[string]string{"forge_full_version": fullVer},
		}, nil

	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}
}

func (d *MinecraftJavaDriver) Prepare(ctx context.Context, srv *models.Server, dataDir, hostDataDir string, runner ContainerRunner, emit func(string)) (*ContainerSpec, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	// Auto-accept Mojang EULA (users manage their server directly via Outpost)
	// Lstat so a dangling symlink counts as present and is never written through.
	if _, err := os.Lstat(filepath.Join(dataDir, "eula.txt")); os.IsNotExist(err) {
		_ = writeFileInRoot(dataDir, "eula.txt", []byte("# Generated by Gaksch Outpost\neula=true\n"), 0o644)
	}

	// Ensure server.properties exists and keep server-port aligned with Outpost port
	propsPath := filepath.Join(dataDir, "server.properties")
	if _, err := os.Stat(propsPath); os.IsNotExist(err) {
		defaults := mergeConfigDefaults(d.Meta().ConfigSchema, map[string]string{
			"server-port": strconv.Itoa(srv.Port),
			"query.port":  strconv.Itoa(srv.Port),
		})
		_ = WriteKeyValueFile(propsPath, defaults, "Minecraft server properties - managed by Gaksch Outpost")
	} else {
		_ = WriteKeyValueFile(propsPath, map[string]string{
			"server-port": strconv.Itoa(srv.Port),
			"query.port":  strconv.Itoa(srv.Port),
		}, "Minecraft server properties - managed by Gaksch Outpost")
	}

	var pluginArgs, pluginEnv []string
	var networkName string
	backendProxy := BackendProxyContextFrom(ctx)
	if backendProxy != nil && srv.GeyserPort != 0 {
		return nil, fmt.Errorf("standalone Geyser cross-play cannot be enabled on a server linked to a Velocity proxy")
	}
	if srv.GeyserPort != 0 {
		platform, ok := CrossplayPlatform(srv.Variant)
		if !ok {
			return nil, fmt.Errorf("Bedrock cross-play requires Paper, Purpur, or Fabric (not %s)", srv.Variant)
		}
		if err := WriteKeyValueFile(propsPath, map[string]string{
			"online-mode": "true", "enforce-secure-profile": "false",
		}, "Minecraft server properties - managed by Gaksch Outpost"); err != nil {
			return nil, err
		}
		if err := ensureCrossplayPlugins(ctx, dataDir, platform, srv.Version, emit); err != nil {
			return nil, err
		}
		if platform == "paper" {
			pluginArgs, pluginEnv = crossplayRuntime(srv.GeyserPort)
		} else {
			_, pluginEnv = crossplayRuntime(srv.GeyserPort)
		}
	} else if backendProxy != nil {
		if err := writeKeyValueFileInRoot(dataDir, "server.properties", map[string]string{
			"online-mode": "false",
		}, "Minecraft server properties - managed by Gaksch Outpost"); err != nil {
			return nil, err
		}
		switch strings.ToLower(strings.TrimSpace(srv.Variant)) {
		case "paper", "purpur":
			if err := ConfigurePaperVelocityForwarding(dataDir, true, backendProxy.ProxySecret); err != nil {
				return nil, fmt.Errorf("configure Paper Velocity forwarding: %w", err)
			}
			if backendProxy.HasGeyser {
				fgArgs, err := EnsureBackendFloodgate(ctx, dataDir, backendProxy.ProxyDataDir, srv.AutoUpdate, emit)
				if err != nil {
					return nil, err
				}
				pluginArgs = append(pluginArgs, fgArgs...)
			}
		case "fabric":
			if err := EnsureFabricProxyLite(ctx, dataDir, srv.Version, backendProxy.ProxySecret, emit); err != nil {
				return nil, err
			}
		}
		networkName = backendProxy.NetworkName
	}

	image := SelectJavaImage(srv.Version, srv.JavaVersion)
	memMB := srv.MemoryMB
	if memMB < 512 {
		memMB = 1024
	}
	// 0 keeps the engine default (256 MiB). New Fabric/Forge servers store
	// 1024 explicitly at creation, so existing servers' limits never change
	// silently on upgrade.
	overheadMB := srv.MemoryOverheadMB
	bindAddr := ""
	if srv.BindLoopback {
		bindAddr = "127.0.0.1"
	}

	// Ensure server binary is installed for the requested build
	markerPath := filepath.Join(dataDir, ".outpost-build.json")
	installedBuild := readBuildMarker(markerPath)

	if srv.Variant == "forge" {
		if err := d.prepareForge(ctx, srv, dataDir, hostDataDir, image, installedBuild, markerPath, runner, emit); err != nil {
			return nil, err
		}
		cmd, err := buildForgeCmd(dataDir, memMB, srv.ExtraArgs, srv.Version)
		if err != nil {
			return nil, err
		}
		return &ContainerSpec{
			Image:            image,
			Cmd:              cmd,
			WorkingDir:       "/data",
			Port:             srv.Port,
			Protocol:         "tcp",
			BindAddress:      bindAddr,
			NetworkName:      networkName,
			MemoryMB:         memMB,
			MemoryOverheadMB: overheadMB,
			RestartPolicy:    srv.RestartPolicy,
			CPULimit:         srv.CPULimit,
			HostDataDir:      hostDataDir,
		}, nil
	}

	jarPath := filepath.Join(dataDir, "server.jar")
	_, jarStatErr := os.Stat(jarPath)
	needDownload := os.IsNotExist(jarStatErr) || srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild

	if needDownload {
		emit(fmt.Sprintf("[Outpost] Resolving %s %s...", srv.Variant, srv.Version))
		resolved, err := ResolveServerBuild(ctx, d, srv)
		if err != nil {
			return nil, fmt.Errorf("resolve %s %s: %w", srv.Variant, srv.Version, err)
		}
		emit(fmt.Sprintf("[Outpost] Downloading %s (%s)...", resolved.BuildID, resolved.DownloadURL))
		if err := downloadFile(ctx, resolved.DownloadURL, jarPath, downloadOpts{
			Game: "minecraft-java", Variant: srv.Variant, SHA256: resolved.SHA256, SHA1: resolved.SHA1,
		}); err != nil {
			return nil, fmt.Errorf("download server.jar: %w", err)
		}
		srv.InstalledBuild = resolved.BuildID
		srv.LatestBuild = resolved.BuildID
		writeBuildMarker(markerPath, resolved.BuildID)
		emit("[Outpost] Server JAR downloaded successfully.")
	}

	cmd := []string{
		"java",
		fmt.Sprintf("-Xms%dM", max(256, memMB/2)),
		fmt.Sprintf("-Xmx%dM", memMB),
		"-XX:+UseG1GC",
	}
	if strings.TrimSpace(srv.ExtraArgs) != "" {
		cmd = append(cmd, strings.Fields(srv.ExtraArgs)...)
	}
	cmd = append(cmd, "-jar", "/data/server.jar")
	cmd = append(cmd, pluginArgs...)
	cmd = append(cmd, "nogui")

	return &ContainerSpec{
		Image:            image,
		Cmd:              cmd,
		Env:              pluginEnv,
		WorkingDir:       "/data",
		Port:             srv.Port,
		Protocol:         "tcp",
		BindAddress:      bindAddr,
		NetworkName:      networkName,
		MemoryMB:         memMB,
		MemoryOverheadMB: overheadMB,
		RestartPolicy:    srv.RestartPolicy,
		CPULimit:         srv.CPULimit,
		HostDataDir:      hostDataDir,
	}, nil
}

func (d *MinecraftJavaDriver) prepareForge(
	ctx context.Context,
	srv *models.Server,
	dataDir, hostDataDir, image, installedBuild, markerPath string,
	runner ContainerRunner,
	emit func(string),
) error {
	argsExist := findForgeArgsFile(dataDir, srv.Version) != "" || findLegacyForgeJar(dataDir) != ""
	mustInstall := srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild
	if argsExist && !mustInstall {
		return nil
	}
	resolved, err := d.ResolveLatest(ctx, "forge", srv.Version)
	if err != nil {
		return err
	}
	installerPath := filepath.Join(dataDir, "forge-installer.jar")
	emit(fmt.Sprintf("[Outpost] Downloading Forge installer (%s)...", resolved.BuildID))
	if err := downloadFile(ctx, resolved.DownloadURL, installerPath, downloadOpts{
		Game: "minecraft-java", Variant: "forge", SHA1: resolved.SHA1,
	}); err != nil {
		return fmt.Errorf("download forge installer: %w", err)
	}
	if err := removeForgeOutput(dataDir); err != nil {
		return err
	}
	emit("[Outpost] Running Forge server installer (this may take a minute)...")
	if runner != nil {
		err := runner.RunEphemeral(ctx, ContainerSpec{
			Image:       image,
			Cmd:         []string{"java", "-jar", "/data/forge-installer.jar", "--installServer"},
			WorkingDir:  "/data",
			User:        ContainerUserFrom(ctx),
			MemoryMB:    max(1024, srv.MemoryMB),
			CPULimit:    srv.CPULimit,
			HostDataDir: hostDataDir,
		}, emit)
		if err != nil {
			return fmt.Errorf("forge install failed: %w", err)
		}
	}
	_ = os.Remove(installerPath)
	srv.InstalledBuild = resolved.BuildID
	srv.LatestBuild = resolved.BuildID
	writeBuildMarker(markerPath, resolved.BuildID)
	return nil
}

func buildForgeCmd(dataDir string, memMB int, extraArgs string, mcVersion string) ([]string, error) {
	jvmArgsPath := filepath.Join(dataDir, "user_jvm_args.txt")
	jvmContent := fmt.Sprintf("-Xms%dM\n-Xmx%dM\n", max(256, memMB/2), memMB)
	if strings.TrimSpace(extraArgs) != "" {
		jvmContent += extraArgs + "\n"
	}
	if err := atomicWriteFile(jvmArgsPath, []byte(jvmContent), 0o644); err != nil {
		return nil, fmt.Errorf("write user_jvm_args.txt: %w", err)
	}

	if unixArgs := findForgeArgsFile(dataDir, mcVersion); unixArgs != "" {
		rel, _ := filepath.Rel(dataDir, unixArgs)
		return []string{"java", "@/data/user_jvm_args.txt", "@/data/" + filepath.ToSlash(rel), "nogui"}, nil
	}
	if legacyJar := findLegacyForgeJar(dataDir); legacyJar != "" {
		cmd := []string{"java", fmt.Sprintf("-Xms%dM", max(256, memMB/2)), fmt.Sprintf("-Xmx%dM", memMB)}
		if strings.TrimSpace(extraArgs) != "" {
			cmd = append(cmd, strings.Fields(extraArgs)...)
		}
		cmd = append(cmd, "-jar", "/data/"+filepath.Base(legacyJar), "nogui")
		return cmd, nil
	}
	return []string{"sh", "-c", "./run.sh nogui"}, nil
}

func findForgeArgsFile(dataDir, mcVersion string) string {
	var matches []string
	_ = filepath.Walk(filepath.Join(dataDir, "libraries"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "unix_args.txt" {
			matches = append(matches, p)
		}
		return nil
	})
	if len(matches) == 0 {
		return ""
	}
	if mcVersion != "" {
		var filtered []string
		for _, p := range matches {
			if strings.Contains(filepath.ToSlash(p), "/"+mcVersion+"-") || strings.Contains(filepath.ToSlash(p), "/"+mcVersion+"/") {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) > 0 {
			matches = filtered
		}
	}
	sort.Strings(matches)
	return matches[len(matches)-1]
}

func removeForgeOutput(dataDir string) error {
	_ = os.RemoveAll(filepath.Join(dataDir, "libraries"))
	for _, name := range []string{"run.sh", "run.bat", "user_jvm_args.txt"} {
		_ = os.Remove(filepath.Join(dataDir, name))
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasPrefix(name, "forge-") && strings.HasSuffix(name, ".jar") && name != "forge-installer.jar" {
			_ = os.Remove(filepath.Join(dataDir, name))
		}
	}
	return nil
}

func findLegacyForgeJar(dataDir string) string {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasPrefix(name, "forge-") && strings.HasSuffix(name, ".jar") && !strings.Contains(name, "installer") {
			return filepath.Join(dataDir, name)
		}
	}
	return ""
}

func (d *MinecraftJavaDriver) StopCommand() string { return "stop" }

func (d *MinecraftJavaDriver) ReadConfig(dataDir string) (map[string]string, error) {
	propsPath := filepath.Join(dataDir, "server.properties")
	existing, err := ParseKeyValueFile(propsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return mergeConfigDefaults(d.Meta().ConfigSchema, existing), nil
}

func (d *MinecraftJavaDriver) WriteConfig(dataDir string, values map[string]string) error {
	propsPath := filepath.Join(dataDir, "server.properties")
	return WriteKeyValueFile(propsPath, values, "Minecraft server properties - managed by Gaksch Outpost")
}

func (d *MinecraftJavaDriver) IsReadyLine(line string) bool {
	return strings.Contains(line, "Done (") && strings.Contains(line, "For help, type")
}

// SelectJavaImage picks the appropriate Eclipse Temurin JRE container image for a Minecraft version.
func SelectJavaImage(mcVersion, override string) string {
	switch strings.TrimSpace(override) {
	case "25":
		return "eclipse-temurin:25-jre"
	case "21":
		return "eclipse-temurin:21-jre"
	case "17":
		return "eclipse-temurin:17-jre"
	case "11":
		return "eclipse-temurin:11-jre"
	case "8":
		return "eclipse-temurin:8-jre"
	}
	if compareMCVersions(mcVersion, "26.1") >= 0 {
		return "eclipse-temurin:25-jre"
	}
	if compareMCVersions(mcVersion, "1.20.5") >= 0 {
		return "eclipse-temurin:21-jre"
	}
	if compareMCVersions(mcVersion, "1.17") >= 0 {
		return "eclipse-temurin:17-jre"
	}
	return "eclipse-temurin:8-jre"
}

func compareMCVersions(a, b string) int {
	pa := parseVersionTuple(a)
	pb := parseVersionTuple(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseVersionTuple(v string) [3]int {
	var out [3]int
	v = strings.SplitN(v, "-", 2)[0]
	parts := strings.Split(v, ".")
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

func readBuildMarker(path string) string {
	b, err := readFileInRoot(filepath.Dir(path), filepath.Base(path), 64*1024)
	if err != nil {
		return ""
	}
	var m struct {
		BuildID string `json:"build_id"`
	}
	_ = json.Unmarshal(b, &m)
	return m.BuildID
}

func writeBuildMarker(path, buildID string) {
	b, _ := json.Marshal(map[string]string{"build_id": buildID})
	_ = writeFileInRoot(filepath.Dir(path), filepath.Base(path), b, 0o644)
}

func resolvePaperBuild(ctx context.Context, version string, stableOnly bool) (*ResolvedBuild, error) {
	type paperDownload struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		Checksums struct {
			SHA256 string `json:"sha256"`
		} `json:"checksums"`
	}
	type paperBuild struct {
		ID        int                      `json:"id"`
		Channel   string                   `json:"channel"`
		Downloads map[string]paperDownload `json:"downloads"`
	}
	var builds []paperBuild
	u := fmt.Sprintf("%s/projects/paper/versions/%s/builds", strings.TrimRight(paperAPIBase, "/"), url.PathEscape(version))
	if err := fetchJSON(ctx, u, &builds); err != nil {
		return nil, err
	}
	if len(builds) == 0 {
		return nil, fmt.Errorf("no Paper builds found for %s", version)
	}
	var chosen *paperBuild
	var chosenFallback *paperBuild
	for i := range builds {
		b := &builds[i]
		dl, ok := b.Downloads["server:default"]
		if !ok || dl.URL == "" {
			continue
		}
		if stableOnly && !validDigest(dl.Checksums.SHA256, 32) {
			continue
		}
		if strings.EqualFold(b.Channel, "STABLE") {
			if chosen == nil || b.ID > chosen.ID {
				chosen = b
			}
		}
		if chosenFallback == nil || b.ID > chosenFallback.ID {
			chosenFallback = b
		}
	}
	if chosen == nil && !stableOnly {
		chosen = chosenFallback
	}
	if chosen == nil {
		return nil, fmt.Errorf("no suitable downloadable Paper build found for %s", version)
	}
	dl := chosen.Downloads["server:default"]
	return &ResolvedBuild{
		Version:     version,
		BuildID:     fmt.Sprintf("paper-%s-%d", version, chosen.ID),
		DownloadURL: dl.URL,
		SHA256:      dl.Checksums.SHA256,
	}, nil
}
