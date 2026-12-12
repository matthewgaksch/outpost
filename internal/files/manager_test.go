package files

import (
	"archive/zip"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFailedReplacementAndInterruptedWipePreserveOriginal(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "server")
	legacyHold := dest + ".wipe-hold"
	if err := os.Mkdir(legacyHold, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyHold, "world"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RecoverServerDataDir(dest); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(parent, "staging")
	if err := os.Mkdir(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	startErr := errors.New("game could not start")
	err := ReplaceServerDataDir(staging, dest, func() error {
		if _, err := os.Stat(filepath.Join(dest, "world")); !os.IsNotExist(err) {
			t.Errorf("replacement should be active during startup: %v", err)
		}
		return startErr
	})
	if !errors.Is(err, startErr) {
		t.Fatalf("expected the startup error, got %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "world"))
	if err != nil || string(got) != "original" {
		t.Fatalf("original world after failed start = %q, %v", got, err)
	}
}

func TestSafeJoinBlocksTraversalAndSymlinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "srv")
	outside := filepath.Join(base, "secret.txt")
	_ = os.MkdirAll(root, 0o755)
	_ = os.WriteFile(outside, []byte("top-secret"), 0o644)

	// Path traversal attempt
	p, err := SafeJoin(root, "../../secret.txt")
	if err != nil {
		// filepath.Clean("/../../secret.txt") => "/secret.txt", which stays inside root!
		t.Fatalf("unexpected error: %v", err)
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	if p != filepath.Join(realRoot, "secret.txt") {
		t.Fatalf("expected clamped path inside root, got %s", p)
	}

	// Symlink escape attempt
	linkPath := filepath.Join(root, "escape")
	if err := os.Symlink(outside, linkPath); err == nil {
		_, err := SafeJoin(root, "escape")
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape for symlink, got %v", err)
		}
	}
}

func TestCRUDCompressAndZipSlipProtection(t *testing.T) {
	root := t.TempDir()
	if err := Mkdir(root, "/plugins"); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(root, "/plugins/config.yml", []byte("enabled: true\n")); err != nil {
		t.Fatal(err)
	}

	entries, err := List(root, "/plugins")
	if err != nil || len(entries) != 1 || entries[0].Name != "config.yml" {
		t.Fatalf("unexpected list: %+v, err=%v", entries, err)
	}

	data, err := ReadFile(root, "/plugins/config.yml")
	if err != nil || string(data) != "enabled: true\n" {
		t.Fatalf("unexpected read: %q, err=%v", string(data), err)
	}

	if err := Compress(root, []string{"/plugins"}, "/plugins-backup.tar.gz"); err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	if err := Delete(root, "/plugins"); err != nil {
		t.Fatal(err)
	}
	if err := Extract(root, "/plugins-backup.tar.gz", "/"); err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	restored, err := ReadFile(root, "/plugins/config.yml")
	if err != nil || string(restored) != "enabled: true\n" {
		t.Fatalf("unexpected restored file: %q, err=%v", string(restored), err)
	}

	// Verify ZipSlip archive does not escape root
	evilZip := filepath.Join(root, "evil.zip")
	f, _ := os.Create(evilZip)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../../../tmp/pwned.txt")
	_, _ = w.Write([]byte("evil"))
	_ = zw.Close()
	_ = f.Close()

	_ = Extract(root, "/evil.zip", "/")
	if _, err := os.Stat("/tmp/pwned.txt"); err == nil {
		t.Fatal("ZipSlip wrote outside server root!")
	}

	// Verify symlinks are skipped when compressing .zip
	outside := filepath.Join(t.TempDir(), "outside.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "pack"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "pack", "normal.txt"), []byte("ok"), 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "pack", "leak.txt")); err == nil {
		if err := Compress(root, []string{"/pack"}, "/pack.zip"); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.OpenReader(filepath.Join(root, "pack.zip"))
		if err != nil {
			t.Fatal(err)
		}
		defer zr.Close()
		for _, f := range zr.File {
			if filepath.Base(f.Name) == "leak.txt" {
				t.Fatal("symlink leak.txt should have been skipped in zip archive")
			}
		}
	}
}

func TestPullFromURLSSRFProtection(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"::1",
		"10.0.0.1",
		"172.16.0.5",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"fe80::1",
		"fc00::1",
	}
	for _, s := range blocked {
		if !IsBlockedIP(net.ParseIP(s)) {
			t.Fatalf("expected IP %s to be blocked", s)
		}
	}
	for _, pub := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if IsBlockedIP(net.ParseIP(pub)) {
			t.Fatalf("expected public IP %s to be allowed", pub)
		}
	}

	root := t.TempDir()
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secret metadata"))
	}))
	defer localSrv.Close()

	if _, _, err := PullFromURL(context.Background(), root, "/", localSrv.URL+"/secret", ""); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost for localhost URL, got %v", err)
	}
	if _, _, err := PullFromURL(context.Background(), root, "/", "file:///etc/passwd", ""); err == nil {
		t.Fatal("expected error for file:// scheme")
	}
}
