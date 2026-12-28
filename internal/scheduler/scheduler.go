package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/backups"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/docker"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/matthewgaksch/outpost/internal/updater"
	"github.com/robfig/cron/v3"
)

type Service struct {
	db      *db.DB
	runtime *docker.Manager
	backups *backups.Manager
	updater *updater.Service

	cron   *cron.Cron
	parser cron.Parser

	workCtx    context.Context
	workCancel context.CancelFunc

	mu      sync.Mutex
	entries map[string]cron.EntryID
	// running holds the cancel function of each schedule's in-flight run.
	running map[string]context.CancelFunc
}

// ErrScheduleRunning is returned when a run is requested while the same
// schedule is still running.
var ErrScheduleRunning = errors.New("this schedule is already running")

var errCommandOffline = errors.New("command skipped because the server is offline")

const (
	maxScheduleDelay = 86400
	catchUpGrace     = 24 * time.Hour
)

func NewService(database *db.DB, runtime *docker.Manager, bm *backups.Manager, up *updater.Service) *Service {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		db:      database,
		runtime: runtime,
		backups: bm,
		updater: up,
		cron: cron.New(
			cron.WithLocation(time.UTC),
			cron.WithParser(parser),
			cron.WithChain(cron.SkipIfStillRunning(cron.DefaultLogger), cron.Recover(cron.DefaultLogger)),
		),
		parser:     parser,
		workCtx:    ctx,
		workCancel: cancel,
		entries:    make(map[string]cron.EntryID),
		running:    make(map[string]context.CancelFunc),
	}
}

func (s *Service) Location() *time.Location { return time.UTC }

func (s *Service) ValidateCron(expr string) (*time.Time, error) {
	sched, err := s.parser.Parse(expr)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	next := sched.Next(now)
	if next.IsZero() {
		return nil, fmt.Errorf("cron expression has no upcoming run")
	}
	following := sched.Next(next)
	if !following.IsZero() && following.Sub(next) < time.Minute {
		return nil, fmt.Errorf("schedule interval must be at least 1 minute")
	}
	return &next, nil
}

func (s *Service) Start() error {
	_ = s.db.FailUnfinishedScheduleRuns()
	list, err := s.db.ListSchedules("")
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].Enabled {
			s.catchUpOne(&list[i])
			_ = s.SyncSchedule(&list[i])
		}
	}
	s.scheduleRetention()
	s.cron.Start()
	return nil
}

func (s *Service) catchUpOne(sched *models.Schedule) {
	if sched == nil || sched.LastRunAt == nil {
		return
	}
	parsed, err := s.parser.Parse(sched.CronExpr)
	if err != nil {
		return
	}
	missed := parsed.Next(sched.LastRunAt.UTC())
	now := time.Now().UTC()
	if missed.IsZero() || !missed.Before(now) || now.Sub(missed) > catchUpGrace {
		return
	}
	id, revision := sched.ID, sched.UpdatedAt
	go func() { _, _ = s.run(id, &revision) }()
}

func (s *Service) Stop() {
	if s.workCancel != nil {
		s.workCancel()
	}
	ctx := s.cron.Stop()
	<-ctx.Done()
}

func (s *Service) SyncSchedule(sched *models.Schedule) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if oldID, ok := s.entries[sched.ID]; ok {
		s.cron.Remove(oldID)
		delete(s.entries, sched.ID)
	}
	if !sched.Enabled {
		s.cancelRunLocked(sched.ID)
		sched.NextRunAt = nil
		return s.db.UpdateScheduleTimes(sched, nil, nil)
	}
	parsed, err := s.parser.Parse(sched.CronExpr)
	if err != nil {
		return err
	}
	schedID, revision := sched.ID, sched.UpdatedAt
	entryID := s.cron.Schedule(parsed, cron.FuncJob(func() {
		_, _ = s.run(schedID, &revision)
	}))
	s.entries[sched.ID] = entryID
	next := parsed.Next(time.Now().UTC())
	sched.NextRunAt = &next
	return s.db.UpdateScheduleTimes(sched, nil, &next)
}

// RemoveSchedule unregisters a schedule and cancels its in-flight run, so a
// run waiting on a delay never acts after the schedule or server is deleted.
func (s *Service) RemoveSchedule(scheduleID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if oldID, ok := s.entries[scheduleID]; ok {
		s.cron.Remove(oldID)
		delete(s.entries, scheduleID)
	}
	s.cancelRunLocked(scheduleID)
}

