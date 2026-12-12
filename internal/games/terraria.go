package games

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

type TerrariaDriver struct {
	cache *versionCache
}

func NewTerrariaDriver() *TerrariaDriver {
	return &TerrariaDriver{cache: newVersionCache()}
}

func (d *TerrariaDriver) ID() string { return "terraria" }

func (d *TerrariaDriver) Meta() GameMetadata {
	return GameMetadata{
		ID:              "terraria",
		Name:            "Terraria",
		ShortName:       "Terraria",
		Description:     "Dedicated Terraria, tModLoader, and TShock servers with automatic world config management.",
		DefaultPort:     7777,
		DefaultMemoryMB: 1024,
		Protocol:        "tcp",
		ConfigFile:      "serverconfig.txt",
		Variants: []VariantInfo{
			{ID: "vanilla", Name: "Terraria Vanilla", Description: "Official Re-Logic dedicated server", Recommended: true},
			{ID: "tmodloader", Name: "tModLoader", Description: "Modded Terraria (Calamity, Thorium, etc.)"},
			{ID: "tshock", Name: "TShock", Description: "Plugin-enabled server administration & permissions"},
		},
		ConfigSchema: []ConfigField{
			{Key: "worldname", Label: "World Name", Type: "text", Default: "OutpostWorld"},
			{Key: "motd", Label: "MOTD", Type: "text", Default: "Welcome to Gaksch Outpost Terraria!"},
			{Key: "maxplayers", Label: "Max Players", Type: "number", Default: "8"},
			{Key: "password", Label: "Server Password", Type: "password", Default: ""},
			{Key: "autocreate", Label: "World Size (Auto-Create)", Type: "select", Default: "2", Options: []SelectOption{
				{Value: "1", Label: "Small"},
				{Value: "2", Label: "Medium"},
				{Value: "3", Label: "Large"},
			}},
			{Key: "difficulty", Label: "Difficulty", Type: "select", Default: "0", Options: []SelectOption{
				{Value: "0", Label: "Classic"},
				{Value: "1", Label: "Expert"},
				{Value: "2", Label: "Master"},
				{Value: "3", Label: "Journey"},
			}},
			{Key: "seed", Label: "World Seed", Type: "text", Default: ""},
			{Key: "secure", Label: "Anti-Cheat (Secure)", Type: "bool", Default: "1"},
		},
	}
}

func (d *TerrariaDriver) ListVersions(ctx context.Context, variant string) ([]VersionInfo, error) {
	if variant == "" {
		variant = "vanilla"
	}
	if cached, ok := d.cache.get("terraria:" + variant); ok {
		return cached, nil
	}

	var versions []VersionInfo
	switch variant {
	case "vanilla":
		versions = []VersionInfo{
			{Version: "1.4.5.8", Type: "release"},
			{Version: "1.4.4.9", Type: "release"},
			{Version: "1.4.4.8.1", Type: "release"},
			{Version: "1.4.4.5", Type: "release"},
			{Version: "1.4.3.6", Type: "release"},
		}
	case "tmodloader":
		versions = d.listGitHubReleases(ctx, "tModLoader/tModLoader", []VersionInfo{
			{Version: "v2024.11.3.0", Type: "release"},
			{Version: "v2024.09.3.0", Type: "release"},
		})
	case "tshock":
		versions = d.listGitHubReleases(ctx, "Pryaxis/TShock", []VersionInfo{
			{Version: "v5.2.4", Type: "release"},
			{Version: "v5.2.0", Type: "release"},
		})
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}
	d.cache.set("terraria:"+variant, versions, 15*time.Minute)
	return versions, nil
}

