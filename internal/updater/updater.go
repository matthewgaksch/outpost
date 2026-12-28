package updater

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

type Service struct {
	cfg     *config.Config
	db      *db.DB
	games   *games.Registry
	runtime *docker.Manager

	stopCh chan struct{}
	once   sync.Once

	lastChecksum   string
	selfMu         sync.Mutex
	applyMu        sync.Mutex
	selfCache      *SelfUpdateInfo
	selfChecked    time.Time
	releaseAPIBase string
}

func NewService(cfg *config.Config, database *db.DB, reg *games.Registry, runtime *docker.Manager) *Service {
	return &Service{
		cfg:            cfg,
		db:             database,
		games:          reg,
		runtime:        runtime,
		stopCh:         make(chan struct{}),
		releaseAPIBase: "https://api.github.com",
	}
}

func (s *Service) Start() {
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.CheckAll(context.Background())
			}
		}
	}()
}

func (s *Service) Stop() {
	s.once.Do(func() {
		close(s.stopCh)
	})
}

func (s *Service) CheckAll(ctx context.Context) {
	servers, err := s.db.ListServers()
	if err != nil {
		return
	}
	for i := range servers {
		srv := &servers[i]
		_, updateAvailable, err := s.CheckServer(ctx, srv)
		if err != nil {
			continue
		}
		if updateAvailable && srv.AutoUpdate {
			announced := s.announceAutoUpdate(ctx, srv)
			if err := s.applyAutomatic(ctx, srv, announced); err != nil {
				log.Printf("auto-update failed for %s: %v", srv.Name, err)
			}
		}
	}
}

// The countdown deliberately does not hold the lifecycle lock. Re-read the
// decision under that lock so an administrator can cancel or change builds.
func (s *Service) applyAutomatic(ctx context.Context, snapshot *models.Server, announced bool) error {
	apply := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stopCh:
			return nil
		default:
		}
		current, err := s.db.GetServer(snapshot.ID)
		if err != nil {
			return err
		}
		if !current.AutoUpdate || current.Game != snapshot.Game || current.Variant != snapshot.Variant ||
			current.Version != snapshot.Version || current.InstalledBuild != snapshot.InstalledBuild ||
			current.LatestBuild != snapshot.LatestBuild || current.GeyserPort != snapshot.GeyserPort {
			if announced && s.runtime != nil {
				_ = s.runtime.SendConsoleQuery(current.ID, "say Automatic update cancelled because server settings changed.")
			}
			return nil
		}
		work := ctx
		if s.runtime != nil {
			work = s.runtime.DetachedContext()
			if announced {
				_ = s.runtime.SendConsoleQuery(current.ID, "say Restarting now to apply the update. Back in about a minute!")
			}
		}
		return s.ApplyUpdateUnderLock(work, current)
	}
	if s.runtime == nil {
		return apply()
	}
	return s.runtime.WithServerLock(snapshot.ID, apply)
}

// autoUpdateWarningSteps counts down an in-game warning before an automatic
// update restarts a running Minecraft server: warn at 5 minutes, 1 minute,
// and 10 seconds, then apply the update.
var autoUpdateWarningSteps = []struct {
	remaining time.Duration
	wait      time.Duration
}{
	{5 * time.Minute, 4 * time.Minute},
	{time.Minute, 50 * time.Second},
	{10 * time.Second, 10 * time.Second},
}

func autoUpdateWarningMessage(remaining time.Duration) string {
	return docker.FormatCountdownMessage(
		"Server restarting for an update in {time}. Please wrap up and log off.", remaining)
}

// announceAutoUpdate warns players through the server console before an
// automatic update restarts their server. Only Minecraft servers get the
// countdown (they understand `say`); other games update as before. A console
// failure never blocks the update.
func (s *Service) announceAutoUpdate(ctx context.Context, srv *models.Server) bool {
	if s.runtime == nil {
		return false
	}
	if srv.Game != "minecraft-java" && srv.Game != "minecraft-bedrock" {
		return false
	}
	running, err := s.runtime.ContainerRunning(ctx, srv)
	if err != nil || !running {
		return false
	}
	for _, step := range autoUpdateWarningSteps {
		if err := s.runtime.SendConsoleQuery(srv.ID, "say "+autoUpdateWarningMessage(step.remaining)); err != nil {
			log.Printf("auto-update: could not announce restart on %s: %v", srv.Name, err)
			return false
		}
		if !s.waitForAnnouncement(ctx, step.wait) {
			return false
		}
	}
	return true
}

