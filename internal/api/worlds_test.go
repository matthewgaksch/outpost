package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/matthewgaksch/outpost/internal/games"
)

func TestMinecraftWorldLayouts(t *testing.T) {
	panel, client, base := newTestAPI(t)
	_, session := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{"username": "admin", "email": "admin@example.test", "password": "fixture-password"})
	token := session["token"].(string)
	for i, variant := range []string{"vanilla", "paper", "fabric", "bds"} {
		t.Run(variant, func(t *testing.T) {
			game, version := "minecraft-java", "1.21.1"
			if variant == "bds" {
				game, version = "minecraft-bedrock", "LATEST"
			}
			resp, result := doJSONReq(t, client, "POST", base+"/api/servers", token, map[string]any{"name": "Test " + variant, "game": game, "variant": variant, "version": version, "port": 25565 + i, "accept_eula": true, "start_now": false})
			if resp.StatusCode != 201 || result["auto_start"] != false {
				t.Fatalf("create %d %+v", resp.StatusCode, result)
			}
			id := result["id"].(string)
			dir := panel.cfg.ServerDataDir(id)
			put := func(name, body string) {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "bds" {
				put("server.properties", "allow-list=true\nlevel-name=Bedrock level\n")
				put("allowlist.json", `[{"name":"Player","xuid":"1234","ignoresPlayerLimit":false}]`)
			} else {
				put("server.properties", "level-name=My World\nwhite-list=true\n")
				put("usercache.json", `[{"name":"Player","uuid":"00000000-0000-4000-8000-000000000001"}]`)
				put("My World/stats/00000000-0000-4000-8000-000000000001.json", `{"stats":{"minecraft:custom":{"minecraft:play_time":2400,"minecraft:deaths":2}}}`)
			}
			_, players := doJSONReq(t, client, "GET", base+"/api/servers/"+id+"/players", token, nil)
			if players["total_joined"] != float64(1) || players["whitelist_enabled"] != true {
				t.Fatalf("players %+v", players)
			}
			if variant != "bds" && players["total_playtime_seconds"] != float64(120) {
				t.Fatalf("stats %+v", players)
			}
			if variant == "paper" {
				put("plugins/Chunky.jar", "fixture")
				if err := games.SavePregenTask(dir, &games.PregenTask{State: "running", World: "My World"}); err != nil {
					t.Fatal(err)
				}
				_, status := doJSONReq(t, client, "GET", base+"/api/servers/"+id+"/pregen", token, nil)
				if status["task"].(map[string]any)["state"] != "unknown" || games.LoadPregenTask(dir).State != "running" {
					t.Fatalf("unconfirmed task %+v", status)
				}
			}
		})
	}
}
