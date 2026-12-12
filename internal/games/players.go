package games

import (
	"encoding/json"
	"io"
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
	f, err := os.OpenInRoot(dataDir, "usercache.json")
	if err != nil {
		return []JoinedPlayer{}
	}
	defer f.Close()
	var out []JoinedPlayer
	if err := json.NewDecoder(io.LimitReader(f, 16<<20)).Decode(&out); err != nil || out == nil {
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

// The stats folder belongs to the configured Java world. Read the
// properties once per roster and keep all lookups under the server root.
func JavaStatsDirectory(dataDir string) string {
	world := "world"
	if f, err := os.OpenInRoot(dataDir, "server.properties"); err == nil {
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		if name := strings.TrimSpace(parseKeyValue(data)["level-name"]); name != "" {
			world = name
		}
	}
	if !filepath.IsLocal(world) {
		return ""
	}
	return filepath.Join(world, "stats")
}

func ReadJavaPlayerStats(dataDir, statsDir, uuid string) JavaPlayerStats {
	var stats JavaPlayerStats
	if statsDir == "" || uuid == "" || filepath.Base(uuid) != uuid {
		return stats
	}
	f, err := os.OpenInRoot(dataDir, filepath.Join(statsDir, uuid+".json"))
	if err != nil {
		return stats
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil {
		stats.LastPlayed = info.ModTime()
	}
	var doc struct {
		Stats map[string]map[string]int64 `json:"stats"`
	}
	if err := json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(&doc); err != nil {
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
	names := make([]string, 0, min(count, 64))
	for _, name := range strings.Split(rest, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names, true
}
