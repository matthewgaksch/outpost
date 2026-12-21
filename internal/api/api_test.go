package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/scheduler"
	"github.com/matthewgaksch/outpost/internal/updater"
	"golang.org/x/crypto/ssh"
)

func newTestAPI(t *testing.T) (*Server, *http.Client, string) {
	t.Helper()
	dataDir := t.TempDir()
	cfg := &config.Config{
		Listen:      ":0",
		DataDir:     dataDir,
		HostDataDir: dataDir,
		DockerHost:  "unix:///var/run/docker.sock",
		SFTPEnabled: true,
		SFTPListen:  ":2022",
		JWTSecret:   []byte("test-secret-key-0123456789abcdef"),
	}
	database, err := db.OpenPath(filepath.Join(dataDir, "outpost.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	reg := games.NewRegistry()
	mockEngine := docker.NewMockEngine()
	runtimeMgr := docker.NewManager(cfg, database, mockEngine, reg)
	t.Cleanup(runtimeMgr.Shutdown)

	bm := backups.NewManager(cfg, database, runtimeMgr)
	up := updater.NewService(cfg, database, reg, runtimeMgr)
	sched := scheduler.NewService(database, runtimeMgr, bm, up)

	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<html><body>Gaksch Outpost</body></html>")},
	}
	srv := NewServer(cfg, database, reg, runtimeMgr, bm, sched, up, uiFS)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return srv, ts.Client(), ts.URL
}

func doJSONReq(t *testing.T, client *http.Client, method, url, token string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp, parsed
}

func TestEndToEndSetupServersConfigFilesBackupsSubusers(t *testing.T) {
	_, client, base := newTestAPI(t)

	// 1. Setup status should be true
	resp, body := doJSONReq(t, client, "GET", base+"/api/auth/setup-status", "", nil)
	if resp.StatusCode != 200 || body["needs_setup"] != true {
		t.Fatalf("expected needs_setup=true, got status=%d body=%+v", resp.StatusCode, body)
	}

	// 2. Complete setup
	resp, body = doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d %+v", resp.StatusCode, body)
	}
	adminToken := body["token"].(string)

	// 3. Second setup attempt must fail
	resp, _ = doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "other",
		"email":    "other@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate setup, got %d", resp.StatusCode)
	}

	// 4. Minecraft server creation requires accept_eula=true
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":    "Bedrock No EULA",
		"game":    "minecraft-bedrock",
		"variant": "bds",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when accept_eula is false, got %d", resp.StatusCode)
	}

	resp, srvBody := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "Bedrock Realm",
		"game":        "minecraft-bedrock",
		"variant":     "bds",
		"version":     "LATEST",
		"memory_mb":   2048,
		"cpu_limit":   2,
		"start_now":   false,
		"accept_eula": true,
		"config":      map[string]string{"server-name": "Outpost Bedrock"},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create server failed: %d %+v", resp.StatusCode, srvBody)
	}
	srvID := srvBody["id"].(string)

	// 5. Visual Config Read & Write
	resp, cfgBody := doJSONReq(t, client, "GET", base+"/api/servers/"+srvID+"/config", adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("get config failed: %d", resp.StatusCode)
	}
	vals := cfgBody["values"].(map[string]any)
	if vals["server-name"] != "Outpost Bedrock" {
		t.Fatalf("unexpected server-name: %v", vals["server-name"])
	}
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/config", adminToken, map[string]any{
		"values": map[string]string{"difficulty": "hard"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("update config failed: %d", resp.StatusCode)
	}

	// 6. Files write & read
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/files/content", adminToken, map[string]string{
		"path":    "/ops.json",
		"content": "[]",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("write file failed: %d", resp.StatusCode)
	}
	resp, fileBody := doJSONReq(t, client, "GET", base+"/api/servers/"+srvID+"/files/content?path=/ops.json", adminToken, nil)
	if resp.StatusCode != 200 || fileBody["content"] != "[]" {
		t.Fatalf("read file failed: %d %+v", resp.StatusCode, fileBody)
	}

	// 7. Create backup & schedule
	resp, bBody := doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/backups", adminToken, map[string]string{
		"name": "Initial Snapshot",
	})
	if resp.StatusCode != 201 || bBody["status"] != "ready" {
		t.Fatalf("create backup failed: %d %+v", resp.StatusCode, bBody)
	}

	resp, scBody := doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/schedules", adminToken, map[string]any{
		"name":      "Daily Backup",
		"cron_expr": "0 4 * * *",
		"enabled":   true,
		"actions":   []map[string]any{{"type": "backup", "delay_seconds": 0}},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create schedule failed: %d %+v", resp.StatusCode, scBody)
	}

	// 8. Start Bedrock server via MockEngine & verify running status + detected host resources
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/power", adminToken, map[string]string{"action": "start"})
	if resp.StatusCode != 202 {
		t.Fatalf("power start failed: %d", resp.StatusCode)
	}
	time.Sleep(150 * time.Millisecond)

	resp, sysBody := doJSONReq(t, client, "GET", base+"/api/system/info", adminToken, nil)
	if resp.StatusCode != 200 || sysBody["host_cpus"] != float64(4) || sysBody["host_memory_mb"] != float64(8192) {
		t.Fatalf("expected host_cpus=4 host_memory_mb=8192, got %d %+v", resp.StatusCode, sysBody)
	}
	if allocMB, _ := sysBody["allocated_memory_mb"].(float64); allocMB <= 0 {
		t.Fatalf("expected non-zero allocated_memory_mb, got %v", sysBody["allocated_memory_mb"])
	}

	// 9. Create regular user & verify sub-user permissions enforcement
	resp, _ = doJSONReq(t, client, "POST", base+"/api/users", adminToken, map[string]string{
		"username": "mod",
		"email":    "mod@example.test",
		"password": "fixture-password",
		"role":     "user",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create user failed: %d", resp.StatusCode)
	}
	resp, modLogin := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":    "mod",
		"password": "fixture-password",
	})
	modToken := modLogin["token"].(string)

	// Without permission, mod gets 403
	resp, _ = doJSONReq(t, client, "GET", base+"/api/servers/"+srvID, modToken, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unassigned user, got %d", resp.StatusCode)
	}

	// Grant console.read only
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", adminToken, map[string]any{
		"login":       "mod",
		"permissions": []string{auth.PermConsoleRead},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("add subuser failed: %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "GET", base+"/api/servers/"+srvID, modToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 after subuser grant, got %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/backups", modToken, map[string]string{"name": "nope"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for ungranted backup permission, got %d", resp.StatusCode)
	}

	// 10. Non-admin cannot create servers or modify resources/ports
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers", modToken, map[string]any{
		"name": "Unauthorized", "game": "terraria",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin server create, got %d", resp.StatusCode)
	}

	// Grant settings to mod, verify mod still cannot change port/memory
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/subusers/"+modLogin["user"].(map[string]any)["id"].(string), adminToken, map[string]any{
		"permissions": []string{auth.PermSettings, auth.PermFilesRead, auth.PermConsoleRead},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("update subuser failed: %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID, modToken, map[string]any{"memory_mb": 65536})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin memory_mb edit, got %d", resp.StatusCode)
	}

	// 11. Admin port update syncs into server.properties
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID, adminToken, map[string]any{"port": 19155})
	if resp.StatusCode != 200 {
		t.Fatalf("admin port update failed: %d", resp.StatusCode)
	}
	resp, cfgAfter := doJSONReq(t, client, "GET", base+"/api/servers/"+srvID+"/config", adminToken, nil)
	if resp.StatusCode != 200 || cfgAfter["values"].(map[string]any)["server-port"] != "19155" {
		t.Fatalf("expected synced server-port=19155, got %+v", cfgAfter)
	}

	// 12. Query-string ?token= must be rejected
	resp, _ = doJSONReq(t, client, "GET", base+"/api/auth/me?token="+modToken, "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when passing token in query string, got %d", resp.StatusCode)
	}

	// 13. Password change revokes old JWT
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/auth/password", modToken, map[string]string{
		"current_password": "fixture-password",
		"new_password":     "newfixture-password",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("password change failed: %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "GET", base+"/api/auth/me", modToken, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token to be revoked (401) after password change, got %d", resp.StatusCode)
	}

	// 14. Cross-origin WebSocket upgrade blocked
	wsURL := strings.Replace(base, "http://", "http://", 1) + "/ws/servers/" + srvID
	wsReq, _ := http.NewRequest("GET", wsURL, nil)
	wsReq.Header.Set("Authorization", "Bearer "+adminToken)
	wsReq.Header.Set("Connection", "Upgrade")
	wsReq.Header.Set("Upgrade", "websocket")
	wsReq.Header.Set("Sec-WebSocket-Version", "13")
	var nonce [16]byte
	rand.Read(nonce[:])
	wsReq.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(nonce[:]))
	wsReq.Header.Set("Origin", "https://evil.example.com")
	wsResp, err := client.Do(wsReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = wsResp.Body.Close()
	if wsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin WebSocket, got %d", wsResp.StatusCode)
	}

	// 15. Admin audit logs list & non-admin 403
	reqAudit, _ := http.NewRequest("GET", base+"/api/system/audit-logs?limit=20", nil)
	reqAudit.Header.Set("Authorization", "Bearer "+adminToken)
	ar, err := client.Do(reqAudit)
	if err != nil {
		t.Fatal(err)
	}
	var auditItems []map[string]any
	_ = json.NewDecoder(ar.Body).Decode(&auditItems)
	_ = ar.Body.Close()
	if ar.StatusCode != 200 || len(auditItems) == 0 {
		t.Fatalf("expected non-empty audit logs, got status=%d len=%d", ar.StatusCode, len(auditItems))
	}

	// Verify audit-logs offset pagination
	if len(auditItems) >= 2 {
		reqAuditPage, _ := http.NewRequest("GET", base+"/api/system/audit-logs?limit=1&offset=1", nil)
		reqAuditPage.Header.Set("Authorization", "Bearer "+adminToken)
		arp, err := client.Do(reqAuditPage)
		if err != nil {
			t.Fatal(err)
		}
		var pageItems []map[string]any
		_ = json.NewDecoder(arp.Body).Decode(&pageItems)
		_ = arp.Body.Close()
		if arp.StatusCode != 200 || len(pageItems) != 1 || pageItems[0]["id"] != auditItems[1]["id"] {
			t.Fatalf("expected offset=1 to return second audit item %v, got status=%d items=%+v", auditItems[1]["id"], arp.StatusCode, pageItems)
		}
	}

	// Re-login mod with new password and confirm audit-logs is 403 for non-admin
	resp, modLogin2 := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":    "mod",
		"password": "newfixture-password",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("mod re-login failed: %d", resp.StatusCode)
	}
	reqAuditMod, _ := http.NewRequest("GET", base+"/api/system/audit-logs", nil)
	reqAuditMod.Header.Set("Authorization", "Bearer "+modLogin2["token"].(string))
	arm, _ := client.Do(reqAuditMod)
	_ = arm.Body.Close()
	if arm.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin audit-logs, got %d", arm.StatusCode)
	}

	// 16. Login rate limiting returns 429 after 10 failures
	for i := 0; i < 10; i++ {
		r, _ := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
			"login": "admin", "password": "wrong-password",
		})
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on attempt %d, got %d", i+1, r.StatusCode)
		}
	}
	r429, _ := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login": "admin", "password": "wrong-password",
	})
	if r429.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 10 failures, got %d", r429.StatusCode)
	}
}

