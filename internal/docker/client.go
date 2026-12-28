package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/games"
)

var ErrDockerUnavailable = errors.New("docker daemon unavailable")

type SystemInfo struct {
	ServerVersion string `json:"server_version"`
	OperatingSys  string `json:"operating_system"`
	Architecture  string `json:"architecture"`
	NCPU          int    `json:"ncpu"`
	MemTotal      int64  `json:"mem_total"`
}

type ContainerInfo struct {
	ID            string            `json:"Id"`
	Names         []string          `json:"Names"`
	State         string            `json:"State"`
	Status        string            `json:"Status"`
	Labels        map[string]string `json:"Labels"`
	Running       bool              `json:"-"`
	GameAddresses []string          `json:"-"`
	Mounts        []containerMount
}

type containerMount struct {
	Type, Name, Source, Destination string
}

type ContainerStats struct {
	CPUPercent    float64   `json:"cpu_percent"`
	MemoryBytes   uint64    `json:"memory_bytes"`
	MemoryCharged uint64    `json:"memory_charged_bytes"`
	MemoryAnon    *uint64   `json:"memory_anon_bytes,omitempty"`
	MemoryFile    *uint64   `json:"memory_file_bytes,omitempty"`
	MemorySwap    *uint64   `json:"memory_swap_bytes,omitempty"`
	MemoryLimit   uint64    `json:"memory_limit"`
	NetRxBytes    uint64    `json:"net_rx_bytes"`
	NetTxBytes    uint64    `json:"net_tx_bytes"`
	Timestamp     time.Time `json:"timestamp"`
}

type Engine interface {
	Ping(ctx context.Context) error
	Info(ctx context.Context) (*SystemInfo, error)
	ImageExists(ctx context.Context, ref string) (bool, error)
	PullImage(ctx context.Context, ref string, onProgress func(string)) error
	CreateContainer(ctx context.Context, name, serverID string, spec games.ContainerSpec) (string, error)
	EnsureNetwork(ctx context.Context, name string, labels map[string]string) error
	ListNetworks(ctx context.Context, label string) ([]string, error)
	RemoveNetwork(ctx context.Context, name string) error
	UpdateContainerRestartPolicy(ctx context.Context, id, policy string) error
	StartContainer(ctx context.Context, id string) error
	StopContainer(ctx context.Context, id string, timeoutSec int) error
	KillContainer(ctx context.Context, id string) error
	RemoveContainer(ctx context.Context, id string, force bool) error
	InspectContainer(ctx context.Context, id string) (*ContainerInfo, error)
	ListManagedContainers(ctx context.Context) ([]ContainerInfo, error)
	AttachContainer(ctx context.Context, id string) (net.Conn, *bufio.Reader, error)
	ContainerLogs(ctx context.Context, id string, tail int) (string, error)
	StreamStats(ctx context.Context, id string) (<-chan ContainerStats, func(), error)
	RunEphemeral(ctx context.Context, spec games.ContainerSpec, emit func(string)) error
	ReapEphemeralContainers(ctx context.Context) error
}

type HTTPClient struct {
	dockerHost string
	scheme     string
	baseURL    string
	sockPath   string
	tcpAddr    string
	http       *http.Client
	streamHTTP *http.Client
	dataVolume string
	dataRoot   string
}

// ConfigureDataMount sets the host root and optional Docker-managed volume
// used for game data and to identify this instance's installer containers.
func (c *HTTPClient) ConfigureDataMount(name, dataRoot string) {
	c.dataVolume = name
	c.dataRoot = path.Clean(dataRoot)
}

