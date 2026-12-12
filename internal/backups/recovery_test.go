package backups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestDamagedBackupDoesNotStopGame(t *testing.T) {
	_, _, srv, rt, m := newScriptedStack(t, "terraria", "offline")
	ctx := context.Background()
	b, err := m.Create(ctx, srv, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	rt.status = "running"
	rt.containerRunning = true
	data, err := os.ReadFile(b.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(b.FilePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.Restore(ctx, srv, b.ID); err == nil || rt.stops != 0 {
		t.Fatalf("err=%v stops=%d", err, rt.stops)
	}
	if extractBackupArchive(b.FilePath, t.TempDir(), maxRestoreBytes) == nil {
		t.Fatal("accepted invalid gzip trailer")
	}
}
func TestMultipartRequiresPositiveConfirmation(t *testing.T) {
	for _, body := range []string{"", "<Error><Code>InternalError</Code></Error>", "<CompleteMultipartUploadResult/>", "<CompleteMultipartUploadResult><ETag>abc</ETag></CompleteMultipartUploadResult>"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		c := S3Client{endpoint: server.URL, bucket: "test", http: server.Client()}
		err := c.completeMultipart(context.Background(), "backup", "id", []s3Part{{1, "etag"}})
		server.Close()
		if (err == nil) != strings.Contains(body, "<ETag>") {
			t.Fatalf("unexpected completion for %s: %v", body, err)
		}
	}
}
func TestDisposableS3Restore(t *testing.T) {
	ep := os.Getenv("OUTPOST_TEST_S3")
	if ep == "" {
		t.Skip("requires disposable loopback S3 service")
	}
	if !strings.HasPrefix(ep, "http://127.0.0.1:") {
		t.Fatal("expected local service")
	}
	cfg, d, srv, _, m := newScriptedStack(t, "terraria", "offline")
	sc := models.BackupStorageConfig{Enabled: true, Endpoint: ep, Region: "us-east-1", Bucket: "outpost-test", AccessKey: "outpost-test", SecretKey: os.Getenv("OUTPOST_TEST_SECRET"), KeepLocal: false}
	if err := SaveS3Config(d, sc); err != nil {
		t.Fatal(err)
	}
	c, err := NewS3Client(sc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req, _ := http.NewRequest("PUT", ep+"/outpost-test", nil)
	c.signRequest(req, emptySHA256)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 409 {
		t.Fatal(res.Status)
	}
	b, err := m.Create(ctx, srv, "remote", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Storage != "s3" || b.RemoteKey == "" {
		t.Fatal("not remote")
	}
	if _, err = os.Stat(b.FilePath); !os.IsNotExist(err) {
		t.Fatal("local copy retained")
	}
	f := filepath.Join(cfg.ServerDataDir(srv.ID), "world.dat")
	if err = os.WriteFile(f, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.Restore(ctx, srv, b.ID); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(f); err != nil || string(data) != "world-v1" {
		t.Fatalf("bad restore %q %v", data, err)
	}
	if err = m.Delete(ctx, srv.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, s3PartSize+1)
	payload[0] = 1
	payload[len(payload)-1] = 2
	sum := sha256.Sum256(payload)
	if err = c.putMultipart(ctx, "multipart", bytes.NewReader(payload), int64(len(payload)), hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	body, _, err := c.GetObject(ctx, "multipart")
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	_, err = io.Copy(h, body)
	body.Close()
	if err != nil || !bytes.Equal(h.Sum(nil), sum[:]) {
		t.Fatalf("multipart content mismatch: %v", err)
	}
	if err = c.DeleteObject(ctx, "multipart"); err != nil {
		t.Fatal(err)
	}
}