// cancelRunLocked cancels the schedule's in-flight run. The caller holds s.mu.
func (s *Service) cancelRunLocked(scheduleID string) {
	if cancel, ok := s.running[scheduleID]; ok {
		cancel()
	}
}

// claimRun registers a run of the schedule and returns its context, or
// ErrScheduleRunning if one is already in flight.
func (s *Service) claimRun(scheduleID string) (context.Context, func(), error) {
	parent := s.workCtx
	if parent == nil {
		parent = context.Background()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.running[scheduleID]; busy {
		return nil, nil, ErrScheduleRunning
	}
	ctx, cancel := context.WithCancel(parent)
	s.running[scheduleID] = cancel
	release := func() {
		s.mu.Lock()
		delete(s.running, scheduleID)
		s.mu.Unlock()
		cancel()
	}
	return ctx, release, nil
}

// RunNow runs the schedule's actions in order. Delays are waited out without
// holding the server operation lock, so power actions, backups and server
// deletion are not blocked while a schedule counts down. Each action takes
// the lock only while it runs.
func (s *Service) RunNow(ctx context.Context, scheduleID string) (*models.ScheduleRun, error) {
	return s.run(scheduleID, nil)
}

func (s *Service) run(scheduleID string, revision *time.Time) (*models.ScheduleRun, error) {
	work, release, err := s.claimRun(scheduleID)
	if err != nil {
		return nil, err
	}
	defer release()
	sched, err := s.db.GetSchedule(scheduleID)
	if err != nil {
		return nil, err
	}
	// Disabled schedules can still be run manually.
	if revision != nil && (!sched.Enabled || !revision.Equal(sched.UpdatedAt)) {
		return nil, context.Canceled
	}
	return s.runBody(work, sched)
}

// withServer runs fn with the server operation lock held and a fresh copy of
// the server, so an action never works from settings read before a delay.
func (s *Service) withServer(serverID string, fn func(srv *models.Server) error) error {
	run := func() error {
		srv, err := s.db.GetServer(serverID)
		if err != nil {
			return err
		}
		return fn(srv)
	}
	if s.runtime == nil {
		return run()
	}
	return s.runtime.WithServerLock(serverID, run)
}

func (s *Service) runBody(ctx context.Context, sched *models.Schedule) (*models.ScheduleRun, error) {
	if _, err := s.db.GetServer(sched.ServerID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	run := &models.ScheduleRun{
		ID:         uuid.NewString(),
		ScheduleID: sched.ID,
		Status:     "running",
		StartedAt:  now,
	}
	if err := s.db.CreateScheduleRun(run); err != nil {
		return nil, err
	}

	var skipped int
	var logs []string
	var runErr error

	for idx, act := range sched.Actions {
		if act.DelaySeconds < 0 || act.DelaySeconds > maxScheduleDelay {
			runErr = fmt.Errorf("delay_seconds must be between 0 and %d", maxScheduleDelay)
			break
		}
		if act.DelaySeconds > 0 {
			// Wait without the server lock held.
			timer := time.NewTimer(time.Duration(act.DelaySeconds) * time.Second)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				runErr = ctx.Err()
				logs = append(logs, fmt.Sprintf("[%d] %s cancelled: the schedule was disabled or deleted, or the panel is shutting down", idx+1, act.Type))
			}
		}
		if runErr != nil {
			break
		}
		if err := ctx.Err(); err != nil {
			runErr = err
			break
		}
		msg, err := s.runAction(ctx, sched, act)
		if errors.Is(err, errCommandOffline) {
			skipped++
			logs = append(logs, fmt.Sprintf("[%d] %s", idx+1, err))
			continue
		}
		if err == nil && msg != "" {
			logs = append(logs, fmt.Sprintf("[%d] %s", idx+1, msg))
		}
		if err != nil {
			logs = append(logs, fmt.Sprintf("[%d] %s error: %v", idx+1, act.Type, err))
			runErr = err
			break
		}
	}

	status := "success"
	if runErr != nil {
		status = "failed"
	} else if skipped > 0 && skipped == len(sched.Actions) {
		status = "skipped"
	}
	output := strings.Join(logs, "\n")
	_ = s.db.FinishScheduleRun(run.ID, status, output)

	var nextRun *time.Time
	if parsed, perr := s.parser.Parse(sched.CronExpr); perr == nil && sched.Enabled {
		n := parsed.Next(time.Now().UTC())
		nextRun = &n
	}
	_ = s.db.UpdateScheduleTimes(sched, &now, nextRun)

	fin := time.Now().UTC()
	run.Status = status
	run.Output = output
	run.FinishedAt = &fin
	return run, runErr
}

// actionContext is the context an action runs with. Cancelling a run (by
// disabling or deleting its schedule) stops it between actions and during
// delays, but never interrupts an update or backup halfway; only panel
// shutdown does, as before.
func (s *Service) actionContext() context.Context {
	if s.workCtx != nil {
		return s.workCtx
	}
	return context.Background()
}

// runAction performs one action and returns its log message.
func (s *Service) runAction(runCtx context.Context, sched *models.Schedule, act models.ScheduleAction) (string, error) {
	// A run can be disabled, removed or edited while queued for the lock.
	// Revalidate at admission, then protect already-started work from edits.
	admit := func(srv *models.Server) error {
		if err := runCtx.Err(); err != nil {
			return err
		}
		current, err := s.db.GetSchedule(sched.ID)
		if errors.Is(err, db.ErrNotFound) {
			return context.Canceled
		}
		if err != nil {
			return err
		}
		if !current.UpdatedAt.Equal(sched.UpdatedAt) {
			return context.Canceled
		}
		if err := s.permitScheduleAction(srv, act); err != nil {
			return err
		}
		return runCtx.Err()
	}
	ctx := s.actionContext()
	if act.Type == "backup" {
		srv, err := s.db.GetServer(sched.ServerID)
		if err != nil {
			return "", err
		}
		if s.backups == nil {
			return "", admit(srv)
		}
		bName := fmt.Sprintf("%s (%s)", sched.Name, time.Now().UTC().Format("2006-01-02 15:04"))
		if _, err := s.backups.CreateChecked(ctx, srv, bName, "Scheduled backup", admit); err != nil {
			return "", err
		}
		return fmt.Sprintf("backup %q created", bName), nil
	}
	var msg string
	err := s.withServer(sched.ServerID, func(srv *models.Server) error {
		if err := admit(srv); err != nil {
			return err
		}
		switch act.Type {
		case "command":
			if s.runtime != nil {
				// Check under the operation lock, after delays and earlier power actions.
				running, err := s.runtime.ContainerRunning(ctx, srv)
				if err != nil {
					return fmt.Errorf("inspect container before command: %w", err)
				}
				if !running {
					return errCommandOffline
				}
				if err := s.runtime.SendCommand(srv.ID, act.Payload); err != nil {
					return err
				}
				msg = fmt.Sprintf("command %q sent", act.Payload)
			}
		case "restart":
			if s.runtime != nil {
				if err := s.runtime.RestartLocked(ctx, srv); err != nil {
					return err
				}
				msg = "server restarted"
			}
		case "start":
			if s.runtime != nil {
				if err := s.runtime.StartLocked(ctx, srv); err != nil {
					return err
				}
				msg = "server started"
			}
		case "stop":
			if s.runtime != nil {
				if err := s.runtime.StopLocked(ctx, srv); err != nil {
					return err
				}
				msg = "server stopped"
			}
		case "update":
			if s.updater != nil {
				_, avail, err := s.updater.CheckServer(ctx, srv)
				if err != nil {
					return err
				}
				if !avail {
					msg = "already up to date"
					return nil
				}
				if err := s.updater.ApplyUpdateUnderLock(ctx, srv); err != nil {
					return err
				}
				msg = "update applied"
			}
		default:
			return fmt.Errorf("unknown action type %q", act.Type)
		}
		return nil
	})
	return msg, err
}

func (s *Service) permitScheduleAction(srv *models.Server, act models.ScheduleAction) error {
	perm, err := auth.ScheduleActionPermission(act.Type)
	if err != nil {
		return err
	}
	if srv == nil || strings.TrimSpace(srv.OwnerID) == "" {
		return fmt.Errorf("scheduled action %s is not permitted: server owner is unavailable", act.Type)
	}
	owner, err := s.db.GetUserByID(srv.OwnerID)
	if err != nil || owner == nil {
		return fmt.Errorf("scheduled action %s is not permitted: server owner is unavailable", act.Type)
	}
	if !auth.HasPermission(s.db, owner, srv, perm) {
		return fmt.Errorf("scheduled action %s is not permitted for the server owner", act.Type)
	}
	return nil
}
