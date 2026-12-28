package docker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

const (
	stdinWriteTimeout   = 5 * time.Second
	startingFallback    = 12 * time.Second
	stopSaveWait        = 60 * time.Second
	dockerStopAfterCmd  = 90
	dockerStopNoCommand = 45
)

var ErrServerDeleted = errors.New("server has been deleted")

func stripConsoleNewlines(cmd string) string {
	cmd = strings.ReplaceAll(cmd, "\r", "")
	cmd = strings.ReplaceAll(cmd, "\n", "")
	return strings.TrimSpace(cmd)
}

func containerName(serverID string) string {
	return "outpost-" + serverID
}

func legacyContainerName(shortID string) string {
	if shortID == "" {
		return ""
	}
	return "outpost-" + shortID
}

func isContainerNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "no such") || strings.Contains(msg, "404")
}

func (m *Manager) DetachedContext() context.Context {
	m.mu.RLock()
	ctx := m.rootCtx
	m.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (m *Manager) opFor(serverID string) *serverOp {
	m.locksMu.Lock()
	defer m.locksMu.Unlock()
	if m.ops == nil {
		m.ops = make(map[string]*serverOp)
	}
	op, ok := m.ops[serverID]
	if !ok {
		op = &serverOp{}
		m.ops[serverID] = op
	}
	return op
}

// WithServerLock holds the per-server operation mutex for the duration of fn.
// Kill may bypass the mutex to interrupt a stuck operation.
// Inside fn, call the Locked variants so the lock is not taken twice.
func (m *Manager) WithServerLock(serverID string, fn func() error) error {
	return m.withStartIntent(serverID, m.opFor(serverID).startIntent(), fn)
}

func (m *Manager) withStartIntent(serverID string, intent context.Context, fn func() error) error {
	op := m.opFor(serverID)
	op.mu.Lock()
	defer op.mu.Unlock()
	if op.deleted {
		return ErrServerDeleted
	}
	op.active = intent
	defer func() { op.active = nil }()
	return fn()
}

// QueueStart snapshots the request before handing it to a goroutine so an
// intervening Kill also cancels work that has not reached the lock yet.
func (m *Manager) QueueStart(srv models.Server, restart bool) {
	m.queueStart(srv, restart, m.opFor(srv.ID).startIntent())
}

// QueueStartLocked carries the current operation's cancellation through a reinstall.
func (m *Manager) QueueStartLocked(srv models.Server) {
	m.queueStart(srv, false, m.opFor(srv.ID).active)
}

func (m *Manager) queueStart(srv models.Server, restart bool, intent context.Context) {
	go m.withStartIntent(srv.ID, intent, func() error {
		if restart {
			return m.RestartLocked(m.DetachedContext(), &srv)
		}
		return m.StartLocked(m.DetachedContext(), &srv)
	})
}

func (m *Manager) Start(ctx context.Context, srv *models.Server) error {
	return m.WithServerLock(srv.ID, func() error {
		return m.StartLocked(ctx, srv)
	})
}

func (m *Manager) Stop(ctx context.Context, srv *models.Server) error {
	return m.WithServerLock(srv.ID, func() error {
		return m.StopLocked(ctx, srv)
	})
}

// Kill force-stops the server. It is the escape hatch for a stuck server, so
// it does not wait behind a long operation (a backup, update, restore or
// scheduled action) holding the server lock: when the lock is busy it kills
// the container directly, and the busy operation sees the container exit.
func (m *Manager) Kill(ctx context.Context, srv *models.Server) error {
	op := m.opFor(srv.ID)
	op.cancelStarts()
	if op.mu.TryLock() {
		defer op.mu.Unlock()
		if op.deleted {
			return ErrServerDeleted
		}
		return m.KillLocked(ctx, srv)
	}
	m.mu.RLock()
	_, known := m.runtimes[srv.ID]
	m.mu.RUnlock()
	if !known && srv.ContainerID == "" {
		// Deleted, or never started by this panel: nothing to kill.
		return nil
	}
	return m.KillLocked(ctx, srv)
}

func (m *Manager) Restart(ctx context.Context, srv *models.Server) error {
	return m.WithServerLock(srv.ID, func() error {
		return m.RestartLocked(ctx, srv)
	})
}

func (m *Manager) RestartLocked(ctx context.Context, srv *models.Server) error {
	if err := m.opFor(srv.ID).active.Err(); err != nil {
		return err
	}
	if err := m.StopLocked(ctx, srv); err != nil {
		return err
	}
	return m.StartLocked(m.DetachedContext(), srv)
}

func (m *Manager) StartLocked(ctx context.Context, srv *models.Server) error {
	return m.startLocked(ctx, srv, true)
}

// StartWithStagedDataLocked starts a wipe-reinstall with the original world held
// for rollback. The caller must stop and release the previous container first.
func (m *Manager) StartWithStagedDataLocked(ctx context.Context, srv *models.Server, staging string) error {
	return files.ReplaceServerDataDir(staging, m.cfg.ServerDataDir(srv.ID), func() error {
		return m.startLocked(ctx, srv, false)
	})
}

// StartWithStagedCrossplayLocked keeps the previous plugin set available until
// Docker has accepted the replacement start.
func (m *Manager) StartWithStagedCrossplayLocked(ctx context.Context, srv *models.Server, staging string) error {
	return games.ActivateCrossplayPlugins(m.cfg.ServerDataDir(srv.ID), staging, func() error {
		return m.startLocked(ctx, srv, false)
	})
}

// PrepareContext enriches ctx with container user and proxy routing/secret context
// so both server startup and updates write consistent proxy configurations.
func (m *Manager) PrepareContext(ctx context.Context, srv *models.Server) (context.Context, error) {
	prepCtx := games.WithContainerUser(ctx, m.cfg.ContainerUser())
	if srv == nil || m.db == nil {
		return prepCtx, nil
	}
	if srv.Game == "velocity" {
		secret := srv.ProxySecret
		if secret == "" {
			cand, err := games.GenerateProxySecret()
			if err != nil {
				return nil, err
			}
			secret, err = m.db.EnsureProxySecret(srv.ID, cand)
			if err != nil {
				return nil, fmt.Errorf("ensure proxy secret: %w", err)
			}
			srv.ProxySecret = secret
		}
		routes, err := m.db.ListProxyRoutes(srv.ID)
		if err != nil {
			return nil, fmt.Errorf("load proxy routes: %w", err)
		}
		targets := make([]games.ProxyRouteTarget, 0, len(routes))
		var nets []string
		for _, r := range routes {
			addr := r.TargetAddress
			if r.BackendServerID != "" {
				backend, err := m.db.GetServer(r.BackendServerID)
				if err != nil || backend == nil {
					continue
				}
				addr = fmt.Sprintf("%s:%d", containerName(backend.ID), backend.Port)
				nets = append(nets, games.ProxyBackendNetworkName(srv.ShortID, backend.ShortID))
			}
			if addr == "" {
				continue
			}
			targets = append(targets, games.ProxyRouteTarget{
				Name:            r.Name,
				BackendServerID: r.BackendServerID,
				Address:         addr,
				Domains:         r.Domains,
				IsDefault:       r.IsDefault,
			})
		}
		pc := games.ProxyContext{Secret: secret, Routes: targets}
		if len(nets) > 0 {
			pc.NetworkName = nets[0]
			pc.ExtraNetworks = nets[1:]
		}
		prepCtx = games.WithProxyContext(prepCtx, pc)
	} else if srv.Game == "minecraft-java" && srv.ProxyID != "" {
		proxy, err := m.db.GetServer(srv.ProxyID)
		if err == nil && proxy != nil {
			secret := proxy.ProxySecret
			if secret == "" {
				cand, cerr := games.GenerateProxySecret()
				if cerr != nil {
					return nil, cerr
				}
				secret, err = m.db.EnsureProxySecret(proxy.ID, cand)
				if err != nil {
					return nil, fmt.Errorf("ensure parent proxy secret: %w", err)
				}
			}
			prepCtx = games.WithBackendProxyContext(prepCtx, games.BackendProxyContext{
				ProxyID:      proxy.ID,
				ProxyShortID: proxy.ShortID,
				ProxySecret:  secret,
				NetworkName:  games.ProxyBackendNetworkName(proxy.ShortID, srv.ShortID),
				HasGeyser:    proxy.GeyserPort != 0,
				ProxyDataDir: m.cfg.ServerDataDir(proxy.ID),
			})
		}
	}
	return prepCtx, nil
}

// proxyNetworkLabel marks every per-backend network created for one proxy so
// stale ones can be found and removed later.
func proxyNetworkLabel(proxyShortID string) (string, string) {
	return "outpost.proxy", proxyShortID
}

// ensureContainerNetworks creates the networks a container joins. For a Velocity
// proxy it also removes networks for backends that are no longer linked, and the
// legacy shared network; Docker refuses to remove one still in use, which is fine.
func (m *Manager) ensureContainerNetworks(ctx context.Context, srv *models.Server, spec *games.ContainerSpec) error {
	var labels map[string]string
	proxyShort := ""
	if srv.Game == "velocity" {
		proxyShort = srv.ShortID
	} else if srv.ProxyID != "" {
		if proxy, err := m.db.GetServer(srv.ProxyID); err == nil && proxy != nil {
			proxyShort = proxy.ShortID
		}
	}
	if proxyShort != "" {
		k, v := proxyNetworkLabel(proxyShort)
		labels = map[string]string{k: v}
	}
	wanted := map[string]bool{}
	for _, n := range append([]string{spec.NetworkName}, spec.ExtraNetworks...) {
		if n == "" || wanted[n] {
			continue
		}
		wanted[n] = true
		if err := m.engine.EnsureNetwork(ctx, n, labels); err != nil {
			return fmt.Errorf("network %s: %w", n, err)
		}
	}
	if srv.Game == "velocity" {
		k, v := proxyNetworkLabel(srv.ShortID)
		if existing, err := m.engine.ListNetworks(ctx, k+"="+v); err == nil {
			for _, n := range existing {
				if !wanted[n] {
					_ = m.engine.RemoveNetwork(ctx, n)
				}
			}
		}
		_ = m.engine.RemoveNetwork(ctx, games.LegacyProxyNetworkName(srv.ShortID))
	} else if srv.ShortID != "" {
		// A backend that was unlinked, or moved to another proxy, stays on its
		// old private network until it restarts; drop that network now.
		if existing, err := m.engine.ListNetworks(ctx, "outpost.managed=true"); err == nil {
			for _, n := range existing {
				if !wanted[n] && isBackendNetworkOf(n, srv.ShortID) {
					_ = m.engine.RemoveNetwork(ctx, n)
				}
			}
		}
	}
	return nil
}

// isBackendNetworkOf reports whether name is a per-backend proxy network
// ("outpost-proxy-<proxy>-<backend>") for the given backend.
func isBackendNetworkOf(name, backendShortID string) bool {
	rest, ok := strings.CutPrefix(name, "outpost-proxy-")
	if !ok {
		return false
	}
	proxyShort, backend, ok := strings.Cut(rest, "-")
	return ok && proxyShort != "" && backend == backendShortID
}

// RemoveProxyNetwork removes every network belonging to a deleted proxy.
func (m *Manager) RemoveProxyNetwork(ctx context.Context, shortID string) error {
	if strings.TrimSpace(shortID) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	k, v := proxyNetworkLabel(shortID)
	if nets, err := m.engine.ListNetworks(ctx, k+"="+v); err == nil {
		for _, n := range nets {
			_ = m.engine.RemoveNetwork(ctx, n)
		}
	}
	return m.engine.RemoveNetwork(ctx, games.LegacyProxyNetworkName(shortID))
}

// RemoveBackendNetwork removes the private network between a proxy and a
// backend that was unlinked. It fails harmlessly while a container still uses
// it; the proxy's next start removes it then.
func (m *Manager) RemoveBackendNetwork(ctx context.Context, proxyShortID, backendShortID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = m.engine.RemoveNetwork(ctx, games.ProxyBackendNetworkName(proxyShortID, backendShortID))
}

func (m *Manager) startLocked(ctx context.Context, srv *models.Server, recoverData bool) (result error) {
	intent := m.opFor(srv.ID).active
	if err := intent.Err(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = m.DetachedContext()
	}
	rt := m.getOrCreateRuntime(srv)
	rt.mu.Lock()
	if rt.deleted {
		rt.mu.Unlock()
		return ErrServerDeleted
	}
	if rt.status == "running" || rt.status == "starting" || rt.status == "installing" {
		rt.mu.Unlock()
		return errors.New("server is already running or starting")
	}
	rt.startIntent = intent
	rt.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(intent, cancel)
	defer cancel()
	defer stop()
	defer func() {
		if intent.Err() != nil {
			m.updateStatus(srv, rt, "offline")
			result = context.Canceled
		}
	}()

	drv, err := m.games.Get(srv.Game)
	if err != nil {
		return err
	}
	if err := m.engine.Ping(ctx); err != nil {
		rt.appendLog("[Outpost] Error: Docker daemon is not reachable (" + err.Error() + ")")
		m.updateStatus(srv, rt, "error")
		return err
	}
	if running, err := m.ContainerRunning(ctx, srv); err != nil {
		return fmt.Errorf("inspect container before starting: %w", err)
	} else if running {
		return errors.New("server container is already running")
	}

	m.updateStatus(srv, rt, "installing")
	rt.appendLog(fmt.Sprintf("[Outpost] Starting %s (%s %s)...", srv.Name, srv.Variant, srv.Version))

	// Configuration is regenerated from this moment, so only changes marked
	// before it are applied by this start.
	prepareStartedAt := time.Now()
	prepCtx, err := m.PrepareContext(ctx, srv)
	if err != nil {
		rt.appendLog("[Outpost] Proxy preparation failed: " + err.Error())
		m.updateStatus(srv, rt, "error")
		return err
	}
	dataDir := m.cfg.ServerDataDir(srv.ID)
	hostDataDir := m.cfg.HostServerDataDir(srv.ID)
	if recoverData {
		if err := files.RecoverServerDataDir(dataDir); err != nil {
			m.updateStatus(srv, rt, "error")
			return err
		}
		if srv.GeyserPort != 0 {
			if err := games.RecoverCrossplayPlugins(dataDir); err != nil {
				m.updateStatus(srv, rt, "error")
				return err
			}
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		m.updateStatus(srv, rt, "error")
		return err
	}
	if err := m.cfg.SetContainerDataOwner(dataDir); err != nil {
		m.updateStatus(srv, rt, "error")
		return fmt.Errorf("set game data ownership: %w", err)
	}
	spec, err := drv.Prepare(prepCtx, srv, dataDir, hostDataDir, m.engine, func(line string) {
		rt.appendLog(line)
	})
	if err != nil {
		rt.appendLog("[Outpost] Preparation failed: " + err.Error())
		m.updateStatus(srv, rt, "error")
		return err
	}
	if err := m.cfg.SetContainerDataOwner(dataDir); err != nil {
		m.updateStatus(srv, rt, "error")
		return fmt.Errorf("set prepared game data ownership: %w", err)
	}
	if spec.User == "" {
		spec.User = m.cfg.ContainerUser()
	}
	// A Velocity proxy is the players' entry point; never hide it on loopback,
	// even if an older panel version saved that setting.
	if srv.BindLoopback && spec.BindAddress == "" && srv.Game != "velocity" {
		spec.BindAddress = "127.0.0.1"
	}
	if srv.MemoryOverheadMB > 0 {
		spec.MemoryOverheadMB = srv.MemoryOverheadMB
	}
	if spec.RestartPolicy == "" && srv.RestartPolicy != "" {
		spec.RestartPolicy = srv.RestartPolicy
	}
	if srv.GeyserPort != 0 && srv.Game != "velocity" && strings.TrimSpace(m.cfg.PublicHost) != "" {
		spec.Cmd = slices.Insert(spec.Cmd, 1, "-DgeyserAdvertiseAddresses="+strings.TrimSpace(m.cfg.PublicHost))
	}
	spec.ExtraPorts = mergeExtraPorts(spec.Port, spec.Protocol, spec.ExtraPorts, srv.ExtraPorts)
	_ = m.db.UpdateServerBuilds(srv.ID, srv.InstalledBuild, srv.LatestBuild)
	_ = m.db.UpdateServerExtraPorts(srv.ID, srv.ExtraPorts)

	exists, err := m.engine.ImageExists(ctx, spec.Image)
	if err != nil {
		rt.appendLog("[Outpost] Docker check failed: " + err.Error())
		m.updateStatus(srv, rt, "error")
		return err
	}
	if !exists {
		rt.appendLog("[Outpost] Pulling Docker image " + spec.Image + "...")
		if err := m.engine.PullImage(ctx, spec.Image, func(line string) {
			rt.appendLog(line)
		}); err != nil {
			rt.appendLog("[Outpost] Image pull failed: " + err.Error())
			m.updateStatus(srv, rt, "error")
			return err
		}
	}

	name := containerName(srv.ID)
	// New containers use the server UUID. An already-running world is found by its
	// stored container id during Reconcile, so this rename does not orphan it.
	// Force-remove only a container inspect says is not running.
	for _, id := range []string{srv.ContainerID, name, legacyContainerName(srv.ShortID)} {
		if err := m.removeIfStopped(ctx, id); err != nil {
			rt.appendLog("[Outpost] Refusing to replace a running container: " + err.Error())
			m.updateStatus(srv, rt, "error")
			return err
		}
	}

	// Networks are set up after the old container is gone, so a proxy can drop
	// networks for backends that were unlinked.
	if err := m.ensureContainerNetworks(ctx, srv, spec); err != nil {
		rt.appendLog("[Outpost] Docker network failed: " + err.Error())
		m.updateStatus(srv, rt, "error")
		return err
	}

	if err := intent.Err(); err != nil {
		return err
	}
	cid, err := m.engine.CreateContainer(ctx, name, srv.ID, *spec)
	if err != nil {
		rt.appendLog("[Outpost] Failed to create container: " + err.Error())
		m.updateStatus(srv, rt, "error")
		return err
	}
	rt.mu.Lock()
	rt.containerID = cid
	rt.mu.Unlock()
	srv.ContainerID = cid
	m.updateStatus(srv, rt, "starting")

	if err := m.attachAndMonitor(ctx, srv, rt, drv, cid); err != nil {
		rt.appendLog("[Outpost] Attach failed: " + err.Error())
		m.cleanupFailedStart(rt, cid)
		m.updateStatus(srv, rt, "error")
		return err
	}
	// Docker may finish a start even if cancellation races its reply.
	err = intent.Err()
	if err == nil {
		err = m.engine.StartContainer(ctx, cid)
		if err == nil {
			err = intent.Err()
		}
	}
	if err != nil {
		rt.appendLog("[Outpost] Start failed: " + err.Error())
		m.cleanupFailedStart(rt, cid)
		m.updateStatus(srv, rt, "error")
		return err
	}
	if m.db != nil {
		if err := m.db.ClearRestartPending(srv.ID, prepareStartedAt); err != nil {
			log.Printf("clear pending restart for %s: %v", srv.Name, err)
		}
	}
	m.armStartingFallback(srv, rt, cid)
	return nil
}

func mergeExtraPorts(primary int, primaryProto string, lists ...[]models.PortAllocation) []models.PortAllocation {
	seen := map[string]bool{}
	if primary > 0 {
		if primaryProto == "" {
			primaryProto = "tcp"
		}
		seen[fmt.Sprintf("%d/%s", primary, primaryProto)] = true
	}
	var out []models.PortAllocation
	for _, list := range lists {
		for _, ep := range list {
			if ep.Port <= 0 {
				continue
			}
			proto := ep.Protocol
			if proto == "" {
				proto = "tcp"
			}
			key := fmt.Sprintf("%d/%s", ep.Port, proto)
			if seen[key] {
				continue
			}
			seen[key] = true
			ep.Protocol = proto
			out = append(out, ep)
		}
	}
	return out
}

func (m *Manager) removeIfStopped(ctx context.Context, idOrName string) error {
	if strings.TrimSpace(idOrName) == "" {
		return nil
	}
	info, err := m.engine.InspectContainer(ctx, idOrName)
	if err != nil {
		if isContainerNotFound(err) {
			return nil
		}
		return err
	}
	if info.Running {
		return fmt.Errorf("container %s is still running", idOrName)
	}
	id := info.ID
	if id == "" {
		id = idOrName
	}
	return m.engine.RemoveContainer(ctx, id, false)
}

func (m *Manager) ContainerRunning(ctx context.Context, srv *models.Server) (bool, error) {
	if srv == nil {
		return false, nil
	}
	rt := m.getOrCreateRuntime(srv)
	rt.mu.Lock()
	rtID := rt.containerID
	rt.mu.Unlock()
	// Stored ids still find older outpost-<short> containers. The deterministic
	// name catches a start that failed before the id was saved.
	var inspectErr error
	for _, id := range distinctIDs(rtID, srv.ContainerID, containerName(srv.ID), legacyContainerName(srv.ShortID)) {
		info, err := m.engine.InspectContainer(ctx, id)
		if err != nil {
			if isContainerNotFound(err) {
				continue
			}
			if inspectErr == nil {
				inspectErr = err
			}
			continue
		}
		if info != nil && info.Running {
			return true, nil
		}
	}
	if inspectErr != nil {
		return false, inspectErr
	}
	return false, nil
}

func distinctIDs(ids ...string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (m *Manager) cleanupFailedStart(rt *serverRuntime, cid string) {
	m.cancelStarting(rt)
	rt.mu.Lock()
	conn := rt.attachConn
	stopStats := rt.stopStats
	statsCID := rt.statsCID
	rt.attachGen++
	if rt.containerID == cid {
		rt.attachConn = nil
	}
	if statsCID == cid || statsCID == "" {
		rt.stopStats = nil
		rt.statsCID = ""
	}
	rt.mu.Unlock()
	if stopStats != nil {
		stopStats()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if cid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stopped, err := m.containerIsStopped(ctx, cid)
	if err != nil || !stopped {
		// Inspect did not show the container stopped. Keep the id so restore
		// and reconcile can still find it.
		return
	}
	rt.mu.Lock()
	if rt.containerID == cid {
		rt.containerID = ""
	}
	rt.mu.Unlock()
	_ = m.engine.RemoveContainer(ctx, cid, false)
}

// containerIsStopped reports whether inspect says cid is gone or not running.
// A running container is stopped once; if it is still running afterwards the
// result is false and the caller must keep the stored id.
func (m *Manager) containerIsStopped(ctx context.Context, cid string) (bool, error) {
	info, err := m.engine.InspectContainer(ctx, cid)
	if err != nil {
		if isContainerNotFound(err) {
			return true, nil
		}
		return false, err
	}
	if info == nil || !info.Running {
		return true, nil
	}
	_ = m.engine.StopContainer(ctx, cid, 10)
	info, err = m.engine.InspectContainer(ctx, cid)
	if err != nil {
		if isContainerNotFound(err) {
			return true, nil
		}
		return false, err
	}
	if info == nil {
		return true, nil
	}
	return !info.Running, nil
}

func (m *Manager) cancelStarting(rt *serverRuntime) {
	rt.mu.Lock()
	cancel := rt.cancelStarting
	rt.cancelStarting = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Manager) armStartingFallback(srv *models.Server, rt *serverRuntime, cid string) {
	m.cancelStarting(rt)
	sctx, cancel := context.WithCancel(context.Background())
	rt.mu.Lock()
	rt.cancelStarting = cancel
	rt.mu.Unlock()
	go func() {
		t := time.NewTimer(startingFallback)
		defer t.Stop()
		select {
		case <-sctx.Done():
			return
		case <-t.C:
		}
		rt.mu.Lock()
		ok := rt.status == "starting" && rt.containerID == cid && !rt.deleted
		rt.mu.Unlock()
		if !ok {
			return
		}
		info, err := m.engine.InspectContainer(context.Background(), cid)
		if err != nil || !info.Running {
			return
		}
		rt.mu.Lock()
		ok = rt.status == "starting" && rt.containerID == cid
		rt.mu.Unlock()
		if ok {
			m.updateStatus(srv, rt, "running")
		}
	}()
}

func (m *Manager) attachAndMonitor(ctx context.Context, srv *models.Server, rt *serverRuntime, drv games.Driver, cid string) error {
	conn, br, err := m.engine.AttachContainer(ctx, cid)
	if err != nil {
		return err
	}
	statsCh, cancelStats, statsErr := m.engine.StreamStats(context.Background(), cid)

	rt.mu.Lock()
	if rt.attachConn != nil && rt.attachConn != conn {
		_ = rt.attachConn.Close()
	}
	if rt.stopStats != nil {
		rt.stopStats()
		rt.stopStats = nil
	}
	rt.attachGen++
	gen := rt.attachGen
	rt.attachConn = conn
	rt.containerID = cid
	if statsErr == nil {
		rt.stopStats = cancelStats
		rt.statsCID = cid
	}
	exitCh := make(chan struct{})
	rt.exitCh = exitCh
	rt.mu.Unlock()
	if statsErr != nil && cancelStats != nil {
		cancelStats()
	}
	if statsErr == nil {
		go func() {
			for st := range statsCh {
				rt.setStats(st)
			}
		}()
	}
	// The reader outlives the operation and updates its own status snapshot.
	snapshot := *srv
	go m.readAttach(&snapshot, rt, drv, cid, conn, br, gen, exitCh)
	return nil
}

func (m *Manager) ownsAttach(rt *serverRuntime, gen uint64, cid string, conn net.Conn) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.attachGen == gen && rt.containerID == cid && rt.attachConn == conn
}

func (m *Manager) readAttach(srv *models.Server, rt *serverRuntime, drv games.Driver, cid string, conn net.Conn, br *bufio.Reader, gen uint64, exitCh chan struct{}) {
	defer conn.Close()
	scanner := bufio.NewScanner(br)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if !m.ownsAttach(rt, gen, cid, conn) {
			return
		}
		line := scanner.Text()
		rt.appendLog(line)
		if drv != nil && drv.IsReadyLine(line) {
			rt.mu.Lock()
			isStarting := rt.status == "starting" && rt.containerID == cid
			rt.mu.Unlock()
			if isStarting {
				m.updateStatus(srv, rt, "running")
			}
		}
	}
	m.finishAttach(srv, rt, drv, cid, conn, gen, exitCh)
}

func (m *Manager) finishAttach(srv *models.Server, rt *serverRuntime, drv games.Driver, cid string, conn net.Conn, gen uint64, exitCh chan struct{}) {
	if !m.ownsAttach(rt, gen, cid, conn) {
		return
	}
	info, ierr := m.engine.InspectContainer(context.Background(), cid)
	if !m.ownsAttach(rt, gen, cid, conn) {
		return
	}
	running := ierr == nil && info != nil && info.Running
	unknown := ierr != nil && !isContainerNotFound(ierr)
	if running || unknown {
		if m.shutting.Load() {
			return
		}
		if running {
			rt.appendLog("[Outpost] Log stream ended while the container is still running; reattaching.")
		} else {
			rt.appendLog("[Outpost] Could not inspect the container after the log stream ended; reattaching.")
		}
		if err := m.attachAndMonitor(context.Background(), srv, rt, drv, cid); err != nil {
			rt.appendLog("[Outpost] Reattach failed: " + err.Error())
		}
		return
	}

	rt.mu.Lock()
	if rt.attachGen != gen || rt.containerID != cid || rt.attachConn != conn {
		rt.mu.Unlock()
		return
	}
	if rt.statsCID == cid && rt.stopStats != nil {
		rt.stopStats()
		rt.stopStats = nil
		rt.statsCID = ""
	}
	rt.attachConn = nil
	rt.lastStats = nil
	wasStopping := rt.status == "stopping"
	intent := rt.startIntent
	rt.mu.Unlock()

	select {
	case <-exitCh:
	default:
		close(exitCh)
	}

	if wasStopping {
		rt.appendLog("[Outpost] Server stopped cleanly.")
	} else {
		rt.appendLog("[Outpost] Server process exited.")
	}
	rt.setPending(nil, nil)
	m.cancelStarting(rt)
	m.updateStatus(srv, rt, "offline")
	if !wasStopping && intent != nil && intent.Err() == nil && srv != nil && (srv.AutoStart || srv.RestartPolicy != "") && !m.shutting.Load() {
		srvCopy := *srv
		go m.autoStartWithBackoff(&srvCopy, intent)
	}
}

func (m *Manager) autoStartWithBackoff(srv *models.Server, intent context.Context) {
	delays := []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}
	for attempt, delay := range delays {
		select {
		case <-m.DetachedContext().Done():
			return
		case <-intent.Done():
			return
		case <-time.After(delay):
		}
		if m.shutting.Load() {
			return
		}
		fresh, err := m.db.GetServer(srv.ID)
		if err != nil || fresh == nil || (!fresh.AutoStart && fresh.RestartPolicy == "") {
			return
		}
		done := false
		lockErr := m.withStartIntent(fresh.ID, intent, func() error {
			if intent.Err() != nil {
				return intent.Err()
			}
			st := m.GetStatus(fresh.ID)
			if st == "running" || st == "starting" || st == "installing" || st == "stopping" {
				done = true
				return nil
			}
			running, ierr := m.ContainerRunning(context.Background(), fresh)
			if ierr != nil {
				done = true
				return ierr
			}
			if running {
				if fresh.RestartPolicy != "" {
					cid := fresh.ContainerID
					if cid == "" {
						cid = containerName(fresh.ID)
					}
					rt := m.getOrCreateRuntime(fresh)
					drv, _ := m.games.Get(fresh.Game)
					if aerr := m.attachAndMonitor(m.DetachedContext(), fresh, rt, drv, cid); aerr == nil {
						m.updateStatus(fresh, rt, "running")
					}
				}
				done = true
				return nil
			}
			if !fresh.AutoStart {
				return nil
			}
			if serr := m.StartLocked(m.DetachedContext(), fresh); serr == nil {
				done = true
			} else {
				log.Printf("auto-start %s attempt %d: %v", fresh.Name, attempt+1, serr)
			}
			return nil
		})
		if errors.Is(lockErr, ErrServerDeleted) || done {
			return
		}
	}
}

func (m *Manager) StopLocked(ctx context.Context, srv *models.Server) error {
	rt := m.getOrCreateRuntime(srv)
	rt.setPending(nil, nil)
	m.cancelStarting(rt)
	rt.mu.Lock()
	cid := rt.containerID
	if cid == "" {
		cid = srv.ContainerID
	}
	status := rt.status
	exitCh := rt.exitCh
	rt.mu.Unlock()

	// An empty stored id can still belong to the deterministic container name.
	adoptedRunningName := false
	if cid == "" {
		named := containerName(srv.ID)
		info, ierr := m.engine.InspectContainer(context.Background(), named)
		if ierr != nil && !isContainerNotFound(ierr) {
			return ierr
		}
		if ierr == nil && info != nil && info.Running {
			if info.ID != "" {
				cid = info.ID
			} else {
				cid = named
			}
			rt.mu.Lock()
			if rt.containerID == "" {
				rt.containerID = cid
			}
			rt.mu.Unlock()
			srv.ContainerID = cid
			adoptedRunningName = true
			m.updateStatus(srv, rt, status)
		}
	}

	if !adoptedRunningName && (status == "offline" || cid == "") {
		m.updateStatus(srv, rt, "offline")
		return nil
	}
	_, ierr := m.engine.InspectContainer(context.Background(), cid)
	if ierr != nil && isContainerNotFound(ierr) {
		rt.mu.Lock()
		if rt.containerID == cid {
			rt.containerID = ""
		}
		rt.mu.Unlock()
		srv.ContainerID = ""
		m.updateStatus(srv, rt, "offline")
		return nil
	}

	m.updateStatus(srv, rt, "stopping")
	if srv.RestartPolicy != "" {
		// Disable Docker auto-restart before graceful stdin stop so exit code 0 doesn't respawn.
		_ = m.engine.UpdateContainerRestartPolicy(context.Background(), cid, "")
	}
	stopCmd := ""
	var drv games.Driver
	if d, err := m.games.Get(srv.Game); err == nil {
		drv = d
		stopCmd = strings.TrimSpace(d.StopCommand())
	}
	dockerTimeout := dockerStopNoCommand
	if stopCmd == "" {
		rt.appendLog("[Outpost] No stdin stop command; stopping the container.")
	} else {
		rt.appendLog("[Outpost] Sending graceful stop command...")
		mark := m.consoleMark(rt)
		if err := m.SendCommand(srv.ID, stopCmd); err != nil {
			rt.appendLog("[Outpost] Stop command failed; stopping container.")
		} else if exitCh != nil {
			m.waitForStop(ctx, rt, drv, exitCh, mark)
		}
		dockerTimeout = dockerStopAfterCmd
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), time.Duration(dockerTimeout+20)*time.Second)
	defer cancel()
	stopErr := m.engine.StopContainer(stopCtx, cid, dockerTimeout)
	info, ierr := m.engine.InspectContainer(context.Background(), cid)
	if ierr != nil && isContainerNotFound(ierr) {
		m.updateStatus(srv, rt, "offline")
		return nil
	}
	if ierr == nil && info != nil && !info.Running {
		m.updateStatus(srv, rt, "offline")
		return nil
	}
	if ierr == nil && info != nil && info.Running {
		return fmt.Errorf("container %s is still running", cid)
	}
	if stopErr != nil && !isContainerNotFound(stopErr) {
		return stopErr
	}
	if ierr != nil {
		return ierr
	}
	m.updateStatus(srv, rt, "offline")
	return nil
}

