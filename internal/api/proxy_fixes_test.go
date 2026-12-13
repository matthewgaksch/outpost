package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVelocityRouteNameTryRejected guards against a route named "try": Velocity
// uses that key for its fallback list, so the generated velocity.toml would
// define it twice and the proxy would refuse to start.
func TestVelocityRouteNameTryRejected(t *testing.T) {
	_, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)
	velID := createTestServer(t, client, base, token, map[string]any{
		"name": "Proxy", "game": "velocity", "variant": "velocity", "version": "3.5.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "start_now": false,
	})

	resp, body := doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", token, map[string]any{
		"name": "try", "target_address": "10.0.0.5:25565",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create route named try = %d %v, want 400", resp.StatusCode, body)
	}

	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", token, map[string]any{
		"name": "hub", "target_address": "10.0.0.5:25565",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create route hub = %d %v", resp.StatusCode, body)
	}
	routeID := body["id"].(string)
	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+velID+"/proxy/routes/"+routeID, token, map[string]any{
		"name": "TRY",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("rename route to TRY = %d %v, want 400", resp.StatusCode, body)
	}
}

// TestVelocityProxyCannotBindLoopback keeps the proxy reachable: it is the
// players' entry point, so 127.0.0.1 would lock everyone out.
func TestVelocityProxyCannotBindLoopback(t *testing.T) {
	_, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)

	resp, body := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Proxy", "game": "velocity", "variant": "velocity", "version": "3.5.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "bind_loopback": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create loopback proxy = %d %v, want 400", resp.StatusCode, body)
	}

	velID := createTestServer(t, client, base, token, map[string]any{
		"name": "Proxy", "game": "velocity", "variant": "velocity", "version": "3.5.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "start_now": false,
	})
	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+velID, token, map[string]any{"bind_loopback": true})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("update proxy to loopback = %d %v, want 400", resp.StatusCode, body)
	}
	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+velID, token, map[string]any{"bind_loopback": false})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update proxy with loopback off = %d %v", resp.StatusCode, body)
	}

	// A backend may still bind to loopback.
	lobbyID := createTestServer(t, client, base, token, map[string]any{
		"name": "Lobby", "game": "minecraft-java", "variant": "paper", "version": "1.21.4",
		"port": 25601, "memory_mb": 1024, "cpu_limit": 1.0, "accept_eula": true, "start_now": false,
	})
	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+lobbyID, token, map[string]any{"bind_loopback": true})
	if resp.StatusCode != http.StatusOK || body["bind_loopback"] != true {
		t.Fatalf("update backend to loopback = %d %v", resp.StatusCode, body)
	}
}

// TestProxyRestartReminderPersists checks that route changes leave a stored
// "restart needed" reminder on the proxy and the linked backend, and that a
// successful start of the proxy clears only the proxy's reminder.
func TestProxyRestartReminderPersists(t *testing.T) {
	panel, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)
	velID := createTestServer(t, client, base, token, map[string]any{
		"name": "Proxy", "game": "velocity", "variant": "velocity", "version": "3.5.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "start_now": false,
	})
	lobbyID := createTestServer(t, client, base, token, map[string]any{
		"name": "Lobby", "game": "minecraft-java", "variant": "paper", "version": "1.21.4",
		"port": 25601, "memory_mb": 1024, "cpu_limit": 1.0, "accept_eula": true, "start_now": false,
	})

	if reason := serverRestartReason(t, client, base, token, velID); reason != "" {
		t.Fatalf("new proxy already needs restart: %q", reason)
	}

	resp, body := doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", token, map[string]any{
		"name": "lobby", "backend_server_id": lobbyID, "is_default": true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add route = %d %v", resp.StatusCode, body)
	}

	if reason := serverRestartReason(t, client, base, token, velID); !strings.Contains(reason, "routes changed") {
		t.Fatalf("proxy restart reason = %q", reason)
	}
	if reason := serverRestartReason(t, client, base, token, lobbyID); !strings.Contains(reason, "Linked to Velocity proxy Proxy") {
		t.Fatalf("backend restart reason = %q", reason)
	}

	resp, network := doJSONReq(t, client, "GET", base+"/api/servers/"+velID+"/proxy/network", token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get network = %d", resp.StatusCode)
	}
	if network["restart_reason"] == "" || network["restart_reason"] == nil {
		t.Fatalf("network view lacks proxy restart reason: %v", network)
	}
	routes := network["routes"].([]any)
	if len(routes) != 1 || routes[0].(map[string]any)["backend_restart_reason"] == nil {
		t.Fatalf("network view lacks backend restart reason: %v", routes)
	}

	// Start the proxy offline against the mock engine: its reminder clears,
	// the backend's stays until the backend itself restarts.
	velData := panel.cfg.ServerDataDir(velID)
	seedPrebuiltJar(t, velData, "velocity-3.5.1-1")
	if err := panel.db.UpdateServerBuilds(velID, "velocity-3.5.1-1", "velocity-3.5.1-1"); err != nil {
		t.Fatal(err)
	}
	vel, err := panel.db.GetServer(velID)
	if err != nil {
		t.Fatal(err)
	}
	if err := panel.runtime.Start(t.Context(), vel); err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	toml, err := os.ReadFile(filepath.Join(velData, "velocity.toml"))
	if err != nil || !strings.Contains(string(toml), `try = ["lobby"]`) {
		t.Fatalf("velocity.toml not regenerated with the route: %v\n%s", err, toml)
	}
	if reason := serverRestartReason(t, client, base, token, velID); reason != "" {
		t.Fatalf("proxy still needs restart after starting: %q", reason)
	}
	if reason := serverRestartReason(t, client, base, token, lobbyID); reason == "" {
		t.Fatal("backend reminder cleared by the proxy's start")
	}
}

