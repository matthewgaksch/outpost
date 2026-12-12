package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/games"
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
