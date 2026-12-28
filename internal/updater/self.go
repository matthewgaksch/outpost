package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
)

type SelfUpdateInfo struct {
	CurrentVersion  string    `json:"current_version"`
	LatestVersion   string    `json:"latest_version"`
	UpdateAvailable bool      `json:"update_available"`
	NoReleasesYet   bool      `json:"no_releases_yet,omitempty"`
	ReleaseURL      string    `json:"release_url,omitempty"`
	ReleaseNotes    string    `json:"release_notes,omitempty"`
	PublishedAt     string    `json:"published_at,omitempty"`
	InstallMode     string    `json:"install_mode"`
	CanAutoApply    bool      `json:"can_auto_apply"`
	UpdateCommand   string    `json:"update_command"`
	CheckedAt       time.Time `json:"checked_at"`
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

var (
	releaseMetaHTTP = &http.Client{Timeout: 15 * time.Second}
	releaseBinHTTP  = &http.Client{Timeout: 5 * time.Minute}
)

func (s *Service) releaseRepo() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.ReleaseRepo) != "" {
		return strings.TrimSpace(s.cfg.ReleaseRepo)
	}
	return "matthewgaksch/outpost"
}

func (s *Service) SetReleaseAPIBase(base string) {
	s.selfMu.Lock()
	s.releaseAPIBase = base
	s.selfCache = nil
	s.selfMu.Unlock()
}

func (s *Service) apiBase() string {
	if strings.TrimSpace(s.releaseAPIBase) != "" {
		return strings.TrimRight(strings.TrimSpace(s.releaseAPIBase), "/")
	}
	return "https://api.github.com"
}

func (s *Service) CheckSelfUpdate(ctx context.Context, force bool) (*SelfUpdateInfo, error) {
	s.selfMu.Lock()
	if !force && s.selfCache != nil && time.Since(s.selfChecked) < 30*time.Minute {
		cp := *s.selfCache
		s.selfMu.Unlock()
		return &cp, nil
	}
	s.selfMu.Unlock()

	installMode := config.DetectInstallMode()
	updateCmd := "outpost-ctl update"
	if installMode == "manual" {
		updateCmd = "git pull && make build"
	}
	canAutoApply := installMode == "binary" && os.Getenv("INVOCATION_ID") != "" && isCurrentExeWritable()

	rel, statusCode, err := s.fetchLatestRelease(ctx)
	now := time.Now().UTC()

	if statusCode == http.StatusNotFound {
		info := &SelfUpdateInfo{
			CurrentVersion:  normalizeSemverDisplay(config.Version),
			LatestVersion:   normalizeSemverDisplay(config.Version),
			UpdateAvailable: false,
			NoReleasesYet:   true,
			ReleaseURL:      fmt.Sprintf("https://github.com/%s/releases", s.releaseRepo()),
			InstallMode:     installMode,
			CanAutoApply:    canAutoApply,
			UpdateCommand:   updateCmd,
			CheckedAt:       now,
		}
		s.selfMu.Lock()
		s.selfCache = info
		s.selfChecked = now
		s.selfMu.Unlock()
		cp := *info
		return &cp, nil
	}
	if err != nil {
		return nil, err
	}

	latest := normalizeSemverDisplay(rel.TagName)
	current := normalizeSemverDisplay(config.Version)
	avail := CompareSemver(latest, current) > 0

	notes := strings.TrimSpace(rel.Body)
	if len(notes) > 2000 {
		notes = notes[:2000] + "\n..."
	}

	info := &SelfUpdateInfo{
		CurrentVersion:  current,
		LatestVersion:   latest,
		UpdateAvailable: avail,
		ReleaseURL:      rel.HTMLURL,
		ReleaseNotes:    notes,
		PublishedAt:     rel.PublishedAt,
		InstallMode:     installMode,
		CanAutoApply:    canAutoApply,
		UpdateCommand:   updateCmd,
		CheckedAt:       now,
	}

	s.selfMu.Lock()
	s.selfCache = info
	s.selfChecked = now
	s.selfMu.Unlock()

	cp := *info
	return &cp, nil
}

