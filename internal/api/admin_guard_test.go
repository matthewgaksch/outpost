package api

import (
	"net/http"
	"testing"
)

func TestLastAdminAndSubuserPeerGuards(t *testing.T) {
	_, client, base := newTestAPI(t)
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin", "email": "admin@example.test", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup: %d %+v", resp.StatusCode, body)
	}
	adminToken := body["token"].(string)
	adminID := body["user"].(map[string]any)["id"].(string)

	// The only admin cannot demote themselves.
	resp, body = doJSONReq(t, client, "PUT", base+"/api/users/"+adminID, adminToken, map[string]string{"role": "user"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("last admin demotion: got %d %+v", resp.StatusCode, body)
	}

	ids := map[string]string{}
	for _, name := range []string{"helper", "senior", "admin2"} {
		role := "user"
		if name == "admin2" {
			role = "admin"
		}
		resp, body = doJSONReq(t, client, "POST", base+"/api/users", adminToken, map[string]string{
			"username": name, "email": name + "@example.test", "password": "fixture-password", "role": role,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %+v", name, resp.StatusCode, body)
		}
		ids[name] = body["id"].(string)
	}
	// With a second admin, demotion is allowed again.
	resp, body = doJSONReq(t, client, "PUT", base+"/api/users/"+ids["admin2"], adminToken, map[string]string{"role": "user"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("demote second admin: %d %+v", resp.StatusCode, body)
	}

	resp, srvBody := doJSONReq(t, client, "POST", base+"/api/servers", adminToken, map[string]any{
		"name": "SMP", "game": "terraria", "variant": "vanilla", "version": "1.4.5.8",
		"memory_mb": 1024, "cpu_limit": 1, "start_now": false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create server: %d %+v", resp.StatusCode, srvBody)
	}
	srvID := srvBody["id"].(string)
	for login, perms := range map[string][]string{
		"helper": {"subusers"},
		"senior": {"subusers", "power", "files.write"},
	} {
		resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", adminToken, map[string]any{
			"login": login, "permissions": perms,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add %s: %d %+v", login, resp.StatusCode, body)
		}
	}
	resp, login := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login": "helper", "password": "fixture-password",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("helper login: %d %+v", resp.StatusCode, login)
	}
	helperToken := login["token"].(string)

	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/subusers/"+ids["senior"], helperToken, map[string]any{
		"permissions": []string{"subusers"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper downgraded a more privileged peer: %d %+v", resp.StatusCode, body)
	}
	resp, body = doJSONReq(t, client, "DELETE", base+"/api/servers/"+srvID+"/subusers/"+ids["senior"], helperToken, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper removed a more privileged peer: %d %+v", resp.StatusCode, body)
	}
	// Anyone may leave the server.
	resp, body = doJSONReq(t, client, "DELETE", base+"/api/servers/"+srvID+"/subusers/"+ids["helper"], helperToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("helper could not leave: %d %+v", resp.StatusCode, body)
	}
}
