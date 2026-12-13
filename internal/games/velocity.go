package games

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

const proxyMetaFile = ".outpost-proxy-meta.json"
const proxyDir = ".outpost-proxy"

// GenerateProxySecret generates a cryptographically random 256-bit hex forwarding secret.
func GenerateProxySecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// MinVelocityVersion is the oldest Velocity release whose configuration format
// (config-version 2.7) Outpost generates. Older releases use other formats and
// would not start with the generated velocity.toml.
const MinVelocityVersion = "3.3.0"

// Velocity reads the MOTD as MiniMessage. The earlier default used a legacy
// colour code that showed up as literal text, so it is replaced on start.
const (
	defaultVelocityMOTD = "<#09add3>A Gaksch Outpost Velocity Network"
	legacyVelocityMOTD  = "&#09add3;A Gaksch Outpost Velocity Network"
)

// ValidateVelocityVersion rejects Velocity releases older than
// MinVelocityVersion. An empty version or "latest" is accepted.
func ValidateVelocityVersion(version string) error {
	v := strings.TrimSpace(version)
	if v == "" || strings.EqualFold(v, "latest") {
		return nil
	}
	if compareMCVersions(v, MinVelocityVersion) < 0 {
		return fmt.Errorf("Velocity %s is not supported; choose %s or newer", v, MinVelocityVersion)
	}
	return nil
}

type VelocityDriver struct {
	cache *versionCache
}

func NewVelocityDriver() *VelocityDriver {
	return &VelocityDriver{cache: newVersionCache()}
}

func (d *VelocityDriver) ID() string { return "velocity" }

func (d *VelocityDriver) Meta() GameMetadata {
	return GameMetadata{
		ID:              "velocity",
		Name:            "Velocity Proxy",
		ShortName:       "Velocity",
		Description:     "High-performance Minecraft proxy for routing Lobby, SMP, modded, and Bedrock players.",
		DefaultPort:     25565,
		DefaultMemoryMB: 512,
		Protocol:        "tcp",
		ConfigFile:      "velocity.toml",
		SupportsJava:    true,
		Variants: []VariantInfo{
			{ID: "velocity", Name: "Velocity", Description: "Official PaperMC Velocity proxy", Recommended: true},
		},
		ConfigSchema: []ConfigField{
			{Key: "motd", Label: "MOTD", Description: "Proxy message displayed in the multiplayer list, in MiniMessage format (for example <#09add3>Text or <bold>Text)", Type: "text", Default: defaultVelocityMOTD},
			{Key: "show-max-players", Label: "Displayed Max Players", Type: "number", Default: "100"},
			{Key: "online-mode", Label: "Online Mode (Mojang Auth)", Description: "Authenticate Java players at the proxy edge", Type: "bool", Default: "true"},
			{Key: "force-key-authentication", Label: "Force Key Authentication", Type: "bool", Default: "true"},
			{Key: "haproxy-protocol", Label: "HAProxy PROXY Protocol", Description: "Enable only when behind a trusted PROXY-protocol TCP relay", Type: "bool", Default: "false"},
			{Key: "read-timeout", Label: "Backend Read Timeout (ms)", Description: "Increase (e.g. 60000) to avoid timeouts on heavy modpack joins", Type: "number", Default: "60000"},
			{Key: "max-known-packs", Label: "Max Known Packs", Description: "JVM -Dvelocity.max-known-packs cap (256+ recommended for Cobbleverse/Fabric)", Type: "number", Default: "256"},
			{Key: "ping-passthrough", Label: "Ping Passthrough", Type: "select", Default: "DISABLED", Options: []SelectOption{
				{Value: "DISABLED", Label: "Disabled"},
				{Value: "MODS", Label: "Mods"},
				{Value: "DESCRIPTION", Label: "Description"},
				{Value: "ALL", Label: "All"},
			}},
			{Key: "forward-hostname", Label: "Forward Bedrock Hostname", Description: "Forward typed Bedrock server address to forced-hosts when Geyser is enabled", Type: "bool", Default: "true"},
		},
	}
}

func (d *VelocityDriver) ListVersions(ctx context.Context, variant string) ([]VersionInfo, error) {
	if cached, ok := d.cache.get("velocity"); ok {
		return cached, nil
	}
	var resp struct {
		Versions map[string][]string `json:"versions"`
	}
	if err := fetchJSON(ctx, strings.TrimRight(paperAPIBase, "/")+"/projects/velocity", &resp); err != nil {
		return velocityFallbackVersions(), nil
	}
	seen := make(map[string]bool)
	var clean []string
	for _, group := range resp.Versions {
		for _, v := range group {
			if !strings.Contains(v, "-") && !seen[v] && ValidateVelocityVersion(v) == nil {
				seen[v] = true
				clean = append(clean, v)
			}
		}
	}
	if len(clean) == 0 {
		return velocityFallbackVersions(), nil
	}
	sort.Slice(clean, func(i, j int) bool {
		return compareMCVersions(clean[i], clean[j]) > 0
	})
	out := make([]VersionInfo, 0, len(clean))
	for _, v := range clean {
		out = append(out, VersionInfo{Version: v, Type: "release"})
	}
	d.cache.set("velocity", out, 15*time.Minute)
	return out, nil
}

