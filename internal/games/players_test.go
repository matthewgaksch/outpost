package games

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseOnlineList(t *testing.T) {
	names, ok := ParseOnlineList("[Server thread/INFO]: There are 2 of a max of 20 players online: alice, Bob_7")
	if !ok || len(names) != 2 || names[0] != "alice" || names[1] != "Bob_7" {
		t.Fatalf("java list parse: %v %v", names, ok)
	}
	names, ok = ParseOnlineList("There are 1/10 players online: Matttic")
	if !ok || len(names) != 1 || names[0] != "Matttic" {
		t.Fatalf("bedrock list parse: %v %v", names, ok)
	}
	names, ok = ParseOnlineList("There are 0 of a max of 20 players online:")
	if !ok || len(names) != 0 {
		t.Fatalf("empty list parse: %v %v", names, ok)
	}
	if _, ok := ParseOnlineList("Done (1.0s)!"); ok {
		t.Fatal("unrelated line parsed")
	}
}

func TestReadJoinedPlayersAndStats(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "usercache.json"),
		[]byte(`[{"uuid":"abc-123","name":"alice"},{"uuid":"def-456","name":"bob"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	joined := ReadJoinedPlayers(dataDir)
	if len(joined) != 2 || joined[0].Name != "alice" {
		t.Fatalf("unexpected joined: %+v", joined)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "stats"), 0o755); err != nil {
		t.Fatal(err)
	}
	stats := `{"stats":{"minecraft:custom":{"minecraft:play_time":72000,"minecraft:deaths":3,"minecraft:leave_game":5}}}`
	if err := os.WriteFile(filepath.Join(dataDir, "stats", "abc-123.json"), []byte(stats), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ReadJavaPlayerStats(dataDir, "abc-123")
	if got.PlaytimeSeconds != 3600 || got.Deaths != 3 || got.Sessions != 5 || got.LastPlayed.IsZero() {
		t.Fatalf("unexpected stats: %+v", got)
	}
	if missing := ReadJoinedPlayers(filepath.Join(dataDir, "nope")); len(missing) != 0 {
		t.Fatal("missing usercache should be empty")
	}
}
