package games

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/models"
)

// The managed preset uses the Java protocol supported by Geyser without a
// separate protocol translation plugin.
const (
	CrossplayPaperVersion = "26.3"
	CrossplayDefaultPort  = 19132

	crossplayDir         = ".outpost-crossplay"
	crossplayManifest    = "versions.json"
	geyserJar            = "Geyser-Spigot.jar"
	floodgateJar         = "floodgate-spigot.jar"
	geyserFabricJar      = "Geyser-Fabric.jar"
	floodgateFabricJar   = "Floodgate-Fabric.jar"
	geyserVelocityJar    = "Geyser-Velocity.jar"
	floodgateVelocityJar = "floodgate-velocity.jar"
	fabricAPIJar         = "fabric-api.jar"
	fabricProxyJar       = "FabricProxy-Lite.jar"
	geyserVersionsURL    = "https://api.modrinth.com/v2/project/geyser/version"
	floodgateBuildsURL   = "https://download.geysermc.org/v2/projects/floodgate/versions/"
)

// CrossplayVersion is the Minecraft version Outpost pins for managed
// cross-play installs created through the wizard.
const CrossplayVersion = CrossplayPaperVersion

// CrossplayPlatform maps a server variant to the Geyser/Floodgate build
// flavour it can run: Bukkit-family servers use plugins, Fabric uses mods,
// and Velocity runs proxy-level plugins.
func CrossplayPlatform(variant string) (string, bool) {
	switch variant {
	case "paper", "purpur":
		return "paper", true
	case "fabric":
		return "fabric", true
	case "velocity":
		return "velocity", true
	default:
		return "", false
	}
}

type crossplayRelease struct {
	project  string
	version  string
	filename string
	url      string
	sha256   string
	sha512   string
}

type CrossplayReleases struct {
	geyser    crossplayRelease
	floodgate crossplayRelease
	fabricAPI *crossplayRelease
}

func (releases CrossplayReleases) all() []crossplayRelease {
	out := []crossplayRelease{releases.geyser, releases.floodgate}
	if releases.fabricAPI != nil {
		out = append(out, *releases.fabricAPI)
	}
	return out
}

