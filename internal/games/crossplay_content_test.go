package games

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestCrossplayPlatformMapping(t *testing.T) {
	for variant, want := range map[string]string{"paper": "paper", "purpur": "paper", "fabric": "fabric"} {
		if platform, ok := CrossplayPlatform(variant); !ok || platform != want {
			t.Fatalf("variant %s: got %q, %v", variant, platform, ok)
		}
	}
	for _, variant := range []string{"vanilla", "forge", "bds", ""} {
		if _, ok := CrossplayPlatform(variant); ok {
			t.Fatalf("variant %s should not support cross-play", variant)
		}
	}
}

func TestDetectServerContentIgnoresManagedJars(t *testing.T) {
	dataDir := t.TempDir()
	for _, dir := range []string{"mods", "plugins"} {
		if err := os.MkdirAll(filepath.Join(dataDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]string{
		"mods":    {"cool-mod.jar", "Geyser-Fabric.jar", "fabric-api-1.0.jar", "notes.txt"},
		"plugins": {"Essentials.jar", "floodgate-spigot.jar"},
	}
	for dir, names := range files {
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dataDir, dir, name), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	content := DetectServerContent(dataDir)
	if len(content) != 2 {
		t.Fatalf("expected 2 user jars, got %+v", content)
	}
	names := []string{content[0].Name, content[1].Name}
	if !slices.Contains(names, "cool-mod.jar") || !slices.Contains(names, "Essentials.jar") {
		t.Fatalf("unexpected content: %+v", content)
	}
}

func TestFabricCrossplayPrepareSyncsModsWithoutPluginArgs(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "server")
	if err := os.MkdirAll(filepath.Join(dataDir, crossplayDir), 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-stage managed Fabric builds so Prepare needs no network.
	manifest := `{"Geyser":"g1","Floodgate":"f1","Fabric API":"a1"}`
	if err := os.WriteFile(filepath.Join(dataDir, crossplayDir, crossplayManifest), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{geyserFabricJar, floodgateFabricJar, fabricAPIJar} {
		if err := os.WriteFile(filepath.Join(dataDir, crossplayDir, name), []byte("jar"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dataDir, "server.jar"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuildMarker(filepath.Join(dataDir, ".outpost-build.json"), "fabric-fixture")
	srv := &models.Server{Game: "minecraft-java", Variant: "fabric", Version: CrossplayVersion,
		Port: 25565, GeyserPort: 19133, InstalledBuild: "fabric-fixture"}
	spec, err := NewMinecraftJavaDriver().Prepare(ctx, srv, dataDir, dataDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range spec.Cmd {
		if arg == "--add-plugin" {
			t.Fatalf("Fabric runtime must not use Paper plugin args: %+v", spec.Cmd)
		}
	}
	if !slices.Contains(spec.Env, "GEYSER_BEDROCK_PORT=19133") {
		t.Fatalf("missing Geyser env: %+v", spec.Env)
	}
	for _, name := range []string{geyserFabricJar, floodgateFabricJar, fabricAPIJar} {
		if _, err := os.Stat(filepath.Join(dataDir, "mods", name)); err != nil {
			t.Fatalf("managed mod %s not synced into mods/: %v", name, err)
		}
	}
}

func TestFabricModSetRollbackAndRecovery(t *testing.T) {
	data := t.TempDir()
	mods := filepath.Join(data, "mods")
	src := filepath.Join(data, crossplayDir)
	for _, dir := range []string{mods, src} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{geyserFabricJar, floodgateFabricJar, fabricAPIJar}
	for _, name := range append(names, "personal.jar") {
		if err := os.WriteFile(filepath.Join(mods, name), []byte("original"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name string) {
		if err := os.WriteFile(filepath.Join(src, name), []byte("new"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put(names[0])
	put(names[1])
	if err := syncFabricCrossplayMods(data); err == nil {
		t.Fatal("incomplete update accepted")
	}
	check := func(name, want string) {
		b, err := os.ReadFile(filepath.Join(mods, name))
		if err != nil || string(b) != want {
			t.Fatalf("%s = %q, %v", name, b, err)
		}
	}
	for _, name := range names {
		check(name, "original")
	}
	if err := os.Rename(mods, filepath.Join(data, ".mods.hold")); err != nil {
		t.Fatal(err)
	}
	put(names[2])
	if err := syncFabricCrossplayMods(data); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		check(name, "new")
	}
	check("personal.jar", "original")
}