func (d *TerrariaDriver) listGitHubReleases(ctx context.Context, repo string, fallback []VersionInfo) []VersionInfo {
	var releases []struct {
		TagName    string `json:"tag_name"`
		Prerelease bool   `json:"prerelease"`
	}
	u := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=15", repo)
	if err := fetchJSON(ctx, u, &releases); err != nil || len(releases) == 0 {
		return fallback
	}
	var out []VersionInfo
	for _, r := range releases {
		if !r.Prerelease && r.TagName != "" {
			out = append(out, VersionInfo{Version: r.TagName, Type: "release"})
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

func (d *TerrariaDriver) ResolveLatest(ctx context.Context, variant, version string) (*ResolvedBuild, error) {
	switch variant {
	case "vanilla", "":
		if err := ValidateGameVersion(version); err != nil {
			return nil, err
		}
		if version == "" || strings.EqualFold(version, "latest") {
			version = "1.4.5.8"
		}
		compact := strings.ReplaceAll(version, ".", "")
		return &ResolvedBuild{
			Version:     version,
			BuildID:     "terraria-" + version,
			DownloadURL: fmt.Sprintf("https://terraria.org/api/download/pc-dedicated-server/terraria-server-%s.zip", compact),
		}, nil

	case "tmodloader":
		tag := version
		if tag == "" {
			tag = "latest"
		}
		return d.resolveGitHubAsset(ctx, "tModLoader/tModLoader", tag, func(name string) bool {
			return name == "tModLoader.zip"
		}, "tmodloader")

	case "tshock":
		tag := version
		if tag == "" {
			tag = "latest"
		}
		return d.resolveGitHubAsset(ctx, "Pryaxis/TShock", tag, tshockAssetMatch, "tshock")

	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
	}
}

func (d *TerrariaDriver) resolveGitHubAsset(
	ctx context.Context,
	repo, tag string,
	match func(string) bool,
	prefix string,
) (*ResolvedBuild, error) {
	if tag != "latest" {
		if err := ValidateGameVersion(tag); err != nil {
			return nil, err
		}
	}
	u := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", repo, url.PathEscape(tag))
	if tag == "latest" {
		u = fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := fetchJSON(ctx, u, &rel); err != nil {
		return nil, err
	}
	for _, a := range rel.Assets {
		if match(a.Name) {
			return &ResolvedBuild{
				Version:     rel.TagName,
				BuildID:     prefix + "-" + rel.TagName,
				DownloadURL: a.BrowserDownloadURL,
			}, nil
		}
	}
	return nil, fmt.Errorf("no matching server archive found in %s release %s", repo, rel.TagName)
}

func (d *TerrariaDriver) Prepare(ctx context.Context, srv *models.Server, dataDir, hostDataDir string, _ ContainerRunner, emit func(string)) (*ContainerSpec, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "worlds"), 0o755); err != nil {
		return nil, err
	}

	// Ensure serverconfig.txt exists and keep port/world keys aligned with Outpost
	cfgPath := filepath.Join(dataDir, "serverconfig.txt")
	existing, parseErr := ParseKeyValueFile(cfgPath)
	updates := map[string]string{
		"port": strconv.Itoa(srv.Port),
	}
	if os.IsNotExist(parseErr) {
		updates = mergeConfigDefaults(d.Meta().ConfigSchema, updates)
	}
	for k, def := range map[string]string{
		"world":     "/data/worlds/world.wld",
		"worldpath": "/data/worlds",
		"upnp":      "0",
		"npcstream": "60",
	} {
		if strings.TrimSpace(existing[k]) == "" {
			updates[k] = def
		}
	}
	_ = WriteKeyValueFile(cfgPath, updates, "Terraria serverconfig.txt - managed by Gaksch Outpost")

	memMB := srv.MemoryMB
	if memMB < 512 {
		memMB = 1024
	}

	markerPath := filepath.Join(dataDir, ".outpost-build.json")
	installedBuild := readBuildMarker(markerPath)

	switch srv.Variant {
	case "vanilla", "":
		linuxDir := filepath.Join(dataDir, "terraria-linux")
		binPath := filepath.Join(linuxDir, "TerrariaServer.bin.x86_64")
		if _, err := os.Stat(binPath); os.IsNotExist(err) || srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild {
			resolved, err := d.ResolveLatest(ctx, "vanilla", srv.Version)
			if err != nil {
				return nil, err
			}
			emit(fmt.Sprintf("[Outpost] Downloading Terraria Dedicated Server %s...", resolved.Version))
			zipPath := filepath.Join(dataDir, "terraria-server.zip")
			if err := downloadFile(ctx, resolved.DownloadURL, zipPath, downloadOpts{Game: "terraria", Variant: "vanilla"}); err != nil {
				return nil, fmt.Errorf("download terraria server: %w", err)
			}
			emit("[Outpost] Extracting Linux server binaries...")
			if err := extractTerrariaVanillaZip(zipPath, linuxDir); err != nil {
				_ = os.Remove(zipPath)
				return nil, fmt.Errorf("extract terraria server: %w", err)
			}
			_ = os.Remove(zipPath)
			_ = os.Chmod(binPath, 0o755)
			srv.InstalledBuild = resolved.BuildID
			srv.LatestBuild = resolved.BuildID
			writeBuildMarker(markerPath, resolved.BuildID)
		}
		return &ContainerSpec{
			Image:       "debian:bookworm-slim",
			Cmd:         []string{"./TerrariaServer.bin.x86_64", "-config", "/data/serverconfig.txt"},
			WorkingDir:  "/data/terraria-linux",
			Port:        srv.Port,
			Protocol:    "tcp",
			MemoryMB:    memMB,
			CPULimit:    srv.CPULimit,
			HostDataDir: hostDataDir,
		}, nil

	case "tmodloader":
		dllPath := filepath.Join(dataDir, "tml", "tModLoader.dll")
		if _, err := os.Stat(dllPath); os.IsNotExist(err) || srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild {
			resolved, err := d.ResolveLatest(ctx, "tmodloader", srv.Version)
			if err != nil {
				return nil, err
			}
			emit(fmt.Sprintf("[Outpost] Downloading tModLoader %s...", resolved.Version))
			zipPath := filepath.Join(dataDir, "tmodloader.zip")
			if err := downloadFile(ctx, resolved.DownloadURL, zipPath, downloadOpts{Game: "terraria", Variant: "tmodloader"}); err != nil {
				return nil, err
			}
			emit("[Outpost] Extracting tModLoader...")
			if err := extractFlatZip(zipPath, filepath.Join(dataDir, "tml"), ""); err != nil {
				_ = os.Remove(zipPath)
				return nil, err
			}
			_ = os.Remove(zipPath)
			srv.InstalledBuild = resolved.BuildID
			srv.LatestBuild = resolved.BuildID
			writeBuildMarker(markerPath, resolved.BuildID)
		}
		return &ContainerSpec{
			Image:       "mcr.microsoft.com/dotnet/runtime:8.0",
			Cmd:         []string{"dotnet", "/data/tml/tModLoader.dll", "-server", "-config", "/data/serverconfig.txt"},
			WorkingDir:  "/data/tml",
			Port:        srv.Port,
			Protocol:    "tcp",
			MemoryMB:    memMB,
			CPULimit:    srv.CPULimit,
			HostDataDir: hostDataDir,
		}, nil

	case "tshock":
		installDir := filepath.Join(dataDir, "tshock")
		if !tshockInstalled(installDir) || srv.InstalledBuild == "" || installedBuild != srv.InstalledBuild {
			resolved, err := d.ResolveLatest(ctx, "tshock", srv.Version)
			if err != nil {
				return nil, err
			}
			emit(fmt.Sprintf("[Outpost] Downloading TShock %s...", resolved.Version))
			isTarGz := strings.HasSuffix(strings.ToLower(resolved.DownloadURL), ".tar.gz") || strings.HasSuffix(strings.ToLower(resolved.DownloadURL), ".tgz")
			ext := ".zip"
			if isTarGz {
				ext = ".tar.gz"
			}
			archPath := filepath.Join(dataDir, "tshock"+ext)
			if err := downloadFile(ctx, resolved.DownloadURL, archPath, downloadOpts{Game: "terraria", Variant: "tshock"}); err != nil {
				return nil, err
			}
			emit("[Outpost] Extracting TShock...")
			var extractErr error
			if isTarGz {
				extractErr = extractFlatTarGz(archPath, filepath.Join(dataDir, "tshock"))
			} else {
				extractErr = extractFlatZip(archPath, filepath.Join(dataDir, "tshock"), "")
			}
			_ = os.Remove(archPath)
			if extractErr != nil {
				return nil, extractErr
			}
			if err := unpackTShockInnerArchive(installDir); err != nil {
				return nil, err
			}
			srv.InstalledBuild = resolved.BuildID
			srv.LatestBuild = resolved.BuildID
			writeBuildMarker(markerPath, resolved.BuildID)
		}
		image, cmd, work := tshockLaunch(installDir)
		return &ContainerSpec{
			Image:       image,
			Cmd:         cmd,
			WorkingDir:  work,
			Port:        srv.Port,
			Protocol:    "tcp",
			MemoryMB:    memMB,
			CPULimit:    srv.CPULimit,
			HostDataDir: hostDataDir,
		}, nil

	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, srv.Variant)
	}
}

func tshockAssetMatch(name string) bool {
	low := strings.ToLower(name)
	if !strings.HasSuffix(low, ".zip") || !strings.Contains(low, "linux") {
		return false
	}
	if runtime.GOARCH == "arm64" {
		return strings.Contains(low, "arm64")
	}
	return (strings.Contains(low, "x64") || strings.Contains(low, "amd64")) && !strings.Contains(low, "arm")
}

func extractTerrariaVanillaZip(zipPath, destDir string) error {
	return extractFlatZip(zipPath, destDir, "/Linux/")
}

func extractFlatZip(zipPath, destDir, requiredSubstr string) error {
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := extractFlatZipInto(zipPath, staging, requiredSubstr); err != nil {
		return err
	}
	return swapExtract(staging, destDir)
}

func extractFlatZipInto(zipPath, destDir, requiredSubstr string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir)
	var total int64
	const maxExtract = int64(4) << 30
	for _, f := range r.File {
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		relName := f.Name
		if requiredSubstr != "" {
			idx := strings.Index(f.Name, requiredSubstr)
			if idx == -1 {
				continue
			}
			relName = f.Name[idx+len(requiredSubstr):]
		}
		relName = strings.TrimPrefix(relName, "./")
		relName = strings.TrimLeft(relName, "/")
		if relName == "" {
			continue
		}
		target := filepath.Join(cleanDest, filepath.FromSlash(relName))
		if !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) && target != cleanDest {
			return fmt.Errorf("illegal path in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if total+int64(f.UncompressedSize64) > maxExtract {
			return fmt.Errorf("zip extract exceeds %d bytes", maxExtract)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, archiveMode(f.Mode()))
		if err != nil {
			_ = rc.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, maxExtract-total+1))
		_ = out.Close()
		_ = rc.Close()
		total += n
		if copyErr != nil {
			return copyErr
		}
		if total > maxExtract {
			return fmt.Errorf("zip extract exceeds %d bytes", maxExtract)
		}
	}
	return nil
}

