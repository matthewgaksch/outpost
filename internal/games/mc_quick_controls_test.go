package games

import (
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestReadMinecraftQuickRuleValues(t *testing.T) {
	for _, tc := range []struct {
		game, version, line, id string
		state, ok               bool
	}{
		{"minecraft-java", "1.21.1", "[12:00:00] [Server thread/INFO]: Gamerule keepInventory is currently set to: true", "keepInventory", true, true},
		{"minecraft-java", "26.3", "[12:00:00] [Server thread/INFO]: Game rule minecraft:advance_time is currently set to false", "doDaylightCycle", false, true},
		{"minecraft-java", "26.3", "Game rule fire_spread_radius_around_player is currently set to 0", "doFireTick", false, true},
		{"minecraft-java", "26.3", "Game rule fire_spread_radius_around_player is currently set to -1", "doFireTick", true, true},
		{"minecraft-bedrock", "LATEST", "[2026-12-11 12:00:00:000 INFO] keepinventory = false", "keepInventory", false, true},
		{"minecraft-java", "1.21.1", "[12:00:00] [Server thread/INFO]: <player> Gamerule keepInventory is currently set to: true", "", false, false},
		{"minecraft-java", "1.21.1", "Gamerule keepInventory is now set to: true", "", false, false},
	} {
		server := &models.Server{Game: tc.game, Version: tc.version}
		id, state, ok := ParseMinecraftQuickRule(server.Game, tc.line, MinecraftQuickRules(server))
		if id != tc.id || state != tc.state || ok != tc.ok {
			t.Errorf("parsing %q: got %q/%t/%t, want %q/%t/%t", tc.line, id, state, ok, tc.id, tc.state, tc.ok)
		}
	}
}
