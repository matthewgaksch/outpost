package auth

import (
	"sync"
	"time"
)

const maxRateLimitKeys = 4096

type attemptRecord struct {
	failures  int
	windowEnd time.Time
}

type RateLimiter struct {
	mu          sync.Mutex
	maxAttempts int
	window      time.Duration
	records     map[string]*attemptRecord
	lastSweep   time.Time
}

func NewRateLimiter(maxAttempts int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		maxAttempts: maxAttempts,
		window:      window,
		records:     make(map[string]*attemptRecord),
		lastSweep:   time.Now(),
	}
}

func (rl *RateLimiter) sweep(now time.Time) {
	for k, r := range rl.records {
		if now.After(r.windowEnd) {
			delete(rl.records, k)
		}
	}
	rl.lastSweep = now
}

func (rl *RateLimiter) evictOldest() {
	var oldestKey string
	var oldest time.Time
	for k, r := range rl.records {
		if oldestKey == "" || r.windowEnd.Before(oldest) {
			oldestKey, oldest = k, r.windowEnd
		}
	}
	if oldestKey != "" {
		delete(rl.records, oldestKey)
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	if rl == nil || key == "" {
		return true
	}
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if now.Sub(rl.lastSweep) > time.Minute {
		rl.sweep(now)
	}
	rec, ok := rl.records[key]
	if !ok {
		return true
	}
	if now.After(rec.windowEnd) {
		delete(rl.records, key)
		return true
	}
	return rec.failures < rl.maxAttempts
}

func (rl *RateLimiter) RecordFailure(key string) {
	if rl == nil || key == "" {
		return
	}
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if now.Sub(rl.lastSweep) > time.Minute || len(rl.records) >= maxRateLimitKeys {
		rl.sweep(now)
	}
	if _, ok := rl.records[key]; !ok && len(rl.records) >= maxRateLimitKeys {
		// Never drop a new failure: an attacker who fills the table (for example
		// by rotating IPv6 addresses) would otherwise get unlimited attempts on
		// any key not yet tracked. Evict the entry whose window ends soonest
		// instead; keys under active attack keep extending their window.
		rl.evictOldest()
	}
	rec, ok := rl.records[key]
	if !ok || now.After(rec.windowEnd) {
		rl.records[key] = &attemptRecord{failures: 1, windowEnd: now.Add(rl.window)}
		return
	}
	rec.failures++
	rec.windowEnd = now.Add(rl.window)
}

func (rl *RateLimiter) Reset(key string) {
	if rl == nil || key == "" {
		return
	}
	rl.mu.Lock()
	delete(rl.records, key)
	rl.mu.Unlock()
}
