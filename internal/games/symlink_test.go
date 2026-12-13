package games

import (
	"os"
	"path/filepath"
	"testing"
)

// Config helpers run on directories a game container controls; they must not
// read or write through symlinks it plants.
func TestConfigHelpersRefuseSymlinks(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "srv")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(base, "outpost.db")
	if err := os.WriteFile(secret, []byte("rcon.password=hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dataDir, "server.properties")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(dataDir, SteamForceUpdateSentinel)); err != nil {
		t.Fatal(err)
	}

	if props, err := ParseKeyValueFile(filepath.Join(dataDir, "server.properties")); err == nil {
		t.Fatalf("read through symlink: %v", props)
	}
	if err := WriteKeyValueFile(filepath.Join(dataDir, "server.properties"), map[string]string{"motd": "x"}, ""); err == nil {
		t.Fatal("wrote through symlink")
	}
	if err := WriteSteamForceUpdateSentinel(dataDir); err == nil {
		t.Fatal("sentinel written through symlink")
	}
	if b, _ := os.ReadFile(secret); string(b) != "rcon.password=hunter2\n" {
		t.Fatalf("target changed: %q", b)
	}

	// A dangling eula.txt symlink must not be followed to create a file.
	created := filepath.Join(base, "created-by-panel")
	if err := os.Symlink(created, filepath.Join(dataDir, "eula.txt")); err != nil {
		t.Fatal(err)
	}
	_ = writeFileInRoot(dataDir, "eula.txt", []byte("eula=true\n"), 0o644)
	if _, err := os.Stat(created); err == nil {
		t.Fatal("eula write followed a dangling symlink")
	}
}
