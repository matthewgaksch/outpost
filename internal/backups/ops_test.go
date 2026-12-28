package backups

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

// *docker.Manager must keep satisfying the backup runtime surface.
var _ gameRuntime = (*docker.Manager)(nil)

type scriptedRuntime struct {
	mu               sync.Mutex
	status           string
	latch            string
	resumed          int
	commands         []string
	lines            []string
	resumeErr        error
	stops            int
	containerRunning bool
	locked           bool
}

func (s *scriptedRuntime) WithServerLock(_ string, fn func() error) error {
	s.mu.Lock()
	s.locked = true
	s.mu.Unlock()
	err := fn()
	s.mu.Lock()
	s.locked = false
	s.mu.Unlock()
	return err
}

func (s *scriptedRuntime) GetStatus(string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *scriptedRuntime) ArmSaveResume(_, cmd string) error {
	s.mu.Lock()
	s.latch = cmd
	s.mu.Unlock()
	return nil
}

func (s *scriptedRuntime) ResumeSave(string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latch == "" {
		return nil
	}
	if s.resumeErr != nil {
		return s.resumeErr
	}
	s.commands = append(s.commands, s.latch)
	s.latch = ""
	s.resumed++
	return nil
}

func (s *scriptedRuntime) ConsoleMark(string) uint64 { return 1 }

func (s *scriptedRuntime) SendCommand(_, cmd string) error {
	s.mu.Lock()
	s.commands = append(s.commands, cmd)
	s.mu.Unlock()
	return nil
}

func (s *scriptedRuntime) lineMatches(match func(string) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range s.lines {
		if match(line) {
			return true
		}
	}
	return false
}

func (s *scriptedRuntime) WaitForConsoleMatch(_ context.Context, _ string, _ uint64, match func(string) bool, _ time.Duration) error {
	if s.lineMatches(match) {
		return nil
	}
	return fmt.Errorf("timed out waiting for console match")
}

func (s *scriptedRuntime) DetachedContext() context.Context { return context.Background() }

func (s *scriptedRuntime) ContainerRunning(context.Context, *models.Server) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.containerRunning, nil
}

func (s *scriptedRuntime) StopLocked(context.Context, *models.Server) error { s.stops++; return nil }

func (s *scriptedRuntime) holdDuring(t *testing.T, path string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latch == "" || s.resumed != 0 {
		t.Errorf("autosave resumed before archive read of %s (latch=%q resumed=%d)", path, s.latch, s.resumed)
	}
}

