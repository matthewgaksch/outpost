package docker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
)

const consoleBufferMax = 500

type PendingPowerAction struct {
	Action        string    `json:"action"` // stop | restart
	ExecuteAt     time.Time `json:"execute_at"`
	DelaySeconds  int       `json:"delay_seconds"`
	Message       string    `json:"message"`
	FinalMessage  string    `json:"final_message,omitempty"`
	CommandPrefix string    `json:"command_prefix,omitempty"`
}

type SchedulePowerOptions struct {
	Action            string
	DelaySeconds      int
	Message           string
	FinalMessage      string
	CommandPrefix     string
	AnnounceIntervals []int
}

type Event struct {
	Type    string              `json:"type"` // console | stats | status | pending_power
	Line    string              `json:"line,omitempty"`
	Status  string              `json:"status,omitempty"`
	Stats   *ContainerStats     `json:"stats,omitempty"`
	Pending *PendingPowerAction `json:"pending,omitempty"`
}

type Subscriber struct {
	Ch chan Event
}

type serverRuntime struct {
	mu               sync.Mutex
	serverID         string
	status           string
	startIntent      context.Context // retained across reattaches for crash recovery
	containerID      string
	logs             []string
	logBase          uint64
	logNext          uint64
	lastStats        *ContainerStats
	attachConn       net.Conn
	attachGen        uint64
	stopStats        func()
	statsCID         string
	subs             map[*Subscriber]struct{}
	exitCh           chan struct{}
	pending          *PendingPowerAction
	cancelPending    context.CancelFunc
	pendingSeq       uint64
	cancelStarting   context.CancelFunc
	deleted          bool
	saveResume       string
	saveContainer    string
	minecraftPlayers minecraftPlayerCache
}

func newServerRuntime(serverID, status, containerID string) *serverRuntime {
	if status == "" {
		status = "offline"
	}
	return &serverRuntime{
		serverID:    serverID,
		status:      status,
		containerID: containerID,
		subs:        make(map[*Subscriber]struct{}),
	}
}

func (rt *serverRuntime) snapshot() (string, []string, *ContainerStats) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	copied := make([]string, len(rt.logs))
	copy(copied, rt.logs)
	var st *ContainerStats
	if rt.lastStats != nil {
		v := *rt.lastStats
		st = &v
	}
	return rt.status, copied, st
}

func (rt *serverRuntime) appendLog(line string) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	rt.mu.Lock()
	rt.logs = append(rt.logs, line)
	rt.logNext++
	if len(rt.logs) > consoleBufferMax {
		drop := len(rt.logs) - consoleBufferMax
		rt.logs = rt.logs[drop:]
		rt.logBase += uint64(drop)
	}
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	ev := Event{Type: "console", Line: line}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
}

func (rt *serverRuntime) setStatus(status string) {
	rt.mu.Lock()
	rt.status = status
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	ev := Event{Type: "status", Status: status}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
}

func (rt *serverRuntime) setStats(st ContainerStats) {
	rt.mu.Lock()
	rt.lastStats = &st
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	ev := Event{Type: "stats", Stats: &st}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
}

func (rt *serverRuntime) setPending(p *PendingPowerAction, cancel context.CancelFunc) uint64 {
	rt.mu.Lock()
	if rt.cancelPending != nil {
		rt.cancelPending()
	}
	rt.pendingSeq++
	seq := rt.pendingSeq
	var copyP *PendingPowerAction
	if p != nil {
		v := *p
		copyP = &v
	}
	rt.pending = copyP
	rt.cancelPending = cancel
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	ev := Event{Type: "pending_power", Pending: copyP}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
	return seq
}

func (rt *serverRuntime) clearPendingIfSeq(seq uint64) bool {
	rt.mu.Lock()
	if rt.pendingSeq != seq {
		rt.mu.Unlock()
		return false
	}
	rt.pending = nil
	rt.cancelPending = nil
	subs := make([]*Subscriber, 0, len(rt.subs))
	for s := range rt.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	ev := Event{Type: "pending_power", Pending: nil}
	for _, s := range subs {
		select {
		case s.Ch <- ev:
		default:
		}
	}
	return true
}

func (rt *serverRuntime) snapshotPending() *PendingPowerAction {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.pending == nil {
		return nil
	}
	v := *rt.pending
	return &v
}

// Kill invalidates all start requests made before it, even those waiting
// for mu. Later explicit requests get a fresh cancellation context.
type serverOp struct {
	intentMu sync.Mutex
	intent   context.Context
	cancel   context.CancelFunc
	active   context.Context // snapshot for the operation holding mu
	mu       sync.Mutex
	deleted  bool
}