func archiveMode(mode os.FileMode) os.FileMode {
	if mode&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

func swapExtract(staging, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		hold := dest + ".replaced"
		_ = os.RemoveAll(hold)
		if err := os.Rename(dest, hold); err != nil {
			return err
		}
		if err := os.Rename(staging, dest); err != nil {
			_ = os.Rename(hold, dest)
			return err
		}
		_ = os.RemoveAll(hold)
		return nil
	}
	return os.Rename(staging, dest)
}

func extractFlatTarGz(tarPath, destDir string) error {
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := extractFlatTarGzInto(tarPath, staging); err != nil {
		return err
	}
	return swapExtract(staging, destDir)
}

func extractFlatTarGzInto(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gw, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gw.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir)
	tr := tar.NewReader(gw)
	var total int64
	const maxExtract = int64(4) << 30
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		relName := hdr.Name
		for strings.HasPrefix(relName, "./") {
			relName = strings.TrimPrefix(relName, "./")
		}
		relName = strings.TrimLeft(relName, "/")
		if relName == "" {
			continue
		}
		target := filepath.Join(cleanDest, filepath.FromSlash(relName))
		if !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) && target != cleanDest {
			return fmt.Errorf("illegal path in tar: %s", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag == tar.TypeReg {
			if total+hdr.Size > maxExtract {
				return fmt.Errorf("tar extract exceeds %d bytes", maxExtract)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, archiveMode(os.FileMode(hdr.Mode)))
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(out, io.LimitReader(tr, maxExtract-total+1))
			_ = out.Close()
			total += n
			if copyErr != nil {
				return copyErr
			}
		}
	}
}

