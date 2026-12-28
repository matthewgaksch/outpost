package db

import (
	"encoding/json"
	"time"
)

// ListUserGrants returns only explicit grants. Admin and owner rights are
// evaluated separately against the already authorized server list.
func (d *DB) ListUserGrants(uid string) (map[string][]string, error) {
	rows, err := d.sql.Query("SELECT server_id,permissions_json FROM server_permissions WHERE user_id=?", uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := map[string][]string{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var perms []string
		if err := json.Unmarshal([]byte(raw), &perms); err != nil {
			return nil, err
		}
		grants[id] = perms
	}
	return grants, rows.Err()
}

// PruneHistory removes at most one batch per table per invocation to bound
// writer lock time. Zero means retain indefinitely. Never touch running jobs.
func (d *DB) PruneHistory(now time.Time, auditDays, runDays int) error {
	for _, task := range []struct {
		days  int
		query string
	}{
		{auditDays, `DELETE FROM audit_logs WHERE rowid IN (SELECT rowid FROM audit_logs WHERE created_at < ? ORDER BY created_at LIMIT 500)`},
		{runDays, `DELETE FROM schedule_runs WHERE rowid IN (SELECT rowid FROM schedule_runs WHERE finished_at IS NOT NULL AND finished_at < ? AND status <> 'running' ORDER BY finished_at LIMIT 500)`},
	} {
		if task.days < 1 || task.days > 36500 {
			continue
		}
		if _, err := d.sql.Exec(task.query, now.UTC().AddDate(0, 0, -task.days)); err != nil {
			return err
		}
	}
	return nil
}
