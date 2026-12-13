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
	"sync"
	"testing"

	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestHTTPClientJoinsExtraNetworksAndListsByLabel(t *testing.T) {
	var mu sync.Mutex
	var connected []string
	var createdLabels map[string]string
	var listFilter string
	var removedContainer bool
	failConnect := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/networks":
			listFilter = r.URL.Query().Get("filters")
			_, _ = w.Write([]byte(`[{"Name":"outpost-proxy-p-a"},{"Name":"outpost-proxy-p-b"}]`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/networks/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/networks/create":
			var body struct {
				Labels map[string]string `json:"Labels"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdLabels = body.Labels
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"n"}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/create"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"c-1"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/connect"):
			if failConnect {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"boom"}`))
				return
			}
			connected = append(connected, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/networks/"), "/connect"))
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/containers/"):
			removedContainer = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	cli := NewHTTPClient(srv.URL)
	ctx := context.Background()

	if err := cli.EnsureNetwork(ctx, "outpost-proxy-p-a", map[string]string{"outpost.proxy": "p"}); err != nil {
		t.Fatal(err)
	}
	if createdLabels["outpost.proxy"] != "p" || createdLabels["outpost.managed"] != "true" {
		t.Fatalf("network labels = %v", createdLabels)
	}
	names, err := cli.ListNetworks(ctx, "outpost.proxy=p")
	if err != nil || len(names) != 2 || !strings.Contains(listFilter, "outpost.proxy=p") {
		t.Fatalf("ListNetworks = %v %v filter=%q", names, err, listFilter)
	}

	spec := games.ContainerSpec{Image: "img", NetworkName: "net-a", ExtraNetworks: []string{"net-a", "net-b", "net-c"}, HostDataDir: "/d"}
	if _, err := cli.CreateContainer(ctx, "c", "c", spec); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(connected, []string{"net-b", "net-c"}) {
		t.Fatalf("connected networks = %v, want net-b and net-c", connected)
	}

	failConnect = true
	if _, err := cli.CreateContainer(ctx, "c", "c", spec); err == nil || !removedContainer {
		t.Fatalf("expected connect failure to remove the container, err=%v removed=%v", err, removedContainer)
	}
}

func TestProxyStartJoinsBackendNetworksAndDropsStaleOnes(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	proxy := &models.Server{ID: "proxy-1", ShortID: "pshort", Name: "Proxy", Game: "velocity", Variant: "velocity",
		Version: "3.5.1", InstalledBuild: "velocity-3.5.1-1", Port: 25577, MemoryMB: 512, CPULimit: 1, OwnerID: "u1"}
	a := &models.Server{ID: "back-a", ShortID: "ashort", Name: "A", Game: "minecraft-java", Variant: "paper", Version: "1.21.4", Port: 25601, MemoryMB: 1024, CPULimit: 1, OwnerID: "u1"}
	b := &models.Server{ID: "back-b", ShortID: "bshort", Name: "B", Game: "minecraft-java", Variant: "fabric", Version: "1.21.4", Port: 25602, MemoryMB: 1024, CPULimit: 1, OwnerID: "u1"}
	for _, s := range []*models.Server{proxy, a, b} {
		if err := database.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	for i, backend := range []*models.Server{a, b} {
		if err := database.CreateProxyRouteTx(&models.ProxyRoute{ID: "r" + backend.ID, ProxyID: proxy.ID, Name: strings.ToLower(backend.Name), BackendServerID: backend.ID, SortOrder: i}, true); err != nil {
			t.Fatal(err)
		}
	}
	// A network for a backend that is no longer linked, and the old shared one.
	stale := games.ProxyBackendNetworkName("pshort", "gone")
	_ = eng.EnsureNetwork(context.Background(), stale, map[string]string{"outpost.proxy": "pshort"})
	_ = eng.EnsureNetwork(context.Background(), games.LegacyProxyNetworkName("pshort"), nil)

	dataDir := mgr.cfg.ServerDataDir(proxy.ID)
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.WriteFile(filepath.Join(dataDir, "server.jar"), []byte("jar"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, ".outpost-build.json"), []byte(`{"build_id":"velocity-3.5.1-1"}`), 0o644)
	if err := mgr.Start(context.Background(), proxy); err != nil {
		t.Fatalf("start proxy: %v", err)
	}

	netA := games.ProxyBackendNetworkName("pshort", "ashort")
	netB := games.ProxyBackendNetworkName("pshort", "bshort")
	eng.mu.Lock()
	defer eng.mu.Unlock()
	var proxyCont *MockContainer
	for _, c := range eng.Containers {
		if c.Name == containerName(proxy.ID) {
			proxyCont = c
		}
	}
	if proxyCont == nil {
		t.Fatal("proxy container not created")
	}
	joined := append([]string{proxyCont.Spec.NetworkName}, proxyCont.Spec.ExtraNetworks...)
	if !slices.Contains(joined, netA) || !slices.Contains(joined, netB) || len(joined) != 2 {
		t.Fatalf("proxy networks = %v, want %s and %s", joined, netA, netB)
	}
	if !eng.Networks[netA] || !eng.Networks[netB] || eng.NetworkLabels[netA]["outpost.proxy"] != "pshort" {
		t.Fatalf("backend networks not created with proxy label: %v %v", eng.Networks, eng.NetworkLabels)
	}
	if eng.Networks[stale] || eng.Networks[games.LegacyProxyNetworkName("pshort")] {
		t.Fatalf("stale networks not removed: %v", eng.Networks)
	}
}

func TestUnlinkedBackendDropsOldNetworkOnStart(t *testing.T) {
	mgr, database, eng := newTestManager(t)
	if err := database.CreateUser(&models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	backend := &models.Server{ID: "back-a", ShortID: "ashort", Name: "A", Game: "minecraft-java", Variant: "paper", Version: "1.21.4",
		Port: 25601, MemoryMB: 1024, CPULimit: 1, OwnerID: "u1"}
	if err := database.CreateServer(backend); err != nil {
		t.Fatal(err)
	}
	old := games.ProxyBackendNetworkName("pshort", "ashort")
	other := games.ProxyBackendNetworkName("pshort", "bshort")
	_ = eng.EnsureNetwork(context.Background(), old, map[string]string{"outpost.proxy": "pshort"})
	_ = eng.EnsureNetwork(context.Background(), other, map[string]string{"outpost.proxy": "pshort"})
	spec := &games.ContainerSpec{}
	if err := mgr.ensureContainerNetworks(context.Background(), backend, spec); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	defer eng.mu.Unlock()
	if eng.Networks[old] {
		t.Fatalf("unlinked backend kept its old network %s", old)
	}
	if !eng.Networks[other] {
		t.Fatalf("another backend's network %s was removed", other)
	}
}

func TestProxyFloodgateKeySyncsToBackends(t *testing.T) {
	mgr, database, _ := newTestManager(t)
	if err := database.CreateUser(&models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	proxy := &models.Server{ID: "proxy-1", ShortID: "pshort", Name: "Proxy", Game: "velocity", Variant: "velocity", Version: "3.5.1", Port: 25577, GeyserPort: 19132, MemoryMB: 512, CPULimit: 1, OwnerID: "u1"}
	paper := &models.Server{ID: "paper-1", ShortID: "pa", Name: "Lobby", Game: "minecraft-java", Variant: "paper", Version: "1.21.4", Port: 25601, MemoryMB: 1024, CPULimit: 1, OwnerID: "u1"}
	fabric := &models.Server{ID: "fabric-1", ShortID: "fa", Name: "Modded", Game: "minecraft-java", Variant: "fabric", Version: "1.21.4", Port: 25602, MemoryMB: 1024, CPULimit: 1, OwnerID: "u1"}
	for _, s := range []*models.Server{proxy, paper, fabric} {
		if err := database.CreateServer(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []*models.Server{paper, fabric} {
		if err := database.SetServerProxyLink(b.ID, proxy.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	keyDir := filepath.Join(mgr.cfg.ServerDataDir(proxy.ID), "plugins", "floodgate")
	_ = os.MkdirAll(keyDir, 0o755)
	if err := os.WriteFile(filepath.Join(keyDir, "key.pem"), []byte("PROXYKEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(mgr.cfg.ServerDataDir(paper.ID), 0o755)
	_ = os.MkdirAll(mgr.cfg.ServerDataDir(fabric.ID), 0o755)

	mgr.syncProxyFloodgateKeys(proxy.ID)

	got, err := os.ReadFile(filepath.Join(mgr.cfg.ServerDataDir(paper.ID), "plugins", "floodgate", "key.pem"))
	if err != nil || string(got) != "PROXYKEY" {
		t.Fatalf("Paper backend key = %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(mgr.cfg.ServerDataDir(fabric.ID), "plugins", "floodgate", "key.pem")); !os.IsNotExist(err) {
		t.Fatalf("Fabric backend should not get a Floodgate key, stat err = %v", err)
	}
	// The backend is offline, so it picks the key up on start: no restart flag.
	if p, _ := database.GetRestartPending(paper.ID); p != nil {
		t.Fatalf("offline backend flagged for restart: %+v", p)
	}
}