func tshockInstalled(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "TShock.Server")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "TShock.Server.dll")); err == nil {
		return true
	}
	return false
}

func unpackTShockInnerArchive(dir string) error {
	if tshockInstalled(dir) {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var tarPath string
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !e.IsDir() && (strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz")) {
			tarPath = filepath.Join(dir, e.Name())
			break
		}
	}
	if tarPath == "" {
		return nil
	}
	inner := filepath.Join(dir, ".inner")
	_ = os.RemoveAll(inner)
	var extractErr error
	if strings.HasSuffix(strings.ToLower(tarPath), ".tar.gz") || strings.HasSuffix(strings.ToLower(tarPath), ".tgz") {
		extractErr = extractFlatTarGzInto(tarPath, inner)
	} else {
		extractErr = extractPlainTar(tarPath, inner)
	}
	if extractErr != nil {
		_ = os.RemoveAll(inner)
		return extractErr
	}
	_ = os.Remove(tarPath)
	entries, _ = os.ReadDir(inner)
	for _, e := range entries {
		_ = os.Rename(filepath.Join(inner, e.Name()), filepath.Join(dir, e.Name()))
	}
	_ = os.RemoveAll(inner)
	if bin := filepath.Join(dir, "TShock.Server"); fileExistsGames(bin) {
		_ = os.Chmod(bin, 0o755)
	}
	return nil
}

