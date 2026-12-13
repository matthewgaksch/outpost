package games

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

// testForwardingSecret is a fixed, non-secret value for forwarding tests.
var testForwardingSecret = strings.Repeat("0123456789abcdef", 2)

func TestSelectVelocityJavaImage(t *testing.T) {
	cases := []struct {
		ver, override string
		hasGeyser     bool
		want          string
	}{
		{"4.3.1", "", false, "eclipse-temurin:25-jre"},
		{"4.0.0", "", false, "eclipse-temurin:25-jre"},
		{"3.5.1", "", false, "eclipse-temurin:21-jre"},
		{"3.5.1", "", true, "eclipse-temurin:25-jre"},
		{"3.1.1", "", false, "eclipse-temurin:17-jre"},
		{"4.3.1", "21", false, "eclipse-temurin:21-jre"},
	}
	for _, tc := range cases {
		got := SelectVelocityJavaImage(tc.ver, tc.override, tc.hasGeyser)
		if got != tc.want {
			t.Errorf("SelectVelocityJavaImage(%q, %q, %v) = %q, want %q", tc.ver, tc.override, tc.hasGeyser, got, tc.want)
		}
	}
}

func TestVelocityDriverListResolveAndPrepare(t *testing.T) {
	jarBytes := []byte("velocity-jar-fixture")
	jarSum := fmt.Sprintf("%x", sha256.Sum256(jarBytes))

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/velocity":
			_, _ = w.Write([]byte(`{"versions":{"4.0.0":["4.3.1","4.3.2-SNAPSHOT"],"3.0.0":["3.5.1","3.4.0"]}}`))
		case "/projects/velocity/versions/4.3.1/builds":
			_, _ = fmt.Fprintf(w, `[{"id":45,"channel":"STABLE","downloads":{"server:default":{"name":"velocity-4.3.1-45.jar","url":"%s/dl/4.3.1","checksums":{"sha256":%q}}}}]`, srv.URL, jarSum)
		case "/projects/velocity/versions/3.5.1/builds":
			_, _ = fmt.Fprintf(w, `[{"id":615,"channel":"RECOMMENDED","downloads":{"server:default":{"name":"velocity-3.5.1-615.jar","url":"%s/dl/3.5.1","checksums":{"sha256":%q}}}}]`, srv.URL, jarSum)
		case "/dl/4.3.1", "/dl/3.5.1":
			_, _ = w.Write(jarBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origBase := paperAPIBase
	paperAPIBase = srv.URL
	t.Cleanup(func() { paperAPIBase = origBase })

	drv := NewVelocityDriver()
	vers, err := drv.ListVersions(context.Background(), "velocity")
	if err != nil {
		t.Fatal(err)
	}
	if len(vers) != 3 || vers[0].Version != "4.3.1" || vers[1].Version != "3.5.1" {
		t.Fatalf("unexpected Velocity versions: %+v", vers)
	}

	// Test Velocity 4.3.1 Prepare with proxy context and Geyser plugins pre-staged
	dataDir := t.TempDir()
	cpDir := filepath.Join(dataDir, crossplayDir)
	if err := os.MkdirAll(cpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cpDir, geyserVelocityJar), []byte("geyser"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cpDir, floodgateVelocityJar), []byte("floodgate"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cpDir, crossplayManifest), []byte(`{"Geyser":"2.12","Floodgate":"2.2.5"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := WithProxyContext(context.Background(), ProxyContext{
		Secret:      testForwardingSecret,
		NetworkName: "outpost-proxy-vel1",
		Routes: []ProxyRouteTarget{
			{Name: "lobby", Address: "outpost-1:25566", Domains: []string{"mc.example.test"}, IsDefault: true},
			{Name: "smp", Address: "outpost-2:25567", Domains: []string{"smp.mc.example.test"}},
			{Name: "cobbleverse", Address: "outpost-3:25568", Domains: []string{"cobbleverse.mc.example.test"}},
		},
	})
	velSrv := &models.Server{
		Game:       "velocity",
		Variant:    "velocity",
		Version:    "4.3.1",
		Port:       25565,
		GeyserPort: 19132,
		MemoryMB:   512,
		CPULimit:   1.0,
	}
	spec, err := drv.Prepare(ctx, velSrv, dataDir, dataDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Image != "eclipse-temurin:25-jre" || spec.NetworkName != "outpost-proxy-vel1" {
		t.Fatalf("unexpected container spec: %+v", spec)
	}
	if !slices.Contains(spec.Cmd, "-Dvelocity.max-known-packs=256") {
		t.Fatalf("expected -Dvelocity.max-known-packs=256 in cmd: %v", spec.Cmd)
	}
	if !slices.Contains(spec.Env, "GEYSER_BEDROCK_PORT=19132") ||
		!slices.Contains(spec.Env, "GEYSER_JAVA_PORT=25565") ||
		!slices.Contains(spec.Env, "GEYSER_JAVA_ADDRESS=auto") ||
		!slices.Contains(spec.Env, "GEYSER_JAVA_AUTH_TYPE=floodgate") ||
		!slices.Contains(spec.Env, "GEYSER_FORWARD_HOSTNAME=true") {
		t.Fatalf("unexpected Geyser env: %v", spec.Env)
	}

	tomlBytes, err := os.ReadFile(filepath.Join(dataDir, "velocity.toml"))
	if err != nil {
		t.Fatal(err)
	}
	tomlStr := string(tomlBytes)
	for _, want := range []string{
		`config-version = "2.9"`,
		`[ping-passthrough]`,
		`lobby = "outpost-1:25566"`,
		`smp = "outpost-2:25567"`,
		`cobbleverse = "outpost-3:25568"`,
		`try = ["lobby"]`,
		`"mc.example.test" = ["lobby"]`,
		`"smp.mc.example.test" = ["smp"]`,
		`read-timeout = 60000`,
	} {
		if !strings.Contains(tomlStr, want) {
			t.Fatalf("velocity.toml missing %q:\n%s", want, tomlStr)
		}
	}

	secretBytes, err := os.ReadFile(filepath.Join(dataDir, "forwarding.secret"))
	if err != nil || strings.TrimSpace(string(secretBytes)) != testForwardingSecret {
		t.Fatalf("unexpected forwarding.secret: %q %v", string(secretBytes), err)
	}
	// First boot leaves config.yml uncreated so Geyser generates its complete default file and reads GEYSER_* env vars.
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "Geyser-Velocity", "config.yml")); !os.IsNotExist(err) {
		t.Fatalf("expected Geyser-Velocity config.yml not to be pre-created before first boot")
	}

	// Verify Velocity 3.5.1 produces 3.x config format and Java 21 without Geyser
	v3Dir := t.TempDir()
	v3Srv := &models.Server{Game: "velocity", Variant: "velocity", Version: "3.5.1", Port: 25565, MemoryMB: 512, CPULimit: 1.0}
	v3Spec, err := drv.Prepare(context.Background(), v3Srv, v3Dir, v3Dir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if v3Spec.Image != "eclipse-temurin:21-jre" {
		t.Fatalf("expected Java 21 for Velocity 3.5.1 without Geyser, got %s", v3Spec.Image)
	}
	v3Toml, err := os.ReadFile(filepath.Join(v3Dir, "velocity.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v3Toml), `config-version = "2.7"`) || !strings.Contains(string(v3Toml), `ping-passthrough = "DISABLED"`) {
		t.Fatalf("expected Velocity 3.x toml format, got:\n%s", string(v3Toml))
	}
}

func TestConfigurePaperAndFabricProxyForwarding(t *testing.T) {
	paperDir := t.TempDir()
	paperGlobal := filepath.Join(paperDir, "config", "paper-global.yml")
	if err := os.MkdirAll(filepath.Dir(paperGlobal), 0o755); err != nil {
		t.Fatal(err)
	}
	initialPaper := `_version: 29
proxies:
  bungee-cord:
    online-mode: true
  proxy-protocol: false
  velocity:
    enabled: false
    online-mode: false
    secret: ''
spark:
  enabled: true
`
	if err := os.WriteFile(paperGlobal, []byte(initialPaper), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paperDir, "spigot.yml"), []byte("settings:\n  bungeecord: true\n  timeout-time: 60\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paperDir, "server.properties"), []byte("online-mode=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ConfigurePaperVelocityForwarding(paperDir, true, "mysecret123"); err != nil {
		t.Fatal(err)
	}
	gotPaperBytes, err := os.ReadFile(paperGlobal)
	if err != nil {
		t.Fatal(err)
	}
	gotPaper := string(gotPaperBytes)
	for _, want := range []string{"online-mode: true", "secret: 'mysecret123'", "enabled: true", "bungee-cord:", "spark:"} {
		if !strings.Contains(gotPaper, want) {
			t.Fatalf("paper-global.yml missing %q:\n%s", want, gotPaper)
		}
	}
	gotSpigot, _ := os.ReadFile(filepath.Join(paperDir, "spigot.yml"))
	if !strings.Contains(string(gotSpigot), "bungeecord: false") || !strings.Contains(string(gotSpigot), "timeout-time: 60") {
		t.Fatalf("unexpected spigot.yml:\n%s", string(gotSpigot))
	}

	if err := UnconfigureBackendProxy(paperDir, "paper"); err != nil {
		t.Fatal(err)
	}
	revertedPaper, _ := os.ReadFile(paperGlobal)
	if !strings.Contains(string(revertedPaper), "enabled: false") {
		t.Fatalf("expected velocity disabled after unconfigure:\n%s", string(revertedPaper))
	}
	props, _ := ParseKeyValueFile(filepath.Join(paperDir, "server.properties"))
	if props["online-mode"] != "true" {
		t.Fatalf("expected online-mode=true after unconfigure, got %+v", props)
	}

	// FabricProxy-Lite pre-installed jar + config generation & removal
	fabricDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fabricDir, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fabricDir, proxyDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fabricDir, "mods", fabricProxyJar), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fabricDir, proxyDir, fabricProxyJar), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fabricDir, "server.properties"), []byte("online-mode=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureFabricProxyLite(context.Background(), fabricDir, "1.21.1", "fabsecret", func(string) {}); err != nil {
		t.Fatal(err)
	}
	fpToml, err := os.ReadFile(filepath.Join(fabricDir, "config", "FabricProxy-Lite.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hackEarlySend = true", "hackMessageChain = true", `secret = "fabsecret"`} {
		if !strings.Contains(string(fpToml), want) {
			t.Fatalf("FabricProxy-Lite.toml missing %q:\n%s", want, string(fpToml))
		}
	}
	if err := UnconfigureBackendProxy(fabricDir, "fabric"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fabricDir, "mods", fabricProxyJar)); !os.IsNotExist(err) {
		t.Fatalf("expected managed FabricProxy-Lite.jar to be removed")
	}
}

func TestPatchYAMLPathNoDuplicateKeysAndInlineEmpty(t *testing.T) {
	initial := `_version: 29
proxies:
  bungee-cord:
    online-mode: true
  velocity:
    enabled: false
    online-mode: false
    secret: ''
spark:
  enabled: true
`
	got := patchYAMLPath(initial, []string{"proxies", "velocity"}, map[string]string{
		"enabled":     "true",
		"online-mode": "true",
		"secret":      "'sec-123'",
	})
	// Check key counts inside the proxies.velocity block (total counts in fixture: enabled appears under spark too)
	if count := strings.Count(got, "enabled: true"); count != 2 {
		t.Fatalf("expected 2 'enabled: true' lines (velocity + spark), got %d:\n%s", count, got)
	}
	if count := strings.Count(got, "enabled: false"); count != 0 {
		t.Fatalf("unexpected 'enabled: false' remaining:\n%s", got)
	}
	if count := strings.Count(got, "online-mode:"); count != 2 {
		t.Fatalf("expected 2 'online-mode:' lines (bungee-cord + velocity), got %d:\n%s", count, got)
	}
	if count := strings.Count(got, "secret:"); count != 1 {
		t.Fatalf("expected exactly 1 'secret:' line, got %d:\n%s", count, got)
	}

	// Idempotent across repeated ConfigurePaperVelocityForwarding calls
	paperDir := t.TempDir()
	paperPath := filepath.Join(paperDir, "config", "paper-global.yml")
	if err := os.MkdirAll(filepath.Dir(paperPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paperPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ConfigurePaperVelocityForwarding(paperDir, true, "sec-123"); err != nil {
		t.Fatal(err)
	}
	firstPass, err := os.ReadFile(paperPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ConfigurePaperVelocityForwarding(paperDir, true, "sec-123"); err != nil {
		t.Fatal(err)
	}
	secondPass, err := os.ReadFile(paperPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstPass) != string(secondPass) {
		t.Fatalf("ConfigurePaperVelocityForwarding not idempotent:\nfirst:\n%s\nsecond:\n%s", firstPass, secondPass)
	}

	// Inline empty mapping velocity: {} expands cleanly without duplicate keys
	inlineEmpty := "proxies:\n  velocity: {}\nspark:\n  enabled: true\n"
	expanded := patchYAMLPath(inlineEmpty, []string{"proxies", "velocity"}, map[string]string{
		"enabled":     "true",
		"online-mode": "true",
		"secret":      "'inline-sec'",
	})
	if strings.Contains(expanded, "{}") {
		t.Fatalf("expected inline {} to be expanded:\n%s", expanded)
	}
	for _, want := range []string{"  velocity:\n", "    enabled: true", "    online-mode: true", "    secret: 'inline-sec'"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("missing %q after expanding inline {}:\n%s", want, expanded)
		}
	}
	if count := strings.Count(expanded, "secret:"); count != 1 {
		t.Fatalf("expected 1 secret line, got %d:\n%s", count, expanded)
	}
}

func TestVelocityTomlRoundTripHaproxyAndTryList(t *testing.T) {
	dir := t.TempDir()
	drv := NewVelocityDriver()
	if err := drv.WriteConfig(dir, map[string]string{
		"haproxy-protocol": "true",
		"read-timeout":     "90000",
		"max-known-packs":  "512",
		"forward-hostname": "false",
	}); err != nil {
		t.Fatal(err)
	}
	readBack, err := drv.ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if readBack["haproxy-protocol"] != "true" {
		t.Fatalf("expected haproxy-protocol=true after ReadConfig, got %q", readBack["haproxy-protocol"])
	}
	if readBack["read-timeout"] != "90000" {
		t.Fatalf("expected read-timeout=90000 after ReadConfig, got %q", readBack["read-timeout"])
	}

	// Prepare with routes and verify haproxy-protocol stays true and try contains only default routes
	seedJar := filepath.Join(dir, "server.jar")
	if err := os.WriteFile(seedJar, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuildMarker(filepath.Join(dir, ".outpost-build.json"), "velocity-4.3.1-45")
	ctx := WithProxyContext(context.Background(), ProxyContext{
		Secret: testForwardingSecret,
		Routes: []ProxyRouteTarget{
			{Name: "lobby", Address: "outpost-1:25566", IsDefault: true},
			{Name: "smp", Address: "outpost-2:25567"},
			{Name: "cobbleverse", Address: "outpost-3:25568"},
		},
	})
	velSrv := &models.Server{
		Game: "velocity", Variant: "velocity", Version: "4.3.1",
		InstalledBuild: "velocity-4.3.1-45", Port: 25565, MemoryMB: 512, CPULimit: 1,
	}
	if _, err := drv.Prepare(ctx, velSrv, dir, dir, nil, func(string) {}); err != nil {
		t.Fatal(err)
	}
	tomlBytes, err := os.ReadFile(filepath.Join(dir, "velocity.toml"))
	if err != nil {
		t.Fatal(err)
	}
	tomlStr := string(tomlBytes)
	if !strings.Contains(tomlStr, "haproxy-protocol = true") {
		t.Fatalf("expected haproxy-protocol = true preserved in Prepare:\n%s", tomlStr)
	}
	if !strings.Contains(tomlStr, `try = ["lobby"]`) {
		t.Fatalf("expected try = [\"lobby\"] only (excluding cobbleverse/smp):\n%s", tomlStr)
	}

	// UpdateVelocityPort updates bind port while preserving routes
	if err := UpdateVelocityPort(dir, 25577); err != nil {
		t.Fatal(err)
	}
	afterPort, err := os.ReadFile(filepath.Join(dir, "velocity.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterPort), `bind = "0.0.0.0:25577"`) {
		t.Fatalf("expected updated bind port in velocity.toml:\n%s", string(afterPort))
	}
	if !strings.Contains(string(afterPort), `try = ["lobby"]`) || !strings.Contains(string(afterPort), `haproxy-protocol = true`) {
		t.Fatalf("UpdateVelocityPort lost routes or haproxy-protocol:\n%s", string(afterPort))
	}
}

func TestWriteGeyserVelocityConfigModernAndLegacy(t *testing.T) {
	// Missing config.yml -> no-op
	emptyDir := t.TempDir()
	if err := WriteGeyserVelocityConfig(emptyDir, 19132, 25565, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(emptyDir, "plugins", "Geyser-Velocity", "config.yml")); !os.IsNotExist(err) {
		t.Fatalf("expected no-op when config.yml does not exist")
	}

	// Modern config.yml (java: + top-level forward-hostname)
	modernDir := t.TempDir()
	modernPath := filepath.Join(modernDir, "plugins", "Geyser-Velocity", "config.yml")
	if err := os.MkdirAll(filepath.Dir(modernPath), 0o755); err != nil {
		t.Fatal(err)
	}
	modernCfg := `bedrock:
  address: 0.0.0.0
  port: 19132
  transport: raknet
java:
  address: 127.0.0.1
  port: 25565
  auth-type: online
forward-hostname: false
config-version: 5
`
	if err := os.WriteFile(modernPath, []byte(modernCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteGeyserVelocityConfig(modernDir, 19140, 25577, true); err != nil {
		t.Fatal(err)
	}
	gotModern, _ := os.ReadFile(modernPath)
	modernStr := string(gotModern)
	for _, want := range []string{
		"port: 19140",
		"transport: nethernet",
		"address: auto",
		"port: 25577",
		"auth-type: floodgate",
		"forward-hostname: true",
		"config-version: 5",
	} {
		if !strings.Contains(modernStr, want) {
			t.Fatalf("modern Geyser config missing %q:\n%s", want, modernStr)
		}
	}
	if strings.Contains(modernStr, "\nremote:\n") {
		t.Fatalf("did not expect remote: section in modern Geyser config:\n%s", modernStr)
	}

	// Legacy config.yml (remote:)
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "plugins", "Geyser-Velocity", "config.yml")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyCfg := `bedrock:
  address: 0.0.0.0
  port: 19132
remote:
  address: 127.0.0.1
  port: 25565
  auth-type: online
  forward-hostname: false
`
	if err := os.WriteFile(legacyPath, []byte(legacyCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteGeyserVelocityConfig(legacyDir, 19155, 25588, true); err != nil {
		t.Fatal(err)
	}
	gotLegacy, _ := os.ReadFile(legacyPath)
	legacyStr := string(gotLegacy)
	for _, want := range []string{
		"port: 19155",
		"port: 25588",
		"auth-type: floodgate",
		"forward-hostname: true",
	} {
		if !strings.Contains(legacyStr, want) {
			t.Fatalf("legacy Geyser config missing %q:\n%s", want, legacyStr)
		}
	}
}

func TestProxyHelpersRejectSymlinkTraversal(t *testing.T) {
	outside := t.TempDir()
	outsideSecret := filepath.Join(outside, "key.pem")
	if err := os.WriteFile(outsideSecret, []byte("SECRET-OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. SyncFloodgateKey & HasFloodgateKey reject symlinked plugins/floodgate dir
	proxyDirSymlink := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proxyDirSymlink, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(proxyDirSymlink, "plugins", "floodgate")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if HasFloodgateKey(proxyDirSymlink) {
		t.Fatalf("HasFloodgateKey should reject symlinked parent directory")
	}
	backendDest := t.TempDir()
	if _, err := SyncFloodgateKey(proxyDirSymlink, backendDest); err == nil {
		t.Fatalf("SyncFloodgateKey should fail when proxy plugins/floodgate is a symlink")
	}

	// Valid source key, symlinked destination plugins/floodgate
	proxyValid := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proxyValid, "plugins", "floodgate"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proxyValid, "plugins", "floodgate", "key.pem"), []byte("VALID-KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	backendSymlink := t.TempDir()
	if err := os.MkdirAll(filepath.Join(backendSymlink, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	outsideWriteTarget := t.TempDir()
	if err := os.Symlink(outsideWriteTarget, filepath.Join(backendSymlink, "plugins", "floodgate")); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncFloodgateKey(proxyValid, backendSymlink); err == nil {
		t.Fatalf("SyncFloodgateKey should refuse writing through symlinked destination dir")
	}
	if _, err := os.Stat(filepath.Join(outsideWriteTarget, "key.pem")); !os.IsNotExist(err) {
		t.Fatalf("SyncFloodgateKey wrote outside backend dir!")
	}

	// 2. ConfigurePaperVelocityForwarding rejects symlinked config dir
	paperSym := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(paperSym, "config")); err != nil {
		t.Fatal(err)
	}
	if err := ConfigurePaperVelocityForwarding(paperSym, true, "sec"); err == nil {
		t.Fatalf("ConfigurePaperVelocityForwarding should reject symlinked config dir")
	}

	// 3. EnsureFabricProxyLite rejects symlinked config or mods dir
	fabSym := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(fabSym, "mods")); err != nil {
		t.Fatal(err)
	}
	if err := EnsureFabricProxyLite(context.Background(), fabSym, "1.21.1", "sec", nil); err == nil {
		t.Fatalf("EnsureFabricProxyLite should reject symlinked mods dir")
	}

	// 4. WriteGeyserVelocityConfig rejects symlinked plugins/Geyser-Velocity
	geyserSym := t.TempDir()
	if err := os.MkdirAll(filepath.Join(geyserSym, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(geyserSym, "plugins", "Geyser-Velocity")); err != nil {
		t.Fatal(err)
	}
	if err := WriteGeyserVelocityConfig(geyserSym, 19132, 25565, true); err == nil {
		t.Fatalf("WriteGeyserVelocityConfig should reject symlinked Geyser-Velocity dir")
	}

	// 5. VelocityDriver.Prepare rejects symlinked forwarding.secret
	velSym := t.TempDir()
	if err := os.Symlink(outsideSecret, filepath.Join(velSym, "forwarding.secret")); err != nil {
		t.Fatal(err)
	}
	velSrv := &models.Server{Game: "velocity", Variant: "velocity", Version: "4.3.1", Port: 25565, MemoryMB: 512, CPULimit: 1}
	if _, err := NewVelocityDriver().Prepare(context.Background(), velSrv, velSym, velSym, nil, func(string) {}); err == nil {
		t.Fatalf("VelocityDriver.Prepare should reject symlinked forwarding.secret")
	}
}

func TestWriteVelocityTomlRejectsReservedRouteName(t *testing.T) {
	dir := t.TempDir()
	pc := &ProxyContext{Routes: []ProxyRouteTarget{
		{Name: "lobby", Address: "outpost-a:25601", IsDefault: true},
		{Name: "try", Address: "10.0.0.5:25565"},
	}}
	err := writeVelocityToml(dir, "velocity.toml", "3.5.1", 25577, map[string]string{}, pc)
	if err == nil || !strings.Contains(err.Error(), `"try"`) {
		t.Fatalf("expected a clear error for route named try, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "velocity.toml")); !os.IsNotExist(statErr) {
		t.Fatalf("velocity.toml should not be written, stat err = %v", statErr)
	}
}

func TestWriteVelocityTomlKeepsUnmanagedEdits(t *testing.T) {
	dir := t.TempDir()
	pc := &ProxyContext{Routes: []ProxyRouteTarget{{Name: "lobby", Address: "outpost-a:25601", IsDefault: true}}}
	if err := writeVelocityToml(dir, "velocity.toml", "3.5.1", 25577, map[string]string{}, pc); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "velocity.toml")
	b, _ := os.ReadFile(path)
	edited := strings.Replace(string(b), "kick-existing-players = false", "kick-existing-players = true", 1)
	edited = strings.Replace(edited, "login-ratelimit = 3000", "login-ratelimit = 1500", 1)
	edited = strings.Replace(edited, "online-mode = true", "online-mode = false", 1)
	edited += "\n[query]\nenabled = true\nport = 25577\nmap = \"Velocity\"\n\n[metrics]\nenabled = false\n"
	edited = strings.Replace(edited, "[advanced]\n", "[advanced]\ncustom-flag = \"kept\"\n", 1)
	edited = "sample-players-in-ping = true\n" + edited
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeVelocityToml(dir, "velocity.toml", "3.5.1", 25577, map[string]string{"online-mode": "true"}, pc); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	got := string(out)
	for _, want := range []string{
		"kick-existing-players = true",
		"login-ratelimit = 1500",
		"sample-players-in-ping = true",
		`custom-flag = "kept"`,
		"[query]\nenabled = true\nport = 25577\nmap = \"Velocity\"\n",
		"[metrics]\nenabled = false\n",
		"online-mode = true",
		`player-info-forwarding-mode = "modern"`,
		`try = ["lobby"]`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q after rewrite:\n%s", want, got)
		}
	}
	if strings.Count(got, "\nkick-existing-players =") != 1 || strings.Count(got, "\n[query]") != 1 || strings.Count(got, "\nonline-mode =") != 1 {
		t.Fatalf("duplicated keys after rewrite:\n%s", got)
	}
}

func TestVelocityVersionFloor(t *testing.T) {
	for v, ok := range map[string]bool{"": true, "latest": true, "3.3.0": true, "3.5.1": true, "4.3.1": true, "3.1.1": false, "1.1.9": false} {
		if err := ValidateVelocityVersion(v); (err == nil) != ok {
			t.Errorf("ValidateVelocityVersion(%q) = %v, want ok=%v", v, err, ok)
		}
	}
}

// TestWriteVelocityTomlAfterVelocityMigration feeds back the file Velocity 3.5
// writes after loading Outpost's config: it bumps config-version, adds
// [packet-limiter] with comments, and stores an empty [forced-hosts] table as an
// inline top-level key. A rewrite must not define forced-hosts twice.
func TestWriteVelocityTomlAfterVelocityMigration(t *testing.T) {
	dir := t.TempDir()
	migrated := "# Managed by Gaksch Outpost. header\n" +
		"config-version = \"2.8\"\nbind = \"0.0.0.0:25877\"\nmotd = \"&#09add3;A Gaksch Outpost Velocity Network\"\n" +
		"online-mode = true\nannounce-forge = false\nforced-hosts = {}\n\n" +
		"[servers]\n\tlobby = \"outpost-a:25871\"\n\ttry = [\"lobby\"]\n\n" +
		"[advanced]\n\tread-timeout = 60000\n\tlogin-ratelimit = 3000\n\n" +
		"[packet-limiter]\n\t#Size of the moving time window.\n\tinterval = 7\n\t#-1 disables this check.\n\tpackets-per-second = -1\n"
	if err := os.WriteFile(filepath.Join(dir, "velocity.toml"), []byte(migrated), 0o644); err != nil {
		t.Fatal(err)
	}
	pc := &ProxyContext{Routes: []ProxyRouteTarget{{Name: "lobby", Address: "outpost-a:25871", IsDefault: true}}}
	var first string
	for i := 0; i < 2; i++ {
		if err := writeVelocityToml(dir, "velocity.toml", "3.5.1", 25877, map[string]string{}, pc); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "velocity.toml"))
		got := string(b)
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("rewrite is not stable:\n--- first\n%s\n--- second\n%s", first, got)
		}
		if strings.Count(got, "\nforced-hosts =") != 0 || strings.Count(got, "\n[forced-hosts]\n") != 1 {
			t.Fatalf("forced-hosts defined twice:\n%s", got)
		}
		for _, want := range []string{
			`config-version = "2.8"`,
			`motd = "<#09add3>A Gaksch Outpost Velocity Network"`,
			"[packet-limiter]\n#Size of the moving time window.\ninterval = 7\n#-1 disables this check.\npackets-per-second = -1\n",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q:\n%s", want, got)
			}
		}
		if strings.Count(got, "# Managed by Gaksch Outpost") != 1 {
			t.Fatalf("header repeated:\n%s", got)
		}
	}
	// A 3.x proxy never keeps a 4.x-only config-version.
	_ = os.WriteFile(filepath.Join(dir, "velocity.toml"), []byte("config-version = \"2.9\"\n"), 0o644)
	if err := writeVelocityToml(dir, "velocity.toml", "3.5.1", 25877, map[string]string{}, pc); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "velocity.toml")); !strings.Contains(string(b), `config-version = "2.7"`) {
		t.Fatalf("3.x proxy kept 2.9:\n%s", b)
	}
}