func (m *Manager) waitForStop(ctx context.Context, rt *serverRuntime, drv games.Driver, exitCh <-chan struct{}, mark uint64) {
	timer := time.NewTimer(stopSaveWait)
	defer timer.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	needle := saveAck(drv)
	for {
		if needle != "" && rt.hasLogSince(mark, needle) {
			return
		}
		select {
		case <-exitCh:
			return
		case <-timer.C:
			rt.appendLog("[Outpost] Graceful stop timed out; stopping container...")
			return
		case <-ctx.Done():
			rt.appendLog("[Outpost] Stop was cancelled; stopping the container anyway.")
			return
		case <-tick.C:
		}
	}
}

func saveAck(drv games.Driver) string {
	if drv == nil {
		return ""
	}
	switch drv.ID() {
	case "minecraft-java", "minecraft-bedrock":
		return "Saved the game"
	default:
		return ""
	}
}

func (m *Manager) KillLocked(ctx context.Context, srv *models.Server) error {
	rt := m.getOrCreateRuntime(srv)
	rt.setPending(nil, nil)
	m.cancelStarting(rt)
	rt.mu.Lock()
	cid := rt.containerID
	if cid == "" {
		cid = srv.ContainerID
	}
	rt.mu.Unlock()
	if cid == "" {
		m.updateStatus(srv, rt, "offline")
		return nil
	}
	rt.appendLog("[Outpost] Force killing server container...")
	killCtx := ctx
	if killCtx == nil || killCtx.Err() != nil {
		killCtx = m.DetachedContext()
	}
	if srv.RestartPolicy != "" {
		_ = m.engine.UpdateContainerRestartPolicy(killCtx, cid, "")
	}
	if err := m.engine.KillContainer(killCtx, cid); err != nil && !isContainerNotFound(err) {
		return err
	}
	m.updateStatus(srv, rt, "offline")
	return nil
}

