package api

import (
	"net/http"
	"testing"
)

func TestLogoutRevokesSessionToken(t *testing.T) {
	_, client, base := newTestAPI(t)
	resp, body := doJSONReq(t, client, "POST", base+"/api/auth/setup", "", map[string]string{
		"username": "admin",
		"email":    "admin@example.test",
		"password": "fixture-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d %+v", resp.StatusCode, body)
	}
	first := body["token"].(string)

	resp, body = doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login":    "admin",
		"password": "fixture-password",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %d %+v", resp.StatusCode, body)
	}
	second := body["token"].(string)

	if resp, _ := doJSONReq(t, client, "POST", base+"/api/auth/logout", first, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("logout failed: %d", resp.StatusCode)
	}
	if resp, _ := doJSONReq(t, client, "GET", base+"/api/auth/me", first, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed-out token still accepted: %d", resp.StatusCode)
	}
	if resp, _ := doJSONReq(t, client, "GET", base+"/api/auth/me", second, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("other session was signed out too: %d", resp.StatusCode)
	}
}