func velocityFallbackVersions() []VersionInfo {
	return []VersionInfo{
		{Version: "4.3.1", Type: "release"},
		{Version: "3.5.1", Type: "release"},
		{Version: "3.4.0", Type: "release"},
	}
}

func (d *VelocityDriver) ResolveLatest(ctx context.Context, variant, version string) (*ResolvedBuild, error) {
	if err := ValidateGameVersion(version); err != nil {
		return nil, err
	}
	if err := ValidateVelocityVersion(version); err != nil {
		return nil, err
	}
	if strings.TrimSpace(version) == "" || strings.EqualFold(version, "latest") {
		vers, _ := d.ListVersions(ctx, variant)
		if len(vers) > 0 {
			version = vers[0].Version
		} else {
			version = "4.3.1"
		}
	}
	type velDownload struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		Checksums struct {
			SHA256 string `json:"sha256"`
		} `json:"checksums"`
	}
	type velBuild struct {
		ID        int                    `json:"id"`
		Channel   string                 `json:"channel"`
		Downloads map[string]velDownload `json:"downloads"`
	}
	var builds []velBuild
	u := fmt.Sprintf("%s/projects/velocity/versions/%s/builds", strings.TrimRight(paperAPIBase, "/"), url.PathEscape(version))
	if err := fetchJSON(ctx, u, &builds); err != nil {
		return nil, err
	}
	if len(builds) == 0 {
		return nil, fmt.Errorf("no Velocity builds found for %s", version)
	}
	var chosen, fallback *velBuild
	for i := range builds {
		b := &builds[i]
		dl, ok := b.Downloads["server:default"]
		if !ok || dl.URL == "" || !validDigest(dl.Checksums.SHA256, 32) {
			continue
		}
		if strings.EqualFold(b.Channel, "STABLE") || strings.EqualFold(b.Channel, "RECOMMENDED") {
			if chosen == nil || b.ID > chosen.ID {
				chosen = b
			}
		}
		if fallback == nil || b.ID > fallback.ID {
			fallback = b
		}
	}
	if chosen == nil {
		chosen = fallback
	}
	if chosen == nil {
		return nil, fmt.Errorf("no downloadable Velocity build found for %s", version)
	}
	dl := chosen.Downloads["server:default"]
	return &ResolvedBuild{
		Version:     version,
		BuildID:     fmt.Sprintf("velocity-%s-%d", version, chosen.ID),
		DownloadURL: dl.URL,
		SHA256:      dl.Checksums.SHA256,
	}, nil
}

// SelectVelocityJavaImage picks Java 25 for Velocity 4.0+ or Geyser-Velocity,
// and Java 21/17 for older Velocity 3.x lines unless overridden.
func SelectVelocityJavaImage(version, override string, hasGeyser bool) string {
	switch strings.TrimSpace(override) {
	case "25", "21", "17", "11", "8":
		return "eclipse-temurin:" + strings.TrimSpace(override) + "-jre"
	}
	if compareMCVersions(version, "4.0") >= 0 || hasGeyser {
		return "eclipse-temurin:25-jre"
	}
	if compareMCVersions(version, "3.3") >= 0 {
		return "eclipse-temurin:21-jre"
	}
	return "eclipse-temurin:17-jre"
}

