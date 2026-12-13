package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// writeTarGz builds a .tar.gz containing the given regular files.
func writeTarGz(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A game container can create symlinks in its own data directory. None of the
// panel's file operations may follow one out of the server root.
func TestOperationsDoNotFollowSymlinksOutOfRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "srv")
	outside := filepath.Join(base, "panel")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "outpost.db")
	if err := os.WriteFile(secret, []byte("panel-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "plugins")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "server.properties")); err != nil {
		t.Fatal(err)
	}

	// Extraction into a directory whose subdirectory is a symlink must not
	// place files outside the root.
	writeTarGz(t, filepath.Join(root, "pack.tar.gz"), map[string]string{"plugins/outpost.db": "overwritten"})
	_ = Extract(root, "/pack.tar.gz", "/")
	if b, _ := os.ReadFile(secret); string(b) != "panel-db" {
		t.Fatalf("extract wrote through symlinked directory: %q", b)
	}

	if _, err := ReadFile(root, "/server.properties"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("read through escaping symlink: err=%v", err)
	}
	if _, err := ReadFileLimit(root, "/plugins/outpost.db", 1024); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("read through symlinked directory: err=%v", err)
	}
	if err := WriteFile(root, "/plugins/outpost.db", []byte("x")); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("write through symlinked directory: err=%v", err)
	}
	if err := WriteFile(root, "/server.properties", []byte("x")); err == nil {
		t.Fatal("write replaced a symlink")
	}
	if err := SaveUpload(root, "/plugins", "outpost.db", bytes.NewReader([]byte("x"))); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("upload through symlinked directory: err=%v", err)
	}
	if _, err := List(root, "/plugins"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("list through symlinked directory: err=%v", err)
	}
	if f, _, err := OpenRead(root, "/plugins/outpost.db"); err == nil {
		_ = f.Close()
		t.Fatal("download through symlinked directory succeeded")
	}
	if err := Rename(root, "/plugins/outpost.db", "/stolen.db"); err == nil {
		t.Fatal("rename out of symlinked directory succeeded")
	}
	if err := Delete(root, "/plugins/outpost.db"); err == nil {
		t.Fatal("delete through symlinked directory succeeded")
	}
	if b, _ := os.ReadFile(secret); string(b) != "panel-db" {
		t.Fatalf("panel file changed: %q", b)
	}
}
