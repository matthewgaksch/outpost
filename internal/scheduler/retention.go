package scheduler

import (
	"log"
	"os"
	"strconv"
	"time"
)

func retentionDays(key string) int {
	raw := os.Getenv(key)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 36500 {
		log.Printf("invalid %s, retaining history indefinitely", key)
		return 0
	}
	return n
}
func (s *Service) scheduleRetention() {
	a, r := retentionDays("OUTPOST_AUDIT_RETENTION_DAYS"), retentionDays("OUTPOST_RUN_RETENTION_DAYS")
	if a == 0 && r == 0 {
		return
	}
	if _, err := s.cron.AddFunc("@every 5m", func() {
		if err := s.db.PruneHistory(time.Now(), a, r); err != nil {
			log.Print("history retention failed")
		}
	}); err != nil {
		log.Print("could not schedule history retention")
	}
}