func TestExtraPorts2FASSHAPIKeysActivityReinstallEarlyAccess(t *testing.T) {
	_, client, base := newTestAPI(t)

	// Setup admin
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	adminToken := body["token"].(string)

	// 1. Create Palworld Early Access server with auto-assigned extra ports & max_backups=2
	resp, pal := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "Palworld EA",
		"game":        "palworld",
		"variant":     "public",
		"version":     "latest",
		"max_backups": 2,
		"start_now":   false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create palworld failed: %d %+v", resp.StatusCode, pal)
	}
	palID := pal["id"].(string)
	epSlice, _ := pal["extra_ports"].([]any)
	if len(epSlice) != 2 {
		t.Fatalf("expected 2 default extra ports for palworld, got %+v", pal["extra_ports"])
	}

	// Conflicting extra port (27015/udp already used by Palworld) must fail on second server
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "Terraria Conflict",
		"game": "terraria",
		"extra_ports": []map[string]any{
			{"port": 27015, "protocol": "udp", "label": "conflict"},
		},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on extra port conflict, got %d", resp.StatusCode)
	}

	// 2. Pull-from-URL SSRF protection (localhost rejected with 403)
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+palID+"/files/pull", adminToken, map[string]string{
		"url":  base + "/api/system/health",
		"path": "/",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on localhost pull URL, got %d", resp.StatusCode)
	}

	// Reinstall server rejects malformed JSON
	reqBad, _ := http.NewRequest("POST", base+"/api/servers/"+palID+"/reinstall", strings.NewReader("{bad-json"))
	reqBad.Header.Set("Authorization", "Bearer "+adminToken)
	badReinstallResp, err := client.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	_ = badReinstallResp.Body.Close()
	if badReinstallResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed reinstall JSON, got %d", badReinstallResp.StatusCode)
	}

	// Updating primary port to collide with own extra_ports (27015/udp) must fail
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+palID, adminToken, map[string]any{
		"port": 27015,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when primary port collides with own extra port, got %d", resp.StatusCode)
	}

	// 3. Reinstall server + verify activity log records create & reinstall
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+palID+"/reinstall", adminToken, map[string]any{
		"wipe_files": false,
		"start_now":  false,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("reinstall failed: %d", resp.StatusCode)
	}

	reqAct, _ := http.NewRequest("GET", base+"/api/servers/"+palID+"/activity", nil)
	reqAct.Header.Set("Authorization", "Bearer "+adminToken)
	ar, err := client.Do(reqAct)
	if err != nil {
		t.Fatal(err)
	}
	var acts []map[string]any
	_ = json.NewDecoder(ar.Body).Decode(&acts)
	_ = ar.Body.Close()
	if ar.StatusCode != 200 || len(acts) < 2 {
		t.Fatalf("expected >= 2 activity logs, got status=%d len=%d", ar.StatusCode, len(acts))
	}

	reqActPage, _ := http.NewRequest("GET", base+"/api/servers/"+palID+"/activity?limit=1&offset=1", nil)
	reqActPage.Header.Set("Authorization", "Bearer "+adminToken)
	arp, err := client.Do(reqActPage)
	if err != nil {
		t.Fatal(err)
	}
	var actPage []map[string]any
	_ = json.NewDecoder(arp.Body).Decode(&actPage)
	_ = arp.Body.Close()
	if arp.StatusCode != 200 || len(actPage) != 1 || actPage[0]["id"] != acts[1]["id"] {
		t.Fatalf("expected activity offset=1 to return second item %v, got status=%d items=%+v", acts[1]["id"], arp.StatusCode, actPage)
	}

	// 4. Scoped API key enforcement (read-only key can GET, fails POST with 403)
	resp, akRes := doJSONReq(t, client, "POST", base+"/api/auth/api-keys", adminToken, map[string]any{
		"name":   "readonly-bot",
		"scopes": []string{"read"},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create api key failed: %d %+v", resp.StatusCode, akRes)
	}
	roToken := akRes["token"].(string)

	resp, _ = doJSONReq(t, client, "GET", base+"/api/servers", roToken, nil)
	// note: doJSONReq expects object, /api/servers returns array, statusCode check still works
	if resp.StatusCode != 200 {
		t.Fatalf("expected read API key GET /api/servers 200, got %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+palID+"/backups", roToken, map[string]string{"name": "blocked"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only API key on POST, got %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "GET", base+"/api/system/audit-logs", roToken, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only API key on admin route, got %d", resp.StatusCode)
	}

	// Write-scoped API key (belonging to admin) MUST be blocked from account-security routes
	resp, wrRes := doJSONReq(t, client, "POST", base+"/api/auth/api-keys", adminToken, map[string]any{
		"name":   "write-bot",
		"scopes": []string{"read", "write"},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create write api key failed: %d %+v", resp.StatusCode, wrRes)
	}
	wrToken := wrRes["token"].(string)
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/auth/api-keys", map[string]any{"name": "escalate", "scopes": []string{"admin"}}},
		{"POST", "/api/auth/ssh-keys", map[string]string{"name": "evil", "public_key": "ssh-ed25519 AAAA"}},
		{"POST", "/api/auth/2fa/setup", nil},
		{"PUT", "/api/auth/password", map[string]string{"current_password": "fixture-password", "new_password": "password456"}},
	} {
		r, _ := doJSONReq(t, client, tc.method, base+tc.path, wrToken, tc.body)
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for API key on %s %s, got %d", tc.method, tc.path, r.StatusCode)
		}
	}

	// 5. SSH key add/list/delete
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	pubStr := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))

	resp, sshRes := doJSONReq(t, client, "POST", base+"/api/auth/ssh-keys", adminToken, map[string]string{
		"name":       "workstation",
		"public_key": pubStr,
	})
	if resp.StatusCode != 201 || sshRes["fingerprint"] == "" {
		t.Fatalf("add ssh key failed: %d %+v", resp.StatusCode, sshRes)
	}
	sshKeyID := sshRes["id"].(string)
	resp, _ = doJSONReq(t, client, "DELETE", base+"/api/auth/ssh-keys/"+sshKeyID, adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete ssh key failed: %d", resp.StatusCode)
	}

	// 6. Backup storage (S3/R2) validation & save
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/system/backup-storage", adminToken, map[string]any{
		"enabled":    true,
		"endpoint":   "https://example.r2.cloudflarestorage.com",
		"region":     "auto",
		"bucket":     "outpost-backups",
		"access_key": "AKIA123",
		"secret_key": "SECRET123",
		"keep_local": true,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("save backup storage failed: %d", resp.StatusCode)
	}
	resp, bs := doJSONReq(t, client, "GET", base+"/api/system/backup-storage", adminToken, nil)
	if resp.StatusCode != 200 || bs["has_secret_key"] != true || bs["secret_key"] != nil && bs["secret_key"] != "" {
		t.Fatalf("expected secret_key omitted and has_secret_key=true, got %+v", bs)
	}

	// Testing a new endpoint without secret_key must NOT reuse stored secret_key
	resp, _ = doJSONReq(t, client, "POST", base+"/api/system/backup-storage/test", adminToken, map[string]any{
		"endpoint":   "https://attacker.example.com",
		"region":     "auto",
		"bucket":     "outpost-backups",
		"access_key": "AKIA123",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when testing new endpoint without secret_key, got %d", resp.StatusCode)
	}

	// 7. 2FA Setup, Enable, Login Challenge, Recovery Code & Disable
	resp, tfaSetup := doJSONReq(t, client, "POST", base+"/api/auth/2fa/setup", adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("2fa setup failed: %d", resp.StatusCode)
	}
	secret := tfaSetup["secret"].(string)
	totpCode, _ := auth.ComputeTOTP(secret, time.Now().UTC())

	resp, tfaEnable := doJSONReq(t, client, "POST", base+"/api/auth/2fa/enable", adminToken, map[string]string{
		"code": totpCode,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("2fa enable failed: %d %+v", resp.StatusCode, tfaEnable)
	}
	recCodes := tfaEnable["recovery_codes"].([]any)
	if len(recCodes) != 8 {
		t.Fatalf("expected 8 recovery codes, got %d", len(recCodes))
	}

	// Login without code returns requires_2fa=true
	resp, loginStep1 := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":    "admin",
		"password": "fixture-password",
	})
	if resp.StatusCode != 200 || loginStep1["requires_2fa"] != true {
		t.Fatalf("expected requires_2fa=true, got %d %+v", resp.StatusCode, loginStep1)
	}

	// Login with recovery code succeeds
	resp, loginStep2 := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":     "admin",
		"password":  "fixture-password",
		"totp_code": recCodes[0].(string),
	})
	if resp.StatusCode != 200 || loginStep2["token"] == "" {
		t.Fatalf("expected login with recovery code to succeed, got %d %+v", resp.StatusCode, loginStep2)
	}

	// Disable 2FA using the active post-2FA session token (also rotates token_version, revoking prior tokens)
	freshAdminToken := loginStep2["token"].(string)
	totpCode2, _ := auth.ComputeTOTP(secret, time.Now().UTC())
	resp, disableRes := doJSONReq(t, client, "POST", base+"/api/auth/2fa/disable", freshAdminToken, map[string]string{
		"password": "fixture-password",
		"code":     totpCode2,
	})
	if resp.StatusCode != 200 || disableRes["token"] == "" {
		t.Fatalf("2fa disable failed: %d %+v", resp.StatusCode, disableRes)
	}
	resp, _ = doJSONReq(t, client, "GET", base+"/api/auth/me", freshAdminToken, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token to be revoked after 2FA disable, got %d", resp.StatusCode)
	}
}