type CrossplayPluginStatus struct {
	Project   string `json:"project"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

func ResolveServerBuild(ctx context.Context, driver Driver, srv *models.Server) (*ResolvedBuild, error) {
	if srv.GeyserPort != 0 {
		if srv.Game == "velocity" {
			return driver.ResolveLatest(ctx, srv.Variant, srv.Version)
		}
		if srv.Game != "minecraft-java" {
			return nil, fmt.Errorf("managed cross-play is only available for Minecraft Java or Velocity")
		}
		switch srv.Variant {
		case "paper":
			return resolvePaperBuild(ctx, srv.Version, true)
		case "purpur", "fabric":
			return driver.ResolveLatest(ctx, srv.Variant, srv.Version)
		default:
			return nil, fmt.Errorf("Bedrock cross-play requires Paper, Purpur, or Fabric (not %s)", srv.Variant)
		}
	}
	return driver.ResolveLatest(ctx, srv.Variant, srv.Version)
}

// resolveModrinthRelease finds the newest Modrinth build of a project for a
// loader and Minecraft version, normalized to a stable target filename.
func resolveModrinthRelease(ctx context.Context, project, slug, loader, mcVersion, targetFilename string) (crossplayRelease, error) {
	query := url.Values{
		"loaders": {fmt.Sprintf(`[%q]`, loader)},
	}
	if strings.TrimSpace(mcVersion) != "" {
		query.Set("game_versions", fmt.Sprintf(`[%q]`, mcVersion))
	}
	var builds []struct {
		Version string `json:"version_number"`
		Files   []struct {
			Filename string            `json:"filename"`
			URL      string            `json:"url"`
			Hashes   map[string]string `json:"hashes"`
		} `json:"files"`
	}
	u := fmt.Sprintf("https://api.modrinth.com/v2/project/%s/version?%s", url.PathEscape(slug), query.Encode())
	if err := fetchJSON(ctx, u, &builds); err != nil {
		return crossplayRelease{}, fmt.Errorf("check compatible %s builds: %w", project, err)
	}
	// Modrinth lists the latest compatible builds first. Geyser publishes its
	// builds as betas, including Bedrock protocol compatibility updates.
	for _, build := range builds {
		for _, asset := range build.Files {
			parsed, err := url.Parse(asset.URL)
			if strings.HasSuffix(asset.Filename, ".jar") && build.Version != "" && validDigest(asset.Hashes["sha512"], 64) &&
				err == nil && parsed.Scheme == "https" && parsed.Host == "cdn.modrinth.com" {
				return crossplayRelease{
					project: project, version: build.Version, filename: targetFilename,
					url: asset.URL, sha512: asset.Hashes["sha512"],
				}, nil
			}
		}
	}
	return crossplayRelease{}, fmt.Errorf("no verified %s build for %s %s", project, loader, mcVersion)
}

func ResolveCrossplayPlugins(ctx context.Context, platform, mcVersion string) (CrossplayReleases, error) {
	if platform != "paper" && platform != "fabric" && platform != "velocity" {
		return CrossplayReleases{}, fmt.Errorf("unknown cross-play platform %q", platform)
	}
	var releases CrossplayReleases
	var err error
	geyserTarget := geyserJar
	switch platform {
	case "fabric":
		geyserTarget = geyserFabricJar
	case "velocity":
		geyserTarget = geyserVelocityJar
		mcVersion = ""
	}
	releases.geyser, err = resolveModrinthRelease(ctx, "Geyser", "geyser", platform, mcVersion, geyserTarget)
	if err != nil {
		return CrossplayReleases{}, err
	}

	if platform == "fabric" {
		releases.floodgate, err = resolveModrinthRelease(ctx, "Floodgate", "floodgate", platform, mcVersion, floodgateFabricJar)
		if err != nil {
			return CrossplayReleases{}, err
		}
		api, err := resolveModrinthRelease(ctx, "Fabric API", "fabric-api", platform, mcVersion, fabricAPIJar)
		if err != nil {
			return CrossplayReleases{}, err
		}
		releases.fabricAPI = &api
		return releases, nil
	}

	floodgatePlatform := "spigot"
	floodgateTarget := floodgateJar
	if platform == "velocity" {
		floodgatePlatform = "velocity"
		floodgateTarget = floodgateVelocityJar
	}
	fg, err := resolveFloodgateRelease(ctx, floodgatePlatform, floodgateTarget)
	if err != nil {
		return CrossplayReleases{}, err
	}
	releases.floodgate = fg
	return releases, nil
}

func resolveFloodgateRelease(ctx context.Context, platformKey, targetFilename string) (crossplayRelease, error) {
	var floodgate struct {
		Version   string `json:"version"`
		Build     int    `json:"build"`
		Downloads map[string]struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"downloads"`
	}
	if err := fetchJSON(ctx, floodgateBuildsURL+"latest/builds/latest", &floodgate); err != nil {
		return crossplayRelease{}, fmt.Errorf("check Floodgate builds: %w", err)
	}
	asset := floodgate.Downloads[platformKey]
	if floodgate.Build <= 0 || floodgate.Version == "" || strings.EqualFold(floodgate.Version, "latest") ||
		ValidateGameVersion(floodgate.Version) != nil || asset.Name != targetFilename || !validDigest(asset.SHA256, 32) {
		return crossplayRelease{}, errors.New("Floodgate download metadata is incomplete")
	}
	return crossplayRelease{
		project:  "Floodgate",
		version:  fmt.Sprintf("%s-b%d", floodgate.Version, floodgate.Build),
		filename: targetFilename,
		url:      fmt.Sprintf("%s%s/builds/%d/downloads/%s", floodgateBuildsURL, url.PathEscape(floodgate.Version), floodgate.Build, url.PathEscape(platformKey)),
		sha256:   asset.SHA256,
	}, nil
}

