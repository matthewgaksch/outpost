package games

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Chunky pre-generation support. Chunky is GPL-3.0 software that Outpost
// never bundles or modifies: users install it from Modrinth (hash-verified,
// like other Modrinth content) and Outpost drives it at arm's length through
// the server console commands documented at
// https://github.com/pop4959/Chunky/wiki/Commands

const pregenTaskFile = ".outpost-pregen.json"

// ChunkyPlatformDir returns the directory Chunky jars live in for a variant:
// Bukkit-family servers load plugins, loader servers load mods.
func ChunkyPlatformDir(variant string) (string, bool) {
	switch variant {
	case "paper", "purpur":
		return "plugins", true
	case "fabric", "forge":
		return "mods", true
	default:
		return "", false
	}
}

// DetectChunky reports whether a Chunky jar is installed for this variant.
func DetectChunky(dataDir, variant string) bool {
	dir, ok := ChunkyPlatformDir(variant)
	if !ok {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, dir))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if !entry.IsDir() && strings.HasPrefix(name, "chunky") && strings.HasSuffix(name, ".jar") {
			return true
		}
	}
	return false
}

type PregenTask struct {
	State     string    `json:"state"` // running | paused | finished | cancelled
	World     string    `json:"world"`
	Shape     string    `json:"shape"`
	CenterX   int       `json:"center_x"`
	CenterZ   int       `json:"center_z"`
	Radius    int       `json:"radius"`
	Percent   float64   `json:"percent"`
	Processed int64     `json:"processed,omitempty"`
	ETA       string    `json:"eta,omitempty"`
	Rate      float64   `json:"rate,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func LoadPregenTask(dataDir string) *PregenTask {
	data, err := os.ReadFile(filepath.Join(dataDir, pregenTaskFile))
	if err != nil {
		return nil
	}
	var task PregenTask
	if err := json.Unmarshal(data, &task); err != nil {
		return nil
	}
	return &task
}

func SavePregenTask(dataDir string, task *PregenTask) error {
	task.UpdatedAt = time.Now().UTC()
	data, err := json.Marshal(task)
	if err != nil {
		return err
	}
	return atomicWriteFile(filepath.Join(dataDir, pregenTaskFile), data, 0o644)
}

var pregenWorldName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.\-:]{0,63}$`)

var pregenShapes = map[string]bool{
	"square": true, "circle": true, "rectangle": true, "ellipse": true,
	"diamond": true, "pentagon": true, "hexagon": true, "octagon": true, "triangle": true,
}

// PregenStartCommand builds the single-command Chunky task start:
// chunky start [world] [shape] [centerX centerZ] [radius]
func PregenStartCommand(world, shape string, centerX, centerZ, radius int) (string, error) {
	if !pregenWorldName.MatchString(world) {
		return "", fmt.Errorf("invalid world name %q", world)
	}
	if !pregenShapes[shape] {
		return "", fmt.Errorf("unsupported shape %q", shape)
	}
	if radius < 16 || radius > 25000 {
		return "", fmt.Errorf("radius must be between 16 and 25000 blocks")
	}
	if centerX < -30000000 || centerX > 30000000 || centerZ < -30000000 || centerZ > 30000000 {
		return "", fmt.Errorf("center coordinates are out of range")
	}
	return fmt.Sprintf("chunky start %s %s %d %d %d", world, shape, centerX, centerZ, radius), nil
}

func PregenControlCommand(action string) (string, error) {
	switch action {
	case "pause", "continue", "cancel", "progress":
		return "chunky " + action, nil
	default:
		return "", fmt.Errorf("unsupported pre-generation action %q", action)
	}
}

// EstimatePregenChunks approximates how many chunks a task will generate.
func EstimatePregenChunks(shape string, radius int) int64 {
	radiusChunks := float64(radius) / 16
	if shape == "circle" || shape == "ellipse" {
		return int64(math.Pi * radiusChunks * radiusChunks)
	}
	side := math.Ceil(radiusChunks * 2)
	return int64(side * side)
}

var (
	pregenProgressLine = regexp.MustCompile(`Processed: ([\d,]+) chunks \(([\d.]+)%\)(?:, ETA: ([^,]+))?(?:, Rate: ([\d.]+) cps)?`)
	pregenFinishedLine = regexp.MustCompile(`(?i)task finished`)
)

// ParseChunkyProgress extracts live progress from a Chunky console line.
// Chunky reports lines like:
//
//	Task running for world. Processed: 1,234 chunks (12.34%), ETA: 0:05:30, Rate: 100.0 cps, Current chunk: [0, 0]
func ParseChunkyProgress(line string) (percent float64, processed int64, eta string, rate float64, finished bool, ok bool) {
	if pregenFinishedLine.MatchString(line) && strings.Contains(line, "Processed:") {
		finished = true
	}
	match := pregenProgressLine.FindStringSubmatch(line)
	if match == nil {
		return 0, 0, "", 0, false, false
	}
	processed, _ = strconv.ParseInt(strings.ReplaceAll(match[1], ",", ""), 10, 64)
	percent, _ = strconv.ParseFloat(match[2], 64)
	eta = strings.TrimSpace(match[3])
	rate, _ = strconv.ParseFloat(match[4], 64)
	if finished {
		percent = 100
	}
	return percent, processed, eta, rate, finished, true
}
