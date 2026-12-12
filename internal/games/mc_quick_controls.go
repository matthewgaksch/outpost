package games

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/matthewgaksch/outpost/internal/models"
)

var modernJavaQuickRules = map[string]string{
	"keepInventory":   "minecraft:keep_inventory",
	"mobGriefing":     "minecraft:mob_griefing",
	"doDaylightCycle": "minecraft:advance_time",
	"doWeatherCycle":  "minecraft:advance_weather",
	"doFireTick":      "minecraft:fire_spread_radius_around_player",
}

func MinecraftQuickRules(server *models.Server) map[string]string {
	rules := make(map[string]string, len(modernJavaQuickRules))
	for id := range modernJavaQuickRules {
		rules[id] = minecraftQuickRuleName(server, id)
	}
	return rules
}

func minecraftQuickRuleName(server *models.Server, id string) string {
	if server.Game == "minecraft-bedrock" {
		return strings.ToLower(id)
	}
	if compareMCVersions(server.Version, "1.21.11") >= 0 {
		return modernJavaQuickRules[id]
	}
	return id
}

var (
	javaRuleReply    = regexp.MustCompile(`^(?:\[[^\]]+\] \[Server thread/INFO\]: )?Game ?rule ([a-zA-Z0-9_:]+) is currently set to:? (true|false|-?\d+)\.?$`)
	bedrockRuleReply = regexp.MustCompile(`^(?:\[[^\]]+\]\s*)?([a-zA-Z0-9_]+)\s*=\s*(true|false)$`)
)

// ParseMinecraftQuickRule reads only the console response to a rule query.
func ParseMinecraftQuickRule(game, line string, rules map[string]string) (string, bool, bool) {
	parser := javaRuleReply
	if game == "minecraft-bedrock" {
		parser = bedrockRuleReply
	}
	match := parser.FindStringSubmatch(strings.TrimSpace(line))
	if match == nil {
		return "", false, false
	}
	name := strings.TrimPrefix(match[1], "minecraft:")
	for id, rule := range rules {
		if !strings.EqualFold(name, strings.TrimPrefix(rule, "minecraft:")) {
			continue
		}
		if rule == "minecraft:fire_spread_radius_around_player" {
			radius, err := strconv.Atoi(match[2])
			return id, radius != 0, err == nil && radius >= -1
		}
		state, err := strconv.ParseBool(match[2])
		return id, state, err == nil && (match[2] == "true" || match[2] == "false")
	}
	return "", false, false
}

func MinecraftQuickCommand(server *models.Server, action, value string) (command string, cheats bool, err error) {
	java := server.Game == "minecraft-java"
	switch action {
	case "broadcast":
		message := strings.TrimSpace(value)
		if message != "" && len(message) <= 1024 && !strings.ContainsAny(message, "\r\n\x00") {
			return "say " + message, false, nil
		}
		return "", false, fmt.Errorf("enter a single-line broadcast of up to 1024 bytes")
	case "save":
		if java && value == "" {
			return "save-all", false, nil
		}
	case "time":
		if value == "sunset" {
			return "time set 12000", true, nil
		}
		if slices.Contains([]string{"day", "noon", "night"}, value) {
			return "time set " + value, true, nil
		}
	case "weather":
		if slices.Contains([]string{"clear", "rain", "thunder"}, value) {
			return "weather " + value, true, nil
		}
	case "difficulty":
		if slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, value) {
			return "difficulty " + value, true, nil
		}
	case "rule-on", "rule-off":
		_, ok := modernJavaQuickRules[value]
		if !ok {
			break
		}
		rule, state := minecraftQuickRuleName(server, value), "false"
		if action == "rule-on" {
			state = "true"
		}
		if rule == "minecraft:fire_spread_radius_around_player" {
			state = "0"
			if action == "rule-on" {
				state = "128"
			}
		}
		return "gamerule " + rule + " " + state, true, nil
	}
	return "", false, fmt.Errorf("unsupported Minecraft quick action or value")
}
