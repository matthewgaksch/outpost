package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/models"
)

func seedPrebuiltJar(t *testing.T, panel *Server, serverID, buildID string) {
	t.Helper()
	dataDir := panel.cfg.ServerDataDir(serverID)
	if err := panel.db.UpdateServerBuilds(serverID, buildID, buildID); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "server.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]string{"build_id": buildID})
	if err := os.WriteFile(filepath.Join(dataDir, ".outpost-build.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVelocityProxyEndToEndFlow(t *testing.T) {
	panel, client, base := newTestAPI(t)

	// 1. Setup admin and create non-admin user
	resp, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup = %d", resp.StatusCode)
	}
	adminToken := session["token"].(string)

	resp, _ = doJSONReq(t, client, "POST", base+"/api/users", adminToken, map[string]string{
		"username": "moduser", "email": "mod@example.test", "password": "fixture-password", "role": "user",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create user = %d", resp.StatusCode)
	}

	resp, modLogin := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login": "moduser", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login mod = %d", resp.StatusCode)
	}
	modToken := modLogin["token"].(string)

	// 2. Create Velocity proxy (without EULA) + Paper Lobby + Paper SMP + Fabric Cobbleverse
	resp, velRes := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "Network Proxy", "game": "velocity", "variant": "velocity", "version": "4.3.1",
		"port": 25565, "memory_mb": 512, "cpu_limit": 1.0, "restart_policy": "on-failure", "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create velocity = %d: %v", resp.StatusCode, velRes)
	}
	velID := velRes["id"].(string)

	// Grant non-admin settings perm on proxy to verify route mutation remains admin-only
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/subusers", adminToken, map[string]any{
		"login": "moduser", "permissions": []string{"settings", "console.read"},
	})
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("add subuser = %d", resp.StatusCode)
	}

	resp, lobbyRes := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "Lobby", "game": "minecraft-java", "variant": "paper", "version": "1.21.1",
		"port": 25566, "memory_mb": 1024, "cpu_limit": 1.0, "accept_eula": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create lobby = %d: %v", resp.StatusCode, lobbyRes)
	}
	lobbyID := lobbyRes["id"].(string)

	resp, smpRes := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "SMP", "game": "minecraft-java", "variant": "paper", "version": "26.3",
		"port": 25567, "memory_mb": 3072, "cpu_limit": 2.0, "accept_eula": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create smp = %d: %v", resp.StatusCode, smpRes)
	}
	smpID := smpRes["id"].(string)

	resp, cobbleRes := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "Cobbleverse", "game": "minecraft-java", "variant": "fabric", "version": "1.21.1",
		"port": 25568, "memory_mb": 4096, "memory_overhead_mb": 1024, "cpu_limit": 2.0, "accept_eula": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create cobbleverse = %d: %v", resp.StatusCode, cobbleRes)
	}
	cobbleID := cobbleRes["id"].(string)

	writeKey := createTestAPIKey(t, client, base, adminToken, "write")
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", writeKey, map[string]any{"name": "blocked", "backend_server_id": lobbyID})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("write key proxy route: %d", resp.StatusCode)
	}

	// 3. Non-admin cannot add proxy routes (403) and cannot enumerate unlinked servers on GET /proxy/network
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", modToken, map[string]any{
		"name": "lobby", "backend_server_id": lobbyID, "domains": []string{"mc.example.test"}, "is_default": true,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin adding route, got %d", resp.StatusCode)
	}
	resp, modNet := doJSONReq(t, client, "GET", base+"/api/servers/"+velID+"/proxy/network", modToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("non-admin GET proxy/network = %d: %v", resp.StatusCode, modNet)
	}
	if elig, ok := modNet["eligible_backends"].([]any); !ok || len(elig) != 0 {
		t.Fatalf("expected empty eligible_backends for non-admin sub-user, got %v", modNet["eligible_backends"])
	}

	// 4. Link Lobby, SMP, Cobbleverse, and an external route
	for _, tc := range []struct {
		name, bid, addr string
		domains         []string
		def             bool
	}{
		{"lobby", lobbyID, "", []string{"mc.example.test"}, true},
		{"smp", smpID, "", []string{"smp.mc.example.test"}, false},
		{"cobbleverse", cobbleID, "", []string{"cobbleverse.mc.example.test"}, false},
		{"event", "", "192.0.2.10:25569", []string{"event.mc.example.test"}, false},
	} {
		body := map[string]any{"name": tc.name, "domains": tc.domains, "is_default": tc.def}
		if tc.bid != "" {
			body["backend_server_id"] = tc.bid
		} else {
			body["target_address"] = tc.addr
		}
		resp, rData := doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", adminToken, body)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add route %s = %d: %v", tc.name, resp.StatusCode, rData)
		}
	}

	// Duplicate domain across routes must be rejected
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", adminToken, map[string]any{
		"name": "dup", "target_address": "192.0.2.11:25570", "domains": []string{"smp.mc.example.test"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected duplicate domain to fail with 400, got %d", resp.StatusCode)
	}

	// Standalone crossplay cannot be enabled on a proxied backend (HTTP 409 and DB-level rejection)
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+smpID+"/crossplay/enable", adminToken, map[string]any{
		"acknowledge_content_warning": true,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 enabling standalone Geyser on proxied backend, got %d", resp.StatusCode)
	}
	if smpRow, err := panel.db.GetServer(smpID); err != nil {
		t.Fatal(err)
	} else if err := panel.db.EnableCrossplay(smpRow, models.PortAllocation{Port: 19144, Protocol: "both", Label: "Bedrock (Geyser)"}); err != db.ErrNotFound {
		t.Fatalf("expected db.ErrNotFound enabling crossplay on proxied backend, got %v", err)
	}

	// Proxied backend config forces online-mode=false and hides online-mode from schema
	resp, cfgGet := doJSONReq(t, client, "GET", base+"/api/servers/"+smpID+"/config", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get config = %d", resp.StatusCode)
	}
	for _, rawField := range cfgGet["schema"].([]any) {
		if rawField.(map[string]any)["key"] == "online-mode" {
			t.Fatalf("online-mode should be hidden for proxied backend")
		}
	}
	resp, cfgPut := doJSONReq(t, client, "PUT", base+"/api/servers/"+smpID+"/config", adminToken, map[string]any{
		"values": map[string]string{"online-mode": "true", "motd": "SMP Behind Velocity"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put config = %d", resp.StatusCode)
	}
	if cfgPut["values"].(map[string]any)["online-mode"] != "false" {
		t.Fatalf("expected online-mode forced to false on proxied backend, got %v", cfgPut["values"])
	}

	// 5. Enable Bedrock cross-play on the Velocity proxy (allocated offline so CI has no external HTTP dependency)
	velSrv, err := panel.db.GetServer(velID)
	if err != nil {
		t.Fatal(err)
	}
	if err := panel.db.EnableCrossplay(velSrv, models.PortAllocation{Port: 19132, Protocol: "both", Label: "Bedrock (Geyser)"}); err != nil {
		t.Fatal(err)
	}

	// Pre-seed jars + staged crossplay + Floodgate key.pem so Start runs 100% offline with MockEngine
	velData := panel.cfg.ServerDataDir(velID)
	seedPrebuiltJar(t, panel, velID, "velocity-4.3.1-45")
	_ = os.MkdirAll(filepath.Join(velData, ".outpost-crossplay"), 0o755)
	_ = os.WriteFile(filepath.Join(velData, ".outpost-crossplay", "Geyser-Velocity.jar"), []byte("gv"), 0o644)
	_ = os.WriteFile(filepath.Join(velData, ".outpost-crossplay", "floodgate-velocity.jar"), []byte("fv"), 0o644)
	_ = os.WriteFile(filepath.Join(velData, ".outpost-crossplay", "versions.json"), []byte(`{"Geyser":"g1","Floodgate":"f1"}`), 0o644)
	_ = os.MkdirAll(filepath.Join(velData, "plugins", "floodgate"), 0o755)
	_ = os.WriteFile(filepath.Join(velData, "plugins", "floodgate", "key.pem"), []byte("KEYDATA"), 0o600)

	smpData := panel.cfg.ServerDataDir(smpID)
	seedPrebuiltJar(t, panel, smpID, "paper-26.3-1")
	_ = os.MkdirAll(filepath.Join(smpData, ".outpost-crossplay"), 0o755)
	_ = os.WriteFile(filepath.Join(smpData, ".outpost-crossplay", "floodgate-spigot.jar"), []byte("fs"), 0o644)

	cobbleData := panel.cfg.ServerDataDir(cobbleID)
	seedPrebuiltJar(t, panel, cobbleID, "fabric-1.21.1-0.16.0-1.0.2")
	_ = os.MkdirAll(filepath.Join(cobbleData, "mods"), 0o755)
	_ = os.WriteFile(filepath.Join(cobbleData, "mods", "FabricProxy-Lite.jar"), []byte("fp"), 0o644)

	// 6. Sync Floodgate key via API
	resp, syncRes := doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/sync-floodgate", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sync floodgate = %d: %v", resp.StatusCode, syncRes)
	}
	if gotKey, err := os.ReadFile(filepath.Join(smpData, "plugins", "floodgate", "key.pem")); err != nil || string(gotKey) != "KEYDATA" {
		t.Fatalf("expected synced key.pem on SMP, got %q %v", string(gotKey), err)
	}

	// 7. Start Velocity, SMP, and Cobbleverse synchronously via runtime and inspect MockEngine containers
	for _, id := range []string{velID, smpID, cobbleID} {
		s, err := panel.db.GetServer(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := panel.runtime.Start(t.Context(), s); err != nil {
			t.Fatalf("start %s: %v", s.Name, err)
		}
	}

	mock := panel.runtime.Engine().(*docker.MockEngine)
	velSnap, _ := panel.db.GetServer(velID)
	byName := map[string]*docker.MockContainer{}
	for _, c := range mock.Containers {
		byName[c.Name] = c
	}
	// Each backend gets a private network shared only with the proxy, so
	// backends cannot reach each other with the shared forwarding secret.
	backendNets := map[string]string{}
	for _, id := range []string{lobbyID, smpID, cobbleID} {
		b, _ := panel.db.GetServer(id)
		backendNets[id] = "outpost-proxy-" + velSnap.ShortID + "-" + b.ShortID
	}
	for _, id := range []string{smpID, cobbleID} {
		c := byName["outpost-"+id]
		if c == nil || c.Spec.NetworkName != backendNets[id] || len(c.Spec.ExtraNetworks) != 0 {
			t.Fatalf("expected container outpost-%s only on network %s, got %+v", id, backendNets[id], c)
		}
		if !mock.Networks[backendNets[id]] {
			t.Fatalf("expected network %s to be created", backendNets[id])
		}
	}
	if backendNets[smpID] == backendNets[cobbleID] {
		t.Fatal("backends share a network")
	}
	velCont := byName["outpost-"+velID]
	proxyNets := append([]string{velCont.Spec.NetworkName}, velCont.Spec.ExtraNetworks...)
	for _, id := range []string{lobbyID, smpID, cobbleID} {
		if !slices.Contains(proxyNets, backendNets[id]) {
			t.Fatalf("proxy not on %s: %v", backendNets[id], proxyNets)
		}
	}
	if smpCont := byName["outpost-"+smpID]; smpCont.Spec.BindAddress != "127.0.0.1" {
		t.Fatalf("expected SMP BindAddress 127.0.0.1, got %q", smpCont.Spec.BindAddress)
	}
	if cobbleCont := byName["outpost-"+cobbleID]; cobbleCont.Spec.MemoryOverheadMB != 1024 {
		t.Fatalf("expected Cobbleverse MemoryOverheadMB 1024, got %d", cobbleCont.Spec.MemoryOverheadMB)
	}

	// Verify velocity.toml contains all 4 routes and forced-hosts
	velToml, _ := os.ReadFile(filepath.Join(velData, "velocity.toml"))
	for _, want := range []string{
		"outpost-" + lobbyID + ":25566",
		"outpost-" + smpID + ":25567",
		"outpost-" + cobbleID + ":25568",
		"192.0.2.10:25569",
		`"cobbleverse.mc.example.test" = ["cobbleverse"]`,
	} {
		if !strings.Contains(string(velToml), want) {
			t.Fatalf("velocity.toml missing %q:\n%s", want, string(velToml))
		}
	}

	// Stop containers cleanly before deleting proxy (use fresh DB snapshots to avoid pointer sharing with readAttach)
	for _, id := range []string{velID, smpID, cobbleID} {
		s, err := panel.db.GetServer(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := panel.runtime.Stop(t.Context(), s); err != nil {
			t.Fatalf("stop %s: %v", s.Name, err)
		}
	}
	time.Sleep(50 * time.Millisecond)

	// Updating Velocity port via PUT /api/servers/{id} immediately updates velocity.toml bind address
	resp, putVel := doJSONReq(t, client, "PUT", base+"/api/servers/"+velID, adminToken, map[string]any{
		"port": 25575,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update velocity port = %d: %v", resp.StatusCode, putVel)
	}
	velTomlAfterPort, _ := os.ReadFile(filepath.Join(velData, "velocity.toml"))
	if !strings.Contains(string(velTomlAfterPort), `bind = "0.0.0.0:25575"`) {
		t.Fatalf("expected bind updated to 25575 in velocity.toml:\n%s", string(velTomlAfterPort))
	}

	// 8. Deleting Velocity proxy unlinks backends, reverts Paper velocity forwarding, and removes Docker bridge network
	resp, _ = doJSONReq(t, client, "DELETE", base+"/api/servers/"+velID, adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete proxy = %d", resp.StatusCode)
	}
	for _, n := range backendNets {
		if mock.Networks[n] {
			t.Fatalf("expected Docker network %s to be removed on Velocity delete", n)
		}
	}
	smpAfter, err := panel.db.GetServer(smpID)
	if err != nil {
		t.Fatal(err)
	}
	if smpAfter.ProxyID != "" || smpAfter.BindLoopback {
		t.Fatalf("expected SMP unlinked after proxy delete, got %+v", smpAfter)
	}
	paperGlobalAfter, _ := os.ReadFile(filepath.Join(smpData, "config", "paper-global.yml"))
	if !strings.Contains(string(paperGlobalAfter), "enabled: false") {
		t.Fatalf("expected Paper velocity forwarding disabled after proxy delete:\n%s", string(paperGlobalAfter))
	}
}
