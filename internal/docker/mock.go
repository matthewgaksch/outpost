package docker

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/games"
)

type MockContainer struct {
	ID      string
	Name    string
	Spec    games.ContainerSpec
	Running bool
	Logs    []string
	Server  net.Conn
}

type MockEngine struct {
	mu                   sync.Mutex
	PingErr              error
	StopLeavesRunning    bool
	Containers           map[string]*MockContainer
	Images               map[string]bool
	Networks             map[string]bool
	NetworkLabels        map[string]map[string]string
	RestartPolicyUpdates []string
	Seq                  int
}

func NewMockEngine() *MockEngine {
	return &MockEngine{
		Containers: make(map[string]*MockContainer),
		Images:     map[string]bool{"eclipse-temurin:21-jre": true, "eclipse-temurin:25-jre": true, "itzg/minecraft-bedrock-server:latest": true, "debian:bookworm-slim": true},
		Networks:   make(map[string]bool),
	}
}

func (m *MockEngine) Ping(ctx context.Context) error {
	return m.PingErr
}

func (m *MockEngine) Info(ctx context.Context) (*SystemInfo, error) {
	if m.PingErr != nil {
		return nil, m.PingErr
	}
	return &SystemInfo{
		ServerVersion: "29.0.0-mock",
		OperatingSys:  "Linux",
		Architecture:  "arm64",
		NCPU:          4,
		MemTotal:      8 * 1024 * 1024 * 1024,
	}, nil
}

func (m *MockEngine) ImageExists(ctx context.Context, ref string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Images[ref], nil
}

func (m *MockEngine) PullImage(ctx context.Context, ref string, onProgress func(string)) error {
	m.mu.Lock()
	m.Images[ref] = true
	m.mu.Unlock()
	if onProgress != nil {
		onProgress("[MockDocker] Pulled " + ref)
	}
	return nil
}

func (m *MockEngine) EnsureNetwork(ctx context.Context, name string, labels map[string]string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Networks == nil {
		m.Networks = make(map[string]bool)
	}
	if m.NetworkLabels == nil {
		m.NetworkLabels = make(map[string]map[string]string)
	}
	m.Networks[name] = true
	m.NetworkLabels[name] = networkLabels(labels)
	return nil
}

func (m *MockEngine) ListNetworks(ctx context.Context, label string) ([]string, error) {
	key, val, _ := strings.Cut(label, "=")
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for name := range m.Networks {
		if m.NetworkLabels[name][key] == val {
			out = append(out, name)
		}
	}
	return out, nil
}

func (m *MockEngine) RemoveNetwork(ctx context.Context, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.Networks, name)
	delete(m.NetworkLabels, name)
	return nil
}

func (m *MockEngine) UpdateContainerRestartPolicy(ctx context.Context, id, policy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.RestartPolicyUpdates = append(m.RestartPolicyUpdates, id+"="+policy)
	if c, ok := m.Containers[id]; ok {
		c.Spec.RestartPolicy = policy
		return nil
	}
	for _, c := range m.Containers {
		if c.Name == id {
			c.Spec.RestartPolicy = policy
			return nil
		}
	}
	return nil
}

func (m *MockEngine) CreateContainer(ctx context.Context, name, serverID string, spec games.ContainerSpec) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Seq++
	id := fmt.Sprintf("mock-%d", m.Seq)
	m.Containers[id] = &MockContainer{
		ID:   id,
		Name: name,
		Spec: spec,
	}
	return id, nil
}

func (m *MockEngine) StartContainer(ctx context.Context, id string) error {
	m.mu.Lock()
	c, ok := m.Containers[id]
	if ok {
		c.Running = true
		if c.Server != nil {
			_, _ = c.Server.Write([]byte("Done (1.2s)! For help, type \"help\"\n"))
		}
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("container %s not found", id)
	}
	return nil
}

func (m *MockEngine) StopContainer(ctx context.Context, id string, timeoutSec int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.Containers[id]; ok {
		if m.StopLeavesRunning {
			return nil
		}
		c.Running = false
		if c.Server != nil {
			_ = c.Server.Close()
			c.Server = nil
		}
	}
	return nil
}

func (m *MockEngine) KillContainer(ctx context.Context, id string) error {
	return m.StopContainer(ctx, id, 0)
}

func (m *MockEngine) RemoveContainer(ctx context.Context, id string, force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, c := range m.Containers {
		if k == id || c.Name == id {
			if c.Server != nil {
				_ = c.Server.Close()
			}
			delete(m.Containers, k)
		}
	}
	return nil
}

func (m *MockEngine) InspectContainer(ctx context.Context, id string) (*ContainerInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.Containers[id]
	if !ok {
		for _, cand := range m.Containers {
			if cand.Name == id || cand.ID == id {
				c = cand
				ok = true
				break
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("container %s not found", id)
	}
	state := "exited"
	if c.Running {
		state = "running"
	}
	return &ContainerInfo{
		ID:      c.ID,
		Names:   []string{"/" + c.Name},
		State:   state,
		Running: c.Running,
	}, nil
}

func (m *MockEngine) ListManagedContainers(ctx context.Context) ([]ContainerInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ContainerInfo
	for _, c := range m.Containers {
		state := "exited"
		if c.Running {
			state = "running"
		}
		out = append(out, ContainerInfo{ID: c.ID, Names: []string{"/" + c.Name}, State: state, Running: c.Running})
	}
	return out, nil
}

func (m *MockEngine) AttachContainer(ctx context.Context, id string) (net.Conn, *bufio.Reader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.Containers[id]
	if !ok {
		return nil, nil, fmt.Errorf("container %s not found", id)
	}
	clientConn, serverConn := net.Pipe()
	c.Server = serverConn

	// Echo stdin commands in mock container
	go func() {
		sc := bufio.NewScanner(serverConn)
		for sc.Scan() {
			txt := sc.Text()
			if txt == "stop" || txt == "exit" || txt == "end" {
				_, _ = serverConn.Write([]byte("Stopping server...\n"))
				m.mu.Lock()
				// Docker restarts unless-stopped containers automatically even on clean exit (0).
				c.Running = c.Spec.RestartPolicy == "unless-stopped"
				m.mu.Unlock()
				_ = serverConn.Close()
				return
			}
			_, _ = serverConn.Write([]byte("Executed: " + txt + "\n"))
		}
	}()

	return clientConn, bufio.NewReader(clientConn), nil
}

func (m *MockEngine) ContainerLogs(ctx context.Context, id string, tail int) (string, error) {
	return "", nil
}

func (m *MockEngine) StreamStats(ctx context.Context, id string) (<-chan ContainerStats, func(), error) {
	sctx, cancel := context.WithCancel(ctx)
	ch := make(chan ContainerStats, 2)
	go func() {
		defer close(ch)
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				select {
				case ch <- ContainerStats{CPUPercent: 12.5, MemoryBytes: 512 * 1024 * 1024, MemoryLimit: 2048 * 1024 * 1024, Timestamp: time.Now().UTC()}:
				default:
				}
			}
		}
	}()
	return ch, cancel, nil
}

func (m *MockEngine) RunEphemeral(ctx context.Context, spec games.ContainerSpec, emit func(string)) error {
	if emit != nil {
		emit("[MockDocker] Ran ephemeral task " + spec.Image)
	}
	return nil
}

func (m *MockEngine) ReapEphemeralContainers(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.Containers {
		if strings.HasPrefix(c.Name, "outpost-task-") {
			delete(m.Containers, id)
		}
	}
	return nil
}