func newScriptedStack(t *testing.T, game, status string) (*config.Config, *db.DB, *models.Server, *scriptedRuntime, *Manager) {
	t.Helper()
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	if err := database.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-flow", ShortID: "flow1234", Name: "World", Game: game, Variant: "vanilla",
		Version: "1.0.0", Port: 25565, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	world := filepath.Join(cfg.ServerDataDir(srv.ID), "world.dat")
	if err := os.MkdirAll(filepath.Dir(world), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(world, []byte("world-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &scriptedRuntime{status: status, containerRunning: status == "running"}
	return cfg, database, srv, rt, NewManager(cfg, database, rt)
}

func backupStatus(t *testing.T, database *db.DB, serverID string) string {
	t.Helper()
	list, err := database.ListBackups(serverID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatal("expected a backup row")
	}
	return list[0].Status
}

func TestTerrariaSaveCompleteIgnoresSavingPrefix(t *testing.T) {
	for _, line := range []string{"Saving", "Saving world data", "Saving world data: 100%"} {
		if terrariaSaveComplete(line) {
			t.Fatalf("line %q is the start of a save", line)
		}
	}
	for _, line := range []string{"Validating world save", "Validating world save: 100%", "World saved.", "Saving world data: 100%\rValidating world save: 5%"} {
		if !terrariaSaveComplete(line) {
			t.Fatalf("line %q should count as a finished save", line)
		}
	}
	for _, line := range []string{"<Steve> World saved.", "<Steve> Validating world save", "* Steve World saved"} {
		if terrariaSaveComplete(line) {
			t.Fatalf("chat line %q must not count as a finished save", line)
		}
	}
}

func TestMinecraftJavaSaveAckIgnoresChat(t *testing.T) {
	for _, line := range []string{
		"Saved the game",
		"[12:00:00] [Server thread/INFO]: Saved the game",
		"[12:00:00 INFO]: Saved the game",
		"\x1b[0m[12:00:00 INFO]: Saved the game\x1b[0m",
	} {
		if !minecraftJavaSaveComplete(line) {
			t.Fatalf("server line %q should acknowledge the save", line)
		}
	}
	for _, line := range []string{
		"[12:00:00] [Server thread/INFO]: <Steve> Saved the game",
		"[12:00:00 INFO]: [Not Secure] <Steve> Saved the game",
		"[12:00:00] [Server thread/INFO]: <Steve> ]: Saved the game",
		"[12:00:00] [Server thread/INFO]: [Steve] Saved the game",
		"[12:00:00] [Server thread/INFO]: * Steve Saved the game",
		"[12:00:00] [Server thread/INFO]: Saving the game (this may take a moment!)",
	} {
		if minecraftJavaSaveComplete(line) {
			t.Fatalf("line %q must not acknowledge the save", line)
		}
	}
}

func TestRunningGamesWithoutFlushAreRefused(t *testing.T) {
	for _, game := range []string{"palworld", "valheim", "satisfactory", "cs2"} {
		t.Run(game, func(t *testing.T) {
			_, database, srv, rt, mgr := newScriptedStack(t, game, "running")
			_, err := mgr.Create(context.Background(), srv, game, "")
			if err == nil || !strings.Contains(err.Error(), "stop the server first") {
				t.Fatalf("expected a stop-the-server error, got %v", err)
			}
			if st := backupStatus(t, database, srv.ID); st != "failed" {
				t.Fatalf("status %s, want failed", st)
			}
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if len(rt.commands) != 0 {
				t.Fatalf("invented console commands: %v", rt.commands)
			}
		})
	}
}

func TestStoppedServerWithoutFlushCanBeArchived(t *testing.T) {
	_, _, srv, _, mgr := newScriptedStack(t, "palworld", "error")
	b, err := mgr.Create(context.Background(), srv, "offline snap", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "ready" || b.SHA256 == "" {
		t.Fatalf("stopped server should archive, got %+v", b)
	}
}

func TestBackupRequiresSaveAcknowledgmentWhileServerIsStarting(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "minecraft-java", "starting")
	rt.containerRunning = true
	if _, err := mgr.Create(context.Background(), srv, "starting server", ""); err == nil || !strings.Contains(err.Error(), "did not acknowledge") {
		t.Fatalf("expected failed save handshake, got %v", err)
	}
	if got := backupStatus(t, database, srv.ID); got != "failed" {
		t.Fatalf("backup status = %q, want failed", got)
	}
	if got := strings.Join(rt.commands, ","); got != "save-off,save-all flush,save-on" {
		t.Fatalf("console commands = %q", got)
	}
}

func TestRestoreRetryRecoversOriginalBeforeReadingArchive(t *testing.T) {
	cfg, _, srv, _, mgr := newScriptedStack(t, "terraria", "offline")
	ctx := context.Background()
	b, err := mgr.Create(ctx, srv, "restore candidate", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.ServerDataDir(srv.ID)
	world := filepath.Join(dir, "world.dat")
	if err := os.WriteFile(world, []byte("newer live world"), 0o644); err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(filepath.Dir(dir), "."+filepath.Base(dir)+".hold")
	if err := os.Rename(dir, hold); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.FilePath, []byte("damaged archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Restore(ctx, srv, b.ID); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum failure after recovery, got %v", err)
	}
	got, err := os.ReadFile(world)
	if err != nil || string(got) != "newer live world" {
		t.Fatalf("original world after retry = %q, %v", got, err)
	}
}

func TestTerrariaSavingPrefixDoesNotFinishFlush(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "terraria", "running")
	rt.lines = []string{"Saving world data: 1%"}
	_, err := mgr.Create(context.Background(), srv, "too soon", "")
	if err == nil {
		t.Fatal("backup succeeded on the Saving prefix")
	}
	if st := backupStatus(t, database, srv.ID); st == "ready" {
		t.Fatal("archive was marked ready before the save finished")
	}

	rt.lines = []string{"Saving world data", "Validating world save"}
	b, err := mgr.Create(context.Background(), srv, "done", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "ready" {
		t.Fatalf("completed terraria save should archive, got %+v", b)
	}
}

func TestSaveHoldLastsThroughArchive(t *testing.T) {
	cases := []struct {
		game   string
		ack    string
		resume string
	}{
		{"minecraft-java", "Saved the game", "save-on"},
		{"minecraft-bedrock", "Data saved", "save resume"},
	}
	for _, tc := range cases {
		t.Run(tc.game, func(t *testing.T) {
			_, _, srv, rt, mgr := newScriptedStack(t, tc.game, "running")
			rt.lines = []string{tc.ack}
			prev := openRegularFile
			openRegularFile = func(open func(string) (*os.File, error), path string, timeout time.Duration) (*os.File, error) {
				rt.holdDuring(t, path)
				return prev(open, path, timeout)
			}
			t.Cleanup(func() { openRegularFile = prev })

			b, err := mgr.Create(context.Background(), srv, "held", "")
			if err != nil {
				t.Fatal(err)
			}
			if b.Status != "ready" {
				t.Fatalf("status %s", b.Status)
			}
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if rt.resumed != 1 || rt.latch != "" {
				t.Fatalf("resume after archive: resumed=%d latch=%q", rt.resumed, rt.latch)
			}
			if len(rt.commands) == 0 || rt.commands[len(rt.commands)-1] != tc.resume {
				t.Fatalf("commands %v, want resume %q last", rt.commands, tc.resume)
			}
		})
	}
}

func TestResumeFailureDoesNotMarkBackupReady(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "minecraft-java", "running")
	rt.lines = []string{"Saved the game"}
	rt.resumeErr = errors.New("server console is not attached")
	_, err := mgr.Create(context.Background(), srv, "held", "")
	if err == nil || !strings.Contains(err.Error(), "autosave is still off") {
		t.Fatalf("expected resume failure, got %v", err)
	}
	if st := backupStatus(t, database, srv.ID); st == "ready" {
		t.Fatal("backup marked ready after resume failed")
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.latch != "save-on" {
		t.Fatalf("latch = %q, want it kept for shutdown retry", rt.latch)
	}
}

func TestResumeOnArchivePanic(t *testing.T) {
	_, _, srv, rt, mgr := newScriptedStack(t, "minecraft-java", "running")
	rt.lines = []string{"Saved the game"}
	prev := openRegularFile
	openRegularFile = func(open func(string) (*os.File, error), path string, timeout time.Duration) (*os.File, error) {
		rt.holdDuring(t, path)
		panic("archive panic")
	}
	t.Cleanup(func() { openRegularFile = prev })
	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatal("expected the archive panic to propagate")
		}
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if rt.resumed != 1 || rt.latch != "" {
			t.Fatalf("panic did not resume autosave: resumed=%d latch=%q", rt.resumed, rt.latch)
		}
	}()
	_, _ = mgr.Create(context.Background(), srv, "panic", "")
}

func TestCancelledArchiveStillResumes(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "minecraft-java", "running")
	rt.lines = []string{"Saved the game"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prev := openRegularFile
	openRegularFile = func(open func(string) (*os.File, error), path string, timeout time.Duration) (*os.File, error) {
		rt.holdDuring(t, path)
		cancel()
		return nil, context.Canceled
	}
	t.Cleanup(func() { openRegularFile = prev })
	_, err := mgr.Create(ctx, srv, "cancel", "")
	if err == nil {
		t.Fatal("expected cancel to fail the backup")
	}
	if st := backupStatus(t, database, srv.ID); st == "ready" {
		t.Fatal("cancelled backup marked ready")
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.resumed != 1 || rt.latch != "" {
		t.Fatalf("cancel did not resume autosave: resumed=%d latch=%q", rt.resumed, rt.latch)
	}
}

func TestSymlinkSkippedAndNotedInBackup(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-link", ShortID: "link1234", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	dir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "world.wld"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.wld")
	if err := os.Symlink("world.wld", link); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	b, err := mgr.Create(context.Background(), srv, "links", "")
	if err != nil {
		t.Fatalf("a symlink must not fail the backup: %v", err)
	}
	if st := backupStatus(t, database, srv.ID); st != "ready" {
		t.Fatalf("backup status = %q, want ready", st)
	}
	stored, err := database.GetBackup(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored.Notes, "linked.wld") {
		t.Fatalf("skipped symlink not recorded in notes: %q", stored.Notes)
	}
	af, err := os.Open(stored.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	defer af.Close()
	gr, err := gzip.NewReader(af)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gr)
	sawWorld := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name == "linked.wld" {
			t.Fatal("symlink was archived")
		}
		if hdr.Name == "world.wld" {
			sawWorld = true
		}
	}
	if !sawWorld {
		t.Fatal("regular file missing from backup")
	}
}

