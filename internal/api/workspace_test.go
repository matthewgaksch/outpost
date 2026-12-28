package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiskUsageRefresh(t *testing.T) {
	s, _, _ := newTestAPI(t)
	root := s.cfg.ServerDataDir("one")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(v string) {
		if err := os.WriteFile(filepath.Join(root, "test"), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if n, pending := s.diskUsage("one"); !pending && n == want {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("no refresh")
	}
	write("abc")
	wait(3)
	write("abcd")
	s.invalidateDiskCache("one")
	if n, pending := s.diskUsage("one"); n != 3 || !pending {
		t.Fatalf("want stale 3 pending, got %d %v", n, pending)
	}
	wait(4)
}