func (op *serverOp) startIntent() context.Context {
	op.intentMu.Lock()
	defer op.intentMu.Unlock()
	if op.intent == nil {
		op.intent, op.cancel = context.WithCancel(context.Background())
	}
	return op.intent
}

func (op *serverOp) cancelStarts() {
	op.intentMu.Lock()
	defer op.intentMu.Unlock()
	if op.cancel != nil {
		op.cancel()
		op.intent, op.cancel = nil, nil
	}
}

// WatchStatus coalesces status changes without subscribing to console output.
// The caller transfers ownership of ids and must unregister when disconnected.
func (m *Manager) WatchStatus(ids map[string]bool) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.watchMu.Lock()
	if m.watchers == nil {
		m.watchers = make(map[chan struct{}]map[string]bool)
	}
	m.watchers[ch] = ids
	m.watchMu.Unlock()
	return ch, func() { m.watchMu.Lock(); delete(m.watchers, ch); m.watchMu.Unlock() }
}
func (m *Manager) notifyStatus(id string) {
	m.watchMu.Lock()
	defer m.watchMu.Unlock()
	for ch, ids := range m.watchers {
		if ids[id] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

type Manager struct {
	watchMu  sync.Mutex
	watchers map[chan struct{}]map[string]bool
	cfg      *config.Config
	db       *db.DB
	engine   Engine
	games    *games.Registry

	mu         sync.RWMutex
	runtimes   map[string]*serverRuntime
	locksMu    sync.Mutex
	ops        map[string]*serverOp
	rootCtx    context.Context
	rootCancel context.CancelFunc
	shutting   atomic.Bool
}

func NewManager(cfg *config.Config, database *db.DB, engine Engine, reg *games.Registry) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		cfg:        cfg,
		db:         database,
		engine:     engine,
		games:      reg,
		runtimes:   make(map[string]*serverRuntime),
		ops:        make(map[string]*serverOp),
		rootCtx:    ctx,
		rootCancel: cancel,
	}
}

func (m *Manager) Engine() Engine { return m.engine }

func (m *Manager) getOrCreateRuntime(srv *models.Server) *serverRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.runtimes[srv.ID]; ok {
		return rt
	}
	rt := newServerRuntime(srv.ID, srv.Status, srv.ContainerID)
	m.runtimes[srv.ID] = rt
	return rt
}

func (m *Manager) GetRuntimeSnapshot(srv *models.Server) (string, []string, *ContainerStats) {
	rt := m.getOrCreateRuntime(srv)
	return rt.snapshot()
}

func (m *Manager) GetStatus(serverID string) string {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return "offline"
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.status
}

func (m *Manager) GetStats(serverID string) *ContainerStats {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.lastStats == nil {
		return nil
	}
	v := *rt.lastStats
	return &v
}

func (m *Manager) Subscribe(srv *models.Server) (*Subscriber, func()) {
	rt := m.getOrCreateRuntime(srv)
	sub := &Subscriber{Ch: make(chan Event, 64)}
	rt.mu.Lock()
	rt.subs[sub] = struct{}{}
	rt.mu.Unlock()

	unsub := func() {
		rt.mu.Lock()
		delete(rt.subs, sub)
		rt.mu.Unlock()
	}
	return sub, unsub
}

var reMinutesPlaceholder = regexp.MustCompile(`(?i)\{minutes\}(?:\s+minutes?)?`)

// FormatCountdownMessage substitutes {minutes}, {seconds}, and {time} placeholders
// cleanly across minute and sub-minute countdown checkpoints.
func FormatCountdownMessage(template string, remaining time.Duration) string {
	out := strings.ReplaceAll(template, "\r", "")
	out = strings.ReplaceAll(out, "\n", " ")
	out = strings.TrimSpace(out)
	if out == "" {
		return ""
	}

	totalSec := int((remaining + 500*time.Millisecond) / time.Second)
	if totalSec < 0 {
		totalSec = 0
	}
	mins := totalSec / 60
	remSec := totalSec % 60

	minUnit := "minutes"
	if mins == 1 {
		minUnit = "minute"
	}
	secUnit := "seconds"
	if totalSec == 1 {
		secUnit = "second"
	}
	remSecUnit := "seconds"
	if remSec == 1 {
		remSecUnit = "second"
	}

	secText := fmt.Sprintf("%d %s", totalSec, secUnit)
	var humanText string
	switch {
	case mins == 0:
		humanText = secText
	case remSec == 0:
		humanText = fmt.Sprintf("%d %s", mins, minUnit)
	default:
		humanText = fmt.Sprintf("%d %s %d %s", mins, minUnit, remSec, remSecUnit)
	}

	out = strings.ReplaceAll(out, "{time}", humanText)
	out = strings.ReplaceAll(out, "{seconds}", strconv.Itoa(totalSec))
	out = reMinutesPlaceholder.ReplaceAllString(out, humanText)
	return out
}