func TestTimedOutFileFailsBackup(t *testing.T) {
	_, database, srv, _, mgr := newScriptedStack(t, "terraria", "offline")
	prev := openRegularFile
	openRegularFile = func(open func(string) (*os.File, error), path string, timeout time.Duration) (*os.File, error) {
		return nil, fmt.Errorf("timed out opening %s", path)
	}
	t.Cleanup(func() { openRegularFile = prev })
	_, err := mgr.Create(context.Background(), srv, "stuck", "")
	if err == nil || !strings.Contains(err.Error(), "timed out opening") {
		t.Fatalf("expected timeout to fail the backup, got %v", err)
	}
	if st := backupStatus(t, database, srv.ID); st == "ready" {
		t.Fatal("timed-out backup marked ready")
	}
}

func TestOpenTimeoutClosesDescriptor(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openWithTimeout(fifo, 40*time.Millisecond)
	if err == nil || f != nil {
		if f != nil {
			_ = f.Close()
		}
		t.Fatal("expected open to time out")
	}
	w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	errCh := make(chan error, 1)
	go func() {
		buf := []byte{1}
		for {
			if _, werr := w.Write(buf); werr != nil {
				errCh <- werr
				return
			}
		}
	}()
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed-out open left the descriptor open")
	}
}

func TestExtractPreservesExecuteBit(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "world.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	writeReg := func(name string, mode int64, body string) {
		t.Helper()
		hdr := &tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "bin/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	writeReg("bin/game", 0o755, "#!/bin/sh\n")
	writeReg("bin/readme", 0o644, "hi")
	writeReg("bin/setuid", 0o4755, "nope")
	if err := tw.WriteHeader(&tar.Header{Name: "bin/link", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "game"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	if err := extractBackupArchive(archive, dest, maxRestoreBytes); err != nil {
		t.Fatal(err)
	}
	check := func(path string, want os.FileMode) {
		t.Helper()
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Fatalf("%s mode %o, want %o", path, st.Mode().Perm(), want)
		}
		if st.Mode()&os.ModeSetuid != 0 || st.Mode()&os.ModeSetgid != 0 {
			t.Fatalf("%s kept privileged mode bits: %o", path, st.Mode())
		}
	}
	check(filepath.Join(dest, "bin/game"), 0o755)
	check(filepath.Join(dest, "bin/readme"), 0o644)
	check(filepath.Join(dest, "bin/setuid"), 0o755)
	if _, err := os.Lstat(filepath.Join(dest, "bin/link")); !os.IsNotExist(err) {
		t.Fatalf("symlink entry was materialized: %v", err)
	}
	st, err := os.Stat(filepath.Join(dest, "bin"))
	if err != nil || !st.IsDir() || st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("directory is not traversable: mode=%v err=%v", st.Mode(), err)
	}
}

