package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestCreateContainerMountsOnlyTheWorldSubdirectory(t *testing.T) {
	var seen struct {
		HostConfig struct {
			Binds  []string
			Mounts []struct {
				Type, Source, Target string
				VolumeOptions        struct {
					Subpath string
					NoCopy  bool
				}
			}
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&seen); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"world"}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL)
	client.ConfigureDataMount("outpost-test", "/data")
	spec := games.ContainerSpec{Image: "fixture", HostDataDir: "/data/servers/world"}
	if _, err := client.CreateContainer(context.Background(), "world", "world", spec); err != nil {
		t.Fatal(err)
	}
	if len(seen.HostConfig.Binds) != 0 || len(seen.HostConfig.Mounts) != 1 {
		t.Fatalf("unexpected mount config: %+v", seen.HostConfig)
	}
	mount := seen.HostConfig.Mounts[0]
	if mount.Type != "volume" || mount.Source != "outpost-test" || mount.Target != "/data" ||
		mount.VolumeOptions.Subpath != "servers/world" || !mount.VolumeOptions.NoCopy {
		t.Fatalf("unexpected world mount: %+v", mount)
	}
	spec.HostDataDir = "/data/servers/../keys"
	if _, err := client.CreateContainer(context.Background(), "world", "world", spec); err == nil {
		t.Fatal("expected unrelated volume directory to be rejected")
	}
}

func TestReapEphemeralContainersChecksOwnershipAndDataMount(t *testing.T) {
	deleted := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted <- r.URL.Path
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`[
			{"Id":"other-name-match","Names":["/outpost-task-other"],"Mounts":[{"Type":"volume","Name":"mine","Destination":"/data"}]},
			{"Id":"other-instance","Labels":{"outpost.managed":"true","outpost.server_id":"ephemeral"},"Mounts":[{"Type":"volume","Name":"theirs","Destination":"/data"}]},
			{"Id":"own-game","Labels":{"outpost.managed":"true","outpost.server_id":"world"},"Mounts":[{"Type":"volume","Name":"mine","Destination":"/data"}]},
			{"Id":"own-task","Labels":{"outpost.managed":"true","outpost.server_id":"ephemeral"},"Mounts":[{"Type":"volume","Name":"mine","Destination":"/data"}]}
		]`))
	}))
	defer srv.Close()
	client := NewHTTPClient(srv.URL)
	client.ConfigureDataMount("mine", "/data")
	if err := client.ReapEphemeralContainers(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(deleted)
	if got := <-deleted; got != "/containers/own-task" || len(deleted) != 0 {
		t.Fatalf("expected to remove only the owned task, got first removal %q and %d more", got, len(deleted))
	}
}

func TestComputeStatsGuardsUnderflow(t *testing.T) {
	var raw dockerRawStats
	raw.PreCPUStats.CPUUsage.TotalUsage = 5000
	raw.CPUStats.CPUUsage.TotalUsage = 1000 // counter reset / smaller than pre
	raw.PreCPUStats.SystemCPUUsage = 10000
	raw.CPUStats.SystemCPUUsage = 2000
	raw.CPUStats.OnlineCPUs = 4

	st := computeStats(&raw)
	if st.CPUPercent != 0 {
		t.Fatalf("expected 0 CPU%% on counter wrap/reset, got %v", st.CPUPercent)
	}
}

func TestRunEphemeralFailsOnNonZeroStatusCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case strings.HasPrefix(r.URL.Path, "/containers/create"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"ephem-1"}`))
		case strings.HasPrefix(r.URL.Path, "/containers/ephem-1/attach"):
			w.WriteHeader(http.StatusBadRequest)
		case strings.HasPrefix(r.URL.Path, "/containers/ephem-1/start"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/containers/ephem-1/wait"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"StatusCode":2}`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewHTTPClient(srv.URL)
	err := cli.RunEphemeral(context.Background(), games.ContainerSpec{
		Image: "eclipse-temurin:21-jre",
		Cmd:   []string{"false"},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "status code 2") {
		t.Fatalf("expected non-zero status code error, got: %v", err)
	}
}

