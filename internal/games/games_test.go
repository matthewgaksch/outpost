package games

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestVersionAllowlistRejectsDotDot(t *testing.T) {
	if err := ValidateGameVersion(".."); err == nil {
		t.Fatal("expected .. to be rejected")
	}
	if err := ValidateGameVersion("../evil"); err == nil {
		t.Fatal("expected ../evil to be rejected")
	}
	if err := ValidateGameVersion("1.21.4"); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicWriteDoesNotFollowSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "server.jar")
	if err := os.Symlink(outside, dest); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(dest, []byte("pwned"), 0o644); err == nil {
		t.Fatal("expected symlink destination to be rejected")
	}
	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "secret" {
		t.Fatalf("symlink was followed, outside file is %q", got)
	}
}

func TestPropsPreservesCommentsAndUnknownKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server.properties")
	initial := "# Custom Header\n\nmotd=Old MOTD\ncustom-plugin-flag=keepme\npvp=true\n"
	if err := os.WriteFile(p, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	err := WriteKeyValueFile(p, map[string]string{
		"motd":        "New Outpost MOTD",
		"max-players": "42",
	}, "")
	if err != nil {
		t.Fatal(err)
	}

	outBytes, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	out := string(outBytes)
	if !strings.Contains(out, "# Custom Header") {
		t.Fatalf("lost comment in: %s", out)
	}
	if !strings.Contains(out, "custom-plugin-flag=keepme") {
		t.Fatalf("lost custom key in: %s", out)
	}
	if !strings.Contains(out, "motd=New Outpost MOTD") {
		t.Fatalf("motd not updated in: %s", out)
	}
	if !strings.Contains(out, "max-players=42") {
		t.Fatalf("new key not appended in: %s", out)
	}

	parsed, err := ParseKeyValueFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if parsed["motd"] != "New Outpost MOTD" || parsed["pvp"] != "true" || parsed["max-players"] != "42" {
		t.Fatalf("unexpected parsed map: %+v", parsed)
	}
}

func TestSelectJavaImage(t *testing.T) {
	cases := []struct {
		mc, override, want string
	}{
		{"26.3", "", "eclipse-temurin:25-jre"},
		{"26.1", "", "eclipse-temurin:25-jre"},
		{"1.21.11", "", "eclipse-temurin:21-jre"},
		{"1.21.4", "", "eclipse-temurin:21-jre"},
		{"1.20.5", "", "eclipse-temurin:21-jre"},
		{"1.20.4", "", "eclipse-temurin:17-jre"},
		{"1.17.1", "", "eclipse-temurin:17-jre"},
		{"1.16.5", "", "eclipse-temurin:8-jre"},
		{"1.12.2", "", "eclipse-temurin:8-jre"},
		{"1.21.4", "25", "eclipse-temurin:25-jre"},
		{"1.21.4", "17", "eclipse-temurin:17-jre"},
	}
	for _, tc := range cases {
		got := SelectJavaImage(tc.mc, tc.override)
		if got != tc.want {
			t.Errorf("SelectJavaImage(%q, %q) = %q, want %q", tc.mc, tc.override, got, tc.want)
		}
	}
}

func TestRegistryHasNativeAndEarlyAccessGames(t *testing.T) {
	reg := NewRegistry()
	meta := reg.ListMeta()
	if len(meta) != 7 {
		t.Fatalf("expected 7 games, got %d", len(meta))
	}
	for _, id := range []string{"minecraft-java", "minecraft-bedrock", "terraria", "palworld", "valheim", "satisfactory", "cs2"} {
		drv, err := reg.Get(id)
		if err != nil {
			t.Fatalf("missing game %s: %v", id, err)
		}
		m := drv.Meta()
		if len(m.Variants) == 0 || len(m.ConfigSchema) == 0 {
			t.Fatalf("game %s missing variants or config schema", id)
		}
		if IsSteamCMDGame(id) {
			if !m.EarlyAccess || m.EarlyAccessNote == "" {
				t.Fatalf("expected %s to be flagged Early Access", id)
			}
			if len(m.DefaultExtraPorts) == 0 {
				t.Fatalf("expected %s to define default extra ports", id)
			}
		}
	}
}