func (d *VelocityDriver) Prepare(ctx context.Context, srv *models.Server, dataDir, hostDataDir string, runner ContainerRunner, emit func(string)) (*ContainerSpec, error) {
	if err := ValidateVelocityVersion(srv.Version); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	proxyCtx := ProxyContextFrom(ctx)
	secret := ""
	if proxyCtx != nil {
		secret = proxyCtx.Secret
	}
	const secretRel = "forwarding.secret"
	if secret == "" {
		existing, err := readFileInRoot(dataDir, secretRel, 4096)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("read forwarding.secret: %w", err)
		}
		if err == nil {
			secret = strings.TrimSpace(string(existing))
		}
		if secret == "" {
			generated, err := GenerateProxySecret()
			if err != nil {
				return nil, err
			}
			secret = generated
		}
	}
	if err := writeFileInRoot(dataDir, secretRel, []byte(secret+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write forwarding.secret: %w", err)
	}

	cfgVals, err := d.ReadConfig(dataDir)
	if err != nil {
		return nil, err
	}
	if err := writeVelocityToml(dataDir, "velocity.toml", srv.Version, srv.Port, cfgVals, proxyCtx); err != nil {
		return nil, fmt.Errorf("write velocity.toml: %w", err)
	}

	var env []string
	if srv.GeyserPort != 0 {
		if err := ensureCrossplayPlugins(ctx, dataDir, "velocity", srv.Version, emit); err != nil {
			return nil, err
		}
		forwardHost := !strings.EqualFold(strings.TrimSpace(cfgVals["forward-hostname"]), "false")
		if err := WriteGeyserVelocityConfig(dataDir, srv.GeyserPort, srv.Port, forwardHost); err != nil {
			return nil, fmt.Errorf("write Geyser-Velocity config: %w", err)
		}
		fwdVal := "false"
		if forwardHost {
			fwdVal = "true"
		}
		env = []string{
			"GEYSER_BEDROCK_ADDRESS=0.0.0.0",
			"GEYSER_BEDROCK_PORT=" + strconv.Itoa(srv.GeyserPort),
			"GEYSER_BEDROCK_TRANSPORT=nethernet",
			"GEYSER_JAVA_ADDRESS=auto",
			"GEYSER_JAVA_PORT=" + strconv.Itoa(srv.Port),
			"GEYSER_JAVA_AUTH_TYPE=floodgate",
			"GEYSER_FORWARD_HOSTNAME=" + fwdVal,
		}
	}

	markerPath := filepath.Join(dataDir, ".outpost-build.json")
	installedBuild := readBuildMarker(markerPath)
	jarPath := filepath.Join(dataDir, "server.jar")
	_, jarStatErr := os.Stat(jarPath)
	needDownload := os.IsNotExist(jarStatErr) || srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild

	if needDownload {
		emit(fmt.Sprintf("[Outpost] Resolving Velocity %s...", srv.Version))
		resolved, err := d.ResolveLatest(ctx, srv.Variant, srv.Version)
		if err != nil {
			return nil, fmt.Errorf("resolve velocity %s: %w", srv.Version, err)
		}
		emit(fmt.Sprintf("[Outpost] Downloading %s (%s)...", resolved.BuildID, resolved.DownloadURL))
		if err := downloadFile(ctx, resolved.DownloadURL, jarPath, downloadOpts{
			Game: "velocity", Variant: "velocity", SHA256: resolved.SHA256,
		}); err != nil {
			return nil, fmt.Errorf("download velocity.jar: %w", err)
		}
		srv.InstalledBuild = resolved.BuildID
		srv.LatestBuild = resolved.BuildID
		writeBuildMarker(markerPath, resolved.BuildID)
		emit("[Outpost] Velocity JAR downloaded successfully.")
	}

	memMB := srv.MemoryMB
	if memMB < 512 {
		memMB = 512
	}
	maxKnownPacks := 256
	if parsed, err := strconv.Atoi(strings.TrimSpace(cfgVals["max-known-packs"])); err == nil && parsed > 0 {
		maxKnownPacks = parsed
	}
	cmd := []string{
		"java",
		fmt.Sprintf("-Xms%dM", max(256, memMB/2)),
		fmt.Sprintf("-Xmx%dM", memMB),
		"-XX:+UseG1GC",
		fmt.Sprintf("-Dvelocity.max-known-packs=%d", maxKnownPacks),
	}
	if strings.TrimSpace(srv.ExtraArgs) != "" {
		cmd = append(cmd, strings.Fields(srv.ExtraArgs)...)
	}
	cmd = append(cmd, "-jar", "/data/server.jar")

	netName := ""
	var extraNets []string
	if proxyCtx != nil {
		netName = proxyCtx.NetworkName
		extraNets = append(extraNets, proxyCtx.ExtraNetworks...)
	}
	return &ContainerSpec{
		Image:            SelectVelocityJavaImage(srv.Version, srv.JavaVersion, srv.GeyserPort != 0),
		Cmd:              cmd,
		Env:              env,
		WorkingDir:       "/data",
		Port:             srv.Port,
		Protocol:         "tcp",
		NetworkName:      netName,
		ExtraNetworks:    extraNets,
		MemoryMB:         memMB,
		MemoryOverheadMB: srv.MemoryOverheadMB,
		RestartPolicy:    srv.RestartPolicy,
		CPULimit:         srv.CPULimit,
		HostDataDir:      hostDataDir,
	}, nil
}

func (d *VelocityDriver) StopCommand() string { return "end" }

func (d *VelocityDriver) IsReadyLine(line string) bool {
	return strings.Contains(line, "Done (") && strings.Contains(line, "s)!")
}

type velocityMetaConfig struct {
	MaxKnownPacks   string `json:"max-known-packs"`
	ForwardHostname string `json:"forward-hostname"`
}

