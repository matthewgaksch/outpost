package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/games"
)

type playerOverviewEntry struct {
	Name            string `json:"name"`
	UUID            string `json:"uuid,omitempty"`
	XUID            string `json:"xuid,omitempty"`
	Online          bool   `json:"online"`
	Whitelisted     bool   `json:"whitelisted"`
	Op              bool   `json:"op"`
	Banned          bool   `json:"banned"`
	PlaytimeSeconds int64  `json:"playtime_seconds,omitempty"`
	Deaths          int64  `json:"deaths,omitempty"`
	Sessions        int64  `json:"sessions,omitempty"`
	LastSeen        string `json:"last_seen,omitempty"`
}

type playersOverview struct {
	Game             string                `json:"game"`
	HistoryAvailable bool                  `json:"history_available"`
	WhitelistEnabled bool                  `json:"whitelist_enabled"`
	Whitelist        []playerOverviewEntry `json:"whitelist"`
	Players          []playerOverviewEntry `json:"players"`
	OnlineNow        []string              `json:"online_now"`
	TotalJoined      int                   `json:"total_joined"`
	TotalPlaytimeSec int64                 `json:"total_playtime_seconds"`
	TotalDeaths      int64                 `json:"total_deaths"`
}

type bedrockAllowlistEntry struct {
	Name               string `json:"name"`
	XUID               string `json:"xuid"`
	IgnoresPlayerLimit bool   `json:"ignoresPlayerLimit"`
}

func (s *Server) handleGetPlayersOverview(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	if srv.Game != "minecraft-java" && srv.Game != "minecraft-bedrock" {
		writeError(w, http.StatusBadRequest, "the Players page is available for Minecraft servers")
		return
	}
	dataDir := s.cfg.ServerDataDir(srv.ID)
	overview := playersOverview{
		Game:      srv.Game,
		Whitelist: []playerOverviewEntry{},
		Players:   []playerOverviewEntry{},
		OnlineNow: []string{},
	}

	// Ask the running server who is online right now.
	online := map[string]bool{}
	if srv.Status == "running" && s.runtime != nil {
		mark := s.runtime.ConsoleMark(srv.ID)
		if err := s.runtime.SendConsoleQuery(srv.ID, "list"); err == nil {
			_ = s.runtime.WaitForConsoleMatch(r.Context(), srv.ID, mark, func(line string) bool {
				names, parsed := games.ParseOnlineList(line)
				if !parsed {
					return false
				}
				for _, name := range names {
					online[strings.ToLower(name)] = true
					overview.OnlineNow = append(overview.OnlineNow, name)
				}
				return true
			}, 2500*time.Millisecond)
		}
	}
	sort.Strings(overview.OnlineNow)

	if srv.Game == "minecraft-java" {
		overview.HistoryAvailable = true
		payload := buildMinecraftPlayersPayload(dataDir)
		overview.WhitelistEnabled = payload["whitelist_enabled"].(bool)
		whitelisted := map[string]bool{}
		for _, entry := range readJSONSlice[mcWhitelistEntry](dataDir, "whitelist.json") {
			whitelisted[strings.ToLower(entry.Name)] = true
			overview.Whitelist = append(overview.Whitelist, playerOverviewEntry{
				Name: entry.Name, UUID: entry.UUID, Whitelisted: true, Online: online[strings.ToLower(entry.Name)],
			})
		}
		ops := map[string]bool{}
		for _, entry := range readJSONSlice[mcOpEntry](dataDir, "ops.json") {
			ops[strings.ToLower(entry.Name)] = true
		}
		banned := map[string]bool{}
		for _, entry := range readJSONSlice[mcBanEntry](dataDir, "banned-players.json") {
			banned[strings.ToLower(entry.Name)] = true
		}
		seen := map[string]bool{}
		statsDir := games.JavaStatsDirectory(dataDir)
		for _, joined := range games.ReadJoinedPlayers(dataDir) {
			stats := games.ReadJavaPlayerStats(dataDir, statsDir, joined.UUID)
			entry := playerOverviewEntry{
				Name: joined.Name, UUID: joined.UUID,
				Online:          online[strings.ToLower(joined.Name)],
				Whitelisted:     whitelisted[strings.ToLower(joined.Name)],
				Op:              ops[strings.ToLower(joined.Name)],
				Banned:          banned[strings.ToLower(joined.Name)],
				PlaytimeSeconds: stats.PlaytimeSeconds,
				Deaths:          stats.Deaths,
				Sessions:        stats.Sessions,
			}
			if !stats.LastPlayed.IsZero() {
				entry.LastSeen = stats.LastPlayed.UTC().Format(time.RFC3339)
			}
			overview.Players = append(overview.Players, entry)
			overview.TotalPlaytimeSec += stats.PlaytimeSeconds
			overview.TotalDeaths += stats.Deaths
			seen[strings.ToLower(joined.Name)] = true
		}
		// Anyone online who never landed in the usercache (or whitelisted
		// players who have not joined yet) still belongs on the roster.
		extra := map[string]bool{}
		for name := range online {
			extra[name] = true
		}
		for name := range whitelisted {
			extra[name] = true
		}
		for name := range extra {
			if seen[name] {
				continue
			}
			display := name
			for _, entry := range overview.Whitelist {
				if strings.ToLower(entry.Name) == name {
					display = entry.Name
				}
			}
			for _, onlineName := range overview.OnlineNow {
				if strings.ToLower(onlineName) == name {
					display = onlineName
				}
			}
			overview.Players = append(overview.Players, playerOverviewEntry{
				Name: display, Online: online[name], Whitelisted: whitelisted[name],
				Op: ops[name], Banned: banned[name],
			})
		}
	} else {
		// Bedrock keeps no usercache: the roster is the allowlist plus
		// whoever is online right now. HistoryAvailable stays false so the
		// UI can say so instead of pretending this is a complete history.
		props, _ := games.ParseKeyValueFile(dataDir + "/server.properties")
		overview.WhitelistEnabled = strings.EqualFold(strings.TrimSpace(props["allow-list"]), "true")
		seen := map[string]bool{}
		for _, entry := range readJSONSlice[bedrockAllowlistEntry](dataDir, "allowlist.json") {
			overview.Whitelist = append(overview.Whitelist, playerOverviewEntry{
				Name: entry.Name, XUID: entry.XUID, Whitelisted: true, Online: online[strings.ToLower(entry.Name)],
			})
			overview.Players = append(overview.Players, playerOverviewEntry{
				Name: entry.Name, XUID: entry.XUID, Whitelisted: true, Online: online[strings.ToLower(entry.Name)],
			})
			seen[strings.ToLower(entry.Name)] = true
		}
		for _, name := range overview.OnlineNow {
			if !seen[strings.ToLower(name)] {
				overview.Players = append(overview.Players, playerOverviewEntry{Name: name, Online: true})
			}
		}
	}

	sort.Slice(overview.Players, func(i, j int) bool {
		if overview.Players[i].Online != overview.Players[j].Online {
			return overview.Players[i].Online
		}
		return strings.ToLower(overview.Players[i].Name) < strings.ToLower(overview.Players[j].Name)
	})
	sort.Slice(overview.Whitelist, func(i, j int) bool {
		return strings.ToLower(overview.Whitelist[i].Name) < strings.ToLower(overview.Whitelist[j].Name)
	})
	overview.TotalJoined = len(overview.Players)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, overview)
}
