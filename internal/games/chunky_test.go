package games

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectChunkyByVariant(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "plugins", "Chunky-Bukkit-1.4.40.jar"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !DetectChunky(dataDir, "paper") || !DetectChunky(dataDir, "purpur") {
		t.Fatal("expected Chunky detected for Bukkit variants")
	}
	if DetectChunky(dataDir, "fabric") || DetectChunky(dataDir, "vanilla") {
		t.Fatal("Chunky must not be detected in the wrong directory or for Vanilla")
	}
}

func TestPregenStartCommandValidation(t *testing.T) {
	cmd, err := PregenStartCommand("world_nether", "circle", -100, 200, 1000)
	if err != nil || cmd != "chunky start world_nether circle -100 200 1000" {
		t.Fatalf("unexpected command: %q, %v", cmd, err)
	}
	for _, args := range [][5]any{
		{"bad world!", "square", 0, 0, 100},
		{"world", "blob", 0, 0, 100},
		{"world", "square", 0, 0, 10},
		{"world", "square", 0, 0, 99999},
	} {
		if _, err := PregenStartCommand(args[0].(string), args[1].(string), args[2].(int), args[3].(int), args[4].(int)); err == nil {
			t.Fatalf("expected rejection for %v", args)
		}
	}
	if _, err := PregenControlCommand("trim"); err == nil {
		t.Fatal("trim must not be a pre-generation control action")
	}
}

func TestParseChunkyProgress(t *testing.T) {
	percent, processed, eta, rate, finished, ok := ParseChunkyProgress(
		"[Chunky] Task running for world. Processed: 1,234 chunks (12.34%), ETA: 0:05:30, Rate: 100.5 cps, Current chunk: [3, -7]")
	if !ok || finished || percent != 12.34 || processed != 1234 || eta != "0:05:30" || rate != 100.5 {
		t.Fatalf("unexpected parse: %v %v %q %v %v %v", percent, processed, eta, rate, finished, ok)
	}
	_, _, _, _, finished, ok = ParseChunkyProgress("[Chunky] Task finished for world. Processed: 100 chunks (100.00%), Total time: 0:01:00")
	if !ok || !finished {
		t.Fatal("expected finished task parse")
	}
	if _, _, _, _, _, ok := ParseChunkyProgress("[Server] Done (1.0s)"); ok {
		t.Fatal("unrelated lines must not parse")
	}
}

func TestPregenTaskRoundTrip(t *testing.T) {
	dataDir := t.TempDir()
	task := &PregenTask{State: "running", World: "world", Shape: "square", Radius: 500}
	if err := SavePregenTask(dataDir, task); err != nil {
		t.Fatal(err)
	}
	loaded := LoadPregenTask(dataDir)
	if loaded == nil || loaded.Radius != 500 || loaded.State != "running" || loaded.UpdatedAt.IsZero() {
		t.Fatalf("unexpected task: %+v", loaded)
	}
	if EstimatePregenChunks("square", 160) != 400 || EstimatePregenChunks("circle", 160) <= 300 {
		t.Fatal("chunk estimates are off")
	}
}
