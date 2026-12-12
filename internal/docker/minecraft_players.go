package docker

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

type minecraftPlayerCache struct {
	mu          sync.Mutex
	containerID string
	lastCheck   time.Time
	count       *games.MinecraftPlayerCount
}

// MinecraftPlayers queries the managed game's status port. A public page's
// display address is never used as the probe target.
func (m *Manager) MinecraftPlayers(ctx context.Context, server *models.Server) *games.MinecraftPlayerCount {
	if server.Status != "running" || server.ContainerID == "" || server.Port <= 0 {
		return nil
	}
	m.mu.RLock()
	rt := m.runtimes[server.ID]
	m.mu.RUnlock()
	if rt == nil {
		return nil
	}
	cache := &rt.minecraftPlayers
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.containerID == server.ContainerID && time.Since(cache.lastCheck) < 5*time.Second {
		return cache.count
	}
	cache.containerID, cache.count = server.ContainerID, nil
	defer func() {
		if ctx.Err() == nil {
			cache.lastCheck = time.Now()
		} else {
			cache.lastCheck = time.Time{}
		}
	}()
	probeCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	container, err := m.engine.InspectContainer(probeCtx, server.ContainerID)
	if err != nil || !container.Running || container.Labels["outpost.server_id"] != server.ID {
		return nil
	}
	port := strconv.Itoa(server.Port)
	for _, ip := range container.GameAddresses {
		probe, cancelProbe := context.WithTimeout(probeCtx, 550*time.Millisecond)
		cache.count = games.QueryMinecraftPlayerCount(probe, server.Game, net.JoinHostPort(ip, port))
		cancelProbe()
		if cache.count != nil || probeCtx.Err() != nil {
			break
		}
	}
	return cache.count
}
