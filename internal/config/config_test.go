package config

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestSetContainerDataOwnerKeepsModeAndSkipsLinks(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(dir, "server")
	external := filepath.Join(parent, "external")
	for _, path := range []string{executable, external} {
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(external, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid, gid = 1000, 1000
	}
	cfg := &Config{ContainerUID: strconv.Itoa(uid), ContainerGID: strconv.Itoa(gid)}
	if err := cfg.SetContainerDataOwner(dir); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, executable} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if int(stat.Uid) != uid || int(stat.Gid) != gid {
			t.Errorf("%s: owner %d:%d, want %d:%d", path, stat.Uid, stat.Gid, uid, gid)
		}
	}
	info, err := os.Stat(executable)
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("expected executable mode 0755, stat error: %v", err)
	}
	outside, err := os.Stat(external)
	if err != nil {
		t.Fatal(err)
	}
	if stat := outside.Sys().(*syscall.Stat_t); int(stat.Uid) != os.Geteuid() {
		t.Fatal("ownership change followed a link outside the server directory")
	}
}

func TestTrustedProxyAndContainerUser(t *testing.T) {
	cfg := &Config{
		TrustedProxies: "127.0.0.1, 172.16.0.0/12",
		ContainerUID:   "1000",
		ContainerGID:   "1000",
	}
	cfg.ParseTrustedProxies()

	if !cfg.IsTrustedProxy("127.0.0.1") {
		t.Fatal("expected 127.0.0.1 to be trusted")
	}
	if !cfg.IsTrustedProxy("172.18.0.5") {
		t.Fatal("expected 172.18.0.5 in CIDR to be trusted")
	}
	if cfg.IsTrustedProxy("203.0.113.10") {
		t.Fatal("expected 203.0.113.10 not to be trusted")
	}
	if cfg.ContainerUser() != "1000:1000" {
		t.Fatalf("expected 1000:1000, got %q", cfg.ContainerUser())
	}

	wild := &Config{TrustedProxies: "*"}
	wild.ParseTrustedProxies()
	if !wild.IsTrustedProxy("8.8.8.8") {
		t.Fatal("expected wildcard to trust any IP")
	}
}
