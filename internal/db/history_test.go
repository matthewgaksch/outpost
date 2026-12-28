package db

import (
	"testing"
	"time"
)

func TestHistoryRetention(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -10)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.sql.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,username,email,password_hash,created_at,updated_at) VALUES('u','x','a@example.test','x',?,?)", now, now)
	exec("INSERT INTO servers(id,short_id,name,game,variant,version,port,owner_id,created_at,updated_at) VALUES('s','s','test','test','','',1234,'u',?,?)", now, now)
	exec("INSERT INTO schedules(id,server_id,name,cron_expr,actions_json,created_at,updated_at) VALUES('j','s','j','','[]',?,?)", now, now)
	exec("INSERT INTO schedule_runs(id,schedule_id,status,started_at,finished_at) VALUES ('a','j','success',?,?),('b','j','running',?,NULL),('c','j','success',?,?)", old, old, old, now, now)
	exec("INSERT INTO audit_logs(id,action,created_at) VALUES('a','test',?),('b','test',?)", old, now)
	for _, tc := range [][4]int{{0, 0, 2, 3}, {7, 0, 1, 3}, {0, 7, 1, 2}, {7, 7, 1, 2}} {
		if err := d.PruneHistory(now, tc[0], tc[1]); err != nil {
			t.Fatal(err)
		}
		var a, r int
		if err := d.sql.QueryRow("SELECT (SELECT COUNT(*) FROM audit_logs),(SELECT COUNT(*) FROM schedule_runs)").Scan(&a, &r); err != nil || a != tc[2] || r != tc[3] {
			t.Fatalf("counts %d %d %v", a, r, err)
		}
	}
}
