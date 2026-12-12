package api

import (
	"github.com/matthewgaksch/outpost/internal/models"
	"net/http"
	"testing"
)

func TestCrossplayCreationReservesBothPorts(t *testing.T) {
	panel, client, base := newTestAPI(t)
	resp, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("test setup = %d", resp.StatusCode)
	}
	token := session["token"].(string)
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Bedrock only", "game": "minecraft-bedrock", "variant": "bds", "version": "LATEST",
		"port": 19132, "start_now": false, "accept_eula": true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("reserve 19132/udp = %d", resp.StatusCode)
	}
	resp, result := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Cross-play test", "crossplay": true, "accept_eula": true, "start_now": false,
		"config": map[string]string{"online-mode": "false"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("cross-play creation = %d: %v", resp.StatusCode, result)
	}
	id := result["id"].(string)
	srv, err := panel.db.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Game != "minecraft-java" || srv.Variant != "paper" || srv.Version != "26.3" || srv.Port != 25565 || srv.Protocol != "tcp" {
		t.Fatalf("incorrect Java server settings: %+v", srv)
	}
	if srv.GeyserPort != 19133 || len(srv.ExtraPorts) != 1 || srv.ExtraPorts[0].Port != 19133 || srv.ExtraPorts[0].Protocol != "both" {
		t.Fatalf("incorrect Bedrock allocation: %+v", srv)
	}
	drv, err := panel.games.Get(srv.Game)
	if err != nil {
		t.Fatal(err)
	}
	values, err := drv.ReadConfig(panel.cfg.ServerDataDir(id))
	if err != nil || values["online-mode"] != "true" || values["enforce-secure-profile"] != "false" {
		t.Fatalf("incorrect managed Java authentication settings: %v, %v", values, err)
	}
	resp, _ = doJSONReq(t, client, "PUT", base+"/api/servers/"+id, token, map[string]any{"extra_ports": []any{}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("managed Bedrock port could be removed: %d", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers/"+id+"/software", token, map[string]string{"variant": "vanilla"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("managed Paper could be switched to Vanilla: %d", resp.StatusCode)
	}
}

func TestFabricCrossplayCreation(t *testing.T) {
	panel, client, base := newTestAPI(t)
	resp, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("test setup = %d", resp.StatusCode)
	}
	token := session["token"].(string)
	resp, result := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Fabric cross-play test", "crossplay": true, "variant": "fabric",
		"accept_eula": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fabric cross-play creation = %d: %v", resp.StatusCode, result)
	}
	id := result["id"].(string)
	srv, err := panel.db.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Game != "minecraft-java" || srv.Variant != "fabric" || srv.Version != "26.3" || srv.GeyserPort == 0 {
		t.Fatalf("incorrect Fabric cross-play settings: %+v", srv)
	}
	resp, _ = doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{
		"name": "Forge cross-play test", "crossplay": true, "variant": "forge",
		"accept_eula": true, "start_now": false,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("forge cross-play should be rejected: %d", resp.StatusCode)
	}
}

func TestCrossplayAllocationPreservesNewSettings(t *testing.T) {
	panel, client, base := newTestAPI(t)
	_, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{"username": "admin", "email": "admin@example.test", "password": "fixture-password"})
	_, result := doJSONReq(t, client, "POST", base+"/api/servers", session["token"].(string), map[string]any{"name": "Paper", "game": "minecraft-java", "variant": "paper", "version": "26.3", "accept_eula": true, "start_now": false})
	old, err := panel.db.GetServer(result["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	latest := *old
	latest.Name = "Edited"
	latest.AutoStart = true
	if err := panel.db.UpdateServer(&latest); err != nil {
		t.Fatal(err)
	}
	allocation := models.PortAllocation{Port: 19132, Protocol: "both"}
	if err := panel.db.EnableCrossplay(old, allocation); err != nil {
		t.Fatal(err)
	}
	if err := panel.db.EnableCrossplay(old, allocation); err == nil {
		t.Fatal("duplicate enable accepted")
	}
	got, err := panel.db.GetServer(old.ID)
	if err != nil || got.Name != "Edited" || !got.AutoStart || len(got.ExtraPorts) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}