func TestMinecraftToolsAndScheduledPower(t *testing.T) {
	srvObj, client, base := newTestAPI(t)

	// Setup admin
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	adminToken := body["token"].(string)

	// Create Minecraft Java server (not started)
	resp, mcSrv := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "MC Tools Test",
		"game":        "minecraft-java",
		"variant":     "paper",
		"version":     "1.21.4",
		"port":        25575,
		"memory_mb":   2048,
		"cpu_limit":   2,
		"accept_eula": true,
		"start_now":   false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create mc server failed: %d %+v", resp.StatusCode, mcSrv)
	}
	mcID := mcSrv["id"].(string)

	// 1. Server icon upload (128x64 -> resized to 64x64 PNG), fetch, and delete
	srcImg := image.NewNRGBA(image.Rect(0, 0, 128, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 128; x++ {
			srcImg.SetNRGBA(x, y, color.NRGBA{R: 59, G: 130, B: 246, A: 255})
		}
	}
	var iconBuf bytes.Buffer
	if err := png.Encode(&iconBuf, srcImg); err != nil {
		t.Fatal(err)
	}
	upReq, _ := http.NewRequest("PUT", base+"/api/servers/"+mcID+"/icon", bytes.NewReader(iconBuf.Bytes()))
	upReq.Header.Set("Authorization", "Bearer "+adminToken)
	upReq.Header.Set("Content-Type", "image/png")
	upResp, err := client.Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	var upRes map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upRes)
	_ = upResp.Body.Close()
	if upResp.StatusCode != 200 || int(upRes["width"].(float64)) != 64 || int(upRes["height"].(float64)) != 64 {
		t.Fatalf("expected 200 with 64x64, got %d %+v", upResp.StatusCode, upRes)
	}

	getIconReq, _ := http.NewRequest("GET", base+"/api/servers/"+mcID+"/icon", nil)
	getIconReq.Header.Set("Authorization", "Bearer "+adminToken)
	getIconResp, err := client.Do(getIconReq)
	if err != nil {
		t.Fatal(err)
	}
	decodedIcon, err := png.Decode(getIconResp.Body)
	_ = getIconResp.Body.Close()
	if getIconResp.StatusCode != 200 || err != nil || decodedIcon.Bounds().Dx() != 64 || decodedIcon.Bounds().Dy() != 64 {
		t.Fatalf("expected valid 64x64 PNG on GET icon, status=%d err=%v", getIconResp.StatusCode, err)
	}

	resp, _ = doJSONReq(t, client, "DELETE", base+"/api/servers/"+mcID+"/icon", adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete icon failed: %d", resp.StatusCode)
	}
	getIconReq2, _ := http.NewRequest("GET", base+"/api/servers/"+mcID+"/icon", nil)
	getIconReq2.Header.Set("Authorization", "Bearer "+adminToken)
	getIconResp2, _ := client.Do(getIconReq2)
	_ = getIconResp2.Body.Close()
	if getIconResp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after icon deletion, got %d", getIconResp2.StatusCode)
	}

	// 2. Offline Minecraft players management (whitelist, ops, bans, validation, kick 409)
	resp, pData := doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action":  "whitelist_toggle",
		"enabled": true,
	})
	if resp.StatusCode != 200 || pData["whitelist_enabled"] != true {
		t.Fatalf("whitelist toggle failed: %d %+v", resp.StatusCode, pData)
	}

	resp, pData = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action": "whitelist_add",
		"player": "Steve",
	})
	if resp.StatusCode != 200 || len(pData["whitelist"].([]any)) != 1 {
		t.Fatalf("whitelist add failed: %d %+v", resp.StatusCode, pData)
	}

	resp, pData = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action": "op_add",
		"player": "Steve",
		"level":  3,
	})
	if resp.StatusCode != 200 || len(pData["ops"].([]any)) != 1 {
		t.Fatalf("op add failed: %d %+v", resp.StatusCode, pData)
	}

	resp, pData = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action": "ban_add",
		"player": "Griefer99",
		"reason": "TNT spam",
	})
	if resp.StatusCode != 200 || len(pData["banned_players"].([]any)) != 1 {
		t.Fatalf("ban add failed: %d %+v", resp.StatusCode, pData)
	}

	// Invalid username -> 400; kick while offline -> 409
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action": "whitelist_add",
		"player": "bad name!",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid MC username, got %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{
		"action": "kick",
		"player": "Steve",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on kick while offline, got %d", resp.StatusCode)
	}

	// Cleanup remove/pardon/deop
	_, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{"action": "whitelist_remove", "player": "Steve"})
	_, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{"action": "op_remove", "player": "Steve"})
	resp, pData = doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/minecraft/players", adminToken, map[string]any{"action": "ban_remove", "player": "Griefer99"})
	if resp.StatusCode != 200 || len(pData["whitelist"].([]any)) != 0 || len(pData["ops"].([]any)) != 0 || len(pData["banned_players"].([]any)) != 0 {
		t.Fatalf("expected all lists empty after removal, got %+v", pData)
	}

	// 3. Scheduled power + cancel via HTTP API using a running Bedrock mock container
	resp, brSrv := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "Bedrock Power",
		"game":        "minecraft-bedrock",
		"variant":     "bds",
		"version":     "1.21.80.3", // Keep mock startup independent of the live version lookup.
		"port":        19132,
		"memory_mb":   1024,
		"cpu_limit":   1,
		"accept_eula": true,
		"start_now":   true,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create bedrock failed: %d %+v", resp.StatusCode, brSrv)
	}
	brID := brSrv["id"].(string)

	// Wait until mock container transitions to starting/running
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := srvObj.runtime.GetStatus(brID)
		if st == "starting" || st == "running" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	resp, schedRes := doJSONReq(t, client, "POST", base+"/api/servers/"+brID+"/power", adminToken, map[string]any{
		"action":         "stop",
		"delay_seconds":  120,
		"message":        "Server shutdown in {minutes}",
		"final_message":  "Shutting down!",
		"command_prefix": "say",
	})
	if resp.StatusCode != http.StatusAccepted || schedRes["pending"] == nil {
		t.Fatalf("expected 202 with pending power action, got %d %+v", resp.StatusCode, schedRes)
	}

	resp, brView := doJSONReq(t, client, "GET", base+"/api/servers/"+brID, adminToken, nil)
	if resp.StatusCode != 200 || brView["pending_power"] == nil {
		t.Fatalf("expected pending_power in GET server view, got %d %+v", resp.StatusCode, brView)
	}

	resp, cancelRes := doJSONReq(t, client, "POST", base+"/api/servers/"+brID+"/power", adminToken, map[string]any{
		"action": "cancel",
	})
	if resp.StatusCode != 200 || cancelRes["cancelled"] != true {
		t.Fatalf("expected cancel=true, got %d %+v", resp.StatusCode, cancelRes)
	}
}