func validDigest(digest string, size int) bool {
	decoded, err := hex.DecodeString(digest)
	return err == nil && len(decoded) == size
}

func installedCrossplayPlugins(dataDir string) map[string]string {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	var installed map[string]string
	if manifest, err := root.Open(filepath.Join(crossplayDir, crossplayManifest)); err == nil {
		err := json.NewDecoder(io.LimitReader(manifest, 4096)).Decode(&installed)
		_ = manifest.Close()
		if err != nil {
			return nil
		}
	}
	for project, filenames := range map[string][]string{
		"Geyser":     {geyserJar, geyserFabricJar, geyserVelocityJar},
		"Floodgate":  {floodgateJar, floodgateFabricJar, floodgateVelocityJar},
		"Fabric API": {fabricAPIJar},
	} {
		found := false
		for _, filename := range filenames {
			if entry, err := root.Lstat(filepath.Join(crossplayDir, filename)); err == nil && entry.Mode().IsRegular() {
				found = true
			}
		}
		if !found {
			delete(installed, project)
		}
	}
	return installed
}

func (releases CrossplayReleases) Status(dataDir string) ([]CrossplayPluginStatus, bool) {
	installed := installedCrossplayPlugins(dataDir)
	items := make([]CrossplayPluginStatus, 0, 3)
	available := false
	for _, release := range releases.all() {
		current := installed[release.project]
		items = append(items, CrossplayPluginStatus{Project: release.project, Installed: current, Latest: release.version})
		available = available || current != release.version
	}
	return items, available
}

// Stage downloads both plugins and validates their checksums before the
// caller stops a running server or changes the active directory.
func (releases CrossplayReleases) Stage(ctx context.Context, dataDir string) (string, error) {
	staging, err := os.MkdirTemp(filepath.Dir(dataDir), ".crossplay-stage-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(staging)
		}
	}()
	manifest := make(map[string]string, 3)
	for _, release := range releases.all() {
		err := downloadFile(ctx, release.url, filepath.Join(staging, release.filename), downloadOpts{
			Game: "crossplay", SHA256: release.sha256, SHA512: release.sha512, MaxSize: 128 << 20,
		})
		if err != nil {
			return "", fmt.Errorf("download %s: %w", release.project, err)
		}
		manifest[release.project] = release.version
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	if err := atomicWriteFile(filepath.Join(staging, crossplayManifest), data, 0o644); err != nil {
		return "", err
	}
	success = true
	return staging, nil
}

func RecoverCrossplayPlugins(dataDir string) error {
	return files.RecoverServerDataDir(filepath.Join(dataDir, crossplayDir))
}

func ActivateCrossplayPlugins(dataDir, staging string, start func() error) error {
	return files.ReplaceServerDataDir(staging, filepath.Join(dataDir, crossplayDir), start)
}

func ensureCrossplayPlugins(ctx context.Context, dataDir, platform, mcVersion string, emit func(string)) error {
	installed := installedCrossplayPlugins(dataDir)
	ready := installed["Geyser"] != "" && installed["Floodgate"] != ""
	if platform == "fabric" && installed["Fabric API"] == "" {
		ready = false
	}
	if !ready {
		emit("[Outpost] Installing Geyser and Floodgate for Java + Bedrock cross-play...")
		releases, err := ResolveCrossplayPlugins(ctx, platform, mcVersion)
		if err != nil {
			return err
		}
		staging, err := releases.Stage(ctx, dataDir)
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		if err := ActivateCrossplayPlugins(dataDir, staging, nil); err != nil {
			return err
		}
	}
	if platform == "fabric" {
		return syncFabricCrossplayMods(dataDir)
	}
	if platform == "velocity" {
		return SyncVelocityCrossplayPlugins(dataDir)
	}
	return nil
}

