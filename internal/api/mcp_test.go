package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/auth"
)

type mcpTestClient struct {
	t      *testing.T
	client *http.Client
	url    string
	token  string
	nextID int
}

func (c *mcpTestClient) post(body string, headers map[string]string) (*http.Response, []byte) {
	c.t.Helper()
	req, err := http.NewRequest(http.MethodPost, c.url, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

// rpc sends one request and returns its result, failing on a JSON-RPC error.
func (c *mcpTestClient) rpc(method string, params any) map[string]any {
	c.t.Helper()
	c.nextID++
	msg := map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method}
	if params != nil {
		msg["params"] = params
	}
	b, _ := json.Marshal(msg)
	resp, raw := c.post(string(b), nil)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("%s: HTTP %d %s", method, resp.StatusCode, raw)
	}
	var out struct {
		Result map[string]any `json:"result"`
		Error  *jsonRPCError  `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		c.t.Fatalf("%s: bad JSON %s", method, raw)
	}
	if out.Error != nil {
		c.t.Fatalf("%s: JSON-RPC error %d %s", method, out.Error.Code, out.Error.Message)
	}
	return out.Result
}

// call runs a tool and returns its text and isError flag.
func (c *mcpTestClient) call(name string, args map[string]any) (string, bool) {
	c.t.Helper()
	res := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		c.t.Fatalf("%s: expected one content block, got %+v", name, res)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	return text, isErr
}

func (c *mcpTestClient) toolNames() []string {
	c.t.Helper()
	res := c.rpc("tools/list", nil)
	var names []string
	for _, t := range res["tools"].([]any) {
		names = append(names, t.(map[string]any)["name"].(string))
	}
	return names
}

func createTestAPIKey(t *testing.T, client *http.Client, base, sessionToken string, scopes ...string) string {
	t.Helper()
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/api-keys", sessionToken, map[string]any{
		"name": "agent " + strings.Join(scopes, "+"), "scopes": scopes,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create API key: %d %+v", resp.StatusCode, body)
	}
	return body["token"].(string)
}

func TestMCPEndpoint(t *testing.T) {
	panel, client, base := newTestAPI(t)
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup: %d %+v", resp.StatusCode, body)
	}
	adminSession := body["token"].(string)
	resp, srvBody := doJSONReq(t, client, "POST", base+"/api/servers", adminSession, map[string]any{
		"name": "SMP", "game": "terraria", "variant": "vanilla", "version": "1.4.5.8",
		"memory_mb": 1024, "cpu_limit": 1, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create server: %d %+v", resp.StatusCode, srvBody)
	}
	srvID := srvBody["id"].(string)

	mcpURL := base + "/api/mcp"
	readKey := createTestAPIKey(t, client, base, adminSession, "read")
	writeKey := createTestAPIKey(t, client, base, adminSession, "read", "write")
	adminKey := createTestAPIKey(t, client, base, adminSession, "admin")

	t.Run("administrator privileges require admin scope", func(t *testing.T) {
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: writeKey}
		if text, failed := c.call("get_system_info", nil); failed || strings.Contains(text, `"hostname"`) {
			t.Error("non-admin key received privileged system information or failed")
		}
		if _, failed := c.call("update_server", map[string]any{"server_id": srvID, "memory_mb": 2048, "name": "unauthorized"}); !failed {
			t.Error("write key changed administrator settings")
		}
		resp, _ := doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID, writeKey, map[string]any{"extra_args": "-Xmx1G"})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("REST resource change: %d", resp.StatusCode)
		}
		srv, err := panel.db.GetServer(srvID)
		if err != nil || srv.MemoryMB != 1024 || srv.Name != "SMP" || srv.ExtraArgs != "" {
			t.Error("rejected update changed server")
		}
		c.token = adminKey
		if _, failed := c.call("update_server", map[string]any{"server_id": srvID, "memory_mb": 1024}); failed {
			t.Error("admin scope cannot update resources")
		}
	})
	t.Run("undeclared fields and invalid values are rejected", func(t *testing.T) {
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: adminKey}
		for _, args := range []map[string]any{
			{"server_id": srvID, "Name": "SMP"},
			{"server_id": srvID, "enable_nethernet": false},
			{"server_id": srvID, "extra_ports": []any{map[string]any{"port": 29998, "protocol": "tcp", "hidden": true}}},
			{"server_id": srvID, "auto_start": nil},
		} {
			if _, failed := c.call("update_server", args); !failed {
				t.Errorf("accepted %v", args)
			}
		}
		if _, failed := c.call("get_server_console", map[string]any{"server_id": srvID, "lines": "10"}); !failed {
			t.Error("accepted wrong native argument type")
		}
	})
	t.Run("native calls recheck key revocation", func(t *testing.T) {
		key := createTestAPIKey(t, client, base, adminSession, "read")
		ak, err := panel.db.GetAPIKeyByHash(auth.HashAPIKey(key))
		if err != nil {
			t.Fatal(err)
		}
		u, err := panel.db.GetUserByID(ak.UserID)
		if err != nil {
			t.Fatal(err)
		}
		caller := &mcpCaller{user: u, scopes: ak.Scopes, authorization: "Bearer " + key}
		if err := panel.db.DeleteAPIKey(u.ID, ak.ID); err != nil {
			t.Fatal(err)
		}
		res := panel.mcpCallTool(t.Context(), caller, mcpTools["get_server_console"], map[string]any{"server_id": srvID})
		if res["isError"] != true {
			t.Error("revoked key still reads console")
		}
	})

	t.Run("keys without valid scopes fail closed", func(t *testing.T) {
		resp, _ := doJSONReq(t, client, "POST", base+"/api/auth/api-keys", adminSession, map[string]any{"name": "invalid", "scopes": []string{"unknown"}})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid key creation: %d", resp.StatusCode)
		}
		ak, err := panel.db.GetAPIKeyByHash(auth.HashAPIKey(readKey))
		if err != nil {
			t.Fatal(err)
		}
		for _, scopes := range [][]string{nil, {"unknown"}} {
			raw, prefix, hash, err := auth.GenerateAPIKey()
			if err != nil {
				t.Fatal(err)
			}
			ak.ID, ak.KeyPrefix, ak.KeyHash, ak.Scopes = prefix, prefix, hash, scopes
			if err := panel.db.CreateAPIKey(ak); err != nil {
				t.Fatal(err)
			}
			r, _ := doJSONReq(t, client, "GET", base+"/api/auth/api-keys", raw, nil)
			if r.StatusCode != http.StatusUnauthorized {
				t.Errorf("interactive REST endpoint with invalid key: %d", r.StatusCode)
			}
			c := &mcpTestClient{t: t, client: client, url: mcpURL, token: raw}
			r, _ = c.post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
			if r.StatusCode != http.StatusUnauthorized {
				t.Errorf("MCP with invalid key: %d", r.StatusCode)
			}
		}
	})

	t.Run("authentication", func(t *testing.T) {
		anon := &mcpTestClient{t: t, client: client, url: mcpURL}
		r, _ := anon.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
		if r.StatusCode != http.StatusUnauthorized || !strings.Contains(r.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("expected 401 with a Bearer challenge, got %d", r.StatusCode)
		}
		// A browser session cookie alone must not reach the endpoint.
		r, _ = anon.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Cookie": "outpost_session=" + adminSession})
		if r.StatusCode != http.StatusUnauthorized && r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected a cookie-only request to be refused, got %d", r.StatusCode)
		}
		bad := &mcpTestClient{t: t, client: client, url: mcpURL, token: "opk_not-a-real-key"}
		if r, _ = bad.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for an unknown key, got %d", r.StatusCode)
		}
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: readKey}
		if r, _ = c.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for a cross-origin request, got %d", r.StatusCode)
		}
		if r, _ = c.post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1999-01-01"}); r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for an unknown protocol version, got %d", r.StatusCode)
		}
		req, _ := http.NewRequest(http.MethodGet, mcpURL, nil)
		req.Header.Set("Authorization", "Bearer "+readKey)
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for GET, got %d", r.StatusCode)
		}
	})

	t.Run("protocol", func(t *testing.T) {
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: readKey}
		init := c.rpc("initialize", map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1"},
		})
		if init["protocolVersion"] != "2025-06-18" {
			t.Fatalf("expected the client's protocol version back, got %v", init["protocolVersion"])
		}
		if _, ok := init["capabilities"].(map[string]any)["tools"]; !ok {
			t.Fatalf("expected tools capability, got %+v", init)
		}
		if c.rpc("initialize", map[string]any{"protocolVersion": "2099-01-01"})["protocolVersion"] != mcpProtocolVersions[0] {
			t.Fatal("expected the newest supported version for an unknown client version")
		}
		r, raw := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
		if r.StatusCode != http.StatusAccepted || len(bytes.TrimSpace(raw)) != 0 {
			t.Fatalf("expected 202 with no body for a notification, got %d %s", r.StatusCode, raw)
		}
		r, raw = c.post(`{"jsonrpc":"2.0","id":7,"method":"no/such"}`, nil)
		if r.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"code":-32601`) {
			t.Fatalf("expected method not found, got %d %s", r.StatusCode, raw)
		}
		r, raw = c.post(`{not json`, nil)
		if !strings.Contains(string(raw), `"code":-32700`) {
			t.Fatalf("expected parse error, got %d %s", r.StatusCode, raw)
		}
		r, raw = c.post(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":2,"method":"ping"}]`, nil)
		var batch []map[string]any
		if err := json.Unmarshal(raw, &batch); err != nil || len(batch) != 2 {
			t.Fatalf("expected two batch replies, got %d %s", r.StatusCode, raw)
		}
		r, raw = c.post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"no_such_tool"}}`, nil)
		if !strings.Contains(string(raw), `"code":-32602`) {
			t.Fatalf("expected invalid params for an unknown tool, got %s", raw)
		}
	})

	t.Run("tools follow key scopes", func(t *testing.T) {
		read := (&mcpTestClient{t: t, client: client, url: mcpURL, token: readKey}).toolNames()
		write := (&mcpTestClient{t: t, client: client, url: mcpURL, token: writeKey}).toolNames()
		admin := (&mcpTestClient{t: t, client: client, url: mcpURL, token: adminKey}).toolNames()
		if !slices.Contains(read, "list_servers") || slices.Contains(read, "power_server") || slices.Contains(read, "create_user") {
			t.Fatalf("read key tools wrong: %v", read)
		}
		if !slices.Contains(write, "power_server") || slices.Contains(write, "create_server") {
			t.Fatalf("write key tools wrong: %v", write)
		}
		if len(admin) != len(mcpToolList) {
			t.Fatalf("admin key should see all %d tools, saw %d", len(mcpToolList), len(admin))
		}
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: readKey}
		text, isErr := c.call("update_server_config", map[string]any{"server_id": srvID, "values": map[string]any{"motd": "x"}})
		if !isErr || !strings.Contains(text, "write scope") {
			t.Fatalf("read key must not write config: %v %s", isErr, text)
		}
	})

	t.Run("tool calls", func(t *testing.T) {
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: writeKey}
		text, isErr := c.call("list_servers", nil)
		if isErr || !strings.Contains(text, srvID) {
			t.Fatalf("list_servers: %v %s", isErr, text)
		}
		text, isErr = c.call("get_server", map[string]any{"server_id": srvID})
		if isErr || !strings.Contains(text, `"name":"SMP"`) {
			t.Fatalf("get_server: %v %s", isErr, text)
		}
		if text, isErr = c.call("get_server", map[string]any{}); !isErr || !strings.Contains(text, "server_id") {
			t.Fatalf("expected a missing argument error, got %v %s", isErr, text)
		}
		text, isErr = c.call("get_server", map[string]any{"server_id": "../users"})
		if !isErr {
			t.Fatalf("a path-like server_id must not resolve to another route: %s", text)
		}

		text, isErr = c.call("update_server", map[string]any{"server_id": srvID, "name": "Renamed by agent"})
		if isErr || !strings.Contains(text, "Renamed by agent") {
			t.Fatalf("update_server: %v %s", isErr, text)
		}
		// The route's own validation still applies.
		admin := &mcpTestClient{t: t, client: client, url: mcpURL, token: adminKey}
		if text, isErr = admin.call("update_server", map[string]any{"server_id": srvID, "memory_mb": 1}); !isErr || !strings.Contains(text, "HTTP 400") {
			t.Fatalf("expected validation error, got %v %s", isErr, text)
		}

		text, isErr = c.call("write_file", map[string]any{"server_id": srvID, "path": "notes/agent.txt", "content": "hello from mcp"})
		if isErr {
			t.Fatalf("write_file: %s", text)
		}
		text, isErr = c.call("read_file", map[string]any{"server_id": srvID, "path": "notes/agent.txt"})
		if isErr || !strings.Contains(text, "hello from mcp") {
			t.Fatalf("read_file: %v %s", isErr, text)
		}
		text, isErr = c.call("list_files", map[string]any{"server_id": srvID, "path": "notes"})
		if isErr || !strings.Contains(text, "agent.txt") {
			t.Fatalf("list_files: %v %s", isErr, text)
		}

		text, isErr = c.call("create_schedule", map[string]any{
			"server_id": srvID, "name": "Nightly", "cron_expr": "0 4 * * *", "enabled": false,
			"actions": []any{map[string]any{"type": "command", "payload": "save"}},
		})
		if isErr || !strings.Contains(text, "Nightly") {
			t.Fatalf("create_schedule: %v %s", isErr, text)
		}

		text, isErr = c.call("get_server_console", map[string]any{"server_id": srvID, "lines": 50})
		if isErr || !strings.Contains(text, `"lines":`) {
			t.Fatalf("get_server_console: %v %s", isErr, text)
		}
		if text, isErr = c.call("get_server_console", map[string]any{"server_id": srvID, "lines": 5000}); !isErr {
			t.Fatalf("expected a lines range error, got %s", text)
		}

		// Write keys are not admin keys, even for an administrator.
		if text, isErr = c.call("list_users", nil); !isErr || !strings.Contains(text, "admin scope") {
			t.Fatalf("write key must not list users: %v %s", isErr, text)
		}
		a := &mcpTestClient{t: t, client: client, url: mcpURL, token: adminKey}
		if text, isErr = a.call("list_users", nil); isErr || !strings.Contains(text, "admin") {
			t.Fatalf("list_users with admin key: %v %s", isErr, text)
		}
	})

	t.Run("sub-user permissions", func(t *testing.T) {
		resp, body := doJSONReq(t, client, "POST", base+"/api/users", adminSession, map[string]string{
			"username": "helper", "email": "helper@example.test", "password": "fixture-password", "role": "user",
		})
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("create user: %d %+v", resp.StatusCode, body)
		}
		resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", adminSession, map[string]any{
			"login": "helper", "permissions": []string{"console.read"},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add sub-user: %d %+v", resp.StatusCode, body)
		}
		resp, login := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
			"login": "helper", "password": "fixture-password",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("helper login: %d %+v", resp.StatusCode, login)
		}
		helperKey := createTestAPIKey(t, client, base, login["token"].(string), "read", "write", "admin")
		c := &mcpTestClient{t: t, client: client, url: mcpURL, token: helperKey}

		if slices.Contains(c.toolNames(), "list_users") {
			t.Fatal("a non-admin's key must not offer admin tools")
		}
		if text, isErr := c.call("get_server_console", map[string]any{"server_id": srvID}); isErr {
			t.Fatalf("console.read should allow the console: %s", text)
		}
		if text, isErr := c.call("read_file", map[string]any{"server_id": srvID, "path": "notes/agent.txt"}); !isErr || !strings.Contains(text, "HTTP 403") {
			t.Fatalf("sub-user without files.read must be refused: %v %s", isErr, text)
		}
		if text, isErr := c.call("power_server", map[string]any{"server_id": srvID, "action": "start"}); !isErr || !strings.Contains(text, "HTTP 403") {
			t.Fatalf("sub-user without power must be refused: %v %s", isErr, text)
		}
		if text, isErr := c.call("list_users", nil); !isErr {
			t.Fatalf("non-admin must not list users: %s", text)
		}
	})
}

func TestMCPToolDefinitions(t *testing.T) {
	for _, tool := range mcpToolList {
		if tool.Name == "" || tool.Title == "" || tool.Description == "" {
			t.Errorf("tool %q needs a name, title and description", tool.Name)
		}
		if tool.Level != "read" && tool.Level != "write" && tool.Level != "admin" {
			t.Errorf("tool %s has bad level %q", tool.Name, tool.Level)
		}
		if tool.Native == nil {
			if tool.Method == "" || !strings.HasPrefix(tool.Path, "/api/") {
				t.Errorf("tool %s needs a method and an /api/ path", tool.Name)
			}
			if tool.Level == "read" && tool.Method != http.MethodGet {
				t.Errorf("tool %s is read level but uses %s", tool.Name, tool.Method)
			}
		}
		if tool.ReadOnly && tool.Destructive {
			t.Errorf("tool %s cannot be both read-only and destructive", tool.Name)
		}
		d := tool.descriptor()
		schema := d["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		for _, r := range tool.required() {
			if _, ok := props[r]; !ok {
				t.Errorf("tool %s requires %s but does not describe it", tool.Name, r)
			}
		}
		for _, q := range tool.Query {
			if _, ok := props[q]; !ok {
				t.Errorf("tool %s sends query %s but does not describe it", tool.Name, q)
			}
		}
		if _, err := json.Marshal(d); err != nil {
			t.Errorf("tool %s descriptor does not marshal: %v", tool.Name, err)
		}
	}
}

func TestMCPHardening(t *testing.T) {
	s, client, base := newTestAPI(t)
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup: %d %+v", resp.StatusCode, body)
	}
	adminSession := body["token"].(string)
	resp, me := doJSONReq(t, client, "GET", base+"/api/auth/me", adminSession, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me: %d %+v", resp.StatusCode, me)
	}
	adminID := me["id"].(string)
	adminKey := createTestAPIKey(t, client, base, adminSession, "admin")
	mcpURL := base + "/api/mcp"
	c := &mcpTestClient{t: t, client: client, url: mcpURL, token: adminKey}

	t.Run("login tokens are refused", func(t *testing.T) {
		jwt := &mcpTestClient{t: t, client: client, url: mcpURL, token: adminSession}
		if r, _ := jwt.post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for a login token, got %d", r.StatusCode)
		}
	})

	t.Run("API keys cannot take over accounts", func(t *testing.T) {
		text, isErr := c.call("create_user", map[string]any{
			"username": "sneaky", "email": "sneaky@example.test", "password": "fixture-password", "role": "admin",
		})
		if !isErr || !strings.Contains(text, "input schema") {
			t.Fatalf("an API key must not create an administrator: %v %s", isErr, text)
		}
		text, isErr = c.call("create_user", map[string]any{
			"username": "helper", "email": "helper@example.test", "password": "fixture-password",
		})
		if isErr || !strings.Contains(text, `"role":"user"`) {
			t.Fatalf("an API key may create a regular user: %v %s", isErr, text)
		}
		var helper struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(text), &helper)

		for _, args := range []map[string]any{
			{"user_id": adminID, "password": "attacker-password"},
			{"user_id": helper.ID, "password": "attacker-password"},
			{"user_id": helper.ID, "role": "admin"},
		} {
			if text, isErr = c.call("update_user", args); !isErr || !strings.Contains(text, "input schema") {
				t.Fatalf("an API key must not change passwords or roles (%v): %v %s", args, isErr, text)
			}
		}
		if text, isErr = c.call("update_user", map[string]any{"user_id": helper.ID, "email": "helper2@example.test"}); isErr {
			t.Fatalf("an API key may change an email: %s", text)
		}
		if _, failed := c.call("update_user", map[string]any{"user_id": adminID, "email": "changed@example.test"}); !failed {
			t.Error("key changed administrator identity")
		}
		if resp, _ := doJSONReq(t, client, "POST", base+"/api/users", adminKey, map[string]any{"username": "blocked", "email": "blocked@example.test", "password": "fixture-password", "role": "admin"}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("REST admin creation: %d", resp.StatusCode)
		}
		if resp, _ := doJSONReq(t, client, "PUT", base+"/api/users/"+helper.ID, adminKey, map[string]any{"role": "admin"}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("REST role change: %d", resp.StatusCode)
		}
		// The REST API enforces the same rule, and a signed-in session still can.
		if resp, _ := doJSONReq(t, client, "PUT", base+"/api/users/"+adminID, adminKey, map[string]any{"password": "attacker-password"}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("REST: expected 403 for a key-driven password change, got %d", resp.StatusCode)
		}
		if resp, _ := doJSONReq(t, client, "PUT", base+"/api/users/"+helper.ID, adminSession, map[string]any{"role": "admin"}); resp.StatusCode != http.StatusOK {
			t.Fatalf("REST: a signed-in admin should change roles, got %d", resp.StatusCode)
		}
		if _, failed := c.call("delete_user", map[string]any{"user_id": helper.ID}); !failed {
			t.Error("key deleted promoted administrator")
		}
		if resp, login := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{"login": "admin", "password": "fixture-password"}); resp.StatusCode != http.StatusOK {
			t.Fatalf("admin password must be unchanged: %d %+v", resp.StatusCode, login)
		}
	})

	t.Run("dot IDs and redirects are errors", func(t *testing.T) {
		for _, id := range []string{".", ".."} {
			if text, isErr := c.call("delete_server", map[string]any{"server_id": id}); !isErr || !strings.Contains(text, "invalid server_id") {
				t.Fatalf("server_id %q: %v %s", id, isErr, text)
			}
		}
		res := mcpRESTResult(http.StatusTemporaryRedirect, []byte(`<a href="/api">Temporary Redirect</a>.`))
		if res["isError"] != true {
			t.Fatalf("a redirect must be reported as an error: %+v", res)
		}
	})

	t.Run("batches are capped", func(t *testing.T) {
		msgs := make([]string, mcpMaxBatch+1)
		for i := range msgs {
			msgs[i] = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
		}
		_, raw := c.post("["+strings.Join(msgs, ",")+"]", nil)
		if !strings.Contains(string(raw), `"code":-32600`) {
			t.Fatalf("expected an oversized batch to be refused, got %s", raw)
		}
	})

	t.Run("writes survive a client disconnect", func(t *testing.T) {
		got := map[string]error{}
		probe := func(w http.ResponseWriter, r *http.Request) {
			got[r.Method] = r.Context().Err()
			w.WriteHeader(http.StatusNoContent)
		}
		s.mux.HandleFunc("GET /api/mcp-ctx-probe", probe)
		s.mux.HandleFunc("POST /api/mcp-ctx-probe", probe)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		caller := &mcpCaller{authorization: "Bearer " + adminKey, forwarded: http.Header{}}
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			if _, _, err := s.mcpDispatch(ctx, caller, &mcpTool{Method: m, Path: "/api/mcp-ctx-probe"}, map[string]any{}); err != nil {
				t.Fatal(err)
			}
		}
		if got[http.MethodPost] != nil {
			t.Fatalf("a write must not see the MCP request's cancellation, got %v", got[http.MethodPost])
		}
		if got[http.MethodGet] == nil {
			t.Fatal("a read should end with the MCP request")
		}
	})
}

func TestMCPResultLimits(t *testing.T) {
	b := newBufferedResponse()
	payload := bytes.Repeat([]byte("a"), mcpMaxResultBytes+4096)
	if n, err := b.Write(payload); err != nil || n != len(payload) || b.body.Len() > mcpMaxResultBytes+1 {
		t.Error("oversized single write was not capped")
	}
	for _, failed := range []bool{false, true} {
		res := mcpToolResult(string(payload), failed)
		text := res["content"].([]map[string]any)[0]["text"].(string)
		if len(text) > mcpMaxResultBytes || !strings.Contains(text, "truncated") {
			t.Error("uncapped tool result")
		}
	}
}