func TestPublicLandingPage(t *testing.T) {
	srvObj, client, base := newTestAPI(t)

	// Setup admin
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	adminToken := body["token"].(string)

	// Create two servers (Minecraft Bedrock + Terraria)
	resp, brSrv := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "Community Realm",
		"game":        "minecraft-bedrock",
		"variant":     "bds",
		"version":     "1.21.80.3", // Keep mock startup independent of the live version lookup.
		"port":        19132,
		"memory_mb":   1024,
		"cpu_limit":   1,
		"accept_eula": true,
		"start_now":   false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create bedrock failed: %d %+v", resp.StatusCode, brSrv)
	}
	brID := brSrv["id"].(string)
	shortID := strings.ToLower(brSrv["short_id"].(string))

	resp, trSrv := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":      "Terraria World",
		"game":      "terraria",
		"variant":   "vanilla",
		"version":   "1449",
		"port":      7777,
		"memory_mb": 1024,
		"cpu_limit": 1,
		"start_now": false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create terraria failed: %d %+v", resp.StatusCode, trSrv)
	}
	trID := trSrv["id"].(string)

	// 1. Disabled public page returns 404 without auth
	resp, _ = doJSONReq(t, client, "GET", base+"/api/public/pages/"+shortID, "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when disabled, got %d", resp.StatusCode)
	}

	// 2. Enable and customize public page (with allow_start initially false)
	resp, saved := doJSONReq(t, client, "PUT", base+"/api/servers/"+brID+"/public-page", adminToken, map[string]any{
		"enabled":            true,
		"slug":               "friends-smp",
		"title":              "Friends SMP Hub",
		"subtitle":           "Cross-play Bedrock Server",
		"description":        "Be kind and have fun.",
		"announcement":       "Event tonight!",
		"connect_address":    "play.example.com:19132",
		"connect_hint":       "Add external server in Bedrock",
		"accent_color":       "#10b981",
		"show_address":       true,
		"show_version":       false,
		"show_stats":         false,
		"show_motd":          true,
		"show_scheduled":     true,
		"allow_start":        false,
		"start_button_label": "Wake Server",
		"start_cooldown_sec": 120,
		"footer_text":        "Powered by Friends",
		"links": []map[string]string{
			{"label": "Discord", "url": "https://discord.gg/example"},
		},
	})
	if resp.StatusCode != 200 || saved["enabled"] != true || saved["slug"] != "friends-smp" {
		t.Fatalf("save public page failed: %d %+v", resp.StatusCode, saved)
	}

	// 3. Duplicate slug on second server -> 409 Conflict
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+trID+"/public-page", adminToken, map[string]any{
		"enabled": true,
		"slug":    "friends-smp",
		"title":   "Conflict",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate slug, got %d", resp.StatusCode)
	}

	// 4. Unauthenticated GET returns sanitized public payload
	resp, pub := doJSONReq(t, client, "GET", base+"/api/public/pages/friends-smp", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("public GET failed: %d %+v", resp.StatusCode, pub)
	}
	if pub["title"] != "Friends SMP Hub" || pub["connect_address"] != "play.example.com:19132" || pub["footer_text"] != "Powered by Friends" {
		t.Fatalf("unexpected public fields: %+v", pub)
	}
	if _, leaked := pub["id"]; leaked {
		t.Fatalf("internal server id leaked in public response: %+v", pub)
	}
	if _, leaked := pub["owner_id"]; leaked {
		t.Fatalf("owner_id leaked in public response: %+v", pub)
	}
	if _, hasVer := pub["version"]; hasVer {
		t.Fatalf("expected version omitted when show_version=false, got %+v", pub)
	}

	// 5. Banner upload, public GET, and delete
	bImg := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			bImg.SetNRGBA(x, y, color.NRGBA{R: 16, G: 185, B: 129, A: 255})
		}
	}
	var bBuf bytes.Buffer
	_ = png.Encode(&bBuf, bImg)
	bReq, _ := http.NewRequest("PUT", base+"/api/servers/"+brID+"/public-page/banner", bytes.NewReader(bBuf.Bytes()))
	bReq.Header.Set("Authorization", "Bearer "+adminToken)
	bReq.Header.Set("Content-Type", "image/png")
	bResp, err := client.Do(bReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bResp.Body.Close()
	if bResp.StatusCode != 200 {
		t.Fatalf("upload banner failed: %d", bResp.StatusCode)
	}

	pubBannerResp, err := client.Get(base + "/api/public/pages/friends-smp/banner")
	if err != nil {
		t.Fatal(err)
	}
	_ = pubBannerResp.Body.Close()
	if pubBannerResp.StatusCode != 200 || pubBannerResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("expected public banner 200 PNG, got %d %s", pubBannerResp.StatusCode, pubBannerResp.Header.Get("Content-Type"))
	}

	resp, _ = doJSONReq(t, client, "DELETE", base+"/api/servers/"+brID+"/public-page/banner", adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("delete banner failed: %d", resp.StatusCode)
	}
	pubBannerResp2, _ := client.Get(base + "/api/public/pages/friends-smp/banner")
	_ = pubBannerResp2.Body.Close()
	if pubBannerResp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after banner delete, got %d", pubBannerResp2.StatusCode)
	}

	// 6. Public start disabled -> 403
	resp, _ = doJSONReq(t, client, "POST", base+"/api/public/pages/friends-smp/start", "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when allow_start=false, got %d", resp.StatusCode)
	}

	// 7. Enable public start with passcode
	resp, saved = doJSONReq(t, client, "PUT", base+"/api/servers/"+brID+"/public-page", adminToken, map[string]any{
		"enabled":            true,
		"slug":               "friends-smp",
		"title":              "Friends SMP Hub",
		"accent_color":       "#10b981",
		"show_address":       true,
		"show_version":       true,
		"show_scheduled":     true,
		"allow_start":        true,
		"start_button_label": "Wake Server",
		"start_cooldown_sec": 120,
		"start_passcode":     "letmein",
	})
	if resp.StatusCode != 200 || saved["has_start_passcode"] != true {
		t.Fatalf("enable public start failed: %d %+v", resp.StatusCode, saved)
	}

	// Wrong passcode -> 401
	resp, _ = doJSONReq(t, client, "POST", base+"/api/public/pages/friends-smp/start", "", map[string]string{
		"passcode": "wrong",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong passcode, got %d", resp.StatusCode)
	}

	// Correct passcode -> 202
	resp, startRes := doJSONReq(t, client, "POST", base+"/api/public/pages/friends-smp/start", "", map[string]string{
		"passcode": "letmein",
	})
	if resp.StatusCode != http.StatusAccepted || startRes["status"] != "installing" {
		t.Fatalf("expected 202 on valid public start, got %d %+v", resp.StatusCode, startRes)
	}

	// Wait for mock container startup, then stop it and verify cooldown (429)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := srvObj.runtime.GetStatus(brID)
		if st == "starting" || st == "running" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	brModel, _ := srvObj.db.GetServer(brID)
	_ = srvObj.runtime.Kill(t.Context(), brModel)

	resp, _ = doJSONReq(t, client, "POST", base+"/api/public/pages/friends-smp/start", "", map[string]string{
		"passcode": "letmein",
	})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 during public start cooldown, got %d", resp.StatusCode)
	}
}

