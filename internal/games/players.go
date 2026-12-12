package games

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// JoinedPlayer is one entry from a Java server's usercache.json: every
// player who has ever joined (that the cache still remembers).
type JoinedPlayer struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func ReadJoinedPlayers(dataDir string) []JoinedPlayer {
	data, err := os.ReadFile(filepath.Join(dataDir, "usercache.json"))
	if err != nil {
		return []JoinedPlayer{}
	}
	var out []JoinedPlayer
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return []JoinedPlayer{}
	}
	return out
}

type JavaPlayerStats struct {
	PlaytimeSeconds int64
	Deaths          int64
	Sessions        int64
	LastPlayed      time.Time
}

// ReadJavaPlayerStats reads stats/<uuid>.json, which Minecraft maintains per
// player. Play time is stored in ticks (20 per second). The file's mtime is
// the last time the player's stats were saved, a good "last seen" proxy.
func ReadJavaPlayerStats(dataDir, uuid string) JavaPlayerStats {
	path := filepath.Join(dataDir, "stats", uuid+".json")
	var stats JavaPlayerStats
	if info, err := os.Stat(path); err == nil {
		stats.LastPlayed = info.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return stats
	}
	var doc struct {
		Stats map[string]map[string]int64 `json:"stats"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return stats
	}
	custom := doc.Stats["minecraft:custom"]
	stats.PlaytimeSeconds = custom["minecraft:play_time"] / 20
	stats.Deaths = custom["minecraft:deaths"]
	stats.Sessions = custom["minecraft:leave_game"]
	return stats
}

var (
	onlineListJava    = regexp.MustCompile(`There are (\d+) of a max of (\d+) players online:\s*(.*)$`)
	onlineListBedrock = regexp.MustCompile(`There are (\d+)/(\d+) players online:\s*(.*)$`)
)

// ParseOnlineList extracts online player names from a `list` console reply.
// Java: "There are 2 of a max of 20 players online: alice, bob"
// Bedrock: "There are 2/10 players online: alice, bob"
func ParseOnlineList(line string) ([]string, bool) {
	match := onlineListJava.FindStringSubmatch(line)
	if match == nil {
		match = onlineListBedrock.FindStringSubmatch(line)
	}
	if match == nil {
		return nil, false
	}
	count, _ := strconv.Atoi(match[1])
	rest := strings.TrimSpace(match[3])
	if count == 0 || rest == "" {
		return []string{}, true
	}
	names := make([]string, 0, count)
	for _, name := range strings.Split(rest, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names, true
}
