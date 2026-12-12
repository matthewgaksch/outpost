package games

import (
	"context"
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
	case "crossplay":
		return []string{"cdn.modrinth.com", "download.geysermc.org"}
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

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	if err := rejectSymlink(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if mode != 0 {
		_ = os.Chmod(tmpName, mode)
	}
	if err := rejectSymlink(path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return syncDir(dir)
}