func (s *Service) ApplySelfUpdate(ctx context.Context) (string, error) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	installMode := config.DetectInstallMode()
	if installMode != "binary" || os.Getenv("INVOCATION_ID") == "" {
		return "", errors.New("automatic in-panel update is only supported on native systemd installations; run 'outpost-ctl update' on your host")
	}

	exePath, err := currentExecutablePath()
	if err != nil {
		return "", fmt.Errorf("locate current executable: %w", err)
	}
	if !isDirWritable(filepath.Dir(exePath)) {
		return "", fmt.Errorf("executable directory %s is not writable by current user; run 'outpost-ctl update' on your host", filepath.Dir(exePath))
	}

	rel, statusCode, err := s.fetchLatestRelease(ctx)
	if statusCode == http.StatusNotFound {
		return "", errors.New("no published releases found yet")
	}
	if err != nil {
		return "", err
	}

	latest := normalizeSemverDisplay(rel.TagName)
	current := normalizeSemverDisplay(config.Version)
	if CompareSemver(latest, current) <= 0 {
		return "", fmt.Errorf("already running latest version (%s)", current)
	}

	assetName := fmt.Sprintf("outpost-%s-%s", runtime.GOOS, runtime.GOARCH)
	var binURL, checksumURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case assetName:
			binURL = a.BrowserDownloadURL
		case "checksums.txt":
			checksumURL = a.BrowserDownloadURL
		}
	}
	if binURL == "" {
		return "", fmt.Errorf("release %s does not include binary %s", rel.TagName, assetName)
	}
	if checksumURL == "" {
		return "", fmt.Errorf("release %s does not include checksums.txt", rel.TagName)
	}

	checksumBytes, err := downloadBytes(ctx, releaseMetaHTTP, checksumURL, 1<<20)
	if err != nil {
		return "", fmt.Errorf("download checksums: %w", err)
	}
	binPath, binSum, err := streamDownload(ctx, releaseBinHTTP, binURL, 200<<20)
	if err != nil {
		return "", fmt.Errorf("download binary: %w", err)
	}
	defer os.Remove(binPath)
	err = verifyChecksumText(string(checksumBytes), assetName, binSum)
	s.selfMu.Lock()
	s.lastChecksum = "Matched"
	if err != nil {
		s.lastChecksum = "Mismatch"
	}
	s.selfMu.Unlock()
	if err != nil {
		return "", err
	}

	// Snapshot SQLite database prior to binary replacement
	if s.cfg != nil && s.cfg.DataDir != "" {
		dbPath := filepath.Join(s.cfg.DataDir, "outpost.db")
		if _, err := os.Stat(dbPath); err == nil {
			bakPath := fmt.Sprintf("%s.pre-update.%s", dbPath, time.Now().UTC().Format("20060102-150405"))
			if err := s.db.VacuumInto(bakPath); err != nil {
				return "", fmt.Errorf("database snapshot failed: %w", err)
			}
		}
	}

	newPath := exePath + ".new"
	prevPath := exePath + ".prev"
	if err := copyFile(binPath, newPath, 0o755); err != nil {
		return "", fmt.Errorf("write staged binary: %w", err)
	}
	if err := os.Chmod(newPath, 0o755); err != nil {
		_ = os.Remove(newPath)
		return "", err
	}

	// Copy current executable to .prev before atomic swap so rollback never leaves a missing binary
	if err := copyFile(exePath, prevPath, 0o755); err != nil {
		_ = os.Remove(newPath)
		return "", fmt.Errorf("backup previous binary: %w", err)
	}
	if err := os.Rename(newPath, exePath); err != nil {
		_ = os.Remove(newPath)
		return "", fmt.Errorf("activate updated binary: %w", err)
	}

	s.selfMu.Lock()
	s.selfCache = nil
	s.selfMu.Unlock()

	return latest, nil
}

func (s *Service) fetchLatestRelease(ctx context.Context) (*githubRelease, int, error) {
	if channel := os.Getenv("OUTPOST_CHANNEL"); channel != "" && config.DetectInstallMode() == "docker" {
		return fetchChannel(ctx, channel)
	}
	url := fmt.Sprintf("%s/repos/%s/releases/latest", s.apiBase(), s.releaseRepo())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "GakschOutpost/"+config.Version)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := releaseMetaHTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, http.StatusNotFound, errors.New("no releases found")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("release check returned HTTP %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, resp.StatusCode, err
	}
	return &rel, resp.StatusCode, nil
}

func streamDownload(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "GakschOutpost/"+config.Version)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, rawURL)
	}
	tmp, err := os.CreateTemp("", "outpost-bin-*")
	if err != nil {
		return "", "", err
	}
	name := tmp.Name()
	h := sha256.New()
	n, copyErr := io.Copy(h, io.TeeReader(io.LimitReader(resp.Body, maxBytes+1), tmp))
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n > maxBytes {
		_ = os.Remove(name)
		if n > maxBytes {
			return "", "", fmt.Errorf("download exceeds %d byte limit", maxBytes)
		}
		if copyErr != nil {
			return "", "", copyErr
		}
		if syncErr != nil {
			return "", "", syncErr
		}
		return "", "", closeErr
	}
	return name, hex.EncodeToString(h.Sum(nil)), nil
}

