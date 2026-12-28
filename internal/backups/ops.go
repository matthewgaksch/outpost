package backups

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/models"
)

const maxRestoreBytes int64 = 64 << 30
const tarAllowance = 256 << 20

// Limit both encoded output and tar bytes, including padding and metadata.
type budgetWriter struct {
	dst  io.Writer
	left int64
}

func (w *budgetWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, errors.New("backup exceeds restore budget")
	}
	n, err := w.dst.Write(p)
	w.left -= int64(n)
	return n, err
}

// Test seams. Production leaves these at the defaults.
var (
	openTimeout           = 2 * time.Second
	openRegularFile       = openWithTimeout
	removeLocalArchive    = os.Remove
	beforeBackupRowDelete func(string)
)

// archiveFileMode keeps a regular file executable when the tar header has any
// execute bit, and never applies setuid, setgid, or sticky bits.
func archiveFileMode(mode os.FileMode) os.FileMode {
	if mode&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// consoleMessages returns the message text of a console line without its
// logger prefix ("[12:00:00] [Server thread/INFO]: "), one entry per
// carriage-return segment, so progress output written on one line is checked
// piece by piece. Save acknowledgements must equal or start with this text:
// a player's chat line carries "<name> " in front of whatever they typed, so
// it can never pass for the server's own message.
func consoleMessages(line string) []string {
	line = ansiEscape.ReplaceAllString(line, "")
	var out []string
	for _, seg := range strings.Split(line, "\r") {
		seg = strings.TrimSpace(seg)
		if i := strings.Index(seg, "]: "); i >= 0 {
			seg = strings.TrimSpace(seg[i+len("]: "):])
		}
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// minecraftJavaSaveComplete reports the server's own "Saved the game" line
// printed when save-all flush finishes.
func minecraftJavaSaveComplete(line string) bool {
	for _, msg := range consoleMessages(line) {
		if msg == "Saved the game" {
			return true
		}
	}
	return false
}

// terrariaSaveComplete reports a finished Terraria save.
// "Saving world data" is the start of the save and must not match.
// Vanilla prints "Validating world save" after the world file is written.
// TShock prints "World saved." when the save command returns.
func terrariaSaveComplete(line string) bool {
	for _, msg := range consoleMessages(line) {
		if strings.HasPrefix(msg, "Validating world save") || strings.HasPrefix(msg, "World saved") {
			return true
		}
	}
	return false
}

// Create backs up the server. The world is archived with the server
// operation lock held; the upload to remote storage runs after the lock is
// released, so power actions are not blocked for the length of the upload.
func (m *Manager) Create(ctx context.Context, srv *models.Server, name, notes string) (*models.Backup, error) {
	return m.CreateChecked(ctx, srv, name, notes, nil)
}

// CreateChecked runs the optional admission check on fresh server state after
// acquiring the lock. Once admitted, cancellation of a schedule must not
// interrupt the snapshot or hold the server lock through remote I/O.
func (m *Manager) CreateChecked(ctx context.Context, srv *models.Server, name, notes string, check func(*models.Server) error) (*models.Backup, error) {
	lock := func(fn func() error) error {
		if m.runtime == nil {
			return fn()
		}
		return m.runtime.WithServerLock(srv.ID, fn)
	}
	var b *models.Backup
	err := lock(func() error {
		if check != nil {
			fresh, err := m.db.GetServer(srv.ID)
			if err != nil {
				return err
			}
			if err := check(fresh); err != nil {
				return err
			}
			srv = fresh
		}
		var e error
		b, e = m.archiveBody(ctx, srv, name, notes)
		if e == nil {
			m.setPublishing(b.ID, true)
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	return m.publishBody(ctx, srv, b, lock)
}

// CreateUnderLock creates a backup. The caller must already hold the server operation lock.
func (m *Manager) CreateUnderLock(ctx context.Context, srv *models.Server, name, notes string) (*models.Backup, error) {
	return m.createBody(ctx, srv, name, notes)
}

func (m *Manager) createBody(ctx context.Context, srv *models.Server, name, notes string) (*models.Backup, error) {
	b, err := m.archiveBody(ctx, srv, name, notes)
	if err != nil {
		return nil, err
	}
	m.setPublishing(b.ID, true)
	return m.publishBody(ctx, srv, b, func(prune func() error) error { return prune() })
}

// archiveBody writes the local archive and leaves the row in "creating".
// publishBody then uploads it if remote storage is on and marks it ready.
func (m *Manager) archiveBody(ctx context.Context, srv *models.Server, name, notes string) (*models.Backup, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = "Backup " + uuid.NewString()[:8]
	}
	backupID := uuid.NewString()
	backupDir := m.cfg.BackupsDir(srv.ID)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return nil, err
	}
	archivePath := filepath.Join(backupDir, backupID+".tar.gz")

	b := &models.Backup{
		ID:       backupID,
		ServerID: srv.ID,
		Name:     name,
		Notes:    notes,
		FilePath: archivePath,
		Storage:  "local",
		Status:   "creating",
	}
	if err := m.db.CreateBackup(b); err != nil {
		return nil, err
	}

	// Resume is armed inside flushWorld and must run after the archive returns,
	// including when the archive fails, the context is cancelled, or the copy panics.
	resumed := false
	var resumeErr error
	resume := func() {
		if resumed || m.runtime == nil {
			return
		}
		resumed = true
		resumeErr = m.runtime.ResumeSave(srv.ID)
	}
	defer resume()
	fail := func(err error) (*models.Backup, error) {
		resume()
		if resumeErr != nil && !errors.Is(err, resumeErr) {
			err = fmt.Errorf("%w; resume autosave failed and autosave may still be off: %v", err, resumeErr)
		}
		_ = m.db.UpdateBackupResult(b.ID, "failed", 0, "")
		return nil, err
	}

	serverDir := m.cfg.ServerDataDir(srv.ID)
	running := false
	if m.runtime != nil {
		var err error
		running, err = m.runtime.ContainerRunning(ctx, srv)
		if err != nil {
			return fail(fmt.Errorf("inspect container before backup: %w", err))
		}
	}
	if running {
		if err := m.flushWorld(ctx, srv); err != nil {
			return fail(err)
		}
	} else if err := files.RecoverServerDataDir(serverDir); err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(serverDir, 0o755); err != nil {
		return fail(err)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}

	// Write the gzip aside and rename it into place only after it is closed,
	// so a download of the final path cannot observe a partial archive.
	partial := archivePath + ".partial"
	size, sum, skipped, err := archiveServerDir(ctx, serverDir, partial, running && srv.Game == "velocity", maxRestoreBytes)
	if err != nil {
		return fail(err)
	}
	note := skippedSymlinksNote(skipped)
	if running && srv.Game == "velocity" {
		note = strings.TrimSpace("Live Velocity backup excludes the logs directory.\n" + note)
	}
	if note != "" {
		if b.Notes != "" {
			b.Notes += "\n"
		}
		b.Notes += note
		if err := m.db.UpdateBackupNotes(b.ID, b.Notes); err != nil {
			_ = os.Remove(partial)
			return fail(err)
		}
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(partial)
		return fail(err)
	}
	if err := os.Rename(partial, archivePath); err != nil {
		_ = os.Remove(partial)
		return fail(err)
	}
	b.SizeBytes = size
	b.SHA256 = sum

	// Unfreeze only after the copy is finished, and before the row is marked ready.
	resume()
	if resumeErr != nil {
		_ = os.Remove(archivePath)
		return fail(fmt.Errorf("failed to resume autosave; autosave is still off: %w", resumeErr))
	}
	return b, nil
}

// publishBody uploads a finished archive when remote storage is on, marks the
// backup ready and applies retention. withLock runs retention under the
// server operation lock.
func (m *Manager) publishBody(ctx context.Context, srv *models.Server, b *models.Backup, withLock func(func() error) error) (*models.Backup, error) {
	defer m.setPublishing(b.ID, false)
	archivePath, size, sum := b.FilePath, b.SizeBytes, b.SHA256
	prune := func() error {
		return withLock(func() error {
			// Ready rows are ordered by creation, not PUT completion. Allow
			// this row to be pruned if a newer snapshot has overtaken it.
			m.setPublishing(b.ID, false)
			return m.pruneExcessBackups(ctx, srv, b.ID)
		})
	}

	s3Cfg := m.loadS3()
	if !s3Cfg.Enabled {
		if err := m.publishLocal(b, size, sum); err != nil {
			return nil, err
		}
		if err := prune(); err != nil {
			return nil, err
		}
		return b, nil
	}

	cli, cerr := NewS3Client(s3Cfg)
	if cerr != nil {
		return m.readyLocalWithWarning(prune, b, size, sum, cerr)
	}
	remoteKey := BuildRemoteKey(s3Cfg.Prefix, srv.ID, b.ID)
	af, oerr := os.Open(archivePath)
	if oerr != nil {
		_ = m.db.UpdateBackupResult(b.ID, "failed", 0, "")
		return nil, oerr
	}
	uerr := cli.PutObject(ctx, remoteKey, af, size, sum)
	_ = af.Close()
	if uerr != nil {
		// Keep the local tar. A failed upload must not discard the only copy.
		return m.readyLocalWithWarning(prune, b, size, sum, uerr)
	}

	storage := "s3"
	filePath := ""
	if s3Cfg.KeepLocal {
		storage = "both"
		filePath = archivePath
	}
	// Commit the remote key, storage, and ready status before deleting the local file.
	destination := s3Destination(s3Cfg)
	if err := m.db.UpdateBackupPublished(b.ID, "ready", storage, remoteKey, destination, filePath, sum, size); err != nil {
		if lerr := m.publishLocal(b, size, sum); lerr != nil {
			return nil, err
		}
		return b, fmt.Errorf("uploaded backup to s3 but failed to record remote key %s; kept the local archive: %w", remoteKey, err)
	}
	b.Status = "ready"
	b.Storage = storage
	b.RemoteKey = remoteKey
	b.RemoteDestination = destination
	b.FilePath = filePath
	b.SizeBytes = size
	b.SHA256 = sum
	if !s3Cfg.KeepLocal {
		if err := removeLocalArchive(archivePath); err != nil && !os.IsNotExist(err) {
			perr := prune()
			msg := fmt.Sprintf("backup %s is stored in s3 at %s; deleting the local archive failed: %v", b.ID, remoteKey, err)
			if errors.Is(perr, ErrBackupSuperseded) {
				return nil, perr
			}
			if perr != nil {
				return b, fmt.Errorf("%s; pruning old backups: %w", msg, perr)
			}
			return b, errors.New(msg)
		}
	}
	if err := prune(); err != nil {
		return nil, err
	}
	return b, nil
}

func (m *Manager) publishLocal(b *models.Backup, size int64, sum string) error {
	if err := m.db.UpdateBackupResult(b.ID, "ready", size, sum); err != nil {
		return err
	}
	b.Status = "ready"
	b.SizeBytes = size
	b.SHA256 = sum
	if b.Storage == "" {
		b.Storage = "local"
	}
	return nil
}

// readyLocalWithWarning marks the finished local archive ready and returns it with err.
// Callers surface err without hiding the usable backup.
func (m *Manager) readyLocalWithWarning(prune func() error, b *models.Backup, size int64, sum string, warn error) (*models.Backup, error) {
	b.Storage = "local"
	if err := m.publishLocal(b, size, sum); err != nil {
		return nil, err
	}
	if err := prune(); err != nil {
		if errors.Is(err, ErrBackupSuperseded) {
			return nil, err
		}
		return b, fmt.Errorf("%v; pruning old backups: %w", warn, err)
	}
	return b, warn
}

func (m *Manager) flushWorld(ctx context.Context, srv *models.Server) error {
	switch srv.Game {
	case "velocity":
		// No world to flush. The archive checks for concurrent file changes.
		return nil
	case "minecraft-java":
		// save-on is sent by the caller after the archive returns. The hold stays armed until then.
		if err := m.runtime.ArmSaveResume(srv.ID, "save-on"); err != nil {
			return fmt.Errorf("record pending save resume: %w", err)
		}
		mark := m.runtime.ConsoleMark(srv.ID)
		if err := m.runtime.SendCommand(srv.ID, "save-off"); err != nil {
			return fmt.Errorf("save-off failed: %w", err)
		}
		if err := m.runtime.SendCommand(srv.ID, "save-all flush"); err != nil {
			return fmt.Errorf("save-all flush failed: %w", err)
		}
		if err := m.runtime.WaitForConsoleMatch(ctx, srv.ID, mark, minecraftJavaSaveComplete, 30*time.Second); err != nil {
			return fmt.Errorf("minecraft did not acknowledge the save: %w", err)
		}
	case "minecraft-bedrock":
		if err := m.runtime.ArmSaveResume(srv.ID, "save resume"); err != nil {
			return fmt.Errorf("record pending save resume: %w", err)
		}
		mark := m.runtime.ConsoleMark(srv.ID)
		if err := m.runtime.SendCommand(srv.ID, "save hold"); err != nil {
			return fmt.Errorf("save hold failed: %w", err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := m.runtime.SendCommand(srv.ID, "save query"); err != nil {
				return fmt.Errorf("save query failed: %w", err)
			}
			waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := m.runtime.WaitForConsoleMatch(waitCtx, srv.ID, mark, bedrockSaveComplete, 2*time.Second)
			cancel()
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("bedrock did not acknowledge the save")
			}
		}
	case "terraria":
		mark := m.runtime.ConsoleMark(srv.ID)
		if err := m.runtime.SendCommand(srv.ID, "save"); err != nil {
			return fmt.Errorf("save failed: %w", err)
		}
		if err := m.runtime.WaitForConsoleMatch(ctx, srv.ID, mark, terrariaSaveComplete, 15*time.Second); err != nil {
			return fmt.Errorf("terraria did not acknowledge the save: %w", err)
		}
	default:
		return fmt.Errorf("cannot back up a running %s server safely; stop the server first", srv.Game)
	}
	return nil
}

// Bedrock emits either raw command replies or timestamped INFO lines.
// Never strip arbitrary prefixes: chat and progress lines are not acknowledgements.
var bedrockInfoPrefix = regexp.MustCompile(`^\[[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}([:.][0-9]+)? INFO\]\s*`)

func bedrockSaveComplete(line string) bool {
	line = strings.TrimSpace(ansiEscape.ReplaceAllString(line, ""))
	msg := bedrockInfoPrefix.ReplaceAllString(line, "")
	switch strings.TrimSuffix(msg, ".") {
	case "Data saved", "Files are now ready", "Files are now ready to be copied", "Data saved. Files are now ready to be copied":
		return true
	}
	return false
}

func (m *Manager) pruneExcessBackups(ctx context.Context, srv *models.Server, keepID string) error {
	if srv == nil || srv.MaxBackups <= 0 {
		return nil
	}
	list, err := m.db.ListBackups(srv.ID)
	if err != nil {
		return err
	}
	var ready []models.Backup
	for _, b := range list {
		if b.Status == "ready" {
			ready = append(ready, b)
		}
	}
	excess := len(ready) - srv.MaxBackups
	for i := len(ready) - 1; i >= 0 && excess > 0; i-- {
		// Always retain the newest recovery point, even if older locked
		// backups consume the whole quota. A pending publisher will prune
		// when it takes the lock, so do not evict a newer row in its place.
		if i == 0 || m.isPublishing(ready[i].ID) {
			break
		}
		if ready[i].Locked {
			continue
		}
		if err := m.deleteBody(ctx, srv.ID, ready[i].ID); err == nil {
			excess--
			continue
		}
		// The row is already gone when object cleanup fails. Count it so retention does not delete extra backups.
		if _, gerr := m.db.GetBackup(ready[i].ID); errors.Is(gerr, db.ErrNotFound) {
			excess--
		}
	}
	if keepID == "" {
		return nil
	}
	if _, err := m.db.GetBackup(keepID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return ErrBackupSuperseded
		}
		return err
	}
	return nil
}

func (m *Manager) Restore(ctx context.Context, srv *models.Server, backupID string) error {
	if m.runtime == nil {
		return m.restoreBody(ctx, srv, backupID)
	}
	return m.runtime.WithServerLock(srv.ID, func() error {
		return m.restoreBody(ctx, srv, backupID)
	})
}

func (m *Manager) restoreBody(ctx context.Context, srv *models.Server, backupID string) error {
	b, err := m.db.GetBackup(backupID)
	if err != nil {
		return err
	}
	if b.ServerID != srv.ID {
		return db.ErrNotFound
	}
	if b.Status != "ready" {
		return errors.New("backup is not ready for restore")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	work := ctx
	if m.runtime != nil {
		work = m.runtime.DetachedContext()
	}
	serverDir := m.cfg.ServerDataDir(srv.ID)
	// Recover an interrupted offline replacement even if the next archive is bad.
	offline := m.runtime == nil
	if !offline && m.runtime.GetStatus(srv.ID) == "offline" {
		active, err := m.runtime.ContainerRunning(work, srv)
		offline = err == nil && !active
	}
	if offline {
		if err := files.RecoverServerDataDir(serverDir); err != nil {
			return err
		}
	}
	archiveToExtract, cleanup, err := m.materializeArchive(ctx, b)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return err
	}
	st, err := os.Stat(archiveToExtract)
	if err != nil {
		return err
	}
	if st.Size() > maxRestoreBytes {
		return fmt.Errorf("backup archive exceeds %d bytes", maxRestoreBytes)
	}
	if b.SHA256 != "" {
		sum, err := hashFile(archiveToExtract)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, b.SHA256) {
			return fmt.Errorf("backup checksum mismatch")
		}
	}
	if b.SizeBytes > 0 && st.Size() != b.SizeBytes {
		return errors.New("backup archive size mismatch")
	}
	parent := filepath.Dir(serverDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := extractBackupArchive(archiveToExtract, staging, maxRestoreBytes); err != nil {
		return err
	}
	if err := os.Chmod(staging, 0o755); err != nil {
		return err
	}
	if err := m.cfg.SetContainerDataOwner(staging); err != nil {
		return fmt.Errorf("set restored game data ownership: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Only stop the live world once the replacement has passed every preflight check.
	if m.runtime != nil {
		running, rerr := m.runtime.ContainerRunning(work, srv)
		if rerr != nil {
			return fmt.Errorf("inspect container before restore: %w", rerr)
		}
		st := m.runtime.GetStatus(srv.ID)
		if running || (st != "offline" && st != "error" && st != "") {
			if err := m.runtime.StopLocked(work, srv); err != nil {
				return fmt.Errorf("stop server before restore: %w", err)
			}
		}
		running, rerr = m.runtime.ContainerRunning(work, srv)
		if rerr != nil {
			return fmt.Errorf("inspect container before restore: %w", rerr)
		}
		if running {
			return fmt.Errorf("server container outpost-%s is still running", srv.ID)
		}
	}

	if err := files.RecoverServerDataDir(serverDir); err != nil {
		return err
	}
	return files.ReplaceServerDataDir(staging, serverDir, nil)
}

func (m *Manager) materializeArchive(ctx context.Context, b *models.Backup) (string, func(), error) {
	if b.FilePath != "" {
		if st, err := os.Stat(b.FilePath); err == nil && st.Mode().IsRegular() {
			return b.FilePath, nil, nil
		}
	}
	if b.RemoteKey == "" {
		return "", nil, errors.New("backup archive not found locally or in remote storage")
	}
	s3Cfg, err := m.remoteS3Config(b)
	if err != nil {
		return "", nil, err
	}
	cli, err := NewS3Client(s3Cfg)
	if err != nil {
		return "", nil, err
	}
	rc, _, err := cli.GetObject(ctx, b.RemoteKey)
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	tmp, err := os.CreateTemp("", "outpost-restore-*.tar.gz")
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	n, copyErr := io.Copy(tmp, io.LimitReader(rc, maxRestoreBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil || n > maxRestoreBytes {
		_ = os.Remove(tmpPath)
		if n > maxRestoreBytes {
			return "", nil, fmt.Errorf("backup archive exceeds %d bytes", maxRestoreBytes)
		}
		if copyErr != nil {
			return "", nil, copyErr
		}
		return "", nil, closeErr
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func (m *Manager) Delete(ctx context.Context, serverID, backupID string) error {
	if m.runtime == nil {
		return m.deleteBody(ctx, serverID, backupID)
	}
	return m.runtime.WithServerLock(serverID, func() error {
		return m.deleteBody(ctx, serverID, backupID)
	})
}

func (m *Manager) deleteBody(ctx context.Context, serverID, backupID string) error {
	b, err := m.db.GetBackup(backupID)
	if err != nil {
		return err
	}
	if b.ServerID != serverID {
		return db.ErrNotFound
	}
	if b.Locked {
		return ErrBackupLocked
	}
	if m.isPublishing(b.ID) {
		return ErrBackupPublishing
	}
	var s3Cfg models.BackupStorageConfig
	var s3Err error
	if b.RemoteKey != "" {
		s3Cfg, s3Err = m.remoteS3Config(b)
	}
	if beforeBackupRowDelete != nil {
		beforeBackupRowDelete(b.ID)
	}
	// Drop the unlocked row first. A lock that lands after the read then
	// changes zero rows, and the objects stay put.
	if err := m.db.DeleteBackupIfUnlocked(backupID); err != nil {
		if fresh, gerr := m.db.GetBackup(backupID); gerr == nil && fresh.Locked {
			return ErrBackupLocked
		}
		return err
	}
	var errs []error
	if b.RemoteKey != "" {
		if s3Err == nil {
			var cli *S3Client
			cli, s3Err = NewS3Client(s3Cfg)
			if s3Err == nil {
				s3Err = cli.DeleteObject(ctx, b.RemoteKey)
			}
		}
		if s3Err != nil {
			errs = append(errs, fmt.Errorf("backup record was deleted but removing remote object %s failed: %w", b.RemoteKey, s3Err))
		}
	}
	if b.FilePath != "" {
		if err := os.Remove(b.FilePath); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("backup record was deleted but removing the local archive failed: %w", err))
		}
	}
	return errors.Join(errs...)
}

// skippedSymlinksNote describes symlinks left out of a backup, for its notes.
func skippedSymlinksNote(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	const maxListed = 10
	listed := paths
	if len(listed) > maxListed {
		listed = listed[:maxListed]
	}
	note := fmt.Sprintf("Skipped %d symbolic link(s): %s", len(paths), strings.Join(listed, ", "))
	if len(paths) > maxListed {
		note += fmt.Sprintf(" and %d more", len(paths)-maxListed)
	}
	return note
}

// archiveServerDir writes srcDir to destArchive as .tar.gz. Symbolic links are
// not archived: a game or mod may create them, and following one could copy
// data from outside the server. They are returned so the backup can record
// what was left out, instead of failing the whole backup.
func archiveServerDir(ctx context.Context, srcDir, destArchive string, liveVelocity bool, maxBytes int64) (int64, string, []string, error) {
	var live *velocitySnapshot
	if liveVelocity {
		root, err := os.OpenRoot(srcDir)
		if err != nil {
			return 0, "", nil, err
		}
		defer root.Close()
		live = &velocitySnapshot{root: root, files: make(map[string]os.FileInfo)}
	}
	var skipped []string
	if err := os.MkdirAll(filepath.Dir(destArchive), 0o755); err != nil {
		return 0, "", nil, err
	}
	f, err := os.OpenFile(destArchive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, "", nil, err
	}
	hasher := sha256.New()
	mw := &budgetWriter{io.MultiWriter(f, hasher), maxBytes}
	gw := gzip.NewWriter(mw)
	tw := tar.NewWriter(&budgetWriter{gw, maxBytes + tarAllowance})
	remaining := maxBytes

	err = filepath.Walk(srcDir, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rerr := filepath.Rel(srcDir, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		if live != nil && rel == "logs" && info.IsDir() {
			return filepath.SkipDir
		}
		if info.Mode()&os.ModeSymlink != 0 {
			skipped = append(skipped, filepath.ToSlash(rel))
			return nil
		}
		hdr, herr := tar.FileInfoHeader(info, "")
		if herr != nil {
			return herr
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > remaining {
			return errors.New("backup exceeds restore payload limit")
		}
		if live != nil {
			remaining -= info.Size()
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			return live.copyFile(tw, rel, info)
		}
		snap, size, serr := snapshotRegular(p, destArchive+".snap", remaining)
		if serr != nil {
			return fmt.Errorf("reading %s: %w", p, serr)
		}
		defer os.Remove(snap)
		remaining -= size
		hdr.Size = size
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		sf, err := os.Open(snap)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, sf)
		_ = sf.Close()
		return copyErr
	})

	if err == nil && live != nil {
		err = live.verify(ctx)
	}
	if closeErr := tw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := gw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := f.Sync(); err == nil {
		err = closeErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(destArchive)
		return 0, "", nil, err
	}
	stat, err := os.Stat(destArchive)
	if err != nil {
		return 0, "", nil, err
	}
	return stat.Size(), hex.EncodeToString(hasher.Sum(nil)), skipped, nil
}

func snapshotRegular(path, scratch string, remaining int64) (string, int64, error) {
	in, err := openRegularFile(path, openTimeout)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	tmp, err := os.OpenFile(scratch, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, err
	}
	n, copyErr := io.Copy(tmp, io.LimitReader(in, remaining+1))
	if n > remaining {
		copyErr = errors.New("backup exceeds restore payload limit")
	}
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmp.Name())
		if copyErr != nil {
			return "", 0, copyErr
		}
		if syncErr != nil {
			return "", 0, syncErr
		}
		return "", 0, closeErr
	}
	return tmp.Name(), n, nil
}

func openWithTimeout(path string, timeout time.Duration) (*os.File, error) {
	return openFileWithTimeout(os.Open, path, timeout)
}

func openFileWithTimeout(open func(string) (*os.File, error), path string, timeout time.Duration) (*os.File, error) {
	type result struct {
		f   *os.File
		err error
	}
	ch := make(chan result, 1)
	go func() {
		f, err := open(path)
		ch <- result{f, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.f, r.err
	case <-timer.C:
		go func() {
			r := <-ch
			if r.f != nil {
				_ = r.f.Close()
			}
		}()
		return nil, fmt.Errorf("timed out opening %s", path)
	}
}

func extractBackupArchive(archivePath, destDir string, maxBytes int64) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gw, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gw.Close()
	// Include tar metadata in the decompression budget and validate the gzip trailer.
	limited := &io.LimitedReader{R: gw, N: maxBytes + tarAllowance + 1}
	tr := tar.NewReader(limited)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if _, err := io.Copy(io.Discard, limited); err != nil {
				return err
			}
			if limited.N == 0 {
				return errors.New("backup exceeds decompression budget")
			}
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		target, err := files.SafeJoin(destDir, hdr.Name)
		if err != nil {
			return fmt.Errorf("unsafe backup entry %q: %w", hdr.Name, err)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if hdr.Size < 0 || hdr.Size > maxBytes-total {
			return fmt.Errorf("backup extract exceeds %d bytes", maxBytes)
		}
		mode := archiveFileMode(hdr.FileInfo().Mode())
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(tr, hdr.Size))
		closeErr := out.Close()
		total += n
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != hdr.Size {
			return fmt.Errorf("short backup entry %s", hdr.Name)
		}
		// Chmod defeats umask and drops setuid/setgid. Execute bits become 0755.
		if err := os.Chmod(target, mode); err != nil {
			return err
		}
	}
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