func readVelocityMeta(dataDir string) velocityMetaConfig {
	var out velocityMetaConfig
	b, err := readFileInRoot(dataDir, proxyMetaFile, 64*1024)
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func writeVelocityMeta(dataDir string, meta velocityMetaConfig) error {
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return writeFileInRoot(dataDir, proxyMetaFile, b, 0o644)
}

func (d *VelocityDriver) ReadConfig(dataDir string) (map[string]string, error) {
	existing := make(map[string]string)
	if b, err := readFileInRoot(dataDir, "velocity.toml", 1<<20); err == nil {
		parseVelocityToml(string(b), existing)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	meta := readVelocityMeta(dataDir)
	if meta.MaxKnownPacks != "" {
		existing["max-known-packs"] = meta.MaxKnownPacks
	}
	if meta.ForwardHostname != "" {
		existing["forward-hostname"] = meta.ForwardHostname
	}
	return mergeConfigDefaults(d.Meta().ConfigSchema, existing), nil
}

func (d *VelocityDriver) WriteConfig(dataDir string, values map[string]string) error {
	merged, err := d.ReadConfig(dataDir)
	if err != nil {
		return err
	}
	for k, v := range values {
		merged[k] = v
	}
	meta := velocityMetaConfig{
		MaxKnownPacks:   strings.TrimSpace(merged["max-known-packs"]),
		ForwardHostname: strings.TrimSpace(merged["forward-hostname"]),
	}
	if err := writeVelocityMeta(dataDir, meta); err != nil {
		return err
	}
	port := 25565
	if b, err := readFileInRoot(dataDir, "velocity.toml", 1<<20); err == nil {
		tmp := map[string]string{}
		parseVelocityToml(string(b), tmp)
		if bindVal, ok := tmp["bind"]; ok {
			if idx := strings.LastIndexByte(bindVal, ':'); idx != -1 {
				if p, err := strconv.Atoi(strings.TrimSpace(bindVal[idx+1:])); err == nil && p > 0 {
					port = p
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeVelocityToml(dataDir, "velocity.toml", "", port, merged, nil)
}

// UpdateVelocityPort updates the bind port in velocity.toml immediately when the
// server port setting changes, preserving existing routes and proxy options.
func UpdateVelocityPort(dataDir string, port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("invalid Velocity port %d", port)
	}
	drv := NewVelocityDriver()
	cfgVals, err := drv.ReadConfig(dataDir)
	if err != nil {
		return err
	}
	return writeVelocityToml(dataDir, "velocity.toml", "", port, cfgVals, nil)
}

func parseVelocityToml(content string, out map[string]string) {
	section := ""
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx == -1 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		val = stripTomlValue(val)
		switch section {
		case "":
			out[key] = val
		case "advanced":
			switch key {
			case "read-timeout":
				out["read-timeout"] = val
			case "haproxy-protocol":
				out["haproxy-protocol"] = val
			}
		case "ping-passthrough":
			if key == "mode" {
				out["ping-passthrough"] = val
			}
		}
	}
}

func stripTomlValue(val string) string {
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		if val[0] == '"' {
			if unq, err := strconv.Unquote(val); err == nil {
				return unq
			}
		}
		return val[1 : len(val)-1]
	}
	if hash := strings.IndexByte(val, '#'); hash != -1 {
		val = strings.TrimSpace(val[:hash])
	}
	return val
}

func formatTomlString(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", " ")
	return strconv.Quote(s)
}

func normalizeTomlBool(v, def string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		return "true"
	case "false":
		return "false"
	default:
		return def
	}
}

func normalizeTomlInt(v string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return n
	}
	return def
}

func writeVelocityToml(dataDir, relPath, version string, port int, cfg map[string]string, proxyCtx *ProxyContext) error {
	existingBytes, err := readFileInRoot(dataDir, relPath, 1<<20)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existing := ""
	if err == nil {
		existing = string(existingBytes)
	}

	isV4 := false
	if version != "" {
		isV4 = compareMCVersions(version, "4.0") >= 0
	} else if strings.Contains(existing, "[ping-passthrough]") || strings.Contains(existing, `config-version = "2.9"`) {
		isV4 = true
	}

	cfgVersion := "2.7"
	if isV4 {
		cfgVersion = "2.9"
	}
	pingMode := strings.ToUpper(strings.TrimSpace(cfg["ping-passthrough"]))
	switch pingMode {
	case "DISABLED", "MODS", "DESCRIPTION", "ALL":
	default:
		pingMode = "DISABLED"
	}

	motd := cfg["motd"]
	if strings.TrimSpace(motd) == "" || motd == legacyVelocityMOTD {
		motd = defaultVelocityMOTD
	}
	showMax := normalizeTomlInt(cfg["show-max-players"], 100)
	onlineMode := normalizeTomlBool(cfg["online-mode"], "true")
	forceKey := normalizeTomlBool(cfg["force-key-authentication"], "true")
	haproxy := normalizeTomlBool(cfg["haproxy-protocol"], "false")
	readTimeout := normalizeTomlInt(cfg["read-timeout"], 60000)

	layout := parseTomlLayout(existing)
	// Velocity migrates velocity.toml to its own newest config-version on load.
	// Keep that version, so the migration does not rerun on every start, but
	// never carry a 4.x-only version (2.9 and later) into a 3.x proxy.
	for _, e := range layout.top {
		if e.key != "config-version" {
			continue
		}
		_, v, _ := strings.Cut(e.raw, "=")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if compareMCVersions(v, cfgVersion) > 0 && (isV4 || compareMCVersions(v, "2.9") < 0) {
			cfgVersion = v
		}
	}

	var b strings.Builder
	b.WriteString("# Managed by Gaksch Outpost. On every start Outpost rewrites the settings it\n")
	b.WriteString("# controls (bind, motd, show-max-players, online-mode, force-key-authentication,\n")
	b.WriteString("# forwarding, ping-passthrough, read-timeout, haproxy-protocol, and the\n")
	b.WriteString("# [servers] and [forced-hosts] routes). Change those in the panel. Any other\n")
	b.WriteString("# setting or section you edit here is kept.\n")
	// Settings Outpost controls: always written from the panel's values.
	b.WriteString(fmt.Sprintf("config-version = %q\n", cfgVersion))
	b.WriteString(fmt.Sprintf("bind = %q\n", fmt.Sprintf("0.0.0.0:%d", port)))
	b.WriteString(fmt.Sprintf("motd = %s\n", formatTomlString(motd)))
	b.WriteString(fmt.Sprintf("show-max-players = %d\n", showMax))
	b.WriteString(fmt.Sprintf("online-mode = %s\n", onlineMode))
	b.WriteString(fmt.Sprintf("force-key-authentication = %s\n", forceKey))
	b.WriteString("player-info-forwarding-mode = \"modern\"\n")
	b.WriteString("forwarding-secret-file = \"forwarding.secret\"\n")
	if !isV4 {
		b.WriteString(fmt.Sprintf("ping-passthrough = %q\n", pingMode))
	}
	// Other top-level settings: Outpost's defaults unless the file sets them.
	managedTop := map[string]bool{
		"config-version": true, "bind": true, "motd": true, "show-max-players": true,
		"online-mode": true, "force-key-authentication": true, "player-info-forwarding-mode": true,
		"forwarding-secret-file": true, "ping-passthrough": true,
		// Written as [sections] below; Velocity saves an empty table as an
		// inline top-level key, which would then be defined twice.
		"servers": true, "forced-hosts": true, "advanced": true,
	}
	for _, name := range layout.order {
		managedTop[name] = true
	}
	writeTomlKeys(&b, layout.top, managedTop, []tomlDefault{
		{"prevent-client-proxy-connections", "false"},
		{"announce-forge", "false"},
		{"kick-existing-players", "false"},
		{"enable-player-address-logging", "true"},
	})
	b.WriteString("\n")

	if isV4 {
		b.WriteString("[ping-passthrough]\n")
		b.WriteString(fmt.Sprintf("mode = %q\n", pingMode))
		writeTomlKeys(&b, layout.sections["ping-passthrough"], map[string]bool{"mode": true}, nil)
		b.WriteString("\n")
	}

	if proxyCtx != nil {
		for _, r := range proxyCtx.Routes {
			if r.Name == "try" {
				return fmt.Errorf("proxy route %q uses a name Velocity reserves; rename it on the Network tab", r.Name)
			}
		}
		b.WriteString("[servers]\n")
		var defaultNames []string
		for _, r := range proxyCtx.Routes {
			b.WriteString(fmt.Sprintf("%s = %s\n", r.Name, formatTomlString(r.Address)))
			if r.IsDefault {
				defaultNames = append(defaultNames, r.Name)
			}
		}
		tryNames := defaultNames
		if len(tryNames) == 0 && len(proxyCtx.Routes) > 0 {
			tryNames = []string{proxyCtx.Routes[0].Name}
		}
		if len(tryNames) == 0 {
			b.WriteString("try = []\n\n")
		} else {
			quoted := make([]string, len(tryNames))
			for i, name := range tryNames {
				quoted[i] = formatTomlString(name)
			}
			b.WriteString(fmt.Sprintf("try = [%s]\n\n", strings.Join(quoted, ", ")))
		}

		b.WriteString("[forced-hosts]\n")
		for _, r := range proxyCtx.Routes {
			for _, dom := range r.Domains {
				dom = strings.TrimSpace(strings.ToLower(dom))
				if dom == "" {
					continue
				}
				b.WriteString(fmt.Sprintf("%s = [%s]\n", formatTomlString(dom), formatTomlString(r.Name)))
			}
		}
		b.WriteString("\n")
	} else {
		// Preserve existing [servers] and [forced-hosts] sections during visual Config edits.
		if preserved := extractTomlSections(existing, []string{"servers", "forced-hosts"}); preserved != "" {
			b.WriteString(preserved)
			if !strings.HasSuffix(preserved, "\n\n") {
				b.WriteString("\n")
			}
		} else {
			b.WriteString("[servers]\ntry = []\n\n[forced-hosts]\n\n")
		}
	}

	b.WriteString("[advanced]\n")
	b.WriteString(fmt.Sprintf("read-timeout = %d\n", readTimeout))
	b.WriteString(fmt.Sprintf("haproxy-protocol = %s\n", haproxy))
	writeTomlKeys(&b, layout.sections["advanced"], map[string]bool{"read-timeout": true, "haproxy-protocol": true}, []tomlDefault{
		{"compression-threshold", "256"},
		{"compression-level", "-1"},
		{"login-ratelimit", "3000"},
		{"connection-timeout", "5000"},
		{"tcp-fast-open", "false"},
		{"bungee-plugin-message-channel", "true"},
		{"show-ping-requests", "false"},
		{"failover-on-unexpected-server-disconnect", "true"},
		{"announce-proxy-commands", "true"},
		{"log-command-executions", "false"},
		{"log-player-connections", "true"},
		{"accepts-transfers", "false"},
	})

	// Every other section (for example [query] or [metrics]) is kept as written.
	for _, name := range layout.order {
		switch name {
		case "servers", "forced-hosts", "advanced", "ping-passthrough":
			continue
		}
		b.WriteString("\n[" + name + "]\n")
		for _, kv := range layout.sections[name] {
			b.WriteString(kv.raw)
		}
	}

	return writeFileInRoot(dataDir, relPath, []byte(b.String()), 0o644)
}

// tomlEntry is one key in a TOML table, with its original text (including any
// continuation lines of a multi-line value) so it can be written back unchanged.
type tomlEntry struct {
	key string
	raw string
}

type tomlDefault struct {
	key string
	val string
}

// tomlLayout is a line-level view of velocity.toml: top-level keys, and the
// keys of each [section] in file order. It does not interpret values.
type tomlLayout struct {
	top      []tomlEntry
	sections map[string][]tomlEntry
	order    []string
}

func parseTomlLayout(content string) tomlLayout {
	layout := tomlLayout{sections: map[string][]tomlEntry{}}
	section := ""
	depth := 0 // open [ brackets of a multi-line array value
	pending := ""
	add := func(e tomlEntry) {
		if section == "" {
			layout.top = append(layout.top, e)
		} else {
			layout.sections[section] = append(layout.sections[section], e)
		}
	}
	appendRaw := func(line string) {
		list := &layout.top
		if section != "" {
			l := layout.sections[section]
			list = &l
			defer func() { layout.sections[section] = l }()
		}
		if n := len(*list); n > 0 {
			(*list)[n-1].raw += line + "\n"
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if depth > 0 {
			appendRaw(raw)
			depth += strings.Count(trimmed, "[") - strings.Count(trimmed, "]")
			continue
		}
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			// Comments inside a section stay with the key below them. Top-level
			// comments are dropped: Outpost writes its own header there.
			if section != "" {
				pending += trimmed + "\n"
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !strings.Contains(trimmed, "=") {
			pending = ""
			section = strings.TrimSpace(strings.Trim(trimmed, "[]"))
			if _, seen := layout.sections[section]; !seen {
				layout.sections[section] = nil
				layout.order = append(layout.order, section)
			}
			continue
		}
		idx := strings.IndexByte(trimmed, '=')
		if idx <= 0 {
			continue
		}
		key := strings.Trim(strings.TrimSpace(trimmed[:idx]), `"`)
		add(tomlEntry{key: key, raw: pending + strings.TrimSpace(raw) + "\n"})
		pending = ""
		val := strings.TrimSpace(trimmed[idx+1:])
		if strings.HasPrefix(val, "[") {
			depth = strings.Count(val, "[") - strings.Count(val, "]")
			if depth < 0 {
				depth = 0
			}
		}
	}
	return layout
}

// writeTomlKeys writes defaults (keeping a value the file already sets) and then
// every other key from existing that is neither managed nor a default.
func writeTomlKeys(b *strings.Builder, existing []tomlEntry, managed map[string]bool, defaults []tomlDefault) {
	byKey := make(map[string]tomlEntry, len(existing))
	for _, e := range existing {
		byKey[e.key] = e
	}
	known := make(map[string]bool, len(defaults))
	for _, d := range defaults {
		known[d.key] = true
		if e, ok := byKey[d.key]; ok {
			b.WriteString(e.raw)
		} else {
			b.WriteString(d.key + " = " + d.val + "\n")
		}
	}
	for _, e := range existing {
		if managed[e.key] || known[e.key] {
			continue
		}
		b.WriteString(e.raw)
	}
}

func extractTomlSections(content string, names []string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	var out strings.Builder
	capturing := false
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			sec := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			capturing = want[sec]
		}
		if capturing {
			out.WriteString(raw)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// ConfigurePaperVelocityForwarding patches config/paper-global.yml (and spigot.yml if present)
// to enable or disable Velocity modern forwarding without touching unrelated settings.
func ConfigurePaperVelocityForwarding(dataDir string, enabled bool, secret string) error {
	const paperRel = "config/paper-global.yml"
	b, err := readFileInRoot(dataDir, paperRel, 4<<20)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	enStr := "false"
	if enabled {
		enStr = "true"
	}
	updates := map[string]string{
		"enabled":     enStr,
		"online-mode": enStr,
		"secret":      formatYAMLString(secret),
	}
	var updated string
	if os.IsNotExist(err) || len(strings.TrimSpace(string(b))) == 0 {
		updated = fmt.Sprintf("# Generated by Gaksch Outpost\nproxies:\n  velocity:\n    enabled: %s\n    online-mode: %s\n    secret: %s\n", enStr, enStr, formatYAMLString(secret))
	} else {
		updated = patchYAMLPath(string(b), []string{"proxies", "velocity"}, updates)
	}
	if err := writeFileInRoot(dataDir, paperRel, []byte(updated), 0o644); err != nil {
		return err
	}
	if enabled {
		if sb, err := readFileInRoot(dataDir, "spigot.yml", 4<<20); err == nil && len(strings.TrimSpace(string(sb))) > 0 {
			patched := patchYAMLPath(string(sb), []string{"settings"}, map[string]string{"bungeecord": "false"})
			if werr := writeFileInRoot(dataDir, "spigot.yml", []byte(patched), 0o644); werr != nil {
				return werr
			}
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// EnsureFabricProxyLite downloads FabricProxy-Lite for the server's Minecraft version
// and writes config/FabricProxy-Lite.toml with modern Velocity forwarding settings.
func EnsureFabricProxyLite(ctx context.Context, dataDir, mcVersion, secret string, emit func(string)) error {
	jarRel := path.Join("mods", fabricProxyJar)
	markerRel := path.Join(proxyDir, fabricProxyJar)
	_, jarStatErr := statRegularInRoot(dataDir, jarRel)
	if jarStatErr != nil && !os.IsNotExist(jarStatErr) {
		return fmt.Errorf("inspect FabricProxy-Lite: %w", jarStatErr)
	}
	if os.IsNotExist(jarStatErr) {
		if emit != nil {
			emit("[Outpost] Installing FabricProxy-Lite for Velocity forwarding...")
		}
		if err := ensureDirInRoot(dataDir, proxyDir); err != nil {
			return err
		}
		rel, err := resolveModrinthRelease(ctx, "FabricProxy-Lite", "fabricproxy-lite", "fabric", mcVersion, fabricProxyJar)
		if err != nil && strings.TrimSpace(mcVersion) != "" {
			rel, err = resolveModrinthRelease(ctx, "FabricProxy-Lite", "fabricproxy-lite", "fabric", "", fabricProxyJar)
		}
		if err != nil {
			return err
		}
		markerJar := filepath.Join(dataDir, proxyDir, fabricProxyJar)
		if err := downloadFile(ctx, rel.url, markerJar, downloadOpts{
			Game: "fabricproxy", SHA512: rel.sha512, MaxSize: 32 << 20,
		}); err != nil {
			return fmt.Errorf("download FabricProxy-Lite: %w", err)
		}
		b, err := readFileInRoot(dataDir, markerRel, 32<<20)
		if err != nil {
			return err
		}
		if err := writeFileInRoot(dataDir, jarRel, b, 0o644); err != nil {
			return fmt.Errorf("install FabricProxy-Lite: %w", err)
		}
	}
	toml := fmt.Sprintf(
		"# Managed by Gaksch Outpost\n"+
			"hackOnlineMode = false\n"+
			"hackEarlySend = true\n"+
			"hackMessageChain = true\n"+
			"disconnectMessage = \"This server requires you to connect with Velocity.\"\n"+
			"secret = %s\n",
		formatTomlString(secret),
	)
	return writeFileInRoot(dataDir, "config/FabricProxy-Lite.toml", []byte(toml), 0o644)
}

// RemoveManagedFabricProxyLite removes the Outpost-installed FabricProxy-Lite jar and metadata.
func RemoveManagedFabricProxyLite(dataDir string) error {
	markerRel := path.Join(proxyDir, fabricProxyJar)
	if _, err := statRegularInRoot(dataDir, markerRel); err == nil {
		if rerr := removeFileInRoot(dataDir, path.Join("mods", fabricProxyJar)); rerr != nil {
			return rerr
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer root.Close()
	if fi, err := root.Lstat(proxyDir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink %s", proxyDir)
		}
		return root.RemoveAll(proxyDir)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// UnconfigureBackendProxy reverts proxy forwarding settings when a backend server is unlinked.
func UnconfigureBackendProxy(dataDir, variant string) error {
	if _, err := statRegularInRoot(dataDir, "server.properties"); err == nil {
		if err := writeKeyValueFileInRoot(dataDir, "server.properties", map[string]string{"online-mode": "true"}, ""); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(variant)) {
	case "paper", "purpur":
		if _, err := statRegularInRoot(dataDir, "config/paper-global.yml"); err == nil {
			if err := ConfigurePaperVelocityForwarding(dataDir, false, ""); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	case "fabric":
		return RemoveManagedFabricProxyLite(dataDir)
	}
	return nil
}

func formatYAMLString(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func hasTopLevelYAMLKey(content, targetKey string) bool {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
			continue
		}
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		if colon := strings.IndexByte(trimmed, ':'); colon > 0 {
			if strings.TrimSpace(trimmed[:colon]) == targetKey {
				return true
			}
		}
	}
	return false
}

func patchTopLevelYAMLKey(content, targetKey, val string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	replaced := false
	out := make([]string, 0, len(lines)+1)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !replaced && trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "-") &&
			len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			if colon := strings.IndexByte(trimmed, ':'); colon > 0 && strings.TrimSpace(trimmed[:colon]) == targetKey {
				out = append(out, targetKey+": "+val)
				replaced = true
				continue
			}
		}
		out = append(out, line)
	}
	if !replaced {
		out = append(out, targetKey+": "+val)
	}
	return strings.Join(out, "\n") + "\n"
}

func stripYAMLComment(rest string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && (i == 0 || rest[i-1] == ' ' || rest[i-1] == '\t') {
				return strings.TrimSpace(rest[:i])
			}
		}
	}
	return strings.TrimSpace(rest)
}

func isExactTargetPrefix(stack []yamlScope, targetPath []string) bool {
	if len(stack) == 0 || len(stack) > len(targetPath) {
		return false
	}
	for i := range stack {
		if stack[i].key != targetPath[i] {
			return false
		}
	}
	return true
}

func patchYAMLSection(content, section string, updates map[string]string) string {
	return patchYAMLPath(content, []string{section}, updates)
}

type yamlScope struct {
	indent int
	key    string
}

func patchYAMLPath(content string, targetPath []string, updates map[string]string) string {
	if len(targetPath) == 0 || len(updates) == 0 {
		return content
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var stack []yamlScope
	inTarget := false
	foundTarget := false
	targetBlockIndent := -1
	childIndent := -1
	applied := make(map[string]bool, len(updates))
	out := make([]string, 0, len(lines)+len(targetPath)+len(updates)+2)

	sortedKeys := make([]string, 0, len(updates))
	for k := range updates {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	flushTargetChildren := func() {
		ind := childIndent
		if ind < 0 {
			if targetBlockIndent >= 0 {
				ind = targetBlockIndent + 2
			} else {
				ind = 2
			}
		}
		pad := strings.Repeat(" ", ind)
		for _, k := range sortedKeys {
			if !applied[k] {
				out = append(out, fmt.Sprintf("%s%s: %s", pad, k, updates[k]))
				applied[k] = true
			}
		}
	}

	insertMissingSubtree := func(baseIndent, startDepth int) {
		ind := baseIndent
		for d := startDepth; d < len(targetPath); d++ {
			ind += 2
			out = append(out, fmt.Sprintf("%s%s:", strings.Repeat(" ", ind), targetPath[d]))
		}
		pad := strings.Repeat(" ", ind+2)
		for _, k := range sortedKeys {
			if !applied[k] {
				out = append(out, fmt.Sprintf("%s%s: %s", pad, k, updates[k]))
				applied[k] = true
			}
		}
	}

	unwindToIndent := func(indent int) {
		for len(stack) > 0 && indent <= stack[len(stack)-1].indent {
			if inTarget && len(stack) == len(targetPath) {
				flushTargetChildren()
				inTarget = false
			} else if !foundTarget && len(stack) < len(targetPath) && isExactTargetPrefix(stack, targetPath) {
				insertMissingSubtree(stack[len(stack)-1].indent, len(stack))
				foundTarget = true
			}
			stack = stack[:len(stack)-1]
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
			out = append(out, line)
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			out = append(out, line)
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		key := strings.TrimSpace(trimmed[:colon])
		rest := strings.TrimSpace(trimmed[colon+1:])
		cleanRest := stripYAMLComment(rest)

		unwindToIndent(indent)

		if inTarget {
			if childIndent < 0 {
				childIndent = indent
			}
			if val, ok := updates[key]; ok {
				out = append(out, fmt.Sprintf("%s%s: %s", strings.Repeat(" ", indent), key, val))
				applied[key] = true
				continue
			}
		}

		// Expand inline empty mapping ({}) along targetPath so child keys can be inserted.
		isEmptyInlineMap := cleanRest == "{}" && len(stack) < len(targetPath) && key == targetPath[len(stack)] &&
			(len(stack) == 0 || isExactTargetPrefix(stack, targetPath))
		if isEmptyInlineMap {
			out = append(out, fmt.Sprintf("%s%s:", strings.Repeat(" ", indent), key))
			stack = append(stack, yamlScope{indent: indent, key: key})
			if len(stack) == len(targetPath) && isExactTargetPrefix(stack, targetPath) {
				inTarget = true
				foundTarget = true
				targetBlockIndent = indent
			}
			continue
		}

		out = append(out, line)
		if cleanRest == "" {
			stack = append(stack, yamlScope{indent: indent, key: key})
			if len(stack) == len(targetPath) && isExactTargetPrefix(stack, targetPath) {
				inTarget = true
				foundTarget = true
				targetBlockIndent = indent
			}
		}
	}

	unwindToIndent(-1)

	if !foundTarget {
		indent := 0
		for _, seg := range targetPath {
			out = append(out, fmt.Sprintf("%s%s:", strings.Repeat(" ", indent), seg))
			indent += 2
		}
		pad := strings.Repeat(" ", indent)
		for _, k := range sortedKeys {
			out = append(out, fmt.Sprintf("%s%s: %s", pad, k, updates[k]))
		}
	}

	return strings.Join(out, "\n") + "\n"
}