func TestSystemSelfUpdateEndpoints(t *testing.T) {
	srvObj, client, base := newTestAPI(t)

	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v9.9.9",
			"html_url": "https://github.com/matthewgaksch/outpost/releases/tag/v9.9.9",
			"body": "Major update",
			"published_at": "2026-12-09T00:00:00Z"
		}`))
	}))
	defer ghMock.Close()
	srvObj.updater.SetReleaseAPIBase(ghMock.URL)

	// Setup admin
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	adminToken := body["token"].(string)

	// Create normal user
	resp, _ = doJSONReq(t, client, "POST", base+"/api/users", adminToken, map[string]string{
		"username": "member",
		"email":    "member@example.test",
		"password": "fixture-password",
		"role":     "user",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create user failed: %d", resp.StatusCode)
	}
	resp, uLogin := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":    "member",
		"password": "fixture-password",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("member login failed: %d", resp.StatusCode)
	}
	memberToken := uLogin["token"].(string)

	// Non-admin -> 403
	resp, _ = doJSONReq(t, client, "GET", base+"/api/system/update", memberToken, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin update check, got %d", resp.StatusCode)
	}

	// Admin -> 200 with update_available=true
	resp, upd := doJSONReq(t, client, "GET", base+"/api/system/update?force=1", adminToken, nil)
	if resp.StatusCode != 200 || upd["update_available"] != true || upd["latest_version"] != "9.9.9" {
		t.Fatalf("expected 200 with update_available=true, got %d %+v", resp.StatusCode, upd)
	}
}

func TestModrinthPluginsAndMods(t *testing.T) {
	srvObj, client, base := newTestAPI(t)

	jarBytes := []byte("PK\x03\x04mock-plugin-jar-payload")
	sum512 := sha512.Sum512(jarBytes)
	hex512 := hex.EncodeToString(sum512[:])

	var mrURL string
	mrMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			qLim := r.URL.Query().Get("limit")
			if qLim == "" {
				qLim = "20"
			}
			qOff := r.URL.Query().Get("offset")
			if qOff == "" {
				qOff = "0"
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"hits": [{
					"project_id": "fALzjamp",
					"slug": "chunky",
					"title": "Chunky",
					"description": "Pre-generates chunks quickly",
					"author": "pop4959",
					"icon_url": "https://cdn.modrinth.com/data/fALzjamp/icon.png",
					"project_type": "mod",
					"downloads": 5000000,
					"categories": ["paper", "utility"],
					"versions": ["1.21.4"],
					"latest_version": "P3y2MXnd"
				}],
				"total_hits": 1,
				"offset": ` + qOff + `,
				"limit": ` + qLim + `
			}`))
		case "/project/fALzjamp":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": "fALzjamp",
				"slug": "chunky",
				"title": "Chunky",
				"icon_url": "https://cdn.modrinth.com/data/fALzjamp/icon.png",
				"project_type": "mod"
			}`))
		case "/project/fALzjamp/version":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{
				"id": "P3y2MXnd",
				"version_number": "1.4.40",
				"version_type": "release",
				"files": [{
					"hashes": {"sha512": "` + hex512 + `"},
					"url": "` + mrURL + `/cdn/Chunky-Bukkit-1.4.40.jar",
					"filename": "Chunky-Bukkit-1.4.40.jar",
					"primary": true,
					"size": ` + "27" + `
				}]
			}]`))
		case "/cdn/Chunky-Bukkit-1.4.40.jar":
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = w.Write(jarBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mrMock.Close()
	mrURL = mrMock.URL

	origBase := modrinthAPIBase
	origHosts := modrinthAllowedDownloadHosts
	modrinthAPIBase = mrMock.URL
	modrinthAllowedDownloadHosts = []string{"127.0.0.1", "cdn.modrinth.com"}
	t.Cleanup(func() {
		modrinthAPIBase = origBase
		modrinthAllowedDownloadHosts = origHosts
	})

	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	adminToken := body["token"].(string)

	// Create Paper MC Java server
	resp, mcSrv := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name":        "Paper Modrinth",
		"game":        "minecraft-java",
		"variant":     "paper",
		"version":     "1.21.4",
		"port":        25577,
		"memory_mb":   2048,
		"cpu_limit":   2,
		"accept_eula": true,
		"start_now":   false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create mc server failed: %d %+v", resp.StatusCode, mcSrv)
	}
	mcID := mcSrv["id"].(string)

	// 1. Search Modrinth
	resp, searchRes := doJSONReq(t, client, "GET", base+"/api/servers/"+mcID+"/modrinth/search?q=chunky", adminToken, nil)
	if resp.StatusCode != 200 || searchRes["supported"] != true || searchRes["target_dir"] != "plugins" {
		t.Fatalf("modrinth search failed: %d %+v", resp.StatusCode, searchRes)
	}
	hits := searchRes["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["recommended"] != true {
		t.Fatalf("expected 1 recommended hit for chunky, got %+v", hits)
	}

	// Verify pagination params (limit > 30 up to 100, plus offset) are forwarded
	resp, pagedRes := doJSONReq(t, client, "GET", base+"/api/servers/"+mcID+"/modrinth/search?limit=48&offset=48", adminToken, nil)
	if resp.StatusCode != 200 || pagedRes["limit"] != float64(48) || pagedRes["offset"] != float64(48) {
		t.Fatalf("expected forwarded limit=48 offset=48, got %d %+v", resp.StatusCode, pagedRes)
	}

	// Verify standalone catalog search endpoint (used by pre-creation wizard)
	resp, catRes := doJSONReq(t, client, "GET", base+"/api/modrinth/search?game=minecraft-java&variant=paper&version=1.21.4&q=chunky&limit=24&offset=0", adminToken, nil)
	if resp.StatusCode != 200 || catRes["supported"] != true || catRes["target_dir"] != "plugins" || len(catRes["hits"].([]any)) != 1 {
		t.Fatalf("modrinth catalog search failed: %d %+v", resp.StatusCode, catRes)
	}

	// 2. Install Chunky into plugins/
	resp, instRes := doJSONReq(t, client, "POST", base+"/api/servers/"+mcID+"/modrinth/install", adminToken, map[string]any{
		"project_id": "fALzjamp",
	})
	if resp.StatusCode != 200 || instRes["ok"] != true {
		t.Fatalf("modrinth install failed: %d %+v", resp.StatusCode, instRes)
	}
	items := instRes["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["filename"] != "Chunky-Bukkit-1.4.40.jar" {
		t.Fatalf("unexpected installed items: %+v", items)
	}

	// Verify file exists in server plugins/
	resp, listed := doJSONReq(t, client, "GET", base+"/api/servers/"+mcID+"/files?path=plugins", adminToken, nil)
	if resp.StatusCode != 200 || len(listed["entries"].([]any)) != 1 {
		t.Fatalf("expected jar inside plugins/, got %d %+v", resp.StatusCode, listed)
	}
	_ = srvObj

	// 3. Remove plugin
	resp, remRes := doJSONReq(t, client, "DELETE", base+"/api/servers/"+mcID+"/modrinth/installed?filename=Chunky-Bukkit-1.4.40.jar", adminToken, nil)
	if resp.StatusCode != 200 || len(remRes["items"].([]any)) != 0 {
		t.Fatalf("modrinth remove failed: %d %+v", resp.StatusCode, remRes)
	}
}

