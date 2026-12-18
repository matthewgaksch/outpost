package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/models"
)

// This file serves the Model Context Protocol (MCP) at /api/mcp, using the
// stateless Streamable HTTP transport: each POST carries one JSON-RPC message
// (or a batch) and gets a JSON reply. There is no server-sent event stream.
//
// Agents authenticate with an Outpost API key sent as a bearer token. Most
// tools are carried out by passing the call to the panel's own REST route
// with the same credentials, so every permission check, API key scope check,
// validation rule and audit entry is exactly the one the web panel uses.

// mcpProtocolVersions lists the MCP revisions this server speaks, newest first.
var mcpProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

const (
	mcpMaxRequestBytes  = 8 << 20
	mcpMaxBatch         = 20
	mcpMaxResultBytes   = 4 << 20
	jsonRPCParseError   = -32700
	jsonRPCInvalidReq   = -32600
	jsonRPCNoMethod     = -32601
	jsonRPCInvalidParam = -32602
	jsonRPCInternal     = -32603
)

const mcpInstructions = `Gaksch Outpost runs game servers in Docker. Call list_servers first to find server IDs, then pass a server's "id" as server_id to the other tools. ` +
	`get_server_console shows recent console output. Settings changes that need a restart say so in the server's restart_reason. ` +
	`Tools marked destructive (delete, restore, reinstall, kill) cannot be undone; confirm with the user before calling them. Power actions return at once; poll get_server for the result. ` +
	`What you can do is limited by the API key's scopes and the key owner's permissions on each server.`

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

// mcpCaller is the authenticated identity behind one MCP request.
type mcpCaller struct {
	user          *models.User
	scopes        []string
	authorization string
	remoteAddr    string
	host          string
	tls           bool
	forwarded     http.Header
}