func (m *Manager) RemoveServerContainer(ctx context.Context, srv *models.Server) error {
	return m.WithServerLock(srv.ID, func() error {
		return m.DeleteLocked(ctx, srv)
	})
}

// ReleaseContainerLocked removes a stopped container without marking the server deleted.
func (m *Manager) ReleaseContainerLocked(ctx context.Context, srv *models.Server) error {
	rt := m.getOrCreateRuntime(srv)
	rt.setPending(nil, nil)
	m.cancelStarting(rt)
	rt.mu.Lock()
	cid := rt.containerID
	if cid == "" {
		cid = srv.ContainerID
	}
	conn := rt.attachConn
	stopStats := rt.stopStats
	rt.attachGen++
	rt.attachConn = nil
	rt.stopStats = nil
	rt.mu.Unlock()
	if stopStats != nil {
		stopStats()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if ctx == nil {
		ctx = m.DetachedContext()
	}
	if err := m.removeIfStopped(ctx, cid); err != nil {
		return err
	}
	if err := m.removeIfStopped(ctx, containerName(srv.ID)); err != nil {
		return err
	}
	if legacy := legacyContainerName(srv.ShortID); legacy != "" && legacy != containerName(srv.ID) {
		if err := m.removeIfStopped(ctx, legacy); err != nil {
			return err
		}
	}
	rt.mu.Lock()
	rt.containerID = ""
	rt.mu.Unlock()
	srv.ContainerID = ""
	m.updateStatus(srv, rt, "offline")
	return nil
}

// DeleteLocked removes a stopped container and drops the runtime entry.
// The caller must hold WithServerLock. The world directory is not removed here.
func (m *Manager) DeleteLocked(ctx context.Context, srv *models.Server) error {
	rt := m.getOrCreateRuntime(srv)
	rt.setPending(nil, nil)
	m.cancelStarting(rt)
	rt.mu.Lock()
	cid := rt.containerID
	if cid == "" {
		cid = srv.ContainerID
	}
	conn := rt.attachConn
	stopStats := rt.stopStats
	rt.attachGen++
	rt.attachConn = nil
	rt.stopStats = nil
	rt.mu.Unlock()
	if stopStats != nil {
		stopStats()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if ctx == nil {
		ctx = m.DetachedContext()
	}
	if err := m.removeIfStopped(ctx, cid); err != nil {
		return err
	}
	if err := m.removeIfStopped(ctx, containerName(srv.ID)); err != nil {
		return err
	}
	if legacy := legacyContainerName(srv.ShortID); legacy != "" && legacy != containerName(srv.ID) {
		if err := m.removeIfStopped(ctx, legacy); err != nil {
			return err
		}
	}
	rt.mu.Lock()
	rt.containerID = ""
	rt.deleted = true
	rt.status = "offline"
	rt.mu.Unlock()
	srv.ContainerID = ""
	srv.Status = "offline"
	_ = m.db.UpdateServerState(srv.ID, "offline", "")
	m.opFor(srv.ID).deleted = true
	m.mu.Lock()
	delete(m.runtimes, srv.ID)
	m.mu.Unlock()
	return nil
}

func (m *Manager) SendCommand(serverID, cmd string) error {
	return m.sendCommand(serverID, cmd, true)
}

// SendConsoleQuery uses the live console without stopping the game if its
// console connection fails. The caller supplies a fixed read-only command.
func (m *Manager) SendConsoleQuery(serverID, cmd string) error {
	return m.sendCommand(serverID, cmd, false)
}

func (m *Manager) sendCommand(serverID, cmd string, stopOnError bool) error {
	return m.sendCommandTo(serverID, cmd, stopOnError, "")
}

func (m *Manager) sendCommandTo(serverID, cmd string, stopOnError bool, expectedCID string) error {
	cmd = stripConsoleNewlines(cmd)
	if cmd == "" {
		return nil
	}
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return errors.New("server is offline")
	}
	rt.mu.Lock()
	conn := rt.attachConn
	cid := rt.containerID
	if expectedCID != "" && cid != expectedCID {
		rt.mu.Unlock()
		return errors.New("save hold container changed")
	}
	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(stdinWriteTimeout))
	}
	rt.mu.Unlock()
	if conn == nil {
		return errors.New("server console is not attached")
	}
	_, err := conn.Write([]byte(cmd + "\n"))
	rt.mu.Lock()
	if rt.attachConn == conn {
		_ = conn.SetWriteDeadline(time.Time{})
	}
	still := rt.attachConn == conn
	rt.mu.Unlock()
	if stopOnError && err != nil && still && cid != "" {
		stopCtx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_ = m.engine.StopContainer(stopCtx, cid, 20)
	}
	return err
}

