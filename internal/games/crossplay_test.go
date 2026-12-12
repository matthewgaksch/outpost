package games

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestManagedCrossplayStagesVerifiedPluginsAndPreservesPreviousPair(t *testing.T) {
	ctx := context.Background()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, r.URL.Path)
	}))
	defer mock.Close()
	dataDir := filepath.Join(t.TempDir(), "server")
	if err := os.Mkdir(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	releases := CrossplayReleases{
		geyser: crossplayRelease{project: "Geyser", version: "g1", filename: geyserJar, url: mock.URL + "/geyser",
			sha512: fmt.Sprintf("%x", sha512.Sum512([]byte("/geyser")))},
		floodgate: crossplayRelease{project: "Floodgate", version: "f1", filename: floodgateJar, url: mock.URL + "/floodgate",
			sha256: fmt.Sprintf("%x", sha256.Sum256([]byte("/floodgate")))},
	}
	stage, err := releases.Stage(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ActivateCrossplayPlugins(dataDir, stage, nil); err != nil {
		t.Fatal(err)
	}
	current, newer := releases.Status(dataDir)
	if newer || current[0].Installed != "g1" || current[1].Installed != "f1" {
		t.Fatalf("expected both installed releases, got %+v", current)
	}
	replacement := releases
	replacement.geyser.version = "g2"
	stage, err = replacement.Stage(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	startErr := errors.New("replacement did not start")
	err = ActivateCrossplayPlugins(dataDir, stage, func() error { return startErr })
	if !errors.Is(err, startErr) {
		t.Fatalf("expected replacement failure, got %v", err)
	}
	replacement.floodgate.sha256 = fmt.Sprintf("%064x", 0)
	if _, err := replacement.Stage(ctx, dataDir); err == nil {
		t.Fatal("staged an artifact with a bad checksum")
	}
	if _, newer := releases.Status(dataDir); newer {
		t.Fatal("the active plugin pair changed on failure")
	}

	if err := os.WriteFile(filepath.Join(dataDir, "server.jar"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuildMarker(filepath.Join(dataDir, ".outpost-build.json"), "paper-fixture")
	srv := &models.Server{Game: "minecraft-java", Variant: "paper", Version: CrossplayPaperVersion,
		Port: 25565, GeyserPort: 19133, InstalledBuild: "paper-fixture"}
	spec, err := NewMinecraftJavaDriver().Prepare(ctx, srv, dataDir, dataDir, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Image != "eclipse-temurin:25-jre" || !slices.Contains(spec.Cmd, "/data/.outpost-crossplay/Geyser-Spigot.jar") ||
		!slices.Contains(spec.Cmd, "/data/.outpost-crossplay/floodgate-spigot.jar") ||
		!slices.Contains(spec.Env, "GEYSER_BEDROCK_PORT=19133") ||
		!slices.Contains(spec.Env, "GEYSER_BEDROCK_TRANSPORT=nethernet") ||
		!slices.Contains(spec.Env, "GEYSER_JAVA_AUTH_TYPE=floodgate") {
		t.Fatalf("incorrect managed runtime: %+v", spec)
	}
}
