package updater

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

func (s *Service) UpdateCrossplayPlugins(srv *models.Server) (games.CrossplayReleases, error) {
	if s.runtime == nil {
		return games.CrossplayReleases{}, errors.New("game runtime is unavailable")
	}
	platform, ok := games.CrossplayPlatform(srv.Variant)
	if !ok {
		return games.CrossplayReleases{}, fmt.Errorf("Bedrock cross-play requires Paper, Purpur, Fabric, or Velocity (not %s)", srv.Variant)
	}
	var releases games.CrossplayReleases
	err := s.runtime.WithServerLock(srv.ID, func() error {
		ctx := s.runtime.DetachedContext()
		var err error
		releases, err = games.ResolveCrossplayPlugins(ctx, platform, srv.Version)
		if err != nil {
			return err
		}
		dataDir := s.cfg.ServerDataDir(srv.ID)
		if _, available := releases.Status(dataDir); !available {
			return nil
		}
		staging, err := releases.Stage(ctx, dataDir)
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		if err := s.cfg.SetContainerDataOwner(staging); err != nil {
			return err
		}
		return s.activateCrossplayPlugins(ctx, srv, staging)
	})
	return releases, err
}

func (s *Service) activateCrossplayPlugins(ctx context.Context, srv *models.Server, staging string) error {
	running, err := s.runtime.ContainerRunning(ctx, srv)
	if err != nil {
		return fmt.Errorf("inspect container before plugin update: %w", err)
	}
	if running {
		if err := s.runtime.StopLocked(ctx, srv); err != nil {
			return err
		}
		active, err := s.runtime.ContainerRunning(ctx, srv)
		if err != nil {
			return fmt.Errorf("inspect stopped container: %w", err)
		}
		if active {
			return errors.New("server must be stopped before updating cross-play plugins")
		}
	}
	dataDir := s.cfg.ServerDataDir(srv.ID)
	if err := files.RecoverServerDataDir(dataDir); err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := games.RecoverCrossplayPlugins(dataDir); err != nil {
		return err
	}
	if !running {
		if err := games.ActivateCrossplayPlugins(dataDir, staging, nil); err != nil {
			return err
		}
		if srv.Game == "velocity" {
			return games.SyncVelocityCrossplayPlugins(dataDir)
		}
		return nil
	}
	if err := s.runtime.StartWithStagedCrossplayLocked(ctx, srv, staging); err != nil {
		return errors.Join(err, s.runtime.StartLocked(ctx, srv))
	}
	return nil
}
