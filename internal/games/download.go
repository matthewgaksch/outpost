package games

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var validGameVersion = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

func ValidateGameVersion(v string) error {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "latest") {
		return nil
	}
	if strings.Contains(v, "..") || !validGameVersion.MatchString(v) {
		return fmt.Errorf("invalid version %q", v)
	}
	return nil
}

func allowedDownloadHosts(game, variant string) []string {
	switch game {
	case "crossplay", "fabricproxy":
		return []string{"cdn.modrinth.com", "download.geysermc.org"}
	case "velocity":
		return []string{"fill.papermc.io", "fill-data.papermc.io", "api.papermc.io"}
	case "terraria":
		switch variant {
		case "tmodloader", "tshock":
			return []string{
				"api.github.com",
				"github.com",
				"objects.githubusercontent.com",
				"release-assets.githubusercontent.com",
				"codeload.github.com",
			}
		default:
			return []string{"terraria.org", "www.terraria.org"}
		}
	case "minecraft-java":
		switch variant {
		case "paper":
			return []string{"fill.papermc.io", "fill-data.papermc.io", "api.papermc.io"}
		case "purpur":
			return []string{"api.purpurmc.org"}
		case "fabric":
			return []string{"meta.fabricmc.net", "maven.fabricmc.net"}
		case "forge":
			return []string{"files.minecraftforge.net", "maven.minecraftforge.net", "libraries.minecraft.net"}
		default:
			return []string{
				"piston-meta.mojang.com",
				"piston-data.mojang.com",
				"launchermeta.mojang.com",
				"launcher.mojang.com",
				"libraries.minecraft.net",
			}
		}
	case "minecraft-bedrock":
		return []string{
			"minecraft.net",
			"www.minecraft.net",
			"minecraft.azureedge.net",
		}
	default:
		return nil
	}
}

func ValidateDownloadURL(game, variant, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("invalid download URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return errors.New("download URL must be https")
	}
	host := strings.ToLower(u.Hostname())
	if isLoopbackHost(host) {
		return nil
	}
	for _, allowed := range allowedDownloadHosts(game, variant) {
		if host == allowed {
			return nil
		}
	}
	return fmt.Errorf("download host %q is not allowed for %s", host, game)
}

func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

type downloadOpts struct {
	Game    string
	Variant string
	SHA256  string
	SHA1    string
	SHA512  string
	MaxSize int64
}

func downloadFile(ctx context.Context, rawURL, destPath string, opts downloadOpts) error {
	if err := ValidateDownloadURL(opts.Game, opts.Variant, rawURL); err != nil {
		return err
	}
	if err := rejectSymlink(destPath); err != nil {
		return err
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if opts.Game == "crossplay" && isLoopbackHost(req.URL.Hostname()) && !isLoopbackHost(via[0].URL.Hostname()) {
				return errors.New("cross-play download redirected to a local address")
			}
			return ValidateDownloadURL(opts.Game, opts.Variant, req.URL.String())
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "GakschOutpost/1.0 (https://outpost.gaksch.net)")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download HTTP %d from %s", resp.StatusCode, rawURL)
	}
	tmp, err := os.CreateTemp(dir, ".dl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	h256 := sha256.New()
	h1 := sha1.New()
	w := io.MultiWriter(tmp, h256, h1)
	h512 := sha512.New()
	if opts.SHA512 != "" {
		w = io.MultiWriter(w, h512)
	}
	var body io.Reader = resp.Body
	if opts.MaxSize > 0 {
		body = io.LimitReader(body, opts.MaxSize+1)
	}
	n, err := io.Copy(w, body)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	if opts.MaxSize > 0 && n > opts.MaxSize {
		_ = tmp.Close()
		return fmt.Errorf("download exceeds %d bytes", opts.MaxSize)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if opts.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(h256.Sum(nil)), opts.SHA256) {
		return fmt.Errorf("sha256 mismatch for %s", filepath.Base(destPath))
	}
	if opts.SHA1 != "" && !strings.EqualFold(hex.EncodeToString(h1.Sum(nil)), opts.SHA1) {
		return fmt.Errorf("sha1 mismatch for %s", filepath.Base(destPath))
	}
	if opts.SHA512 != "" && !strings.EqualFold(hex.EncodeToString(h512.Sum(nil)), opts.SHA512) {
		return fmt.Errorf("sha512 mismatch for %s", filepath.Base(destPath))
	}
	if err := rejectSymlink(destPath); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	ok = true
	return syncDir(dir)
}