func (m *Manager) consoleMark(rt *serverRuntime) uint64 {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.logNext
}

func (m *Manager) ConsoleMark(serverID string) uint64 {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return 0
	}
	return m.consoleMark(rt)
}

func (rt *serverRuntime) hasLogSince(mark uint64, substr string) bool {
	if substr == "" {
		return false
	}
	return rt.hasLogMatch(mark, func(line string) bool {
		return strings.Contains(line, substr)
	})
}

func (rt *serverRuntime) hasLogMatch(mark uint64, match func(string) bool) bool {
	if match == nil {
		return false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	start := 0
	if mark >= rt.logBase {
		start = int(mark - rt.logBase)
	}
	if start < 0 {
		start = 0
	}
	if start > len(rt.logs) {
		start = len(rt.logs)
	}
	for _, line := range rt.logs[start:] {
		if match(line) {
			return true
		}
	}
	return false
}

func (m *Manager) WaitForConsoleSince(ctx context.Context, serverID string, mark uint64, substr string, timeout time.Duration) error {
	if substr == "" {
		return errors.New("empty console wait")
	}
	return m.waitForConsole(ctx, serverID, mark, timeout, fmt.Sprintf("%q", substr), func(line string) bool {
		return strings.Contains(line, substr)
	})
}

func (m *Manager) WaitForConsoleMatch(ctx context.Context, serverID string, mark uint64, match func(string) bool, timeout time.Duration) error {
	if match == nil {
		return errors.New("empty console wait")
	}
	return m.waitForConsole(ctx, serverID, mark, timeout, "a completed save", match)
}

func (m *Manager) waitForConsole(ctx context.Context, serverID string, mark uint64, timeout time.Duration, what string, match func(string) bool) error {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return errors.New("server is offline")
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		if rt.hasLogMatch(mark, match) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

func (m *Manager) ArmSaveResume(serverID, cmd string) error {
	rt := m.runtimeByID(serverID)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.containerID == "" {
		return errors.New("missing container identity for save hold")
	}
	if err := m.db.RecordSaveResume(serverID, rt.containerID, cmd); err != nil {
		return err
	}
	rt.saveResume = cmd
	rt.saveContainer = rt.containerID
	return nil
}

func (m *Manager) ResumeSave(serverID string) error {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	rt.mu.Lock()
	cmd, cid := rt.saveResume, rt.saveContainer
	if cmd != "" && cid != rt.containerID {
		rt.mu.Unlock()
		return errors.New("save hold belongs to a different container")
	}
	rt.mu.Unlock()
	if cmd == "" {
		return nil
	}
	if err := m.sendCommandTo(serverID, cmd, false, cid); err != nil {
		return err
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.saveResume == cmd && rt.saveContainer == cid {
		if err := m.db.ClearSaveResume(serverID, cid); err != nil {
			return err
		}
		rt.saveContainer = ""
		rt.saveResume = ""
	}
	return nil
}

func (m *Manager) runtimeByID(serverID string) *serverRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.runtimes[serverID]; ok {
		return rt
	}
	rt := newServerRuntime(serverID, "offline", "")
	m.runtimes[serverID] = rt
	return rt
}

func (m *Manager) resumeAllSaves() {
	m.mu.RLock()
	rts := make([]*serverRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		rts = append(rts, rt)
	}
	m.mu.RUnlock()
	for _, rt := range rts {
		rt.mu.Lock()
		id := rt.serverID
		cmd := rt.saveResume
		rt.mu.Unlock()
		if cmd != "" && id != "" {
			_ = m.ResumeSave(id)
		}
	}
}

func (m *Manager) Reconcile(ctx context.Context) {
	m.ReapLeftoverTasks(ctx)
	servers, err := m.db.ListServers()
	if err != nil {
		log.Printf("reconcile list servers: %v", err)
		return
	}
	if err := m.engine.Ping(ctx); err != nil {
		log.Printf("warning: Docker daemon not reachable (%v); leaving stored status unchanged", err)
		return
	}
	for i := range servers {
		s := &servers[i]
		intent := m.opFor(s.ID).startIntent()
		rt := m.getOrCreateRuntime(s)
		rt.mu.Lock()
		rt.startIntent = intent
		rt.mu.Unlock()
		if s.ContainerID == "" {
			m.updateStatus(s, rt, "offline")
			if s.AutoStart {
				srvCopy := *s
				go m.autoStartWithBackoff(&srvCopy, intent)
			}
			continue
		}
		info, ierr := m.engine.InspectContainer(ctx, s.ContainerID)
		if ierr != nil && !isContainerNotFound(ierr) {
			log.Printf("reconcile %s: inspect failed (%v); not marking offline", s.Name, ierr)
			continue
		}
		if ierr == nil && info.Running {
			drv, _ := m.games.Get(s.Game)
			if logs, err := m.engine.ContainerLogs(ctx, s.ContainerID, 100); err == nil {
				for _, line := range strings.Split(logs, "\n") {
					rt.appendLog(line)
				}
			}
			if err := m.attachAndMonitor(ctx, s, rt, drv, s.ContainerID); err == nil {
				if err := m.recoverSave(s); err != nil {
					log.Printf("warning: autosave recovery failed for %s: %v", s.Name, err)
				}
				m.updateStatus(s, rt, "running")
				continue
			}
			log.Printf("reconcile %s: container is running but attach failed", s.Name)
			continue
		}
		m.updateStatus(s, rt, "offline")
		if s.AutoStart {
			srvCopy := *s
			go m.autoStartWithBackoff(&srvCopy, intent)
		}
	}
}

func (m *Manager) ReapLeftoverTasks(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.engine.ReapEphemeralContainers(ctx); err != nil {
		log.Printf("reap task containers: %v", err)
	}
}

func (m *Manager) Shutdown() {
	m.shutting.Store(true)
	m.resumeAllSaves()
	if m.rootCancel != nil {
		m.rootCancel()
	}
	m.mu.RLock()
	rts := make([]*serverRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		rts = append(rts, rt)
	}
	m.mu.RUnlock()
	for _, rt := range rts {
		rt.setPending(nil, nil)
		m.cancelStarting(rt)
		rt.mu.Lock()
		if rt.stopStats != nil {
			rt.stopStats()
			rt.stopStats = nil
		}
		if rt.attachConn != nil {
			_ = rt.attachConn.Close()
			rt.attachConn = nil
		}
		rt.attachGen++
		rt.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m.ReapLeftoverTasks(ctx)
}

func (m *Manager) updateStatus(srv *models.Server, rt *serverRuntime, status string) {
	rt.mu.Lock()
	rt.status = status
	cid := rt.containerID
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()
	if srv != nil {
		srv.Status = status
		srv.ContainerID = cid
	}
	ev := Event{Type: "status", Status: status}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
	if srv != nil {
		_ = m.db.UpdateServerState(srv.ID, status, cid)
		m.notifyStatus(srv.ID)
		if status == "running" && srv.Game == "velocity" && srv.GeyserPort != 0 {
			go m.syncProxyFloodgateKeys(srv.ID)
		}
	}
}

// syncProxyFloodgateKeys copies a running Velocity proxy's Floodgate key to its
// linked Paper/Purpur backends, so Bedrock players can join without a manual
// sync. Floodgate creates key.pem on the proxy's first start; a backend that is
// already running only loads the new key after a restart, so it is flagged.
// Offline backends pick the key up on their next start anyway.
func (m *Manager) syncProxyFloodgateKeys(proxyID string) {
	if m.db == nil {
		return
	}
	proxy, err := m.db.GetServer(proxyID)
	if err != nil || proxy == nil {
		return
	}
	proxyDir := m.cfg.ServerDataDir(proxy.ID)
	if !games.HasFloodgateKey(proxyDir) {
		return
	}
	backends, err := m.db.ListServersByProxy(proxy.ID)
	if err != nil {
		return
	}
	for _, b := range backends {
		if v := strings.ToLower(strings.TrimSpace(b.Variant)); v != "paper" && v != "purpur" {
			continue
		}
		backendDir := m.cfg.ServerDataDir(b.ID)
		changed := false
		err := m.WithServerLock(b.ID, func() error {
			if games.FloodgateKeyMatches(proxyDir, backendDir) {
				return nil
			}
			if _, err := games.SyncFloodgateKey(proxyDir, backendDir); err != nil {
				return err
			}
			changed = true
			return m.cfg.SetContainerDataOwner(backendDir)
		})
		if err != nil {
			log.Printf("sync Floodgate key from %s to %s: %v", proxy.Name, b.Name, err)
			continue
		}
		if changed {
			if st := m.GetStatus(b.ID); st == "running" || st == "starting" {
				_ = m.db.MarkRestartPending("Floodgate key updated from Velocity proxy "+proxy.Name, b.ID)
			}
		}
	}
}

// Only replay during startup. Reattaching mid-backup must not release an active hold.
func (m *Manager) recoverSave(s *models.Server) error {
	cid, cmd, err := m.db.PendingSaveResume(s.ID)
	if err != nil || cmd == "" {
		return err
	}
	if cid != s.ContainerID {
		return m.db.ClearSaveResume(s.ID, cid)
	}
	rt := m.runtimeByID(s.ID)
	rt.mu.Lock()
	rt.saveResume, rt.saveContainer = cmd, cid
	rt.mu.Unlock()
	return m.ResumeSave(s.ID)
}