func TestDownloadRejectsBackupThatIsNotReady(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	if err := database.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-dl", ShortID: "dl123456", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(dataDir, "partial.tar.gz")
	if err := os.WriteFile(partial, []byte("not a finished gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &models.Backup{ID: "partial", ServerID: srv.ID, Name: "partial", FilePath: partial, Status: "creating"}
	if err := database.CreateBackup(b); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	if _, _, _, err := mgr.OpenDownload(context.Background(), srv.ID, b.ID); !errors.Is(err, ErrBackupNotReady) {
		t.Fatalf("expected ErrBackupNotReady, got %v", err)
	}
}

func TestInvalidS3ConfigKeepsLocalReady(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-bads3", ShortID: "bads3123", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	dir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "world.wld"), []byte("v1"), 0o644)
	if err := SaveS3Config(database, models.BackupStorageConfig{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	b, err := mgr.Create(context.Background(), srv, "local", "")
	if err == nil || b == nil {
		t.Fatalf("expected config error and a backup, got b=%+v err=%v", b, err)
	}
	if b.Status != "ready" || b.Storage != "local" || len(b.SHA256) != 64 {
		t.Fatalf("local archive should stay ready, got %+v", b)
	}
	if _, err := os.Stat(b.FilePath); err != nil {
		t.Fatalf("local archive missing: %v", err)
	}
	stored, err := database.GetBackup(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != "ready" || stored.SHA256 == "" {
		t.Fatalf("database row lost the ready archive: %+v", stored)
	}
}

func TestS3KeepLocalOffCommitsRemoteKeyBeforeDelete(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/mybucket")
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[key] = body
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s3Srv.Close()

	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-order", ShortID: "order123", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	dir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "world.wld"), []byte("v1"), 0o644)
	if err := SaveS3Config(database, models.BackupStorageConfig{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "mybucket",
		AccessKey: "AKIA", SecretKey: "secret", KeepLocal: false,
	}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	prev := removeLocalArchive
	removeLocalArchive = func(path string) error {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("local archive already gone before the delete hook: %v", err)
		}
		list, err := database.ListBackups(srv.ID)
		if err != nil || len(list) != 1 {
			t.Errorf("backup row: %+v %v", list, err)
			return fmt.Errorf("disk full")
		}
		row := list[0]
		if row.Status != "ready" || row.Storage != "s3" || row.RemoteKey == "" {
			t.Errorf("remote key was not committed before local delete: %+v", row)
		}
		return fmt.Errorf("disk full")
	}
	t.Cleanup(func() { removeLocalArchive = prev })

	b, err := mgr.Create(context.Background(), srv, "remote", "")
	if err == nil || b == nil {
		t.Fatalf("expected local-delete error with the backup kept, got b=%+v err=%v", b, err)
	}
	if !strings.Contains(err.Error(), "stored in s3") {
		t.Fatalf("error should say the backup remains in s3, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(cfg.BackupsDir(srv.ID), b.ID+".tar.gz")); statErr != nil {
		t.Fatalf("local archive was removed despite the delete failure: %v", statErr)
	}
	stored, err := database.GetBackup(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != "ready" || stored.Storage != "s3" || stored.RemoteKey == "" {
		t.Fatalf("row should point at s3, got %+v", stored)
	}
}

func TestDeleteDropsRowBeforeObjects(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	deleteCalls := 0
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/mybucket")
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[key] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			deleteCalls++
			if _, ok := objects[key]; ok {
				// Leave the object. The row must already be gone.
			}
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s3Srv.Close()

	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-del", ShortID: "del12345", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	dir := cfg.ServerDataDir(srv.ID)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "world.wld"), []byte("v1"), 0o644)
	if err := SaveS3Config(database, models.BackupStorageConfig{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "mybucket",
		AccessKey: "AKIA", SecretKey: "secret", KeepLocal: true,
	}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(cfg, database, nil)
	b, err := mgr.Create(context.Background(), srv, "both", "")
	if err != nil {
		t.Fatal(err)
	}

	prev := beforeBackupRowDelete
	beforeBackupRowDelete = func(id string) {
		if _, err := mgr.SetLocked(srv.ID, id, true); err != nil {
			t.Errorf("lock during delete: %v", err)
		}
	}
	err = mgr.Delete(context.Background(), srv.ID, b.ID)
	beforeBackupRowDelete = prev
	if !errors.Is(err, ErrBackupLocked) {
		t.Fatalf("expected lock to win the race, got %v", err)
	}
	if deleteCalls != 0 {
		t.Fatalf("object delete ran even though the row stayed locked (%d calls)", deleteCalls)
	}
	if _, err := database.GetBackup(b.ID); err != nil {
		t.Fatalf("locked row was removed: %v", err)
	}

	if _, err := mgr.SetLocked(srv.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	err = mgr.Delete(context.Background(), srv.ID, b.ID)
	if err == nil || !strings.Contains(err.Error(), "record was deleted") {
		t.Fatalf("expected object-delete failure after the record was removed, got %v", err)
	}
	if _, err := database.GetBackup(b.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("row should stay gone, get err=%v", err)
	}
	mu.Lock()
	left := len(objects)
	mu.Unlock()
	if left == 0 {
		t.Fatal("remote object was removed or never stored")
	}
}

func TestRestoreAbortsWhileNamedContainerRuns(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	u := &models.User{ID: "u1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	_ = database.CreateUser(u)
	srv := &models.Server{
		ID: "srv-live", ShortID: "live1234", Name: "World", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
		Status: "offline",
	}
	_ = database.CreateServer(srv)
	world := filepath.Join(cfg.ServerDataDir(srv.ID), "world.wld")
	_ = os.MkdirAll(filepath.Dir(world), 0o755)
	if err := os.WriteFile(world, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := docker.NewMockEngine()
	runtime := docker.NewManager(cfg, database, eng, games.NewRegistry())
	t.Cleanup(runtime.Shutdown)
	mgr := NewManager(cfg, database, runtime)
	b, err := mgr.Create(context.Background(), srv, "snap", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(world, []byte("v2-live"), 0o644); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.CreateContainer(context.Background(), "outpost-"+srv.ID, srv.ID, games.ContainerSpec{Port: 7777})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.StartContainer(context.Background(), cid); err != nil {
		t.Fatal(err)
	}
	eng.StopLeavesRunning = true
	srv.Status = "error"
	srv.ContainerID = ""

	err = mgr.Restore(context.Background(), srv, b.ID)
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("expected restore to abort, got %v", err)
	}
	got, err := os.ReadFile(world)
	if err != nil {
		t.Fatalf("live world removed: %v", err)
	}
	if string(got) != "v2-live" {
		t.Fatalf("restore changed the live world to %q", got)
	}
	info, err := eng.InspectContainer(context.Background(), "outpost-"+srv.ID)
	if err != nil || info == nil || !info.Running {
		t.Fatalf("named container should still be running: %+v %v", info, err)
	}
}

// The S3 upload runs after the server lock is released, and the backup
// cannot be deleted until the upload has finished.
func TestS3UploadRunsWithoutServerLock(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "terraria", "offline")
	var once sync.Once
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			once.Do(func() {
				rt.mu.Lock()
				locked := rt.locked
				rt.mu.Unlock()
				if locked {
					t.Error("S3 upload ran with the server lock held")
				}
				list, err := database.ListBackups(srv.ID)
				if err != nil || len(list) != 1 {
					t.Errorf("backup rows during upload: %+v %v", list, err)
					return
				}
				if err := mgr.Delete(context.Background(), srv.ID, list[0].ID); !errors.Is(err, ErrBackupPublishing) {
					t.Errorf("delete during upload = %v, want ErrBackupPublishing", err)
				}
			})
			_, _ = io.Copy(io.Discard, r.Body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()
	if err := SaveS3Config(database, models.BackupStorageConfig{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "mybucket",
		AccessKey: "AKIA", SecretKey: "secret", KeepLocal: true,
	}); err != nil {
		t.Fatal(err)
	}
	b, err := mgr.Create(context.Background(), srv, "upload", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "ready" || b.Storage != "both" {
		t.Fatalf("backup after upload = %+v", b)
	}
	if mgr.isPublishing(b.ID) {
		t.Fatal("backup still marked as uploading after Create returned")
	}
	if err := mgr.Delete(context.Background(), srv.ID, b.ID); err != nil {
		t.Fatalf("delete after upload: %v", err)
	}
}

// Hold the first PUT so a newer archive can finish or the server can be deleted.
func TestPublishingOverlap(t *testing.T) {
	for _, deleting := range []bool{false, true} {
		t.Run(map[bool]string{true: "delete", false: "retention"}[deleting], func(t *testing.T) {
			_, database, srv, _, mgr := newScriptedStack(t, "terraria", "offline")
			srv.MaxBackups = 1
			started, release, removed := make(chan struct{}), make(chan struct{}), make(chan string, 2)
			var first sync.Once
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPut:
					_, _ = io.Copy(io.Discard, r.Body)
					hold := false
					first.Do(func() { hold = true; close(started) })
					if hold {
						<-release
					}
				case http.MethodDelete:
					removed <- r.URL.Path
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer endpoint.Close()
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			if err := SaveS3Config(database, models.BackupStorageConfig{Enabled: true, Endpoint: endpoint.URL, Region: "auto", Bucket: "test", AccessKey: "test", SecretKey: "test", KeepLocal: true}); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := mgr.Create(context.Background(), srv, "old", ""); done <- err }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("PUT did not start: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("PUT timeout")
			}
			if deleting {
				cleaned := make(chan struct{})
				go func() { mgr.DeleteAllForServer(context.Background(), srv.ID); close(cleaned) }()
				select {
				case <-cleaned:
					t.Error("cleanup returned before the upload finished")
				case <-time.After(100 * time.Millisecond):
				}
				unblock()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				<-cleaned
				select {
				case <-removed:
				default:
					t.Error("remote archive left behind")
				}
				return
			}
			newest, err := mgr.Create(context.Background(), srv, "new", "")
			if err != nil {
				t.Fatal(err)
			}
			unblock()
			oldErr := <-done
			if !errors.Is(oldErr, ErrBackupSuperseded) {
				t.Fatalf("old backup: %v", oldErr)
			}
			rows, err := database.ListBackups(srv.ID)
			if err != nil || len(rows) != 1 || rows[0].ID != newest.ID {
				t.Fatalf("expected only newest backup %s, got %v (old result %v, list %v)", newest.ID, rows, oldErr, err)
			}
		})
	}
}

func TestBedrockSaveMessages(t *testing.T) {
	for _, tc := range []struct {
		line  string
		valid bool
	}{
		{"[2026-12-18 12:00:00:001 INFO] <Alex> Data saved", false},
		{"<Alex> Files are now ready to be copied.", false},
		{"Data saved partially", false},
		{"Data saved. Files are now ready to be copied.", true},
		{"[2026-12-18 12:00:00:001 INFO] Data saved. Files are now ready to be copied.", true},
		{"Files are now ready to be copied.", true},
	} {
		t.Run(tc.line, func(t *testing.T) {
			if got := bedrockSaveComplete(tc.line); got != tc.valid {
				t.Fatalf("save acknowledgement = %v, want %v", got, tc.valid)
			}
		})
	}
}

func TestOnlineVelocityBackup(t *testing.T) {
	cfg, _, srv, rt, mgr := newScriptedStack(t, "velocity", "running")
	dir := cfg.ServerDataDir(srv.ID)
	for _, name := range []string{"velocity.toml", "forwarding.secret", "server.jar", "plugins/test/config.yml", "logs/latest.log"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := mgr.Create(context.Background(), srv, "live", "scheduled")
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "ready" || b.SHA256 == "" || rt.stops != 0 || len(rt.commands) > 0 || !strings.Contains(b.Notes, "logs") {
		t.Fatalf("unexpected live backup: %+v", b)
	}
	dest := t.TempDir()
	if err := extractBackupArchive(b.FilePath, dest, maxRestoreBytes); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"velocity.toml", "forwarding.secret", "server.jar", "plugins/test/config.yml"} {
		if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(got) != name {
			t.Fatalf("missing or damaged %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "logs/latest.log")); !os.IsNotExist(err) {
		t.Fatal("included active logs")
	}
}

func TestOnlineVelocityMissingConfigFailsClosed(t *testing.T) {
	_, database, srv, rt, mgr := newScriptedStack(t, "velocity", "running")
	if _, err := mgr.Create(context.Background(), srv, "live", ""); err == nil || !strings.Contains(err.Error(), "velocity.toml") {
		t.Fatalf("missing config: %v", err)
	}
	if backupStatus(t, database, srv.ID) != "failed" || rt.stops != 0 || len(rt.commands) != 0 {
		t.Fatal("unsafe live backup")
	}
}

func TestVelocitySnapshotRejectsChangedFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "velocity.toml"
	if err := root.WriteFile(name, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := velocitySnapshot{root: root, files: make(map[string]os.FileInfo)}
	snapshot.files[name] = info
	if err := copyStable(t.Context(), io.Discard, root, name, info); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(name, []byte("changed during backup"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.verify(context.Background()); err == nil {
		t.Fatal("accepted a modified configuration")
	}
}

func TestInterruptedBackupRecovery(t *testing.T) {
	cfg, database, srv, _, mgr := newScriptedStack(t, "minecraft-java", "offline")
	b, err := mgr.Create(t.Context(), srv, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.UpdateBackupResult(b.ID, "creating", 0, ""); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(cfg.ServerDataDir(srv.ID), ".snap-user")
	for _, p := range []string{b.FilePath + ".partial", b.FilePath + ".partial.snap", unrelated} {
		if err = os.WriteFile(p, []byte("stub"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err = mgr.RecoverInterrupted(); err != nil {
			t.Fatal(err)
		}
	}
	if backupStatus(t, database, srv.ID) != "failed" {
		t.Fatal("job still creating")
	}
	for _, p := range []string{b.FilePath + ".partial", b.FilePath + ".partial.snap"} {
		if _, err = os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected scratch state: %v", err)
		}
	}
	for _, p := range []string{b.FilePath, unrelated} {
		if _, err = os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArchiveBudgets(t *testing.T) {
	src := t.TempDir()
	dest := filepath.Join(t.TempDir(), "backup")
	for _, tc := range []struct {
		size  int
		limit int64
		want  string
	}{{1025, 1024, "payload"}, {1, 8, "budget"}, {1024, 1024, ""}} {
		if err := os.WriteFile(filepath.Join(src, "data"), make([]byte, tc.size), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, _, err := archiveServerDir(t.Context(), src, dest, offlineArchive, tc.limit)
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
			if _, err = os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial archive left %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		} else if err = extractBackupArchive(dest, t.TempDir(), tc.limit); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOversizedBackupPreservesRecoveryPoint(t *testing.T) {
	cfg, database, srv, _, mgr := newScriptedStack(t, "minecraft-java", "offline")
	srv.MaxBackups = 1
	b, err := mgr.Create(t.Context(), srv, "good", "")
	if err != nil {
		t.Fatal(err)
	}
	// Sparse file, rejected by stat before reading its contents.
	if err = os.Truncate(filepath.Join(cfg.ServerDataDir(srv.ID), "world.dat"), maxRestoreBytes+1); err != nil {
		t.Skipf("sparse file unavailable: %v", err)
	}
	if _, err = mgr.Create(t.Context(), srv, "large", ""); err == nil || !strings.Contains(err.Error(), "payload") {
		t.Fatalf("unexpected error: %v", err)
	}
	if old, err := database.GetBackup(b.ID); err != nil || old.Status != "ready" {
		t.Fatalf("previous recovery point lost: %v", err)
	}
}
