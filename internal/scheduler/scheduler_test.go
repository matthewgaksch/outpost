package scheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/matthewgaksch/outpost/internal/updater"
)

func TestScheduledUpdateCompletesWithRuntime(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.HostDataDir = cfg.DataDir
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.CreateUser(&models.User{ID: "admin", Username: "admin", Email: "admin@example.test", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "server", ShortID: "test1234", OwnerID: "admin", Name: "Bedrock",
		Game: "minecraft-bedrock", Variant: "bds", Version: "1.21.20", InstalledBuild: "bds-1.21.10", Status: "offline",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	sched := &models.Schedule{
		ID: "update", ServerID: srv.ID, Name: "Update", CronExpr: "0 4 * * *",
		Actions: []models.ScheduleAction{{Type: "update"}},
	}
	if err := database.CreateSchedule(sched); err != nil {
		t.Fatal(err)
	}
	reg := games.NewRegistry()
	runtime := docker.NewManager(cfg, database, docker.NewMockEngine(), reg)
	svc := NewService(database, runtime, nil, updater.NewService(cfg, database, reg, runtime))
	done := make(chan error, 1)
	go func() {
		_, err := svc.RunNow(context.Background(), sched.ID)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("update did not return while the scheduler held the server lock")
	}
	updated, err := database.GetServer(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.InstalledBuild != "bds-1.21.20" {
		t.Fatalf("installed build = %q", updated.InstalledBuild)
	}
}

func TestScheduleValidationAndRunNow(t *testing.T) {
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
		ID: "srv-1", ShortID: "11223344", Name: "SMP", Game: "minecraft-java", Variant: "paper",
		Version: "1.21.4", Port: 25565, Protocol: "tcp", MemoryMB: 2048, CPULimit: 2, OwnerID: u.ID,
	}
	_ = database.CreateServer(srv)
	_ = os.MkdirAll(cfg.ServerDataDir(srv.ID), 0o755)
	_ = os.WriteFile(filepath.Join(cfg.ServerDataDir(srv.ID), "eula.txt"), []byte("eula=true\n"), 0o644)

	bm := backups.NewManager(cfg, database, nil)
	svc := NewService(database, nil, bm, nil)

	if svc.Location() != time.UTC {
		t.Fatalf("cron location = %v, want UTC", svc.Location())
	}
	if _, err := svc.ValidateCron("@every 1s"); err == nil {
		t.Fatal("expected sub-minute interval to be rejected")
	}
	if _, err := svc.ValidateCron("invalid cron"); err == nil {
		t.Fatal("expected invalid cron error")
	}
	next, err := svc.ValidateCron("0 4 * * *")
	if err != nil || next == nil {
		t.Fatalf("expected valid cron, got %v", err)
	}

	sc := &models.Schedule{
		ID:       "sched-1",
		ServerID: srv.ID,
		Name:     "Nightly Backup",
		CronExpr: "0 4 * * *",
		Actions:  []models.ScheduleAction{{Type: "backup"}},
		Enabled:  true,
	}
	if err := database.CreateSchedule(sc); err != nil {
		t.Fatal(err)
	}

	run, err := svc.RunNow(context.Background(), sc.ID)
	if err != nil || run.Status != "success" {
		t.Fatalf("RunNow failed: run=%+v err=%v", run, err)
	}
	stored, err := database.GetSchedule(sc.ID)
	if err != nil || stored.LastRunAt == nil || stored.NextRunAt == nil {
		t.Fatalf("schedule times after run: %+v, %v", stored, err)
	}
	revision := stored.UpdatedAt
	stored.Name = "Edited"
	if err := database.UpdateSchedule(stored); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.run(sc.ID, &revision); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale cron callback: %v", err)
	}
	bks, err := database.ListBackups(srv.ID)
	if err != nil || len(bks) != 1 {
		t.Fatalf("expected 1 backup from schedule, got %d (err=%v)", len(bks), err)
	}
}

func TestScheduleRunRejectsActionTheOwnerCannotPermit(t *testing.T) {
	dataDir := t.TempDir()
	cfg := &config.Config{DataDir: dataDir, HostDataDir: dataDir}
	database, err := db.OpenPath(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	u := &models.User{ID: "u1", Username: "owner", Email: "a@example.test", PasswordHash: "x", Role: models.RoleUser}
	if err := database.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "srv-1", ShortID: "11223344", Name: "SMP", Game: "minecraft-java", Variant: "paper",
		Version: "1.21.4", Port: 25565, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: u.ID,
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(cfg.ServerDataDir(srv.ID), 0o755)
	bm := backups.NewManager(cfg, database, nil)
	svc := NewService(database, nil, bm, nil)
	// A stored action the create API would reject must not run just because cron fired.
	sc := &models.Schedule{
		ID: "sched-bad", ServerID: srv.ID, Name: "Nightly", CronExpr: "0 4 * * *",
		Actions: []models.ScheduleAction{{Type: "wipe-world"}, {Type: "backup"}}, Enabled: true,
	}
	if err := database.CreateSchedule(sc); err != nil {
		t.Fatal(err)
	}
	run, err := svc.RunNow(context.Background(), sc.ID)
	if err == nil || run == nil || run.Status != "failed" {
		t.Fatalf("expected the run to reject the action, run=%+v err=%v", run, err)
	}
	if !strings.Contains(err.Error(), "unknown action type") {
		t.Fatalf("expected an unknown-action error, got %v", err)
	}
	bks, err := database.ListBackups(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bks) != 0 {
		t.Fatalf("later backup action ran after a rejected action, got %d backups", len(bks))
	}
}

// A delay step must not hold the server operation lock: power actions,
// backups and deletion stay available while a schedule counts down, and
// removing the schedule cancels the waiting run.
func TestScheduleDelayDoesNotHoldServerLock(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.HostDataDir = cfg.DataDir
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.CreateUser(&models.User{ID: "admin", Username: "admin", Email: "admin@example.test", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "server", ShortID: "test1234", OwnerID: "admin", Name: "SMP",
		Game: "minecraft-java", Variant: "paper", Version: "1.21.4", Status: "offline",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	sched := &models.Schedule{
		ID: "delayed", ServerID: srv.ID, Name: "Delayed stop", CronExpr: "0 4 * * *", Enabled: true,
		Actions: []models.ScheduleAction{{Type: "stop", DelaySeconds: 3600}},
	}
	if err := database.CreateSchedule(sched); err != nil {
		t.Fatal(err)
	}
	runtime := docker.NewManager(cfg, database, docker.NewMockEngine(), games.NewRegistry())
	svc := NewService(database, runtime, nil, nil)

	type result struct {
		run *models.ScheduleRun
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := svc.RunNow(context.Background(), sched.ID)
		done <- result{run, err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.mu.Lock()
		_, busy := svc.running[sched.ID]
		svc.mu.Unlock()
		if busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run never started")
		}
		time.Sleep(10 * time.Millisecond)
	}

	locked := make(chan error, 1)
	go func() { locked <- runtime.WithServerLock(srv.ID, func() error { return nil }) }()
	select {
	case err := <-locked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the server lock was held while the schedule waited on a delay")
	}

	if _, err := svc.RunNow(context.Background(), sched.ID); !errors.Is(err, ErrScheduleRunning) {
		t.Fatalf("second run of a busy schedule = %v, want ErrScheduleRunning", err)
	}

	svc.RemoveSchedule(sched.ID)
	select {
	case res := <-done:
		if !errors.Is(res.err, context.Canceled) || res.run == nil || res.run.Status != "failed" {
			t.Fatalf("cancelled run = %+v, err %v", res.run, res.err)
		}
		if !strings.Contains(res.run.Output, "cancelled") {
			t.Fatalf("run output should record the cancel, got %q", res.run.Output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("removing the schedule did not cancel the waiting run")
	}
}

func TestDisableQueuedAction(t *testing.T) {
	for _, action := range []string{"stop", "backup"} {
		t.Run(action, func(t *testing.T) { testDisableQueuedAction(t, action, false) })
		t.Run(action+"-deleted", func(t *testing.T) { testDisableQueuedAction(t, action, true) })
	}
}

func testDisableQueuedAction(t *testing.T, action string, remove bool) {
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.HostDataDir = cfg.DataDir
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.CreateUser(&models.User{ID: "admin", Username: "admin", Email: "admin@example.test", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{
		ID: "server", ShortID: "test1234", OwnerID: "admin", Name: "SMP",
		Game: "minecraft-java", Variant: "paper", Version: "1.21.4", Status: "offline",
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	sched := &models.Schedule{
		ID: "delayed", ServerID: srv.ID, Name: "Delayed stop", CronExpr: "0 4 * * *", Enabled: true,
		Actions: []models.ScheduleAction{{Type: action}},
	}
	if err := database.CreateSchedule(sched); err != nil {
		t.Fatal(err)
	}
	runtime := docker.NewManager(cfg, database, docker.NewMockEngine(), games.NewRegistry())
	svc := NewService(database, runtime, backups.NewManager(cfg, database, runtime), nil)
	if err := svc.SyncSchedule(sched); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	err = runtime.WithServerLock(srv.ID, func() error {
		go func() { _, err := svc.RunNow(context.Background(), sched.ID); done <- err }()
		deadline := time.Now().Add(2 * time.Second)
		for {
			runs, e := database.ListScheduleRuns(sched.ID, 1)
			if e != nil {
				return e
			}
			if len(runs) > 0 {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("run did not start")
			}
			time.Sleep(time.Millisecond)
		}
		if remove {
			// Delete before notifying the service to exercise the database check.
			return database.DeleteSchedule(sched.ID)
		}
		sched.Enabled = false
		if err := database.UpdateSchedule(sched); err != nil {
			return err
		}
		return svc.SyncSchedule(sched)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("queued action was not cancelled: %v", err)
	}
	if remove {
		return
	}
	got, err := database.GetSchedule(sched.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt != nil {
		t.Error("old run assigned a next run to disabled schedule")
	}
}

func TestOfflineCommandSchedule(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, HostDataDir: dir}
	database, err := db.OpenPath(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.CreateUser(&models.User{ID: "owner", Username: "owner", Role: models.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	srv := &models.Server{ID: "srv", ShortID: "12345678", OwnerID: "owner", Game: "minecraft-java", Status: "offline"}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	engine := docker.NewMockEngine()
	rt := docker.NewManager(cfg, database, engine, games.NewRegistry())
	defer rt.Shutdown()
	svc := NewService(database, rt, backups.NewManager(cfg, database, rt), nil)
	cmd := models.ScheduleAction{Type: "command", Payload: "say hello"}
	for _, tc := range []struct {
		id, status string
		actions    []models.ScheduleAction
	}{
		{"offline", "skipped", []models.ScheduleAction{cmd}},
		{"mixed", "success", []models.ScheduleAction{cmd, {Type: "backup"}}},
		{"detached", "failed", []models.ScheduleAction{cmd}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if tc.id == "detached" {
				engine.Containers["outpost-srv"] = &docker.MockContainer{ID: "outpost-srv", Running: true}
			}
			sched := &models.Schedule{ID: tc.id, ServerID: srv.ID, CronExpr: "*/2 * * * *", Enabled: true, Actions: tc.actions}
			if err := database.CreateSchedule(sched); err != nil {
				t.Fatal(err)
			}
			run, err := svc.RunNow(context.Background(), sched.ID)
			if (err != nil) != (tc.status == "failed") || run == nil || run.Status != tc.status {
				t.Fatalf("run=%+v err=%v", run, err)
			}
			history, err := database.ListScheduleRuns(sched.ID, 1)
			if err != nil || len(history) != 1 || history[0].Status != tc.status {
				t.Fatalf("history=%+v err=%v", history, err)
			}
			if tc.id != "detached" && !strings.Contains(run.Output, "offline") {
				t.Fatal(run.Output)
			}
			if tc.id == "mixed" && !strings.Contains(run.Output, "created") {
				t.Fatal(run.Output)
			}
		})
	}
}
