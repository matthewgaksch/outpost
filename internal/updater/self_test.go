package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/matthewgaksch/outpost/internal/config"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.0", "1.0.0", 1},
		{"1.0.0", "v1.0.0", 0},
		{"1.0.1", "1.1.0", -1},
		{"1.0.0", "1.0.0-rc1", 1},
		{"1.0.0-rc1", "1.0.0-rc2", -1},
		{"1.0.0-rc10", "1.0.0-rc2", 1},
		{"1.0.0-rc.2", "v1.0.0-rc.3", -1},
		{"1.0.0-rc.3", "v1.0.0-rc.2", 1},
		{"1.0.0-rc.3", "v1.0.0-rc.3", 0},
		{"1.0.0-rc.3", "v1.0.0", -1},
		{"1.0.0-rc.3", "v1.0.0-rc.4", -1},
		{"1.0.0-rc.4", "v1.0.0-rc.3", 1},
		{"1.0.0-rc.4", "v1.0.0-rc.4", 0},
		{"1.0.0-rc.4", "v1.0.0", -1},
		{"1.0.0-rc.10", "1.0.0-rc.2", 1},
		{"2.0.0", "1.99.99", 1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseAndVerifySHA256(t *testing.T) {
	payload := []byte("outpost-binary-bytes")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	checksums := hexSum + "  outpost-linux-amd64\n" +
		"0000000000000000000000000000000000000000000000000000000000000000  other-file\n"

	if err := ParseAndVerifySHA256(checksums, "outpost-linux-amd64", payload); err != nil {
		t.Fatalf("expected valid checksum verification, got %v", err)
	}
	if err := ParseAndVerifySHA256(checksums, "outpost-linux-amd64", []byte("tampered")); err == nil {
		t.Fatalf("expected error on tampered bytes")
	}
	if err := ParseAndVerifySHA256(checksums, "missing-asset", payload); err == nil {
		t.Fatalf("expected error on missing asset entry")
	}
}

func TestCheckSelfUpdate(t *testing.T) {
	origVer := config.Version
	config.Version = "1.0.0"
	t.Cleanup(func() { config.Version = origVer })

	mode := 200
	tag := "v1.2.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == 404 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "` + tag + `",
			"html_url": "https://github.com/matthewgaksch/outpost/releases/tag/` + tag + `",
			"body": "Bug fixes and improvements",
			"published_at": "2026-12-09T00:00:00Z"
		}`))
	}))
	defer srv.Close()

	svc := NewService(&config.Config{ReleaseRepo: "matthewgaksch/outpost"}, nil, nil, nil)
	svc.SetReleaseAPIBase(srv.URL)

	info, err := svc.CheckSelfUpdate(context.Background(), true)
	if err != nil {
		t.Fatalf("CheckSelfUpdate newer failed: %v", err)
	}
	if !info.UpdateAvailable || info.LatestVersion != "1.2.0" || info.CurrentVersion != "1.0.0" {
		t.Fatalf("unexpected update info: %+v", info)
	}

	tag = "v1.0.0"
	info2, err := svc.CheckSelfUpdate(context.Background(), true)
	if err != nil {
		t.Fatalf("CheckSelfUpdate same failed: %v", err)
	}
	if info2.UpdateAvailable || info2.LatestVersion != "1.0.0" {
		t.Fatalf("expected up-to-date info, got %+v", info2)
	}

	mode = 404
	info3, err := svc.CheckSelfUpdate(context.Background(), true)
	if err != nil {
		t.Fatalf("CheckSelfUpdate 404 failed: %v", err)
	}
	if !info3.NoReleasesYet || info3.UpdateAvailable {
		t.Fatalf("expected no_releases_yet=true and update_available=false, got %+v", info3)
	}
}

func TestPreviewManifestRejectsInvalidSignature(t *testing.T) {
	if _, err := checkManifest([]byte("outpost preview 1.0.0-rc.1 1\n"), nil, "preview"); err == nil {
		t.Fatal("unsigned manifest accepted")
	}
}

func TestPreviewPackage(t *testing.T) {
	dir := os.Getenv("OUTPOST_TEST_PACKAGE")
	if dir == "" {
		t.Skip("requires a signed candidate")
	}
	data, err := os.ReadFile(filepath.Join(dir, "preview.txt"))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := os.ReadFile(filepath.Join(dir, "preview.txt.sig"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := checkManifest(data, signature, "preview")
	if err != nil || version != config.DisplayVersion() {
		t.Fatalf("version=%s err=%v", version, err)
	}
	if _, err = checkManifest(data, signature, "stable"); err == nil {
		t.Fatal("preview accepted on stable")
	}
	data[0] ^= 1
	if _, err = checkManifest(data, signature, "preview"); err == nil {
		t.Fatal("altered package accepted")
	}
}