const floodgateBackendMeta = "floodgate-backend.json"

// SyncVelocityCrossplayPlugins copies staged Geyser-Velocity and Floodgate-Velocity
// jars into plugins/ because Velocity loads plugins from plugins/ rather than --add-plugin.
func SyncVelocityCrossplayPlugins(dataDir string) error {
	if err := ensureDirInRoot(dataDir, "plugins"); err != nil {
		return err
	}
	for _, name := range []string{geyserVelocityJar, floodgateVelocityJar} {
		b, err := readFileInRoot(dataDir, path.Join(crossplayDir, name), 128<<20)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if err := writeFileInRoot(dataDir, path.Join("plugins", name), b, 0o644); err != nil {
			return fmt.Errorf("sync %s: %w", name, err)
		}
	}
	return nil
}

// HasFloodgateKey checks whether plugins/floodgate/key.pem exists as a non-empty regular file
// inside proxyDataDir without traversing symlinks.
func HasFloodgateKey(proxyDataDir string) bool {
	if strings.TrimSpace(proxyDataDir) == "" {
		return false
	}
	fi, err := statRegularInRoot(proxyDataDir, "plugins/floodgate/key.pem")
	return err == nil && fi.Size() > 0 && fi.Size() <= 64*1024
}

// FloodgateKeyMatches reports whether the backend already has the proxy's key.
func FloodgateKeyMatches(proxyDataDir, backendDataDir string) bool {
	const keyRel = "plugins/floodgate/key.pem"
	want, err := readFileInRoot(proxyDataDir, keyRel, 64*1024)
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := readFileInRoot(backendDataDir, keyRel, 64*1024)
	return err == nil && string(got) == string(want)
}