func setupAdminToken(t *testing.T, client *http.Client, base string) string {
	t.Helper()
	resp, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup = %d", resp.StatusCode)
	}
	return session["token"].(string)
}

func createTestServer(t *testing.T, client *http.Client, base, token string, body map[string]any) string {
	t.Helper()
	resp, res := doJSONReq(t, client, "POST", base+"/api/servers", token, body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create %v = %d: %v", body["name"], resp.StatusCode, res)
	}
	return res["id"].(string)
}

func serverRestartReason(t *testing.T, client *http.Client, base, token, id string) string {
	t.Helper()
	resp, res := doJSONReq(t, client, "GET", base+"/api/servers/"+id, token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get server = %d", resp.StatusCode)
	}
	reason, _ := res["restart_reason"].(string)
	return reason
}

func TestProxyRouteReorder(t *testing.T) {
	_, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)
	velID := createTestServer(t, client, base, token, map[string]any{
		"name": "Proxy", "game": "velocity", "variant": "velocity", "version": "3.5.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "start_now": false,
	})
	var ids []string
	for i, name := range []string{"alpha", "beta", "gamma"} {
		resp, body := doJSONReq(t, client, "POST", base+"/api/servers/"+velID+"/proxy/routes", token, map[string]any{
			"name": name, "target_address": "192.0.2.10:2556" + string(rune('5'+i)),
		})
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("create route %s = %d %v", name, resp.StatusCode, body)
		}
		ids = append(ids, body["id"].(string))
	}
	order := base + "/api/servers/" + velID + "/proxy/route-order"
	for _, bad := range [][]string{{ids[0], ids[1]}, {ids[0], ids[0], ids[1]}, {ids[0], ids[1], "nope"}} {
		if resp, body := doJSONReq(t, client, "PUT", order, token, map[string]any{"route_ids": bad}); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("reorder %v = %d %v, want 400", bad, resp.StatusCode, body)
		}
	}
	if resp, body := doJSONReq(t, client, "PUT", order, token, map[string]any{"route_ids": []string{ids[2], ids[0], ids[1]}}); resp.StatusCode != http.StatusOK {
		t.Fatalf("reorder = %d %v", resp.StatusCode, body)
	}
	resp, network := doJSONReq(t, client, "GET", base+"/api/servers/"+velID+"/proxy/network", token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("network = %d", resp.StatusCode)
	}
	routes := network["routes"].([]any)
	var got []string
	for _, r := range routes {
		got = append(got, r.(map[string]any)["name"].(string))
	}
	if strings.Join(got, ",") != "gamma,alpha,beta" {
		t.Fatalf("route order = %v", got)
	}
	if serverRestartReason(t, client, base, token, velID) == "" {
		t.Fatal("reorder should mark the proxy for restart")
	}
}

func TestOldVelocityVersionRejected(t *testing.T) {
	_, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)
	resp, body := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Old", "game": "velocity", "variant": "velocity", "version": "3.1.1",
		"port": 25577, "memory_mb": 512, "cpu_limit": 1.0, "start_now": false,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create Velocity 3.1.1 = %d %v, want 400", resp.StatusCode, body)
	}
}

func TestModdedServersGetExplicitMemoryOverhead(t *testing.T) {
	_, client, base := newTestAPI(t)
	token := setupAdminToken(t, client, base)
	for variant, want := range map[string]float64{"fabric": 1024, "paper": 0} {
		resp, body := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
			"name": "S-" + variant, "game": "minecraft-java", "variant": variant, "version": "1.21.4",
			"memory_mb": 2048, "cpu_limit": 1.0, "start_now": false, "accept_eula": true,
		})
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("create %s = %d %v", variant, resp.StatusCode, body)
		}
		if got, _ := body["memory_overhead_mb"].(float64); got != want {
			t.Fatalf("%s memory_overhead_mb = %v, want %v", variant, body["memory_overhead_mb"], want)
		}
	}
}