var defaultAnnounceIntervals = []int{3600, 1800, 900, 600, 300, 180, 120, 60, 30, 15, 10, 5}

func (m *Manager) GetPendingPower(serverID string) *PendingPowerAction {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	return rt.snapshotPending()
}

func (m *Manager) CancelPendingPower(serverID string) bool {
	m.mu.RLock()
	rt, ok := m.runtimes[serverID]
	m.mu.RUnlock()
	if !ok {
		return false
	}
	if rt.snapshotPending() == nil {
		return false
	}
	rt.setPending(nil, nil)
	rt.appendLog("[Outpost] Scheduled power action cancelled.")
	return true
}

func (m *Manager) SchedulePower(srv *models.Server, opts SchedulePowerOptions) (*PendingPowerAction, error) {
	if opts.Action != "stop" && opts.Action != "restart" {
		return nil, errors.New("scheduled action must be stop or restart")
	}
	if opts.DelaySeconds < 1 || opts.DelaySeconds > 86400 {
		return nil, errors.New("delay_seconds must be between 1 and 86400")
	}

	intent := m.opFor(srv.ID).startIntent()
	rt := m.getOrCreateRuntime(srv)
	rt.mu.Lock()
	status := rt.status
	rt.mu.Unlock()
	if status != "running" && status != "starting" {
		return nil, errors.New("server must be running or starting to schedule a power action")
	}

	intervals := opts.AnnounceIntervals
	if len(intervals) == 0 {
		intervals = defaultAnnounceIntervals
	}
	filtered := make([]int, 0, len(intervals))
	seen := make(map[int]bool)
	for _, s := range intervals {
		if s > 0 && s < opts.DelaySeconds && !seen[s] {
			seen[s] = true
			filtered = append(filtered, s)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(filtered)))

	delay := time.Duration(opts.DelaySeconds) * time.Second
	executeAt := time.Now().Add(delay)
	pending := &PendingPowerAction{
		Action:        opts.Action,
		ExecuteAt:     executeAt,
		DelaySeconds:  opts.DelaySeconds,
		Message:       strings.TrimSpace(opts.Message),
		FinalMessage:  strings.TrimSpace(opts.FinalMessage),
		CommandPrefix: stripConsoleNewlines(opts.CommandPrefix),
	}

	ctx, cancel := context.WithCancel(context.Background())
	seq := rt.setPending(pending, cancel)

	srvCopy := *srv
	announce := func(msg string) {
		msg = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(msg, "\r", ""), "\n", " "))
		if msg == "" {
			return
		}
		rt.appendLog("[Outpost] Announcement: " + msg)
		if pending.CommandPrefix != "" {
			_ = m.SendCommand(srvCopy.ID, pending.CommandPrefix+" "+msg)
		}
	}

	if pending.Message != "" {
		announce(FormatCountdownMessage(pending.Message, delay))
	}

	go func() {
		defer cancel()

		for _, sec := range filtered {
			targetAt := executeAt.Add(-time.Duration(sec) * time.Second)
			wait := time.Until(targetAt)
			if wait > 0 {
				t := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
			if pending.Message != "" {
				announce(FormatCountdownMessage(pending.Message, time.Duration(sec)*time.Second))
			}
		}

		if pending.FinalMessage != "" {
			finalWait := time.Until(executeAt.Add(-1 * time.Second))
			if finalWait > 0 {
				t := time.NewTimer(finalWait)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
			announce(FormatCountdownMessage(pending.FinalMessage, 0))
		}

		if rem := time.Until(executeAt); rem > 0 {
			t := time.NewTimer(rem)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}

		if ctx.Err() != nil {
			return
		}
		if !rt.clearPendingIfSeq(seq) {
			return
		}
		fresh := &srvCopy
		if loaded, err := m.db.GetServer(srvCopy.ID); err == nil && loaded != nil {
			fresh = loaded
		}
		work := m.DetachedContext()
		if pending.Action == "restart" {
			_ = m.withStartIntent(fresh.ID, intent, func() error { return m.RestartLocked(work, fresh) })
		} else {
			_ = m.Stop(work, fresh)
		}
	}()

	cp := *pending
	return &cp, nil
}
