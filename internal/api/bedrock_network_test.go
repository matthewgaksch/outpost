package api

import (
	"testing"
)

func TestBedrockPortReservationAndMigration(t *testing.T) {
	panel, client, base := newTestAPI(t)
	_, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{"username": "admin", "email": "admin@example.test", "password": "fixture-password"})
	token := session["token"].(string)
	create := func(game string, port int, want int) map[string]any {
		t.Helper()
		resp, body := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{"name": game, "game": game, "version": "LATEST", "port": port, "accept_eula": true})
		if resp.StatusCode != want {
			t.Fatalf("%s on %d: %d %v", game, port, resp.StatusCode, body)
		}
		return body
	}
	create("minecraft-java", 19132, 201)
	create("minecraft-bedrock", 19132, 400)
	result := create("minecraft-bedrock", 0, 201)
	id := result["id"].(string)
	srv, err := panel.db.GetServer(id)
	if err != nil || srv.Port != 19133 || srv.Protocol != "both" || srv.AutoStart {
		t.Fatal(srv, err)
	}
	create("minecraft-java", 19133, 400)
	srv.Protocol = "udp"
	if err := panel.db.UpdateServer(srv); err != nil {
		t.Fatal(err)
	}
	create("minecraft-java", 19133, 201)
	req := map[string]any{"enable_nethernet": true}
	resp, _ := doJSONReq(t, client, "PUT", base+"/api/servers/"+id, token, req)
	if resp.StatusCode != 400 {
		t.Fatalf("expected conflicting TCP port to block migration: %d", resp.StatusCode)
	}
	req["port"] = 19134
	resp, body := doJSONReq(t, client, "PUT", base+"/api/servers/"+id, token, req)
	if resp.StatusCode != 200 || body["protocol"] != "both" {
		t.Fatal(resp.StatusCode, body)
	}
}