func fileExistsGames(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func extractPlainTar(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir)
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		relName := hdr.Name
		for strings.HasPrefix(relName, "./") {
			relName = strings.TrimPrefix(relName, "./")
		}
		relName = strings.TrimLeft(relName, "/")
		if relName == "" {
			continue
		}
		target := filepath.Join(cleanDest, filepath.FromSlash(relName))
		if !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) && target != cleanDest {
			return fmt.Errorf("illegal path in tar: %s", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, archiveMode(os.FileMode(hdr.Mode)))
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		_ = out.Close()
		if copyErr != nil {
			return copyErr
		}
	}
}

func tshockLaunch(dir string) (image string, cmd []string, work string) {
	work = "/data/tshock"
	dll := filepath.Join(dir, "TShock.Server.dll")
	bin := filepath.Join(dir, "TShock.Server")
	_, dllErr := os.Stat(dll)
	_, binErr := os.Stat(bin)
	if dllErr == nil && binErr != nil {
		return "mcr.microsoft.com/dotnet/runtime:9.0", []string{"dotnet", "/data/tshock/TShock.Server.dll", "-config", "/data/serverconfig.txt"}, work
	}
	if binErr == nil && dllErr != nil {
		return "mcr.microsoft.com/dotnet/runtime-deps:9.0", []string{"/data/tshock/TShock.Server", "-config", "/data/serverconfig.txt"}, work
	}
	if binErr == nil {
		return "mcr.microsoft.com/dotnet/runtime:9.0", []string{"/data/tshock/TShock.Server", "-config", "/data/serverconfig.txt"}, work
	}
	return "mcr.microsoft.com/dotnet/runtime:9.0", []string{"dotnet", "/data/tshock/TShock.Server.dll", "-config", "/data/serverconfig.txt"}, work
}

func (d *TerrariaDriver) StopCommand() string { return "exit" }

func (d *TerrariaDriver) ReadConfig(dataDir string) (map[string]string, error) {
	cfgPath := filepath.Join(dataDir, "serverconfig.txt")
	existing, err := ParseKeyValueFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return mergeConfigDefaults(d.Meta().ConfigSchema, existing), nil
}

func (d *TerrariaDriver) WriteConfig(dataDir string, values map[string]string) error {
	cfgPath := filepath.Join(dataDir, "serverconfig.txt")
	return WriteKeyValueFile(cfgPath, values, "Terraria serverconfig.txt - managed by Gaksch Outpost")
}

func (d *TerrariaDriver) IsReadyLine(line string) bool {
	return strings.Contains(line, "Listening on port") || strings.Contains(line, "Server started")
}
