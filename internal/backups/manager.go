package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
)

var ErrBackupLocked = errors.New("backup is locked and cannot be deleted")
var ErrBackupNotReady = errors.New("backup is not ready for download")
var ErrBackupSuperseded = errors.New("a newer backup superseded this archive during upload")
var ErrBackupPublishing = errors.New("backup is still being uploaded; try again when it finishes")

// gameRuntime is the Docker control surface backups need. *docker.Manager implements it.
type gameRuntime interface {
	WithServerLock(serverID string, fn func() error) error
	GetStatus(serverID string) string
	ArmSaveResume(serverID, cmd string) error
	ResumeSave(serverID string) error
	ConsoleMark(serverID string) uint64
	SendCommand(serverID, cmd string) error
	WaitForConsoleMatch(ctx context.Context, serverID string, mark uint64, match func(string) bool, timeout time.Duration) error
	DetachedContext() context.Context
	ContainerRunning(ctx context.Context, srv *models.Server) (bool, error)
	StopLocked(ctx context.Context, srv *models.Server) error
}

type Manager struct {
	cfg     *config.Config
	db      *db.DB
	runtime gameRuntime

	// publishing holds backups whose archive is finished but which are still
	// being uploaded without the server lock. They cannot be deleted yet.
	publishMu  sync.Mutex
	publishing map[string]chan struct{}
}

func NewManager(cfg *config.Config, database *db.DB, runtime gameRuntime) *Manager {
	return &Manager{
		cfg:        cfg,
		db:         database,
		runtime:    runtime,
		publishing: make(map[string]chan struct{}),
	}
}

func (m *Manager) setPublishing(id string, on bool) {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	if m.publishing == nil {
		m.publishing = make(map[string]chan struct{})
	}
	if on {
		m.publishing[id] = make(chan struct{})
	} else if done := m.publishing[id]; done != nil {
		close(done)
		delete(m.publishing, id)
	}
}

func (m *Manager) isPublishing(id string) bool {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	return m.publishing[id] != nil
}

func (m *Manager) loadS3() models.BackupStorageConfig {
	var s3Key []byte
	if m.cfg != nil {
		s3Key = m.cfg.JWTSecret
	}
	return LoadS3ConfigWithKey(m.db, s3Key)
}

func (m *Manager) remoteS3Config(b *models.Backup) (models.BackupStorageConfig, error) {
	active := m.loadS3()
	id := b.RemoteDestination
	if id == "" {
		// A settings change may have associated a legacy row after it was read.
		fresh, err := m.db.GetBackup(b.ID)
		if err != nil {
			return models.BackupStorageConfig{}, err
		}
		id = fresh.RemoteDestination
	}
	if id == "" || id == s3Destination(active) {
		return active, nil
	}
	raw, err := m.db.GetSetting(s3DestinationPrefix + id)
	if err != nil {
		return models.BackupStorageConfig{}, fmt.Errorf("load backup's S3 destination: %w", err)
	}
	var stored models.BackupStorageConfig
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return stored, err
	}
	stored.SecretKey = decryptS3Secret(m.cfg.JWTSecret, stored.SecretKey)
	return stored, nil
}

// DeleteAllForServer runs after the runtime has closed the server to new
// operations and released its lock. Wait outside that lock: a publisher may
// need it for retention. Read remote keys only after the PUTs have settled.
func (m *Manager) DeleteAllForServer(ctx context.Context, serverID string) {
	list, err := m.db.ListBackups(serverID)
	if err != nil || len(list) == 0 {
		return
	}
	m.publishMu.Lock()
	var waiting []chan struct{}
	for _, b := range list {
		if done := m.publishing[b.ID]; done != nil {
			waiting = append(waiting, done)
		}
	}
	m.publishMu.Unlock()
	for _, done := range waiting {
		<-done
	}
	// An upload may have finished between the first query and the map check.
	list, err = m.db.ListBackups(serverID)
	if err != nil {
		return
	}
	clients := make(map[string]*S3Client)
	for _, b := range list {
		if b.RemoteKey == "" {
			continue
		}
		cfg, err := m.remoteS3Config(&b)
		if err != nil {
			continue
		}
		id := s3Destination(cfg)
		cli := clients[id]
		if cli == nil {
			cli, err = NewS3Client(cfg)
			if err != nil {
				continue
			}
			clients[id] = cli
		}
		_ = cli.DeleteObject(ctx, b.RemoteKey)
	}
}

func (m *Manager) SetLocked(serverID, backupID string, locked bool) (*models.Backup, error) {
	b, err := m.db.GetBackup(backupID)
	if err != nil {
		return nil, err
	}
	if b.ServerID != serverID {
		return nil, db.ErrNotFound
	}
	if err := m.db.SetBackupLocked(backupID, locked); err != nil {
		return nil, err
	}
	b.Locked = locked
	return b, nil
}

func (m *Manager) OpenFile(serverID, backupID string) (*models.Backup, *os.File, error) {
	b, err := m.db.GetBackup(backupID)
	if err != nil {
		return nil, nil, err
	}
	if b.ServerID != serverID {
		return nil, nil, db.ErrNotFound
	}
	f, err := os.Open(b.FilePath)
	if err != nil {
		return nil, nil, err
	}
	return b, f, nil
}

func (m *Manager) OpenDownload(ctx context.Context, serverID, backupID string) (*models.Backup, io.ReadCloser, int64, error) {
	open := func() (*models.Backup, io.ReadCloser, int64, error) {
		b, err := m.db.GetBackup(backupID)
		if err != nil {
			return nil, nil, 0, err
		}
		if b.ServerID != serverID {
			return nil, nil, 0, db.ErrNotFound
		}
		// Create publishes the final gzip only after it is closed, then marks
		// the row ready. Refuse anything else so a reader cannot stream a
		// gzip that is still being written.
		if b.Status != "ready" {
			return nil, nil, 0, ErrBackupNotReady
		}
		if b.FilePath != "" {
			if f, err := os.Open(b.FilePath); err == nil {
				sz := b.SizeBytes
				if st, serr := f.Stat(); serr == nil {
					sz = st.Size()
				}
				return b, f, sz, nil
			}
		}
		if b.RemoteKey != "" {
			s3Cfg, err := m.remoteS3Config(b)
			if err != nil {
				return nil, nil, 0, err
			}
			cli, err := NewS3Client(s3Cfg)
			if err != nil {
				return nil, nil, 0, err
			}
			rc, sz, err := cli.GetObject(ctx, b.RemoteKey)
			if err != nil {
				return nil, nil, 0, err
			}
			if sz <= 0 {
				sz = b.SizeBytes
			}
			return b, rc, sz, nil
		}
		return nil, nil, 0, errors.New("backup archive not found")
	}
	if m.runtime == nil {
		return open()
	}
	// Hold the server lock only while the ready archive is opened. Streaming
	// the body happens after the lock is released so a download does not block stop.
	var b *models.Backup
	var rc io.ReadCloser
	var n int64
	err := m.runtime.WithServerLock(serverID, func() error {
		var e error
		b, rc, n, e = open()
		return e
	})
	if err != nil && rc != nil {
		_ = rc.Close()
		return nil, nil, 0, err
	}
	return b, rc, n, err
}