func NewHTTPClient(dockerHost string) *HTTPClient {
	c := &HTTPClient{dockerHost: dockerHost}
	if strings.HasPrefix(dockerHost, "unix://") {
		c.scheme = "unix"
		c.sockPath = strings.TrimPrefix(dockerHost, "unix://")
		c.baseURL = "http://docker"
	} else if strings.HasPrefix(dockerHost, "tcp://") {
		c.scheme = "tcp"
		c.tcpAddr = ensureDockerPort(strings.TrimPrefix(dockerHost, "tcp://"), "2375")
		c.baseURL = "http://" + c.tcpAddr
	} else if strings.HasPrefix(dockerHost, "http://") || strings.HasPrefix(dockerHost, "https://") {
		u, err := url.Parse(dockerHost)
		if err == nil {
			c.scheme = u.Scheme
			port := "2375"
			if u.Scheme == "https" {
				port = "2376"
			}
			c.tcpAddr = ensureDockerPort(u.Host, port)
			c.baseURL = strings.TrimRight(dockerHost, "/")
		}
	} else {
		c.scheme = "unix"
		c.sockPath = dockerHost
		c.baseURL = "http://docker"
	}

	dialFn := func(ctx context.Context, _, addr string) (net.Conn, error) {
		// HTTP transport wraps https itself. Attach dials and handshakes separately.
		return c.dialRaw(ctx)
	}
	tr := &http.Transport{
		DialContext:           dialFn,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	streamTr := &http.Transport{
		DialContext: dialFn,
	}
	c.http = &http.Client{Transport: tr, Timeout: 60 * time.Second}
	c.streamHTTP = &http.Client{Transport: streamTr}
	return c
}

func ensureDockerPort(host, defaultPort string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return host
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(host, defaultPort)
}

func (c *HTTPClient) dialRaw(ctx context.Context) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if c.scheme == "unix" {
		return d.DialContext(ctx, "unix", c.sockPath)
	}
	return d.DialContext(ctx, "tcp", c.tcpAddr)
}

func (c *HTTPClient) dial(ctx context.Context) (net.Conn, error) {
	conn, err := c.dialRaw(ctx)
	if err != nil || c.scheme != "https" {
		return conn, err
	}
	host, _, splitErr := net.SplitHostPort(c.tcpAddr)
	if splitErr != nil {
		host = c.tcpAddr
	}
	tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

func (c *HTTPClient) doJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrDockerUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, fmt.Errorf("docker API %s %s (%d): %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (c *HTTPClient) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/_ping", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDockerUnavailable, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("docker ping failed: %d", resp.StatusCode)
	}
	return nil
}

func (c *HTTPClient) Info(ctx context.Context) (*SystemInfo, error) {
	var raw struct {
		ServerVersion   string `json:"ServerVersion"`
		OperatingSystem string `json:"OperatingSystem"`
		Architecture    string `json:"Architecture"`
		NCPU            int    `json:"NCPU"`
		MemTotal        int64  `json:"MemTotal"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/info", nil, &raw); err != nil {
		return nil, err
	}
	return &SystemInfo{
		ServerVersion: raw.ServerVersion,
		OperatingSys:  raw.OperatingSystem,
		Architecture:  raw.Architecture,
		NCPU:          raw.NCPU,
		MemTotal:      raw.MemTotal,
	}, nil
}

func (c *HTTPClient) ImageExists(ctx context.Context, ref string) (bool, error) {
	code, err := c.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, nil)
	if code == http.StatusNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (c *HTTPClient) PullImage(ctx context.Context, ref string, onProgress func(string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/images/create?fromImage="+url.QueryEscape(ref), nil)
	if err != nil {
		return err
	}
	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDockerUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("pull image %s (%d): %s", ref, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	scanner := bufio.NewScanner(resp.Body)
	lastLayerStatus := ""
	for scanner.Scan() {
		var ev struct {
			Status string `json:"status"`
			ID     string `json:"id"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			continue
		}
		if ev.Error != "" {
			return fmt.Errorf("pull error: %s", ev.Error)
		}
		if onProgress != nil && ev.Status != "" {
			msg := ev.Status
			if ev.ID != "" {
				msg = ev.ID + ": " + ev.Status
			}
			if msg != lastLayerStatus && (strings.Contains(ev.Status, "Pulling") || strings.Contains(ev.Status, "Status") || strings.Contains(ev.Status, "Digest") || strings.Contains(ev.Status, "Pull complete")) {
				onProgress("[Docker] " + msg)
				lastLayerStatus = msg
			}
		}
	}
	return scanner.Err()
}