func (s *Service) waitForAnnouncement(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-s.stopCh:
		return false
	case <-timer.C:
		return true
	}
}

func (s *Service) CheckServer(ctx context.Context, srv *models.Server) (*games.ResolvedBuild, bool, error) {
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		return nil, false, err
	}
	resolved, err := games.ResolveServerBuild(ctx, drv, srv)
	if err != nil {
		return nil, false, err
	}
	srv.LatestBuild = resolved.BuildID
	if err := s.db.UpdateServerLatestBuild(srv.ID, resolved.BuildID); err != nil {
		return nil, false, err
	}
	updateAvailable := (srv.InstalledBuild != "" || srv.GeyserPort != 0) && resolved.BuildID != "" && srv.InstalledBuild != resolved.BuildID
	return resolved, updateAvailable, nil
}

func (s *Service) ApplyUpdate(_ context.Context, srv *models.Server) error {
	if s.runtime == nil {
		return s.ApplyUpdateUnderLock(context.Background(), srv)
	}
	return s.runtime.WithServerLock(srv.ID, func() error {
		return s.ApplyUpdateUnderLock(s.runtime.DetachedContext(), srv)
	})
}

// ApplyUpdateUnderLock applies an update. The caller must hold the server operation lock when a runtime is configured.
func (s *Service) ApplyUpdateUnderLock(ctx context.Context, srv *models.Server) error {
	drv, err := s.games.Get(srv.Game)
	if err != nil {
		return err
	}
	resolved, err := games.ResolveServerBuild(ctx, drv, srv)
	if err != nil {
		return err
	}
	if resolved.Version != "" && !strings.EqualFold(resolved.Version, "latest") && !strings.EqualFold(srv.Version, "latest") && !strings.EqualFold(srv.Version, "LATEST") {
		// Keep an explicit pin. Latest-track servers adopt the resolved version.
	}
	if strings.EqualFold(srv.Version, "latest") || strings.EqualFold(srv.Version, "LATEST") || srv.Version == "" {
		if resolved.Version != "" && !strings.EqualFold(resolved.Version, "latest") && !strings.EqualFold(resolved.Version, "LATEST") {
			srv.Version = resolved.Version
			_ = s.db.UpdateServer(srv)
		}
	}

	wasRunning := false
	prevBuild := srv.InstalledBuild
	if s.runtime != nil {
		running, err := s.runtime.ContainerRunning(ctx, srv)
		if err != nil {
			return fmt.Errorf("inspect container before update: %w", err)
		}
		if running {
			wasRunning = true
			if err := s.runtime.StopLocked(ctx, srv); err != nil {
				return err
			}
			if running, err := s.runtime.ContainerRunning(ctx, srv); err != nil {
				return fmt.Errorf("inspect container after stopping for update: %w", err)
			} else if running {
				return fmt.Errorf("server container is still running")
			}
		}
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	if err := files.RecoverServerDataDir(dataDir); err != nil {
		return err
	}
	if srv.GeyserPort != 0 {
		if err := games.RecoverCrossplayPlugins(dataDir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := s.cfg.SetContainerDataOwner(dataDir); err != nil {
		return fmt.Errorf("set game data ownership: %w", err)
	}
	hostDataDir := s.cfg.HostServerDataDir(srv.ID)
	if games.IsSteamCMDGame(srv.Game) {
		_ = games.WriteSteamForceUpdateSentinel(dataDir)
	}
	srv.InstalledBuild = ""

	var engine games.ContainerRunner
	prepCtx := games.WithContainerUser(ctx, s.cfg.ContainerUser())
	if s.runtime != nil {
		engine = s.runtime.Engine()
		if enriched, perr := s.runtime.PrepareContext(ctx, srv); perr == nil {
			prepCtx = enriched
		} else {
			return perr
		}
	}
	_, err = drv.Prepare(prepCtx, srv, dataDir, hostDataDir, engine, func(string) {})
	if err == nil {
		err = s.cfg.SetContainerDataOwner(dataDir)
	}
	if err != nil {
		srv.InstalledBuild = prevBuild
		if wasRunning && s.runtime != nil {
			_ = s.runtime.StartLocked(ctx, srv)
		}
		return err
	}
	if srv.InstalledBuild == "" {
		srv.InstalledBuild = resolved.BuildID
	}
	srv.LatestBuild = resolved.BuildID
	if err := s.db.UpdateServerBuilds(srv.ID, srv.InstalledBuild, srv.LatestBuild); err != nil {
		return err
	}
	if wasRunning && s.runtime != nil {
		return s.runtime.StartLocked(ctx, srv)
	}
	return nil
}