// canUse reports whether the caller could ever succeed with a tool, so
// tools/list only offers tools that fit the key's scopes and role.
func (c *mcpCaller) canUse(t *mcpTool) bool {
	if c.user == nil || !auth.HasScope(c.scopes, t.Level) {
		return false
	}
	switch t.Level {
	case auth.ScopeAdmin:
		return c.user.Role == models.RoleAdmin
	case auth.ScopeWrite, auth.ScopeRead:
		return true
	default:
		return false
	}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "the Outpost MCP endpoint accepts POST only; it does not offer an event stream")
		return
	}
	// Browsers attach an Origin header. Refuse other sites so a page cannot
	// reach a panel on the local network (DNS rebinding).
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !originMatchesRequest(s.cfg, r, origin) {
		writeError(w, http.StatusForbidden, "cross-origin request blocked")
		return
	}
	// Only API keys: a browser session cookie or a login token must never
	// drive tools, so every call is bound by an API key's scopes and the
	// account-security routes stay out of reach.
	if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer opk_") {
		w.Header().Set("WWW-Authenticate", `Bearer realm="outpost"`)
		writeError(w, http.StatusUnauthorized, "send an Outpost API key as a bearer token (Authorization: Bearer opk_...)")
		return
	}
	u, scopes, _, _, err := s.authenticateRequestSession(r)
	if err != nil || scopes == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="outpost", error="invalid_token"`)
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if v := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version")); v != "" && !slices.Contains(mcpProtocolVersions, v) {
		writeError(w, http.StatusBadRequest, "unsupported MCP-Protocol-Version "+v)
		return
	}
	caller := &mcpCaller{
		user:          u,
		scopes:        scopes,
		authorization: r.Header.Get("Authorization"),
		remoteAddr:    r.RemoteAddr,
		host:          r.Host,
		tls:           r.TLS != nil,
		forwarded:     http.Header{},
	}
	// Keep what the panel uses to tell the client's address and scheme
	// behind a trusted proxy (it only honours these from a trusted proxy).
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-IP", "User-Agent"} {
		if v := r.Header.Values(h); len(v) > 0 {
			caller.forwarded[h] = v
		}
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxRequestBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read request body")
		return
	}
	if len(raw) > mcpMaxRequestBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "MCP request is too large")
		return
	}
	trimmed := bytes.TrimSpace(raw)

	if len(trimmed) > 0 && trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil || len(batch) == 0 {
			writeJSON(w, http.StatusOK, rpcError(nil, jsonRPCInvalidReq, "invalid batch"))
			return
		}
		if len(batch) > mcpMaxBatch {
			writeJSON(w, http.StatusOK, rpcError(nil, jsonRPCInvalidReq, fmt.Sprintf("a batch may hold at most %d messages", mcpMaxBatch)))
			return
		}
		var replies []jsonRPCResponse
		for _, msg := range batch {
			if reply := s.mcpHandleMessage(r.Context(), caller, msg); reply != nil {
				replies = append(replies, *reply)
			}
		}
		if len(replies) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, replies)
		return
	}

	reply := s.mcpHandleMessage(r.Context(), caller, trimmed)
	if reply == nil {
		// Notifications and client responses get no reply.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func rpcError(id json.RawMessage, code int, msg string) *jsonRPCResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &jsonRPCResponse{JSONRPC: "2.0", ID: id, Error: &jsonRPCError{Code: code, Message: msg}}
}

func rpcResult(id json.RawMessage, result any) *jsonRPCResponse {
	return &jsonRPCResponse{JSONRPC: "2.0", ID: id, Result: result}
}

// mcpHandleMessage answers one JSON-RPC message. It returns nil when no reply
// is due (a notification, or a response from the client).
func (s *Server) mcpHandleMessage(ctx context.Context, caller *mcpCaller, raw json.RawMessage) *jsonRPCResponse {
	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcError(nil, jsonRPCParseError, "parse error")
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if req.Method == "" {
		if isNotification {
			return rpcError(nil, jsonRPCInvalidReq, "invalid request")
		}
		return nil // a response to a server request; this server sends none
	}
	if req.JSONRPC != "2.0" {
		if isNotification {
			return nil
		}
		return rpcError(req.ID, jsonRPCInvalidReq, `jsonrpc must be "2.0"`)
	}
	if isNotification {
		return nil // notifications/initialized, notifications/cancelled, ...
	}

	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpProtocolVersions[0]
		if slices.Contains(mcpProtocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return rpcResult(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "gaksch-outpost",
				"title":   "Gaksch Outpost",
				"version": config.DisplayVersion(),
			},
			"instructions": mcpInstructions,
		})
	case "ping":
		return rpcResult(req.ID, map[string]any{})
	case "tools/list":
		tools := make([]map[string]any, 0, len(mcpToolList))
		for _, t := range mcpToolList {
			if caller.canUse(t) {
				tools = append(tools, t.descriptor())
			}
		}
		return rpcResult(req.ID, map[string]any{"tools": tools})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcError(req.ID, jsonRPCInvalidParam, "invalid tools/call params")
		}
		t, ok := mcpTools[p.Name]
		if !ok {
			return rpcError(req.ID, jsonRPCInvalidParam, "unknown tool: "+p.Name)
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}
		return rpcResult(req.ID, s.mcpCallTool(ctx, caller, t, p.Arguments))
	case "resources/list":
		return rpcResult(req.ID, map[string]any{"resources": []any{}})
	case "resources/templates/list":
		return rpcResult(req.ID, map[string]any{"resourceTemplates": []any{}})
	case "prompts/list":
		return rpcResult(req.ID, map[string]any{"prompts": []any{}})
	default:
		return rpcError(req.ID, jsonRPCNoMethod, "method not found: "+req.Method)
	}
}

// mcpToolResult is the result of a tools/call.
func mcpToolResult(text string, isError bool) map[string]any {
	if len(text) > mcpMaxResultBytes {
		const suffix = "\n[output truncated]"
		end := mcpMaxResultBytes - len(suffix)
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + suffix
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func (s *Server) mcpCallTool(ctx context.Context, caller *mcpCaller, t *mcpTool, args map[string]any) (result map[string]any) {
	defer func() {
		if rec := recover(); rec != nil {
			result = mcpToolResult("internal error while running "+t.Name, true)
		}
	}()
	if !caller.canUse(t) {
		switch t.Level {
		case auth.ScopeAdmin:
			return mcpToolResult(t.Name+" needs an administrator's API key with the admin scope", true)
		default:
			return mcpToolResult(t.Name+" needs an API key with the "+t.Level+" scope", true)
		}
	}
	for _, name := range t.required() {
		if v, ok := args[name]; !ok || v == nil || v == "" {
			return mcpToolResult("missing required argument: "+name, true)
		}
	}
	if !validMCPInput(t.inputSchema(), args) {
		return mcpToolResult("arguments do not match the tool input schema", true)
	}
	if t.Native != nil {
		// REST routes authenticate on each dispatch. Do the same for native
		// tools, including after a long-running earlier call in a batch.
		req := &http.Request{Header: make(http.Header)}
		req.Header.Set("Authorization", caller.authorization)
		u, scopes, keyID, _, err := s.authenticateRequestSession(req)
		if err != nil || keyID == "" || u.ID != caller.user.ID {
			return mcpToolResult("authentication required", true)
		}
		fresh := *caller
		fresh.user, fresh.scopes = u, scopes
		if !fresh.canUse(t) {
			return mcpToolResult("insufficient API key scope", true)
		}
		text, err := t.Native(s, ctx, &fresh, args)
		if err != nil {
			return mcpToolResult(err.Error(), true)
		}
		return mcpToolResult(text, false)
	}
	status, body, err := s.mcpDispatch(ctx, caller, t, args)
	if err != nil {
		return mcpToolResult(err.Error(), true)
	}
	return mcpRESTResult(status, body)
}

// mcpRESTResult turns a REST reply into a tool result.
func mcpRESTResult(status int, body []byte) map[string]any {
	text := strings.TrimSpace(string(body))
	if status >= 300 && status < 400 {
		return mcpToolResult(fmt.Sprintf("HTTP %d: the request did not reach a panel route; check the IDs passed", status), true)
	}
	if status >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			text = e.Error
		}
		if text == "" {
			text = http.StatusText(status)
		}
		return mcpToolResult(fmt.Sprintf("HTTP %d: %s", status, text), true)
	}
	if text == "" || text == "null" {
		text = `{"ok":true}`
	}
	return mcpToolResult(text, false)
}

// mcpDispatch runs a tool through the panel's REST route with the caller's
// own credentials.
func (s *Server) mcpDispatch(ctx context.Context, caller *mcpCaller, t *mcpTool, args map[string]any) (int, []byte, error) {
	p, err := t.buildPath(args)
	if err != nil {
		return 0, nil, err
	}
	var body io.Reader = http.NoBody
	if t.Method != http.MethodGet && t.Method != http.MethodDelete {
		payload := map[string]any{}
		for k, v := range args {
			if !t.isRouteParam(k) {
				payload[k] = v
			}
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	// A change must not stop halfway because the agent's client timed out or
	// disconnected: run writes detached from the MCP request. Reads still end
	// with it.
	if t.Method != http.MethodGet {
		ctx = context.WithoutCancel(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, t.Method, p, body)
	if err != nil {
		return 0, nil, err
	}
	for h, v := range caller.forwarded {
		req.Header[h] = v
	}
	if caller.tls {
		req.TLS = &tls.ConnectionState{HandshakeComplete: true}
	}
	req.Header.Set("Authorization", caller.authorization)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = caller.remoteAddr
	req.Host = caller.host
	rec := newBufferedResponse()
	s.mux.ServeHTTP(rec, req)
	return rec.status, rec.body.Bytes(), nil
}

// buildPath fills the route's {placeholders} and query string from args.
func (t *mcpTool) buildPath(args map[string]any) (string, error) {
	p := t.Path
	for _, name := range t.pathParams() {
		v, ok := args[name]
		sv := argString(v)
		if !ok || sv == "" {
			return "", errors.New("missing required argument: " + name)
		}
		if sv == "." || sv == ".." {
			return "", errors.New("invalid " + name)
		}
		p = strings.ReplaceAll(p, "{"+name+"}", url.PathEscape(sv))
	}
	q := url.Values{}
	for _, name := range t.Query {
		if v, ok := args[name]; ok && v != nil {
			if sv := argString(v); sv != "" {
				q.Set(name, sv)
			}
		}
	}
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	return p, nil
}

func argString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// bufferedResponse collects a REST reply for an MCP tool result.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: http.Header{}, status: http.StatusOK}
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(code int) {
	if !b.wrote {
		b.status = code
		b.wrote = true
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	b.wrote = true
	// Keep one byte past the limit to signal truncation even on a single large write.
	remaining := mcpMaxResultBytes + 1 - b.body.Len()
	_, err := b.body.Write(p[:min(len(p), remaining)])
	return len(p), err
}