func TestSubuserCannotGrantPermissionsTheyLack(t *testing.T) {
	_, client, base := newTestAPI(t)
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != 201 {
		t.Fatalf("setup: %d %+v", resp.StatusCode, body)
	}
	adminToken := body["token"].(string)
	resp, srvBody := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "SMP", "game": "terraria", "variant": "vanilla", "version": "1.4.5.8",
		"memory_mb": 1024, "cpu_limit": 1, "start_now": false,
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create server: %d %+v", resp.StatusCode, srvBody)
	}
	srvID := srvBody["id"].(string)
	for _, user := range []map[string]string{
		{"username": "helper", "email": "helper@example.test", "password": "fixture-password", "role": "user"},
		{"username": "victim", "email": "victim@example.test", "password": "fixture-password", "role": "user"},
	} {
		resp, body = doJSONReq(t, client, "POST", base+"/api/users", adminToken, user)
		if resp.StatusCode != 201 && resp.StatusCode != 200 {
			t.Fatalf("create user %s: %d %+v", user["username"], resp.StatusCode, body)
		}
	}
	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", adminToken, map[string]any{
		"login": "helper", "permissions": []string{"subusers"},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("add helper: %d %+v", resp.StatusCode, body)
	}
	resp, login := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login": "helper", "password": "fixture-password",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("helper login: %d %+v", resp.StatusCode, login)
	}
	helperToken := login["token"].(string)
	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", helperToken, map[string]any{
		"login": "victim", "permissions": []string{"power"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when granting power, got %d %+v", resp.StatusCode, body)
	}
	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/software", adminToken, map[string]any{
		"variant": "vanilla", "version": "..",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for version .., got %d %+v", resp.StatusCode, body)
	}
}