func verifyChecksumText(checksumsText, assetName, actual string) error {
	var expected string
	for _, rawLine := range strings.Split(strings.ReplaceAll(checksumsText, "\r\n", "\n"), "\n") {
		fields := strings.Fields(strings.TrimSpace(rawLine))
		if len(fields) < 2 {
			continue
		}
		fileField := strings.TrimPrefix(fields[1], "*")
		fileField = strings.TrimPrefix(fileField, "./")
		if fileField == assetName || filepath.Base(fileField) == assetName {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if len(expected) != 64 {
		return fmt.Errorf("checksum entry for %s not found in checksums.txt", assetName)
	}
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", assetName, actual, expected)
	}
	return nil
}

func downloadBytes(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GakschOutpost/"+config.Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download exceeds %d byte limit", maxBytes)
	}
	return data, nil
}

// ParseAndVerifySHA256 locates assetName in sha256sum output and verifies data matches its digest.
func ParseAndVerifySHA256(checksumsText, assetName string, data []byte) error {
	var expected string
	for _, rawLine := range strings.Split(strings.ReplaceAll(checksumsText, "\r\n", "\n"), "\n") {
		fields := strings.Fields(strings.TrimSpace(rawLine))
		if len(fields) < 2 {
			continue
		}
		fileField := strings.TrimPrefix(fields[1], "*")
		fileField = strings.TrimPrefix(fileField, "./")
		if fileField == assetName || filepath.Base(fileField) == assetName {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if len(expected) != 64 {
		return fmt.Errorf("checksum entry for %s not found in checksums.txt", assetName)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", assetName, actual, expected)
	}
	return nil
}

// CompareSemver compares semantic versions such as v1.2.3 and 1.2.4-rc1.
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareSemver(a, b string) int {
	aMaj, aMin, aPat, aPre := parseSemver(a)
	bMaj, bMin, bPat, bPre := parseSemver(b)
	if aMaj != bMaj {
		if aMaj > bMaj {
			return 1
		}
		return -1
	}
	if aMin != bMin {
		if aMin > bMin {
			return 1
		}
		return -1
	}
	if aPat != bPat {
		if aPat > bPat {
			return 1
		}
		return -1
	}
	if aPre == bPre {
		return 0
	}
	if aPre == "" && bPre != "" {
		return 1
	}
	if aPre != "" && bPre == "" {
		return -1
	}
	return comparePrerelease(aPre, bPre)
}

func comparePrerelease(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		if i >= len(as) {
			return -1
		}
		if i >= len(bs) {
			return 1
		}
		if c := compareIdent(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return 0
}

func compareIdent(a, b string) int {
	aNum, aErr := strconv.Atoi(a)
	bNum, bErr := strconv.Atoi(b)
	if aErr == nil && bErr == nil {
		if aNum == bNum {
			return 0
		}
		if aNum > bNum {
			return 1
		}
		return -1
	}
	if aErr == nil && bErr != nil {
		return -1
	}
	if aErr != nil && bErr == nil {
		return 1
	}
	ap, an, aok := splitAlphaNum(a)
	bp, bn, bok := splitAlphaNum(b)
	if aok && bok && ap == bp {
		if an == bn {
			return 0
		}
		if an > bn {
			return 1
		}
		return -1
	}
	if a == b {
		return 0
	}
	if a > b {
		return 1
	}
	return -1
}

func splitAlphaNum(s string) (string, int, bool) {
	i := 0
	for i < len(s) && (s[i] < '0' || s[i] > '9') {
		i++
	}
	if i == 0 || i == len(s) {
		return "", 0, false
	}
	n, err := strconv.Atoi(s[i:])
	if err != nil {
		return "", 0, false
	}
	return s[:i], n, true
}

func parseSemver(v string) (int, int, int, string) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexByte(v, '+'); idx != -1 {
		v = v[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(v, '-'); idx != -1 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var nums [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		nums[i], _ = strconv.Atoi(parts[i])
	}
	return nums[0], nums[1], nums[2], pre
}

func normalizeSemverDisplay(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if v == "" {
		return "0.0.0"
	}
	return v
}

func currentExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

func isCurrentExeWritable() bool {
	exe, err := currentExecutablePath()
	if err != nil {
		return false
	}
	return isDirWritable(filepath.Dir(exe))
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".outpost-perm-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// LastChecksumStatus describes binary verification, not release discovery.
func (s *Service) LastChecksumStatus() string {
	s.selfMu.Lock()
	defer s.selfMu.Unlock()
	if s.lastChecksum == "" {
		return "Not checked"
	}
	return s.lastChecksum
}
