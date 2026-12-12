package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMinecraftQuickControlsConfirmationAndOptIn(t *testing.T) {
	panel, client, base := newTestAPI(t)
	response, session := doJSONReq(t, client, http.MethodPost, base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("setup: %d %v", response.StatusCode, session)
	}
	token := session["token"].(string)
	create := func(name string) string {
		t.Helper()
		response, result := doJSONReq(t, client, http.MethodPost, base+"/api/servers", token, map[string]any{
			"name": name, "game": "minecraft-java", "variant": "fabric", "version": "1.21.1",
			"accept_eula": true, "start_now": false,
		})
		if response.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, response.StatusCode, result)
		}
		return result["id"].(string)
	}
	id, otherID := create("World One"), create("World Two")
	path := func(id string) string { return base + "/api/servers/" + id + "/minecraft/quick-controls" }
	check := func(method, id string, payload any, status int) map[string]any {
		t.Helper()
		response, result := doJSONReq(t, client, method, path(id), token, payload)
		if response.StatusCode != status {
			t.Fatalf("%s expected %d, got %d: %v", method, status, response.StatusCode, result)
		}
		return result
	}
	post := func(action, value string, confirmed bool, status int) {
		t.Helper()
		check(http.MethodPost, id, map[string]any{"action": action, "value": value, "confirmed": confirmed}, status)
	}

	if got := check(http.MethodGet, id, nil, http.StatusOK)["cheats_enabled"]; got != false {
		t.Fatalf("new worlds should have cheats disabled, got %v", got)
	}
	build := "fixture"
	for name, data := range map[string]string{"server.jar": "mock", ".outpost-build.json": `{"build_id":"fixture"}`} {
		if err := os.WriteFile(filepath.Join(panel.cfg.ServerDataDir(id), name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := panel.db.UpdateServerBuilds(id, build, build); err != nil {
		t.Fatal(err)
	}
	world, err := panel.db.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := panel.runtime.Start(context.Background(), world); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		fresh, err := panel.db.GetServer(id)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.Status == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("mock Minecraft server did not go online")
		}
		time.Sleep(10 * time.Millisecond)
	}

	post("time", "sunset", false, http.StatusBadRequest)
	post("time", "sunset", true, http.StatusConflict)
	post("broadcast", "Maintenance soon", false, http.StatusBadRequest)
	post("broadcast", "Maintenance soon", true, http.StatusOK)
	post("save", "", true, http.StatusOK)
	check(http.MethodPut, id, map[string]bool{"cheats_enabled": true}, http.StatusOK)
	if got := check(http.MethodGet, otherID, nil, http.StatusOK)["cheats_enabled"]; got != false {
		t.Fatalf("the other world should have cheats disabled, got %v", got)
	}
	post("time", "sunset", false, http.StatusBadRequest)
	mark := panel.runtime.ConsoleMark(id)
	post("time", "sunset", true, http.StatusOK)
	post("rule-on", "keepInventory", true, http.StatusOK)
	post("time", "arbitrary command", true, http.StatusBadRequest)
	post("broadcast", "line one\nline two", true, http.StatusBadRequest)
	check(http.MethodPut, id, map[string]bool{"cheats_enabled": false}, http.StatusOK)
	post("weather", "clear", true, http.StatusConflict)

	if err := panel.runtime.WaitForConsoleSince(context.Background(), id, mark, "Executed: time set 12000", time.Second); err != nil {
		t.Fatalf("confirmed sunset did not reach the mock Minecraft console: %v", err)
	}
}