func (c *HTTPClient) EnsureNetwork(ctx context.Context, name string, labels map[string]string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	code, err := c.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil)
	if err == nil {
		return nil
	}
	if code != http.StatusNotFound {
		return err
	}
	req := map[string]any{
		"Name":           name,
		"Driver":         "bridge",
		"CheckDuplicate": true,
		"Labels":         networkLabels(labels),
	}
	code, err = c.doJSON(ctx, http.MethodPost, "/networks/create", req, nil)
	if code == http.StatusConflict {
		return nil
	}
	return err
}

func networkLabels(extra map[string]string) map[string]string {
	out := map[string]string{"outpost.managed": "true"}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// ListNetworks returns the names of networks carrying label ("key=value").
func (c *HTTPClient) ListNetworks(ctx context.Context, label string) ([]string, error) {
	filters, err := json.Marshal(map[string][]string{"label": {label}})
	if err != nil {
		return nil, err
	}
	var nets []struct {
		Name string `json:"Name"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/networks?filters="+url.QueryEscape(string(filters)), nil, &nets); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(nets))
	for _, n := range nets {
		out = append(out, n.Name)
	}
	return out, nil
}

func (c *HTTPClient) RemoveNetwork(ctx context.Context, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	code, err := c.doJSON(ctx, http.MethodDelete, "/networks/"+url.PathEscape(name), nil, nil)
	if code == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *HTTPClient) UpdateContainerRestartPolicy(ctx context.Context, id, policy string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	rp := map[string]any{"Name": "no"}
	switch strings.TrimSpace(policy) {
	case "on-failure":
		rp = map[string]any{"Name": "on-failure", "MaximumRetryCount": 5}
	case "unless-stopped":
		rp = map[string]any{"Name": "unless-stopped"}
	}
	req := map[string]any{"RestartPolicy": rp}
	code, err := c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/update", req, nil)
	if code == http.StatusNotFound {
		return nil
	}
	return err
}

func addPortBinding(exposed map[string]struct{}, bindings map[string][]map[string]string, hostIP string, port int, proto string) {
	if port <= 0 {
		return
	}
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	if proto == "" {
		proto = "tcp"
	}
	var protos []string
	if proto == "both" {
		protos = []string{"tcp", "udp"}
	} else {
		protos = []string{proto}
	}
	pStr := strconv.Itoa(port)
	for _, p := range protos {
		key := pStr + "/" + p
		exposed[key] = struct{}{}
		bindings[key] = []map[string]string{
			{"HostIp": hostIP, "HostPort": pStr},
		}
	}
}

func (c *HTTPClient) CreateContainer(ctx context.Context, name, serverID string, spec games.ContainerSpec) (string, error) {
	exposedPorts := map[string]struct{}{}
	portBindings := map[string][]map[string]string{}
	addPortBinding(exposedPorts, portBindings, spec.BindAddress, spec.Port, spec.Protocol)
	for _, ep := range spec.ExtraPorts {
		if ep.Port == spec.Port && ep.Protocol == spec.Protocol {
			continue
		}
		addPortBinding(exposedPorts, portBindings, spec.BindAddress, ep.Port, ep.Protocol)
	}

	memBytes := int64(spec.MemoryMB) * 1024 * 1024
	if memBytes <= 0 {
		memBytes = 1024 * 1024 * 1024
	}
	overheadMB := spec.MemoryOverheadMB
	if overheadMB <= 0 {
		overheadMB = 256
	}
	// Allow container overhead above JVM/game heap so OOM killer doesn't trip prematurely
	memLimit := memBytes + int64(overheadMB)*1024*1024
	nanoCPUs := int64(spec.CPULimit * 1e9)
	if nanoCPUs <= 0 {
		nanoCPUs = 2 * 1e9
	}

	hostConfig := map[string]any{
		"PortBindings": portBindings,
		"Memory":       memLimit,
		"NanoCpus":     nanoCPUs,
		"PidsLimit":    1024,
		"SecurityOpt":  []string{"no-new-privileges:true"},
		"CapDrop":      []string{"ALL"},
		"LogConfig": map[string]any{
			"Type": "json-file",
			"Config": map[string]string{
				"max-size": "10m",
				"max-file": "5",
			},
		},
	}
	if spec.NetworkName != "" {
		hostConfig["NetworkMode"] = spec.NetworkName
	}
	switch spec.RestartPolicy {
	case "on-failure":
		hostConfig["RestartPolicy"] = map[string]any{"Name": "on-failure", "MaximumRetryCount": 5}
	case "unless-stopped":
		hostConfig["RestartPolicy"] = map[string]any{"Name": "unless-stopped"}
	}
	if c.dataVolume == "" {
		hostConfig["Binds"] = []string{spec.HostDataDir + ":/data"}
	} else {
		subpath, ok := strings.CutPrefix(path.Clean(spec.HostDataDir), path.Join(c.dataRoot, "servers")+"/")
		if !ok || subpath == "" || strings.Contains(subpath, "/") {
			return "", fmt.Errorf("game data path must be a single server directory in the Outpost data volume")
		}
		hostConfig["Mounts"] = []map[string]any{{
			"Type": "volume", "Source": c.dataVolume, "Target": "/data",
			"VolumeOptions": map[string]any{"Subpath": "servers/" + subpath, "NoCopy": true},
		}}
	}
	if spec.StopSignal != "" {
		hostConfig["StopSignal"] = spec.StopSignal
	}
	if strings.Contains(spec.Image, "itzg/") || (strings.Contains(spec.Image, "steamcmd/") && spec.User == "") {
		hostConfig["CapAdd"] = []string{"CHOWN", "SETUID", "SETGID", "DAC_OVERRIDE"}
	}

	env := append([]string(nil), spec.Env...)
	userField := ""
	if spec.User != "" {
		if strings.Contains(spec.Image, "itzg/") {
			if parts := strings.SplitN(spec.User, ":", 2); len(parts) == 2 {
				env = append(env, "UID="+parts[0], "GID="+parts[1])
			}
		} else {
			userField = spec.User
		}
	}

	payload := map[string]any{
		"Image":        spec.Image,
		"Cmd":          spec.Cmd,
		"Env":          env,
		"WorkingDir":   spec.WorkingDir,
		"Tty":          true,
		"OpenStdin":    true,
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"ExposedPorts": exposedPorts,
		"Labels": map[string]string{
			"outpost.managed":   "true",
			"outpost.server_id": serverID,
		},
		"HostConfig": hostConfig,
	}
	if userField != "" {
		payload["User"] = userField
	}
	if len(spec.Entrypoint) > 0 {
		payload["Entrypoint"] = spec.Entrypoint
	}

	var res struct {
		ID string `json:"Id"`
	}
	path := "/containers/create?name=" + url.QueryEscape(name)
	if _, err := c.doJSON(ctx, http.MethodPost, path, payload, &res); err != nil {
		return "", err
	}
	for _, netName := range spec.ExtraNetworks {
		if netName == "" || netName == spec.NetworkName {
			continue
		}
		body := map[string]any{"Container": res.ID}
		if _, err := c.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(netName)+"/connect", body, nil); err != nil {
			_ = c.RemoveContainer(ctx, res.ID, true)
			return "", fmt.Errorf("connect container to network %s: %w", netName, err)
		}
	}
	return res.ID, nil
}

func (c *HTTPClient) StartContainer(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil)
	return err
}

func (c *HTTPClient) StopContainer(ctx context.Context, id string, timeoutSec int) error {
	_, err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/containers/%s/stop?t=%d", id, timeoutSec), nil, nil)
	return err
}

func (c *HTTPClient) KillContainer(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/containers/"+id+"/kill", nil, nil)
	return err
}

func (c *HTTPClient) RemoveContainer(ctx context.Context, id string, force bool) error {
	q := ""
	if force {
		q = "?force=true"
	}
	code, err := c.doJSON(ctx, http.MethodDelete, "/containers/"+id+q, nil, nil)
	if code == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *HTTPClient) InspectContainer(ctx context.Context, id string) (*ContainerInfo, error) {
	var raw struct {
		ID    string `json:"Id"`
		Name  string `json:"Name"`
		State struct {
			Status  string `json:"Status"`
			Running bool   `json:"Running"`
		} `json:"State"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		NetworkSettings struct {
			Networks map[string]struct {
				Gateway   string `json:"Gateway"`
				IPAddress string `json:"IPAddress"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/containers/"+id+"/json", nil, &raw); err != nil {
		return nil, err
	}
	var gameAddresses []string
	for _, network := range raw.NetworkSettings.Networks {
		if net.ParseIP(network.Gateway) != nil {
			gameAddresses = append(gameAddresses, network.Gateway)
		}
		if net.ParseIP(network.IPAddress) != nil {
			gameAddresses = append(gameAddresses, network.IPAddress)
		}
	}
	return &ContainerInfo{
		ID:            raw.ID,
		Names:         []string{raw.Name},
		State:         raw.State.Status,
		Labels:        raw.Config.Labels,
		Running:       raw.State.Running,
		GameAddresses: gameAddresses,
	}, nil
}

func (c *HTTPClient) ListManagedContainers(ctx context.Context) ([]ContainerInfo, error) {
	filter := url.QueryEscape(`{"label":["outpost.managed=true"]}`)
	var list []ContainerInfo
	if _, err := c.doJSON(ctx, http.MethodGet, "/containers/json?all=true&filters="+filter, nil, &list); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Running = strings.EqualFold(list[i].State, "running")
	}
	return list, nil
}

func (c *HTTPClient) AttachContainer(ctx context.Context, id string) (net.Conn, *bufio.Reader, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrDockerUnavailable, err)
	}
	reqLine := fmt.Sprintf("POST /containers/%s/attach?stream=1&stdin=1&stdout=1&stderr=1 HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n", id)
	if _, err := conn.Write([]byte(reqLine)); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("attach failed with status %d", resp.StatusCode)
	}
	return conn, br, nil
}

func (c *HTTPClient) ContainerLogs(ctx context.Context, id string, tail int) (string, error) {
	u := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1&tail=%d", c.baseURL, id, tail)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("docker logs %s (%d): %s", id, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *HTTPClient) StreamStats(ctx context.Context, id string) (<-chan ContainerStats, func(), error) {
	sctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.baseURL+"/containers/"+id+"/stats?stream=true", nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		cancel()
		return nil, nil, fmt.Errorf("stats stream error %d", resp.StatusCode)
	}

	ch := make(chan ContainerStats, 4)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		dec := json.NewDecoder(resp.Body)
		for {
			var raw dockerRawStats
			if err := dec.Decode(&raw); err != nil {
				return
			}
			st := computeStats(&raw)
			select {
			case ch <- st:
			case <-sctx.Done():
				return
			default:
			}
		}
	}()
	return ch, cancel, nil
}

func (c *HTTPClient) RunEphemeral(ctx context.Context, spec games.ContainerSpec, emit func(string)) error {
	exists, err := c.ImageExists(ctx, spec.Image)
	if err != nil {
		return err
	}
	if !exists {
		if emit != nil {
			emit("[Docker] Pulling image " + spec.Image + "...")
		}
		if err := c.PullImage(ctx, spec.Image, emit); err != nil {
			return err
		}
	}
	name := fmt.Sprintf("outpost-task-%d", time.Now().UnixNano())
	cid, err := c.CreateContainer(ctx, name, "ephemeral", spec)
	if err != nil {
		return err
	}
	defer func() {
		_ = c.RemoveContainer(context.Background(), cid, true)
	}()

	conn, br, err := c.AttachContainer(ctx, cid)
	if err == nil {
		defer conn.Close()
		go func() {
			sc := bufio.NewScanner(br)
			for sc.Scan() {
				if emit != nil {
					emit(sc.Text())
				}
			}
		}()
	}

	if err := c.StartContainer(ctx, cid); err != nil {
		return err
	}

	// Wait for container exit using streamHTTP (no 60s cap for long installers like Forge)
	waitReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/containers/"+cid+"/wait", nil)
	if err != nil {
		return err
	}
	waitResp, err := c.streamHTTP.Do(waitReq)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDockerUnavailable, err)
	}
	defer waitResp.Body.Close()
	if waitResp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(waitResp.Body, 4096))
		return fmt.Errorf("docker wait (%d): %s", waitResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var waitRes struct {
		StatusCode int64 `json:"StatusCode"`
		Error      *struct {
			Message string `json:"Message"`
		} `json:"Error"`
	}
	if err := json.NewDecoder(waitResp.Body).Decode(&waitRes); err != nil {
		return fmt.Errorf("decode wait response: %w", err)
	}
	if waitRes.Error != nil && waitRes.Error.Message != "" {
		return errors.New(waitRes.Error.Message)
	}
	if waitRes.StatusCode != 0 {
		return fmt.Errorf("ephemeral task exited with status code %d", waitRes.StatusCode)
	}
	return nil
}

func (c *HTTPClient) ReapEphemeralContainers(ctx context.Context) error {
	filter := url.QueryEscape(`{"label":["outpost.managed=true","outpost.server_id=ephemeral"]}`)
	var list []ContainerInfo
	if _, err := c.doJSON(ctx, http.MethodGet, "/containers/json?all=true&filters="+filter, nil, &list); err != nil {
		return err
	}
	var errs []error
	for _, info := range list {
		if info.ID == "" || info.Labels["outpost.managed"] != "true" ||
			info.Labels["outpost.server_id"] != "ephemeral" || !c.ownsTaskMount(info.Mounts) {
			continue
		}
		if strings.EqualFold(info.State, "running") {
			_ = c.StopContainer(ctx, info.ID, 5)
		}
		if err := c.RemoveContainer(ctx, info.ID, true); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *HTTPClient) ownsTaskMount(mounts []containerMount) bool {
	for _, mount := range mounts {
		if mount.Destination != "/data" {
			continue
		}
		if c.dataVolume != "" {
			return mount.Type == "volume" && mount.Name == c.dataVolume
		}
		root := path.Join(c.dataRoot, "servers") + "/"
		serverDir, ok := strings.CutPrefix(path.Clean(mount.Source), root)
		return c.dataRoot != "" && mount.Type == "bind" && ok && serverDir != "" && !strings.Contains(serverDir, "/")
	}
	return false
}

type dockerRawStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
}

func computeStats(raw *dockerRawStats) ContainerStats {
	var cpuDelta, sysDelta float64
	if raw.CPUStats.CPUUsage.TotalUsage >= raw.PreCPUStats.CPUUsage.TotalUsage {
		cpuDelta = float64(raw.CPUStats.CPUUsage.TotalUsage - raw.PreCPUStats.CPUUsage.TotalUsage)
	}
	if raw.CPUStats.SystemCPUUsage >= raw.PreCPUStats.SystemCPUUsage {
		sysDelta = float64(raw.CPUStats.SystemCPUUsage - raw.PreCPUStats.SystemCPUUsage)
	}
	cpus := raw.CPUStats.OnlineCPUs
	if cpus <= 0 {
		cpus = 1
	}
	var cpuPct float64
	if sysDelta > 0 && cpuDelta > 0 {
		cpuPct = (cpuDelta / sysDelta) * float64(cpus) * 100.0
	}

	// Prefer hierarchical v1 counters. Missing fields and measured zeros
	// have different meanings, especially for swap on cgroup v2.
	counter := func(keys ...string) *uint64 {
		for _, key := range keys {
			if v, ok := raw.MemoryStats.Stats[key]; ok {
				return &v
			}
		}
		return nil
	}
	memUsed := raw.MemoryStats.Usage
	if inactive := counter("total_inactive_file", "inactive_file", "total_cache", "cache"); inactive != nil && *inactive <= memUsed {
		memUsed -= *inactive
	}

	var rx, tx uint64
	for _, n := range raw.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}

	return ContainerStats{
		CPUPercent:    cpuPct,
		MemoryBytes:   memUsed,
		MemoryCharged: raw.MemoryStats.Usage,
		MemoryAnon:    counter("anon", "total_rss", "rss"),
		MemoryFile:    counter("file", "total_cache", "cache"),
		MemorySwap:    counter("total_swap", "swap"),
		MemoryLimit:   raw.MemoryStats.Limit,
		NetRxBytes:    rx,
		NetTxBytes:    tx,
		Timestamp:     time.Now().UTC(),
	}
}
