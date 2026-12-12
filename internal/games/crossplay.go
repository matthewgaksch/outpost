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
	geyserVersionsURL  = "https://api.modrinth.com/v2/project/geyser/version"
	floodgateBuildsURL = "https://download.geysermc.org/v2/projects/floodgate/versions/"
)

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
}

type CrossplayPluginStatus struct {
	Project   string `json:"project"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

func ResolveServerBuild(ctx context.Context, driver Driver, srv *models.Server) (*ResolvedBuild, error) {
	if srv.GeyserPort != 0 {
		if srv.Game != "minecraft-java" || srv.Variant != "paper" || srv.Version != CrossplayPaperVersion {
			return nil, fmt.Errorf("managed cross-play requires Paper %s", CrossplayPaperVersion)
		}
		return resolvePaperBuild(ctx, srv.Version, true)
	}
	return driver.ResolveLatest(ctx, srv.Variant, srv.Version)
}

func ResolveCrossplayPlugins(ctx context.Context) (CrossplayReleases, error) {
	query := url.Values{
		"loaders":       {`["paper"]`},
		"game_versions": {fmt.Sprintf(`[%q]`, CrossplayPaperVersion)},
	}
	var builds []struct {
		Version string `json:"version_number"`
		Files   []struct {
			Filename string            `json:"filename"`
			URL      string            `json:"url"`
			Hashes   map[string]string `json:"hashes"`
		} `json:"files"`
	}
	if err := fetchJSON(ctx, geyserVersionsURL+"?"+query.Encode(), &builds); err != nil {
		return CrossplayReleases{}, fmt.Errorf("check compatible Geyser builds: %w", err)
	}
	var releases CrossplayReleases
	// Modrinth lists the latest compatible builds first. Geyser publishes its
	// Paper builds as betas, including Bedrock protocol compatibility updates.
	for _, build := range builds {
		for _, asset := range build.Files {
			u, err := url.Parse(asset.URL)
			if asset.Filename == geyserJar && build.Version != "" && validDigest(asset.Hashes["sha512"], 64) &&
				err == nil && u.Scheme == "https" && u.Host == "cdn.modrinth.com" {
				releases.geyser = crossplayRelease{
					project: "Geyser", version: build.Version, filename: geyserJar,
					url: asset.URL, sha512: asset.Hashes["sha512"],
				}
				break
			}
		}
		if releases.geyser.version != "" {
			break
		}
	}
	if releases.geyser.version == "" {
		return CrossplayReleases{}, fmt.Errorf("no verified Geyser build for Paper %s", CrossplayPaperVersion)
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
	for project, filename := range map[string]string{"Geyser": geyserJar, "Floodgate": floodgateJar} {
		if entry, err := root.Lstat(filepath.Join(crossplayDir, filename)); err != nil || !entry.Mode().IsRegular() {
			delete(installed, project)
		}
	}
	return installed
}

func (releases CrossplayReleases) Status(dataDir string) ([]CrossplayPluginStatus, bool) {
	installed := installedCrossplayPlugins(dataDir)
	items := make([]CrossplayPluginStatus, 0, 2)
	available := false
	for _, release := range []crossplayRelease{releases.geyser, releases.floodgate} {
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
	manifest := make(map[string]string, 2)
	for _, release := range []crossplayRelease{releases.geyser, releases.floodgate} {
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

func ensureCrossplayPlugins(ctx context.Context, dataDir string, emit func(string)) error {
	installed := installedCrossplayPlugins(dataDir)
	if installed["Geyser"] != "" && installed["Floodgate"] != "" {
		return nil
	}
	emit("[Outpost] Installing Geyser and Floodgate for Java + Bedrock cross-play...")
	releases, err := ResolveCrossplayPlugins(ctx)
	if err != nil {
		return err
	}
	staging, err := releases.Stage(ctx, dataDir)
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	return ActivateCrossplayPlugins(dataDir, staging, nil)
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