func TestSteamCMDDriverPrepareDoesNotInterpolateUserValues(t *testing.T) {
	drv := NewValheimDriver()
	dataDir := t.TempDir()
	evilName := `Test"; rm -rf / #`
	if err := drv.WriteConfig(dataDir, map[string]string{
		"server_name": evilName,
		"world_name":  "OutpostWorld",
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID:       "s1",
		ShortID:  "s1",
		Name:     "Valheim",
		Game:     "valheim",
		Variant:  "public",
		Version:  "latest",
		Port:     2456,
		Protocol: "udp",
		MemoryMB: 4096,
		CPULimit: 2,
	}
	spec, err := drv.Prepare(context.Background(), srv, dataDir, dataDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Image != SteamCMDImage {
		t.Fatalf("unexpected image: %s", spec.Image)
	}
	joinedCmd := strings.Join(spec.Cmd, " ")
	if strings.Contains(joinedCmd, "rm -rf") {
		t.Fatalf("user config value must never be interpolated into Cmd: %s", joinedCmd)
	}
	joinedEnv := strings.Join(spec.Env, "\n")
	if !strings.Contains(joinedEnv, "OUTPOST_CFG_NAME="+evilName) {
		t.Fatalf("expected user value inside Env, got: %s", joinedEnv)
	}
	if !strings.Contains(joinedEnv, "-savedir /data/saves") {
		t.Fatalf("expected Valheim -savedir /data/saves in Env script, got: %s", joinedEnv)
	}
	if !strings.Contains(joinedCmd, "setpriv --reuid=1000 --regid=1000") {
		t.Fatalf("expected SteamCMD root-to-1000 privilege drop in Cmd, got: %s", joinedCmd)
	}
}

func TestSteamCMDBetaPasswordOnlyForValheimPublicTest(t *testing.T) {
	public := prepareSteamCMD(t, NewValheimDriver(), "valheim", "public", 2456, "udp")
	drv := NewValheimDriver()
	dir := t.TempDir()
	srv := &models.Server{Game: "valheim", Variant: "public-test", Port: 2456, Protocol: "udp"}
	if _, err := drv.Prepare(context.Background(), srv, dir, dir, nil, func(string) {}); err == nil {
		t.Fatal("missing public-test code accepted")
	}
	if err := drv.WriteConfig(dir, map[string]string{"public_test_code": "fixture-beta-code"}); err != nil {
		t.Fatal(err)
	}
	publicTest, err := drv.Prepare(context.Background(), srv, dir, dir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	first, _ := steamEnv(public.Env, "OUTPOST_CFG_PASS")
	second, _ := steamEnv(publicTest.Env, "OUTPOST_CFG_PASS")
	saved, err := drv.ReadConfig(dir)
	if err != nil || len(first) < 5 || len(second) < 5 || first == second || saved["password"] != second {
		t.Fatal("expected distinct, persistent Valheim passwords")
	}
	experimental := prepareSteamCMD(t, NewSatisfactoryDriver(), "satisfactory", "experimental", 7777, "both")

	publicScript, _ := steamEnv(public.Env, "OUTPOST_RUN_SCRIPT")
	if strings.Contains(publicScript, "-betapassword") || strings.Contains(strings.Join(public.Env, "\n"), "fixture-beta-code") {
		t.Fatalf("public branch must not pass a beta password: %s", publicScript)
	}
	if beta, _ := steamEnv(public.Env, "OUTPOST_STEAM_BETA"); beta != "" {
		t.Fatalf("public branch beta = %q", beta)
	}
	if _, ok := steamEnv(public.Env, "OUTPOST_STEAM_BETA_PASSWORD"); ok {
		t.Fatal("public branch set OUTPOST_STEAM_BETA_PASSWORD")
	}

	testScript, _ := steamEnv(publicTest.Env, "OUTPOST_RUN_SCRIPT")
	if !strings.Contains(testScript, `-beta "$OUTPOST_STEAM_BETA" -betapassword "$OUTPOST_STEAM_BETA_PASSWORD"`) {
		t.Fatalf("public-test steamcmd args missing quoted beta password: %s", testScript)
	}
	if strings.Contains(testScript, "fixture-beta-code") || strings.Contains(strings.Join(publicTest.Cmd, "\n"), "fixture-beta-code") {
		t.Fatal("beta password was interpolated into the script")
	}
	if got, _ := steamEnv(publicTest.Env, "OUTPOST_STEAM_BETA"); got != "public-test" {
		t.Fatalf("public-test beta branch = %q", got)
	}
	if got, ok := steamEnv(publicTest.Env, "OUTPOST_STEAM_BETA_PASSWORD"); !ok || got != "fixture-beta-code" {
		t.Fatal("incorrect public-test access code")
	}

	expScript, _ := steamEnv(experimental.Env, "OUTPOST_RUN_SCRIPT")
	if !strings.Contains(expScript, `-beta "$OUTPOST_STEAM_BETA"`) || strings.Contains(expScript, "-betapassword") {
		t.Fatalf("non-Valheim beta should pass -beta without a password: %s", expScript)
	}
	if _, ok := steamEnv(experimental.Env, "OUTPOST_STEAM_BETA_PASSWORD"); ok {
		t.Fatal("experimental branch set a beta password")
	}
}

func prepareSteamCMD(t *testing.T, drv *SteamCMDDriver, game, variant string, port int, protocol string) *ContainerSpec {
	t.Helper()
	dataDir := t.TempDir()
	spec, err := drv.Prepare(context.Background(), &models.Server{
		ID:       "s1",
		ShortID:  "s1",
		Name:     game,
		Game:     game,
		Variant:  variant,
		Version:  "latest",
		Port:     port,
		Protocol: protocol,
		MemoryMB: 4096,
		CPULimit: 2,
	}, dataDir, dataDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func steamEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix), true
		}
	}
	return "", false
}

func TestPropsBlocksNewlineInjectionAndCS2OmitsEmptyFlags(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server.properties")
	if err := WriteKeyValueFile(p, map[string]string{
		"motd":         "hello\nevil-key=true",
		"bad\nkey":     "ignored",
		"ignored=name": "ignored",
	}, ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	txt := string(raw)
	if strings.Contains(txt, "\nevil-key=") || strings.Contains(txt, "bad\nkey") || strings.Contains(txt, "ignored=name") {
		t.Fatalf("newline or bad key injected into properties: %q", txt)
	}

	cs2 := NewCS2Driver()
	csDir := t.TempDir()
	spec, err := cs2.Prepare(context.Background(), &models.Server{
		ID: "cs1", ShortID: "cs1", Name: "CS2", Game: "cs2", Variant: "public", Version: "latest", Port: 27015, Protocol: "both", MemoryMB: 4096, CPULimit: 2,
	}, csDir, csDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	combined := strings.Join(spec.Cmd, " ") + "\n" + strings.Join(spec.Env, "\n")
	if !strings.Contains(combined, `if [ -n "$OUTPOST_CFG_GSLT" ]`) || !strings.Contains(combined, `if [ -n "$OUTPOST_CFG_SVPASS" ]`) {
		t.Fatalf("expected conditional optional flags in CS2 launch script, got: %s", combined)
	}
}

func TestTerrariaPrepareEnsuresWorldKeysAfterPreCreateConfig(t *testing.T) {
	drv := NewTerrariaDriver()
	dataDir := t.TempDir()

	// Simulate UI wizard writing serverconfig.txt without world/worldpath before first Prepare
	if err := drv.WriteConfig(dataDir, map[string]string{
		"worldname":  "MyWorld",
		"maxplayers": "16",
	}); err != nil {
		t.Fatal(err)
	}
	// Pre-create dummy binary so Prepare skips network download
	binPath := filepath.Join(dataDir, "terraria-linux", "TerrariaServer.bin.x86_64")
	_ = os.MkdirAll(filepath.Dir(binPath), 0o755)
	_ = os.WriteFile(binPath, []byte("dummy"), 0o755)
	writeBuildMarker(filepath.Join(dataDir, ".outpost-build.json"), "terraria-1.4.5.8")

	srv := &models.Server{
		ID:             "tr-1",
		ShortID:        "tr1",
		Name:           "Terraria",
		Game:           "terraria",
		Variant:        "vanilla",
		Version:        "1.4.5.8",
		InstalledBuild: "terraria-1.4.5.8",
		Port:           7779,
		Protocol:       "tcp",
		MemoryMB:       1024,
		CPULimit:       1,
	}
	if _, err := drv.Prepare(context.Background(), srv, dataDir, dataDir, nil, func(string) {}); err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseKeyValueFile(filepath.Join(dataDir, "serverconfig.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg["world"] != "/data/worlds/world.wld" || cfg["worldpath"] != "/data/worlds" || cfg["upnp"] != "0" || cfg["port"] != "7779" || cfg["worldname"] != "MyWorld" {
		t.Fatalf("unexpected Terraria serverconfig.txt values: %+v", cfg)
	}
}

func TestPaperFillV3(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/paper":
			_, _ = w.Write([]byte(`{
				"versions": {
					"26": ["26.4", "26.4-rc-1", "26.3"],
					"1.21": ["1.21.4", "1.21.1"]
				}
			}`))
		case "/projects/paper/versions/1.21.4/builds":
			_, _ = w.Write([]byte(`[
				{"id": 230, "channel": "STABLE", "downloads": {"server:default": {"name": "paper-1.21.4-230.jar", "url": "https://fill-data.papermc.io/paper-230.jar"}}},
				{"id": 235, "channel": "ALPHA", "downloads": {"server:default": {"name": "paper-1.21.4-235.jar", "url": "https://fill-data.papermc.io/paper-235.jar"}}}
			]`))
		case "/projects/paper/versions/26.4/builds":
			_, _ = w.Write([]byte(`[
				{"id": 58, "channel": "ALPHA", "downloads": {"server:default": {"name": "paper-26.4-58.jar", "url": "https://fill-data.papermc.io/paper-58.jar"}}}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	origBase := paperAPIBase
	paperAPIBase = ts.URL
	t.Cleanup(func() { paperAPIBase = origBase })

	drv := NewMinecraftJavaDriver()
	vers, err := drv.listPaperVersions(context.Background())
	if err != nil {
		t.Fatalf("listPaperVersions failed: %v", err)
	}
	if len(vers) != 4 || vers[0].Version != "26.4" || vers[3].Version != "1.21.1" {
		t.Fatalf("unexpected sorted versions (rc filtered): %+v", vers)
	}

	bStable, err := drv.ResolveLatest(context.Background(), "paper", "1.21.4")
	if err != nil {
		t.Fatalf("ResolveLatest 1.21.4 failed: %v", err)
	}
	if bStable.BuildID != "paper-1.21.4-230" || bStable.DownloadURL != "https://fill-data.papermc.io/paper-230.jar" {
		t.Fatalf("expected STABLE build 230 preferred over ALPHA 235, got %+v", bStable)
	}

	bAlpha, err := drv.ResolveLatest(context.Background(), "paper", "26.4")
	if err != nil {
		t.Fatalf("ResolveLatest 26.4 failed: %v", err)
	}
	if bAlpha.BuildID != "paper-26.4-58" || bAlpha.DownloadURL != "https://fill-data.papermc.io/paper-58.jar" {
		t.Fatalf("expected fallback to newest ALPHA build 58, got %+v", bAlpha)
	}
}