// SyncFloodgateKey copies Velocity's plugins/floodgate/key.pem to a linked backend.
// Returns false, nil if the proxy has not generated key.pem yet.
func SyncFloodgateKey(proxyDataDir, backendDataDir string) (bool, error) {
	if strings.TrimSpace(proxyDataDir) == "" {
		return false, nil
	}
	const keyRel = "plugins/floodgate/key.pem"
	b, err := readFileInRoot(proxyDataDir, keyRel, 64*1024)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if len(b) == 0 {
		return false, fmt.Errorf("invalid Floodgate key file")
	}
	if err := writeFileInRoot(backendDataDir, keyRel, b, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func readBackendFloodgateVersion(dataDir string) string {
	b, err := readFileInRoot(dataDir, path.Join(crossplayDir, floodgateBackendMeta), 4096)
	if err != nil {
		return ""
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return ""
	}
	return meta.Version
}

func writeBackendFloodgateVersion(dataDir, version string) error {
	b, err := json.Marshal(struct {
		Version string `json:"version"`
	}{Version: version})
	if err != nil {
		return err
	}
	return writeFileInRoot(dataDir, path.Join(crossplayDir, floodgateBackendMeta), b, 0o644)
}

// EnsureBackendFloodgate installs Floodgate-Spigot (without Geyser) on a Paper/Purpur
// backend behind a Geyser-enabled Velocity proxy, updates it when autoUpdate is true,
// and syncs key.pem when present.
func EnsureBackendFloodgate(ctx context.Context, dataDir, proxyDataDir string, autoUpdate bool, emit func(string)) ([]string, error) {
	jarRel := path.Join(crossplayDir, floodgateJar)
	_, statErr := statRegularInRoot(dataDir, jarRel)
	missing := os.IsNotExist(statErr)
	if statErr != nil && !missing {
		return nil, fmt.Errorf("inspect Floodgate jar: %w", statErr)
	}
	needInstall := missing
	installedVer := ""
	if !missing && autoUpdate {
		installedVer = readBackendFloodgateVersion(dataDir)
	}
	var pendingRelease *crossplayRelease
	if !missing && autoUpdate {
		fg, err := resolveFloodgateRelease(ctx, "spigot", floodgateJar)
		if err != nil {
			if emit != nil {
				emit("[Outpost] Warning: could not check Floodgate update: " + err.Error())
			}
		} else if fg.version != installedVer {
			needInstall = true
			pendingRelease = &fg
		}
	}
	if needInstall {
		var fg crossplayRelease
		if pendingRelease != nil {
			fg = *pendingRelease
			if emit != nil {
				emit(fmt.Sprintf("[Outpost] Updating Floodgate to %s...", fg.version))
			}
		} else {
			if emit != nil {
				emit("[Outpost] Installing Floodgate for Velocity Bedrock cross-play...")
			}
			resolved, err := resolveFloodgateRelease(ctx, "spigot", floodgateJar)
			if err != nil {
				return nil, err
			}
			fg = resolved
		}
		if err := ensureDirInRoot(dataDir, crossplayDir); err != nil {
			return nil, err
		}
		tmpRel := path.Join(crossplayDir, ".floodgate-stage.jar")
		tmpFull := filepath.Join(dataDir, crossplayDir, ".floodgate-stage.jar")
		_ = removeFileInRoot(dataDir, tmpRel)
		if err := downloadFile(ctx, fg.url, tmpFull, downloadOpts{
			Game: "crossplay", SHA256: fg.sha256, MaxSize: 64 << 20,
		}); err != nil {
			_ = removeFileInRoot(dataDir, tmpRel)
			return nil, fmt.Errorf("download Floodgate: %w", err)
		}
		jarBytes, err := readFileInRoot(dataDir, tmpRel, 64<<20)
		_ = removeFileInRoot(dataDir, tmpRel)
		if err != nil {
			return nil, fmt.Errorf("read downloaded Floodgate: %w", err)
		}
		if err := writeFileInRoot(dataDir, jarRel, jarBytes, 0o644); err != nil {
			return nil, fmt.Errorf("install Floodgate: %w", err)
		}
		if err := writeBackendFloodgateVersion(dataDir, fg.version); err != nil {
			return nil, fmt.Errorf("record Floodgate version: %w", err)
		}
	}
	synced, err := SyncFloodgateKey(proxyDataDir, dataDir)
	if err != nil {
		return nil, fmt.Errorf("sync Floodgate key: %w", err)
	}
	if !synced && emit != nil {
		emit("[Outpost] Floodgate key.pem not found on the proxy yet. Outpost copies it here when the Velocity proxy starts; then restart this backend.")
	}
	return []string{"--add-plugin", "/data/" + crossplayDir + "/" + floodgateJar}, nil
}

// WriteGeyserVelocityConfig updates plugins/Geyser-Velocity/config.yml when it exists
// to keep Bedrock port, Java port, Floodgate auth, and forward-hostname aligned while
// preserving other user settings. On first boot before Geyser generates config.yml,
// this is a no-op so Geyser generates its complete default file and reads GEYSER_* env vars.
func WriteGeyserVelocityConfig(dataDir string, bedrockPort, javaPort int, forwardHostname bool) error {
	const cfgRel = "plugins/Geyser-Velocity/config.yml"
	b, err := readFileInRoot(dataDir, cfgRel, 1<<20)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if javaPort <= 0 {
		javaPort = 25565
	}
	fwdVal := "false"
	if forwardHostname {
		fwdVal = "true"
	}
	updated := patchYAMLSection(string(b), "bedrock", map[string]string{
		"address":   "0.0.0.0",
		"port":      strconv.Itoa(bedrockPort),
		"transport": "nethernet",
	})
	if hasTopLevelYAMLKey(updated, "remote") && !hasTopLevelYAMLKey(updated, "java") {
		updated = patchYAMLSection(updated, "remote", map[string]string{
			"address":          "auto",
			"port":             strconv.Itoa(javaPort),
			"auth-type":        "floodgate",
			"forward-hostname": fwdVal,
		})
	} else {
		updated = patchYAMLSection(updated, "java", map[string]string{
			"address":   "auto",
			"port":      strconv.Itoa(javaPort),
			"auth-type": "floodgate",
		})
		updated = patchTopLevelYAMLKey(updated, "forward-hostname", fwdVal)
	}
	return writeFileInRoot(dataDir, cfgRel, []byte(updated), 0o644)
}

// Build a complete sibling tree before swapping. The lifecycle lock keeps
// the server stopped. Link unmanaged files so large modpacks aren't copied
// on every startup and user files keep their original permissions.
func syncFabricCrossplayMods(dataDir string) error {
	dest := filepath.Join(dataDir, "mods")
	if err := files.RecoverServerDataDir(dest); err != nil {
		return err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	managed := map[string]bool{geyserFabricJar: true, floodgateFabricJar: true, fabricAPIJar: true}
	if info, err := root.Lstat("mods"); err == nil && !info.IsDir() {
		return errors.New("mods must be a directory")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := root.MkdirAll("mods", 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dataDir, ".fabric-mods-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	err = filepath.WalkDir(dest, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dest, path)
		if err != nil {
			return err
		}
		target := filepath.Join(stage, rel)
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("cannot safely stage symbolic links in mods")
		}
		if managed[rel] {
			if !entry.Type().IsRegular() {
				return fmt.Errorf("expected regular mod file %s", rel)
			}
			return nil
		}
		if entry.IsDir() {
			if rel == "." {
				return os.Chmod(stage, 0755)
			}
			return os.Mkdir(target, 0755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported mod entry %s", rel)
		}
		return os.Link(path, target)
	})
	if err != nil {
		return err
	}
	for name := range managed {
		src, err := root.Open(filepath.Join(crossplayDir, name))
		if err != nil {
			return fmt.Errorf("read managed mod %s: %w", name, err)
		}
		target, err := os.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			src.Close()
			return err
		}
		n, copyErr := io.Copy(target, io.LimitReader(src, (128<<20)+1))
		if err := errors.Join(copyErr, src.Close(), target.Sync(), target.Close()); err != nil {
			return err
		}
		if n == 0 || n > 128<<20 {
			return fmt.Errorf("invalid size for managed mod %s", name)
		}
	}
	return files.ReplaceServerDataDir(stage, dest, nil)
}

// ServerContent is one user-installed mod or plugin jar found in a server
// directory. Managed cross-play jars are not reported.
type ServerContent struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // mods | plugins
}

// DetectServerContent lists user-installed mod and plugin jars. Content mods
// add blocks, items, or entities Bedrock clients cannot see, so callers warn
// before enabling Geyser on a server that has any.
func DetectServerContent(dataDir string) []ServerContent {
	var out []ServerContent
	for _, kind := range []string{"mods", "plugins"} {
		entries, err := os.ReadDir(filepath.Join(dataDir, kind))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			lower := strings.ToLower(name)
			if entry.IsDir() || !strings.HasSuffix(lower, ".jar") {
				continue
			}
			if strings.HasPrefix(lower, "geyser") || strings.HasPrefix(lower, "floodgate") || strings.HasPrefix(lower, "fabric-api") {
				continue
			}
			out = append(out, ServerContent{Name: name, Kind: kind})
		}
	}
	return out
}

func crossplayRuntime(port int) (args, env []string) {
	return []string{
			"--add-plugin", "/data/" + crossplayDir + "/" + geyserJar,
			"--add-plugin", "/data/" + crossplayDir + "/" + floodgateJar,
		}, []string{
			"GEYSER_BEDROCK_ADDRESS=0.0.0.0",
			"GEYSER_BEDROCK_PORT=" + strconv.Itoa(port),
			"GEYSER_BEDROCK_TRANSPORT=nethernet",
			"GEYSER_JAVA_AUTH_TYPE=floodgate",
		}
}
