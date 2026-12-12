package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestCreateBackupWarnsWhenS3ConfigIsInvalid(t *testing.T) {
	apiSrv, client, base := newTestAPI(t)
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
	if err := backups.SaveS3Config(apiSrv.db, models.BackupStorageConfig{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/backups", adminToken, map[string]string{
		"name": "Local despite S3",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for a ready local backup, got %d %+v", resp.StatusCode, body)
	}
	if body["status"] != "ready" || body["sha256"] == "" {
		t.Fatalf("local archive should stay ready with its hash, got %+v", body)
	}
	warning, _ := body["warning"].(string)
	if warning == "" {
		t.Fatalf("expected the S3 configuration error in the response, got %+v", body)
	}
	resp, listBody := doJSONReq(t, client, "GET", base+"/api/servers/"+srvID+"/backups", adminToken, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("list backups: %d %+v", resp.StatusCode, listBody)
	}
}

func TestDownloadRejectsBackupThatIsNotReady(t *testing.T) {
	apiSrv, client, base := newTestAPI(t)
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
	partial := &models.Backup{
		ID: "partial-backup", ServerID: srvID, Name: "partial", FilePath: "/tmp/does-not-matter.tar.gz", Status: "creating",
	}
	if err := apiSrv.db.CreateBackup(partial); err != nil {
		t.Fatal(err)
	}
	resp, body = doJSONReq(t, client, "GET", base+"/api/servers/"+srvID+"/backups/partial-backup/download", adminToken, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for a creating backup, got %d %+v", resp.StatusCode, body)
	}
}

func TestEnableOnlyScheduleUpdateValidatesActions(t *testing.T) {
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
	resp, body = doJSONReq(t, client, "POST", base+"/api/users", adminToken, map[string]string{
		"username": "sched", "email": "sched@example.test", "password": "fixture-password", "role": "user",
	})
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		t.Fatalf("create user: %d %+v", resp.StatusCode, body)
	}
	resp, body = doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/subusers", adminToken, map[string]any{
		"login": "sched", "permissions": []string{"schedules"},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("add subuser: %d %+v", resp.StatusCode, body)
	}
	resp, login := doJSONReq(t, client, "POST", base+"/api/auth/login", "", map[string]string{
		"login": "sched", "password": "fixture-password",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("login: %d %+v", resp.StatusCode, login)
	}
	schedToken := login["token"].(string)
	userID := login["user"].(map[string]any)["id"].(string)

	resp, schedBody := doJSONReq(t, client, "POST", base+"/api/servers/"+srvID+"/schedules", adminToken, map[string]any{
		"name": "Nightly", "cron_expr": "0 4 * * *", "enabled": false,
		"actions": []map[string]any{{"type": "command", "payload": "say hi", "delay_seconds": 0}},
	})
	if resp.StatusCode != 201 {
		t.Fatalf("create schedule: %d %+v", resp.StatusCode, schedBody)
	}
	sid := schedBody["id"].(string)

	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/schedules/"+sid, schedToken, map[string]any{
		"enabled": true,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("enable-only update should validate the stored command, got %d %+v", resp.StatusCode, body)
	}
	if !strings.Contains(body["error"].(string), "permission") {
		t.Fatalf("expected a missing-permission error, got %+v", body)
	}

	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/subusers/"+userID, adminToken, map[string]any{
		"permissions": []string{"schedules", "console.write"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("grant console.write: %d %+v", resp.StatusCode, body)
	}
	resp, body = doJSONReq(t, client, "PUT", base+"/api/servers/"+srvID+"/schedules/"+sid, schedToken, map[string]any{
		"enabled": true,
	})
	if resp.StatusCode != 200 || body["enabled"] != true {
		t.Fatalf("subuser with console.write should be able to enable the schedule, got %d %+v", resp.StatusCode, body)
	}
}
