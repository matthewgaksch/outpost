package scheduler

import (
	"context"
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
}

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
	id := sched.ID
	go func() { _, _ = s.RunNow(s.workCtx, id) }()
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
		return nil
	}
	parsed, err := s.parser.Parse(sched.CronExpr)
	if err != nil {
		return err
	}
	schedID := sched.ID
	entryID := s.cron.Schedule(parsed, cron.FuncJob(func() {
		_, _ = s.RunNow(s.workCtx, schedID)
	}))
	s.entries[sched.ID] = entryID
	next := parsed.Next(time.Now().UTC())
	_ = s.db.UpdateScheduleTimes(sched.ID, sched.LastRunAt, &next)
	return nil
}

func (s *Service) RemoveSchedule(scheduleID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if oldID, ok := s.entries[scheduleID]; ok {
		s.cron.Remove(oldID)
		delete(s.entries, scheduleID)
	}
}

func (s *Service) RunNow(ctx context.Context, scheduleID string) (*models.ScheduleRun, error) {
	_ = ctx
	sched, err := s.db.GetSchedule(scheduleID)
	if err != nil {
		return nil, err
	}
	work := s.workCtx
	if work == nil {
		work = context.Background()
	}
	if s.runtime == nil {
		return s.runBody(work, sched)
	}
	var run *models.ScheduleRun
	err = s.runtime.WithServerLock(sched.ServerID, func() error {
		var e error
		run, e = s.runBody(work, sched)
		return e
	})
	return run, err
}

func (s *Service) runBody(ctx context.Context, sched *models.Schedule) (*models.ScheduleRun, error) {
	srv, err := s.db.GetServer(sched.ServerID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	run := &models.ScheduleRun{
		ID:         uuid.NewString(),
		ScheduleID: sched.ID,
		Status:     "running",
		StartedAt:  now,
	}
	_ = s.db.CreateScheduleRun(run)

	var logs []string
	var runErr error

	for idx, act := range sched.Actions {
		if act.DelaySeconds < 0 || act.DelaySeconds > maxScheduleDelay {
			runErr = fmt.Errorf("delay_seconds must be between 0 and %d", maxScheduleDelay)
			break
		}
		if act.DelaySeconds > 0 {
			select {
			case <-time.After(time.Duration(act.DelaySeconds) * time.Second):
			case <-ctx.Done():
				runErr = ctx.Err()
				break
			}
		}
		if runErr != nil {
			break
		}
		if err := s.permitScheduleAction(srv, act); err != nil {
			logs = append(logs, fmt.Sprintf("[%d] %s error: %v", idx+1, act.Type, err))
			runErr = err
			break
		}

		var err error
		switch act.Type {
		case "command":
			if s.runtime != nil {
				err = s.runtime.SendCommand(srv.ID, act.Payload)
				if err == nil {
					logs = append(logs, fmt.Sprintf("[%d] command %q sent", idx+1, act.Payload))
				}
			}
		case "backup":
			if s.backups != nil {
				bName := fmt.Sprintf("%s (%s)", sched.Name, time.Now().UTC().Format("2006-01-02 15:04"))
				if s.runtime != nil {
					_, err = s.backups.CreateUnderLock(ctx, srv, bName, "Scheduled backup")
				} else {
					_, err = s.backups.Create(ctx, srv, bName, "Scheduled backup")
				}
				if err == nil {
					logs = append(logs, fmt.Sprintf("[%d] backup %q created", idx+1, bName))
				}
			}
		case "restart":
			if s.runtime != nil {
				err = s.runtime.RestartLocked(ctx, srv)
				if err == nil {
					logs = append(logs, fmt.Sprintf("[%d] server restarted", idx+1))
				}
			}
		case "start":
			if s.runtime != nil {
				err = s.runtime.StartLocked(ctx, srv)
				if err == nil {
					logs = append(logs, fmt.Sprintf("[%d] server started", idx+1))
				}
			}
		case "stop":
			if s.runtime != nil {
				err = s.runtime.StopLocked(ctx, srv)
				if err == nil {
					logs = append(logs, fmt.Sprintf("[%d] server stopped", idx+1))
				}
			}
		case "update":
			if s.updater != nil {
				_, avail, cerr := s.updater.CheckServer(ctx, srv)
				if cerr != nil {
					err = cerr
				} else if avail {
					err = s.updater.ApplyUpdateUnderLock(ctx, srv)
					if err == nil {
						logs = append(logs, fmt.Sprintf("[%d] update applied", idx+1))
					}
				} else {
					logs = append(logs, fmt.Sprintf("[%d] already up to date", idx+1))
				}
			}
		default:
			err = fmt.Errorf("unknown action type %q", act.Type)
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
	}
	output := strings.Join(logs, "\n")
	_ = s.db.FinishScheduleRun(run.ID, status, output)

	var nextRun *time.Time
	if parsed, perr := s.parser.Parse(sched.CronExpr); perr == nil && sched.Enabled {
		n := parsed.Next(time.Now().UTC())
		nextRun = &n
	}
	_ = s.db.UpdateScheduleTimes(sched.ID, &now, nextRun)

	fin := time.Now().UTC()
	run.Status = status
	run.Output = output
	run.FinishedAt = &fin
	return run, runErr
}

// permitScheduleAction rejects a cron action the server owner can no longer run.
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
