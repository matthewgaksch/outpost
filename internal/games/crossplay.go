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

	crossplayDir       = ".outpost-crossplay"
	crossplayManifest  = "versions.json"
	geyserJar          = "Geyser-Spigot.jar"
	floodgateJar       = "floodgate-spigot.jar"
	geyserFabricJar    = "Geyser-Fabric.jar"
	floodgateFabricJar = "Floodgate-Fabric.jar"
	fabricAPIJar       = "fabric-api.jar"
	geyserVersionsURL  = "https://api.modrinth.com/v2/project/geyser/version"
	floodgateBuildsURL = "https://download.geysermc.org/v2/projects/floodgate/versions/"
)

// CrossplayVersion is the Minecraft version Outpost pins for managed
// cross-play installs created through the wizard.
const CrossplayVersion = CrossplayPaperVersion

// CrossplayPlatform maps a server variant to the Geyser/Floodgate build
// flavour it can run: Bukkit-family servers use plugins, Fabric uses mods.
func CrossplayPlatform(variant string) (string, bool) {
	switch variant {
	case "paper", "purpur":
		return "paper", true
	case "fabric":
		return "fabric", true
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
		if srv.Game != "minecraft-java" {
			return nil, fmt.Errorf("managed cross-play is only available for Minecraft Java")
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
		"loaders":       {fmt.Sprintf(`[%q]`, loader)},
		"game_versions": {fmt.Sprintf(`[%q]`, mcVersion)},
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
	if platform != "paper" && platform != "fabric" {
		return CrossplayReleases{}, fmt.Errorf("unknown cross-play platform %q", platform)
	}
	var releases CrossplayReleases
	var err error
	geyserTarget := geyserJar
	if platform == "fabric" {
		geyserTarget = geyserFabricJar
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

	var floodgate struct {
		Version   string `json:"version"`
		Build     int    `json:"build"`
		Downloads map[string]struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"downloads"`
	}
	if err := fetchJSON(ctx, floodgateBuildsURL+"latest/builds/latest", &floodgate); err != nil {
		return CrossplayReleases{}, fmt.Errorf("check Floodgate builds: %w", err)
	}
	asset := floodgate.Downloads["spigot"]
	if floodgate.Build <= 0 || floodgate.Version == "" || strings.EqualFold(floodgate.Version, "latest") ||
		ValidateGameVersion(floodgate.Version) != nil || asset.Name != floodgateJar || !validDigest(asset.SHA256, 32) {
		return CrossplayReleases{}, errors.New("Floodgate download metadata is incomplete")
	}
	releases.floodgate = crossplayRelease{
		project: "Floodgate", version: fmt.Sprintf("%s-b%d", floodgate.Version, floodgate.Build), filename: floodgateJar,
		url:    fmt.Sprintf("%s%s/builds/%d/downloads/spigot", floodgateBuildsURL, url.PathEscape(floodgate.Version), floodgate.Build),
		sha256: asset.SHA256,
	}
	return releases, nil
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
		"Geyser":     {geyserJar, geyserFabricJar},
		"Floodgate":  {floodgateJar, floodgateFabricJar},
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
	return nil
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