func TestEnsureNetworkAndHardenedContainerSpec(t *testing.T) {
	var createdNet string
	var seenCreate struct {
		HostConfig struct {
			PortBindings  map[string][]map[string]string
			Memory        int64
			NetworkMode   string
			RestartPolicy struct {
				Name              string
				MaximumRetryCount int
			}
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/networks/outpost-proxy-abc1":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/networks/create":
			var body struct {
				Name string `json:"Name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdNet = body.Name
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"net-1"}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/create"):
			_ = json.NewDecoder(r.Body).Decode(&seenCreate)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"c-1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewHTTPClient(srv.URL)
	if err := cli.EnsureNetwork(context.Background(), "outpost-proxy-abc1", nil); err != nil {
		t.Fatal(err)
	}
	if createdNet != "outpost-proxy-abc1" {
		t.Fatalf("expected network outpost-proxy-abc1 to be created, got %q", createdNet)
	}

	_, err := cli.CreateContainer(context.Background(), "c-1", "c-1", games.ContainerSpec{
		Image:            "eclipse-temurin:21-jre",
		Port:             25568,
		Protocol:         "tcp",
		BindAddress:      "127.0.0.1",
		NetworkName:      "outpost-proxy-abc1",
		MemoryMB:         4096,
		MemoryOverheadMB: 1024,
		RestartPolicy:    "on-failure",
		HostDataDir:      "/data/servers/c-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	bindings := seenCreate.HostConfig.PortBindings["25568/tcp"]
	if len(bindings) != 1 || bindings[0]["HostIp"] != "127.0.0.1" {
		t.Fatalf("expected loopback port binding, got %+v", seenCreate.HostConfig.PortBindings)
	}
	wantMem := int64(4096+1024) * 1024 * 1024
	if seenCreate.HostConfig.Memory != wantMem {
		t.Fatalf("expected memory limit %d, got %d", wantMem, seenCreate.HostConfig.Memory)
	}
	if seenCreate.HostConfig.NetworkMode != "outpost-proxy-abc1" {
		t.Fatalf("expected NetworkMode outpost-proxy-abc1, got %q", seenCreate.HostConfig.NetworkMode)
	}
	if seenCreate.HostConfig.RestartPolicy.Name != "on-failure" || seenCreate.HostConfig.RestartPolicy.MaximumRetryCount != 5 {
		t.Fatalf("unexpected RestartPolicy: %+v", seenCreate.HostConfig.RestartPolicy)
	}
}

func TestHTTPClientRemoveNetworkAndUpdateRestartPolicy(t *testing.T) {
	var deletedNet string
	var updatedPath string
	var updatedPolicy string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/networks/"):
			deletedNet = strings.TrimPrefix(r.URL.Path, "/networks/")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/update"):
			updatedPath = r.URL.Path
			var body struct {
				RestartPolicy struct {
					Name string `json:"Name"`
				} `json:"RestartPolicy"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			updatedPolicy = body.RestartPolicy.Name
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewHTTPClient(srv.URL)
	if err := cli.RemoveNetwork(context.Background(), "outpost-proxy-abc1"); err != nil {
		t.Fatal(err)
	}
	if deletedNet != "outpost-proxy-abc1" {
		t.Fatalf("expected DELETE /networks/outpost-proxy-abc1, got %q", deletedNet)
	}
	if err := cli.UpdateContainerRestartPolicy(context.Background(), "c-1", ""); err != nil {
		t.Fatal(err)
	}
	if updatedPath != "/containers/c-1/update" || updatedPolicy != "no" {
		t.Fatalf("unexpected update call: path=%q policy=%q", updatedPath, updatedPolicy)
	}
}

func TestStopUnlessStoppedClearsRestartPolicyBeforeGracefulStop(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{
		ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-unless", ShortID: "shortun", Name: "Proxy", Game: "velocity", Variant: "velocity",
		Version: "4.3.1", InstalledBuild: "velocity-4.3.1-45", Port: 25565, MemoryMB: 512, CPULimit: 1,
		RestartPolicy: "unless-stopped", OwnerID: "u1",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	dataDir := mgr.cfg.ServerDataDir(srv.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "server.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, ".outpost-build.json"), []byte(`{"build_id":"velocity-4.3.1-45"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Start(context.Background(), srv); err != nil {
		t.Fatalf("Start: %v", err)
	}

	fresh, err := database.GetServer(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Stop(context.Background(), fresh); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !slices.Contains(eng.RestartPolicyUpdates, fresh.ContainerID+"=") {
		t.Fatalf("expected UpdateContainerRestartPolicy(%s, \"\") before stop, got %v", fresh.ContainerID, eng.RestartPolicyUpdates)
	}
	eng.mu.Lock()
	c := eng.Containers[fresh.ContainerID]
	running := c != nil && c.Running
	eng.mu.Unlock()
	if running {
		t.Fatalf("expected container with unless-stopped to stay stopped after graceful Stop")
	}

	// Verify RemoveProxyNetwork removes bridge network from engine
	_ = eng.EnsureNetwork(context.Background(), "outpost-proxy-shortun", nil)
	if err := mgr.RemoveProxyNetwork(context.Background(), "shortun"); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	stillExists := eng.Networks["outpost-proxy-shortun"]
	eng.mu.Unlock()
	if stillExists {
		t.Fatalf("expected outpost-proxy-shortun network to be removed")
	}
}

func TestMemoryAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, stats      string
		working          uint64
		anon, file, swap int64
	}{
		{"v2", `{"anon":12,"file":80,"inactive_file":30,"swapcached":5}`, 70, 12, 80, -1},
		{"v1 hierarchy", `{"total_rss":40,"rss":1,"cache":3,"total_cache":50,"total_swap":0,"total_inactive_file":20,"inactive_file":2}`, 80, 40, 50, 0},
		{"zero inactive", `{"inactive_file":0,"cache":65,"swap":4}`, 100, -1, 65, 4},
		{"legacy", `{"cache":20}`, 80, -1, 20, -1},
		{"all inactive", `{"inactive_file":100}`, 0, -1, -1, -1},
		{"invalid", `{"inactive_file":110}`, 100, -1, -1, -1},
		{"missing", `{}`, 100, -1, -1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw dockerRawStats
			if err := json.Unmarshal([]byte(`{"memory_stats":{"usage":100,"limit":500,"stats":`+tc.stats+`}}`), &raw); err != nil {
				t.Fatal(err)
			}
			got := computeStats(&raw)
			if got.MemoryBytes != tc.working || got.MemoryLimit != 500 || got.MemoryCharged != 100 {
				t.Fatalf("unexpected memory: %+v", got)
			}
			data, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err = json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]int64{"memory_anon_bytes": tc.anon, "memory_file_bytes": tc.file, "memory_swap_bytes": tc.swap} {
				v, ok := wire[key]
				if ok != (want >= 0) || ok && v != float64(want) {
					t.Errorf("%s=%v want %d", key, v, want)
				}
			}
		})
	}
}

func TestContainerMemoryMB(t *testing.T) {
	for _, v := range [][3]int{{4096, 1024, 5120}, {1024, 0, 1280}, {0, 0, 1280}, {2048, 384, 2432}} {
		if got := ContainerMemoryMB(v[0], v[1]); got != v[2] {
			t.Errorf("got %d want %d", got, v[2])
		}
	}
}