func rejectSymlink(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink %s", path)
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	_ = d.Close()
	return err
}

func openExclusive(path string, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, mode)
}

// atomicWriteFile replaces path through os.Root rooted at its directory, so
// neither the final component nor the temporary file can be a symlink.
func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	return writeFileInRoot(filepath.Dir(path), filepath.Base(path), data, mode)
}

func cleanRelPathInRoot(relPath string) (string, error) {
	slash := filepath.ToSlash(strings.TrimSpace(relPath))
	if slash == "" || strings.HasPrefix(slash, "/") {
		return "", fmt.Errorf("invalid relative path %q", relPath)
	}
	cleaned := path.Clean(slash)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("path %q escapes root", relPath)
	}
	return cleaned, nil
}

func verifyNoSymlinkPathInRoot(root *os.Root, cleanRel string, allowMissing bool) error {
	parts := strings.Split(cleanRel, "/")
	cur := ""
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid path segment in %q", cleanRel)
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		fi, err := root.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) && allowMissing {
				return nil
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink %s", cur)
		}
		if i < len(parts)-1 && !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", cur)
		}
	}
	return nil
}

func ensureDirInRoot(rootDir, relDir string) error {
	cleanRel, err := cleanRelPathInRoot(relDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := verifyNoSymlinkPathInRoot(root, cleanRel, true); err != nil {
		return err
	}
	if err := root.MkdirAll(cleanRel, 0o755); err != nil {
		return err
	}
	fi, err := root.Lstat(cleanRel)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a real directory", cleanRel)
	}
	return nil
}

func statRegularInRoot(rootDir, relPath string) (os.FileInfo, error) {
	cleanRel, err := cleanRelPathInRoot(relPath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := verifyNoSymlinkPathInRoot(root, cleanRel, true); err != nil {
		return nil, err
	}
	fi, err := root.Lstat(cleanRel)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", cleanRel)
	}
	return fi, nil
}

func readFileInRoot(rootDir, relPath string, maxBytes int64) ([]byte, error) {
	cleanRel, err := cleanRelPathInRoot(relPath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := verifyNoSymlinkPathInRoot(root, cleanRel, true); err != nil {
		return nil, err
	}
	fi, err := root.Lstat(cleanRel)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", cleanRel)
	}
	if maxBytes > 0 && fi.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum allowed size", cleanRel)
	}
	f, err := root.Open(cleanRel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if maxBytes > 0 {
		b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > maxBytes {
			return nil, fmt.Errorf("%s exceeds maximum allowed size", cleanRel)
		}
		return b, nil
	}
	return io.ReadAll(f)
}

func writeFileInRoot(rootDir, relPath string, data []byte, mode os.FileMode) error {
	cleanRel, err := cleanRelPathInRoot(relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := verifyNoSymlinkPathInRoot(root, cleanRel, true); err != nil {
		return err
	}
	parent := path.Dir(cleanRel)
	if parent != "." {
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		if err := verifyNoSymlinkPathInRoot(root, parent, false); err != nil {
			return err
		}
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmpName := ".write-" + hex.EncodeToString(rnd[:]) + ".tmp"
	tmpRel := tmpName
	if parent != "." {
		tmpRel = parent + "/" + tmpName
	}
	perm := mode
	if perm == 0 {
		perm = 0o644
	}
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = root.Remove(tmpRel)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if mode != 0 {
		if err := f.Chmod(mode); err != nil {
			cleanup()
			return err
		}
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpRel)
		return err
	}
	if fi, err := root.Lstat(cleanRel); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			_ = root.Remove(tmpRel)
			return fmt.Errorf("refusing to replace symlink %s", cleanRel)
		}
	} else if !os.IsNotExist(err) {
		_ = root.Remove(tmpRel)
		return err
	}
	if err := root.Rename(tmpRel, cleanRel); err != nil {
		_ = root.Remove(tmpRel)
		return err
	}
	if parent == "." {
		return syncDir(rootDir)
	}
	return syncDir(filepath.Join(rootDir, filepath.FromSlash(parent)))
}

func removeFileInRoot(rootDir, relPath string) error {
	cleanRel, err := cleanRelPathInRoot(relPath)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := verifyNoSymlinkPathInRoot(root, cleanRel, true); err != nil {
		return err
	}
	fi, err := root.Lstat(cleanRel)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlink %s", cleanRel)
	}
	if fi.IsDir() {
		return fmt.Errorf("%s is a directory", cleanRel)
	}
	return root.Remove(cleanRel)
}
