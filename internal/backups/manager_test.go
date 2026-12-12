package backups

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestBackupCreateLockRestoreDelete(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-1", ShortID: "11223344", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.4.9", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)

	srvDir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(filepath.Join(srvDir, "worlds"), 0o755)
	_ = os.WriteFile(filepath.Join(srvDir, "worlds", "world.wld"), []byte("world-v1"), 0o644)

	mgr := NewManager(cfg, database, nil)
	b, err := mgr.Create(context.Background(), srv, "Snap 1", "initial")
	if err != nil {
		t.Fatalf("Create backup: %v", err)
	}
	if b.Status != "ready" || b.SizeBytes == 0 || len(b.SHA256) != 64 {
		t.Fatalf("unexpected backup metadata: %+v", b)
	}

	// Modify world file, then restore
	_ = os.WriteFile(filepath.Join(srvDir, "worlds", "world.wld"), []byte("corrupted"), 0o644)
	if err := mgr.Restore(context.Background(), srv, b.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored, _ := os.ReadFile(filepath.Join(srvDir, "worlds", "world.wld"))
	if string(restored) != "world-v1" {
		t.Fatalf("expected restored world-v1, got %q", string(restored))
	}

	// Lock & prevent deletion
	if _, err := mgr.SetLocked(srv.ID, b.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(context.Background(), srv.ID, b.ID); !errors.Is(err, ErrBackupLocked) {
		t.Fatalf("expected ErrBackupLocked, got %v", err)
	}
	if _, err := mgr.SetLocked(srv.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(context.Background(), srv.ID, b.ID); err != nil {
		t.Fatalf("expected delete after unlock, got %v", err)
	}
}

func TestBackupRetentionAndS3Storage(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	var lastAuth string
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		lastAuth = r.Header.Get("Authorization")
		key := strings.TrimPrefix(r.URL.Path, "/mybucket")
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, key)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer s3Srv.Close()

	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir, JWTSecret: []byte("test-only destination history key")}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-s3", ShortID: "s3s3s3s3", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.4.9", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, MaxBackups: 2, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	if err := SaveS3ConfigWithKey(database, cfg.JWTSecret, models.BackupStorageConfig{
		Enabled:   true,
		Endpoint:  s3Srv.URL,
		Region:    "auto",
		Bucket:    "mybucket",
		Prefix:    "outpost",
		AccessKey: "AKIAEXAMPLE",
		SecretKey: "SECRETEXAMPLE",
		KeepLocal: false,
	}); err != nil {
		t.Fatal(err)
	}

	srvDir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(srvDir, 0o755)
	_ = os.WriteFile(filepath.Join(srvDir, "world.wld"), []byte("v1"), 0o644)

	mgr := NewManager(cfg, database, nil)
	b1, err := mgr.Create(context.Background(), srv, "b1", "")
	if err != nil {
		t.Fatalf("Create b1: %v", err)
	}
	if b1.Storage != "s3" || b1.RemoteKey == "" {
		t.Fatalf("expected s3 storage and remote key, got %+v", b1)
	}
	mu.Lock()
	authHeader := lastAuth
	mu.Unlock()
	if !strings.HasPrefix(authHeader, "AWS4-HMAC-SHA256 ") {
		t.Fatalf("expected SigV4 auth header, got %q", authHeader)
	}

	// Lock b1 so retention skips it
	_, _ = mgr.SetLocked(srv.ID, b1.ID, true)
	_ = os.WriteFile(filepath.Join(srvDir, "world.wld"), []byte("v2"), 0o644)
	b2, err := mgr.Create(context.Background(), srv, "b2", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(srvDir, "world.wld"), []byte("v3"), 0o644)
	b3, err := mgr.Create(context.Background(), srv, "b3", "")
	if err != nil {
		t.Fatal(err)
	}

	remaining, err := database.ListBackups(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected retention max_backups=2 to leave 2 backups, got %d", len(remaining))
	}
	// b2 (unlocked older) should be pruned; b1 (locked) and b3 (newest) preserved
	ids := map[string]bool{}
	for _, x := range remaining {
		ids[x.ID] = true
	}
	if !ids[b1.ID] || ids[b2.ID] || !ids[b3.ID] {
		t.Fatalf("unexpected retention result: kept=%+v (b1=%s b2=%s b3=%s)", ids, b1.ID, b2.ID, b3.ID)
	}

	// A row written by an older version has a key but no destination reference.
	legacy := *b1
	legacy.ID = "legacy-remote"
	legacy.RemoteDestination = ""
	if err := database.CreateBackup(&legacy); err != nil {
		t.Fatal(err)
	}
	newS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("old archive request went to the new destination: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer newS3.Close()
	if err := SaveS3ConfigWithKey(database, cfg.JWTSecret, models.BackupStorageConfig{
		Enabled: true, Endpoint: newS3.URL, Bucket: "newbucket", AccessKey: "NEWKEY", SecretKey: "NEWSECRET",
	}); err != nil {
		t.Fatal(err)
	}
	history, err := database.GetSetting(s3DestinationPrefix + b1.RemoteDestination)
	if err != nil || strings.Contains(history, "SECRETEXAMPLE") {
		t.Fatalf("old S3 destination was not kept with encrypted credentials: err=%v", err)
	}
	old, err := database.GetBackup(legacy.ID)
	if err != nil || old.RemoteDestination == "" || old.RemoteDestination != b1.RemoteDestination {
		t.Fatalf("legacy row was not bound to the original destination: %+v, %v", old, err)
	}

	// Restore the legacy row after the active endpoint and bucket change.
	_ = os.WriteFile(filepath.Join(srvDir, "world.wld"), []byte("wiped"), 0o644)
	if err := mgr.Restore(context.Background(), srv, legacy.ID); err != nil {
		t.Fatalf("Restore from S3: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(srvDir, "world.wld"))
	if string(got) != "v1" {
		t.Fatalf("expected v1 restored from S3, got %q", string(got))
	}

	// Download stream from S3
	_, rc, _, err := mgr.OpenDownload(context.Background(), srv.ID, b3.ID)
	if err != nil {
		t.Fatalf("OpenDownload S3: %v", err)
	}
	_ = rc.Close()
	if err := mgr.Delete(context.Background(), srv.ID, b3.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	_, stillStored := objects["/"+b3.RemoteKey]
	authHeader = lastAuth
	mu.Unlock()
	if stillStored || !strings.Contains(authHeader, "Credential=AKIAEXAMPLE/") {
		t.Fatalf("expected deletion using the original bucket and access key")
	}
}

func TestRestoreDoesNotDeleteLiveDirOnBadArchive(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-bad", ShortID: "badbad12", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	world := filepath.Join(cfg.ServerDataDir(srv.ID), "worlds", "world.wld")
	_ = os.MkdirAll(filepath.Dir(world), 0o755)
	if err := os.WriteFile(world, []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := os.WriteFile(bad, []byte("not-a-gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &models.Backup{
		ID: "bad-archive", ServerID: srv.ID, Name: "bad", FilePath: bad, Status: "ready", SHA256: strings.Repeat("ab", 32),
	}
	if err := database.CreateBackup(b); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	if err := mgr.Restore(context.Background(), srv, b.ID); err == nil {
		t.Fatal("expected restore of a bad archive to fail")
	}
	got, err := os.ReadFile(world)
	if err != nil {
		t.Fatalf("live world was removed: %v", err)
	}
	if string(got) != "keep-me" {
		t.Fatalf("live world changed to %q", got)
	}
}
