package scheduler

import "testing"

func TestRetentionDefaults(t *testing.T) {
	for input, want := range map[string]int{"": 0, "0": 0, "30": 30, "-1": 0, "invalid": 0, "36501": 0} {
		t.Setenv("OUTPOST_RUN_RETENTION_DAYS", input)
		if n := retentionDays("OUTPOST_RUN_RETENTION_DAYS"); n != want {
			t.Errorf("%s: got %d", input, n)
		}
	}
}
