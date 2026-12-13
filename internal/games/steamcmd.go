package games

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/models"
)

const (
	SteamCMDImage            = "steamcmd/steamcmd:ubuntu-24"
	SteamForceUpdateSentinel = ".outpost-steam-force-update"
	steamEarlyAccessNote     = "Early Access — SteamCMD runtime (Linux x86_64). Stability and updates are not guaranteed."
)

type steamGameDef struct {
	id                string
	name              string
	shortName         string
	description       string
	appID             string
	defaultPort       int
	defaultMemoryMB   int
	protocol          string
	defaultExtraPorts []models.PortAllocation
	variants          []VariantInfo
	binaryRelPath     string
	stopCmd           string
	readyMarker       string
	configSchema      []ConfigField
	buildLaunch       func(srv *models.Server, cfg map[string]string) (extraEnv []string, launchCmd string)
}

type SteamCMDDriver struct {
	def steamGameDef
}

func IsSteamCMDGame(gameID string) bool {
	switch gameID {
	case "palworld", "valheim", "satisfactory", "cs2":
		return true
	default:
		return false
	}
}

func (d *SteamCMDDriver) ID() string { return d.def.id }

func (d *SteamCMDDriver) Meta() GameMetadata {
	return GameMetadata{
		ID:                d.def.id,
		Name:              d.def.name,
		ShortName:         d.def.shortName,
		Description:       d.def.description,
		DefaultPort:       d.def.defaultPort,
		DefaultMemoryMB:   d.def.defaultMemoryMB,
		DefaultExtraPorts: d.def.defaultExtraPorts,
		Protocol:          d.def.protocol,
		ConfigFile:        "outpost-game.conf",
		EarlyAccess:       true,
		EarlyAccessNote:   steamEarlyAccessNote,
		Variants:          d.def.variants,
		ConfigSchema:      d.def.configSchema,
	}
}

func (d *SteamCMDDriver) ListVersions(_ context.Context, variant string) ([]VersionInfo, error) {
	if variant != "" {
		found := false
		for _, v := range d.def.variants {
			if v.ID == variant {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: %s", ErrUnknownVariant, variant)
		}
	}
	return []VersionInfo{{Version: "latest", Type: "latest"}}, nil
}

func (d *SteamCMDDriver) ResolveLatest(ctx context.Context, variant, _ string) (*ResolvedBuild, error) {
	if err := ValidateGameVersion(variant); err != nil {
		return nil, err
	}
	if variant == "" && len(d.def.variants) > 0 {
		variant = d.def.variants[0].ID
	}
	id := fmt.Sprintf("steam-%s-%s", d.def.appID, variant)
	if numeric := fetchSteamBuildID(ctx, d.def.appID, steamBranch(variant)); numeric != "" {
		id += "-" + numeric
	}
	return &ResolvedBuild{Version: "latest", BuildID: id}, nil
}

func steamBranch(variant string) string {
	if variant == "" || variant == "public" {
		return "public"
	}
	return variant
}

func steamInstalledVariant(buildID, appID string) string {
	prefix := "steam-" + appID + "-"
	if !strings.HasPrefix(buildID, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(buildID, prefix)
	if i := strings.LastIndex(rest, "-"); i > 0 && isAllDigits(rest[i+1:]) {
		return rest[:i]
	}
	return rest
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func fetchSteamBuildID(ctx context.Context, appID, branch string) string {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://api.steamcmd.net/v1/info/"+appID, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "GakschOutpost/1.0 (https://outpost.gaksch.net)")
	resp, err := sharedHTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&raw); err != nil {
		return ""
	}
	data, _ := raw["data"].(map[string]any)
	app, _ := data[appID].(map[string]any)
	depots, _ := app["depots"].(map[string]any)
	branches, _ := depots["branches"].(map[string]any)
	info, _ := branches[branch].(map[string]any)
	if info == nil && branch != "public" {
		info, _ = branches["public"].(map[string]any)
	}
	switch v := info["buildid"].(type) {
	case string:
		if isAllDigits(v) {
			return v
		}
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

func (d *SteamCMDDriver) Prepare(_ context.Context, srv *models.Server, dataDir, hostDataDir string, _ ContainerRunner, emit func(string)) (*ContainerSpec, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	cfg, err := d.ReadConfig(dataDir)
	if err != nil {
		return nil, err
	}
	variant := srv.Variant
	if variant == "" && len(d.def.variants) > 0 {
		variant = d.def.variants[0].ID
	}
	betaBranch := ""
	betaPassword := ""
	if variant != "" && variant != "public" {
		betaBranch = variant
	}
	if d.def.id == "valheim" && variant == "public-test" {
		betaPassword = cfg["public_test_code"]
		if strings.TrimSpace(betaPassword) == "" {
			return nil, fmt.Errorf("set the Valheim Public Test access code in server configuration before starting")
		}
	}

	confPath := filepath.Join(dataDir, "outpost-game.conf")
	_, statErr := os.Stat(confPath)
	if d.def.id == "valheim" && strings.TrimSpace(cfg["password"]) == "" {
		cfg["password"] = rand.Text()
		if err := d.WriteConfig(dataDir, map[string]string{"password": cfg["password"]}); err != nil {
			return nil, err
		}
	} else if os.IsNotExist(statErr) {
		if err := d.WriteConfig(dataDir, cfg); err != nil {
			return nil, err
		}
	}

	if srv.InstalledBuild == "" {
		if marker := readBuildMarker(filepath.Join(dataDir, ".outpost-build.json")); marker != "" {
			srv.InstalledBuild = marker
		}
	}
	installedVariant := steamInstalledVariant(srv.InstalledBuild, d.def.appID)
	if srv.InstalledBuild == "" || installedVariant != variant {
		_ = WriteSteamForceUpdateSentinel(dataDir)
	}

	updateOnStart := "0"
	if strings.EqualFold(cfg["auto_update_on_start"], "true") || cfg["auto_update_on_start"] == "1" {
		updateOnStart = "1"
	}

	extraEnv, launchCmd := d.def.buildLaunch(srv, cfg)
	env := []string{
		"HOME=/data",
		"OUTPOST_PORT=" + strconv.Itoa(srv.Port),
		"OUTPOST_STEAM_APPID=" + d.def.appID,
		"OUTPOST_STEAM_BETA=" + betaBranch,
		"OUTPOST_STEAM_VARIANT=" + variant,
		"OUTPOST_STEAM_UPDATE=" + updateOnStart,
		"OUTPOST_BINARY=/data/" + d.def.binaryRelPath,
		"OUTPOST_STEAM_SENTINEL=/data/" + SteamForceUpdateSentinel,
	}
	if betaPassword != "" {
		env = append(env, "OUTPOST_STEAM_BETA_PASSWORD="+betaPassword)
	}
	env = append(env, extraEnv...)

	// Branch name and password stay in env so they are not spliced into the script.
	steamUpdate := `  steamcmd +force_install_dir /tmp/outpost-steam-staging +login anonymous +app_update "$OUTPOST_STEAM_APPID" validate +quit`
	if betaPassword != "" {
		steamUpdate = `  steamcmd +force_install_dir /tmp/outpost-steam-staging +login anonymous +app_update "$OUTPOST_STEAM_APPID" -beta "$OUTPOST_STEAM_BETA" -betapassword "$OUTPOST_STEAM_BETA_PASSWORD" validate +quit`
	} else if betaBranch != "" {
		steamUpdate = `  steamcmd +force_install_dir /tmp/outpost-steam-staging +login anonymous +app_update "$OUTPOST_STEAM_APPID" -beta "$OUTPOST_STEAM_BETA" validate +quit`
	}

	innerScript := strings.Join([]string{
		"set -e",
		`mkdir -p /data/.steam/sdk64`,
		`if [ ! -f "$OUTPOST_BINARY" ] || [ -f "$OUTPOST_STEAM_SENTINEL" ] || [ "$OUTPOST_STEAM_UPDATE" = "1" ]; then`,
		`  echo "[Outpost] Running SteamCMD install/update for AppID $OUTPOST_STEAM_APPID..."`,
		`  rm -rf /tmp/outpost-steam-staging`,
		`  mkdir -p /tmp/outpost-steam-staging`,
		steamUpdate,
		`  cp -a /tmp/outpost-steam-staging/. /data/`,
		`  rm -rf /tmp/outpost-steam-staging`,
		`  rm -f "$OUTPOST_STEAM_SENTINEL"`,
		`  manifest="/data/steamapps/appmanifest_${OUTPOST_STEAM_APPID}.acf"`,
		`  if [ -f "$manifest" ]; then`,
		`    buildid=$(sed -n 's/.*"buildid"[^0-9]*\([0-9][0-9]*\).*/\1/p' "$manifest" | head -n 1)`,
		`    if [ -n "$buildid" ]; then printf '{"build_id":"steam-%s-%s-%s"}\n' "$OUTPOST_STEAM_APPID" "$OUTPOST_STEAM_VARIANT" "$buildid" > /data/.outpost-build.json; fi`,
		`  fi`,
		`fi`,
		`if [ -f /data/linux64/steamclient.so ] && [ ! -e /data/.steam/sdk64/steamclient.so ]; then cp /data/linux64/steamclient.so /data/.steam/sdk64/steamclient.so || true; fi`,
		launchCmd,
	}, "\n")
	env = append(env, "OUTPOST_RUN_SCRIPT="+innerScript)

	script := strings.Join([]string{
		"set -e",
		`mkdir -p /data/.steam/sdk64`,
		`for src in /root/.steam/sdk64/steamclient.so /root/.local/share/Steam/steamcmd/linux64/steamclient.so /root/.steam/steamcmd/linux64/steamclient.so /root/.steam/steam/steamclient.so; do`,
		`  if [ -f "$src" ]; then cp "$src" /data/.steam/sdk64/steamclient.so; break; fi`,
		`done`,
		`if [ "$(id -u)" -eq 0 ] && command -v setpriv >/dev/null 2>&1; then`,
		`  chown -R 1000:1000 /data || true`,
		`  exec setpriv --reuid=1000 --regid=1000 --clear-groups sh -c "$OUTPOST_RUN_SCRIPT"`,
		`fi`,
		`exec sh -c "$OUTPOST_RUN_SCRIPT"`,
	}, "\n")

	emit(fmt.Sprintf("[Outpost] Preparing %s (Early Access SteamCMD AppID %s)...", d.def.name, d.def.appID))

	memMB := srv.MemoryMB
	if memMB < 512 {
		memMB = d.def.defaultMemoryMB
	}

	if d.def.id == "valheim" && srv.Port > 0 {
		srv.ExtraPorts = []models.PortAllocation{
			{Port: srv.Port + 1, Protocol: "udp", Label: "Steam"},
			{Port: srv.Port + 2, Protocol: "udp", Label: "Query"},
		}
	}
	if d.def.id == "satisfactory" {
		rel := satisfactoryReliablePort(srv)
		found := false
		for i := range srv.ExtraPorts {
			if strings.EqualFold(srv.ExtraPorts[i].Label, "Reliable") {
				srv.ExtraPorts[i].Port = rel
				srv.ExtraPorts[i].Protocol = "tcp"
				found = true
			}
		}
		if !found {
			srv.ExtraPorts = append(srv.ExtraPorts, models.PortAllocation{Port: rel, Protocol: "tcp", Label: "Reliable"})
		}
	}
	if d.def.id == "palworld" {
		_ = writePalworldSettings(dataDir, srv)
	}
	stopSignal := ""
	switch d.def.id {
	case "palworld", "valheim", "satisfactory":
		stopSignal = "SIGINT"
	}
	return &ContainerSpec{
		Image:       SteamCMDImage,
		Entrypoint:  []string{"/bin/sh"},
		Cmd:         []string{"-c", script},
		Env:         env,
		WorkingDir:  "/data",
		StopSignal:  stopSignal,
		Port:        srv.Port,
		Protocol:    d.def.protocol,
		ExtraPorts:  srv.ExtraPorts,
		MemoryMB:    memMB,
		CPULimit:    srv.CPULimit,
		HostDataDir: hostDataDir,
	}, nil
}

func satisfactoryReliablePort(srv *models.Server) int {
	for _, ep := range srv.ExtraPorts {
		if strings.EqualFold(ep.Label, "Reliable") && ep.Port > 0 {
			return ep.Port
		}
	}
	if srv.Port > 0 {
		return srv.Port + 1
	}
	return 7778
}

var palSettingKeys = regexp.MustCompile(`(PublicPort|RCONEnabled|RCONPort)=[^,)]*`)

func writePalworldSettings(dataDir string, srv *models.Server) error {
	rcon := 0
	for _, ep := range srv.ExtraPorts {
		if strings.EqualFold(ep.Label, "RCON") && ep.Port > 0 {
			rcon = ep.Port
		}
	}
	enabled := "False"
	if rcon > 0 {
		enabled = "True"
	}
	const settingsRel = "Pal/Saved/Config/LinuxServer/PalWorldSettings.ini"
	if b, err := readFileInRoot(dataDir, settingsRel, 4<<20); err == nil && strings.Contains(string(b), "OptionSettings=(") {
		text := string(b)
		repl := map[string]string{
			"PublicPort":  strconv.Itoa(srv.Port),
			"RCONEnabled": enabled,
			"RCONPort":    strconv.Itoa(rcon),
		}
		text = palSettingKeys.ReplaceAllStringFunc(text, func(m string) string {
			key := strings.SplitN(m, "=", 2)[0]
			if v, ok := repl[key]; ok {
				delete(repl, key)
				return key + "=" + v
			}
			return m
		})
		if len(repl) > 0 {
			insert := ""
			for k, v := range repl {
				insert += "," + k + "=" + v
			}
			text = strings.Replace(text, "OptionSettings=(", "OptionSettings=("+insert[1:]+",", 1)
		}
		return writeFileInRoot(dataDir, settingsRel, []byte(text), 0o644)
	}
	body := fmt.Sprintf("[/Script/Pal.PalGameWorldSettings]\nOptionSettings=(PublicPort=%d,RCONEnabled=%s,RCONPort=%d)\n", srv.Port, enabled, rcon)
	return writeFileInRoot(dataDir, settingsRel, []byte(body), 0o644)
}

// WriteSteamForceUpdateSentinel asks the next SteamCMD start to validate the
// install. It writes through os.Root so a symlink in the server directory
// cannot redirect the write to a panel file.
func WriteSteamForceUpdateSentinel(dataDir string) error {
	return writeFileInRoot(dataDir, SteamForceUpdateSentinel, []byte("1"), 0o644)
}

func (d *SteamCMDDriver) StopCommand() string { return d.def.stopCmd }

func (d *SteamCMDDriver) ReadConfig(dataDir string) (map[string]string, error) {
	p := filepath.Join(dataDir, "outpost-game.conf")
	existing, err := ParseKeyValueFile(p)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return mergeConfigDefaults(d.def.configSchema, existing), nil
}

func (d *SteamCMDDriver) WriteConfig(dataDir string, values map[string]string) error {
	p := filepath.Join(dataDir, "outpost-game.conf")
	return WriteKeyValueFile(p, values, d.def.name+" config - managed by Gaksch Outpost")
}

func (d *SteamCMDDriver) IsReadyLine(line string) bool {
	if d.def.readyMarker == "" {
		return false
	}
	return strings.Contains(line, d.def.readyMarker)
}

func NewPalworldDriver() *SteamCMDDriver {
	return &SteamCMDDriver{def: steamGameDef{
		id:              "palworld",
		name:            "Palworld",
		shortName:       "Palworld",
		description:     "SteamCMD dedicated server for Palworld (Early Access, Linux x86_64).",
		appID:           "2394010",
		defaultPort:     8211,
		defaultMemoryMB: 8192,
		protocol:        "udp",
		defaultExtraPorts: []models.PortAllocation{
			{Port: 27015, Protocol: "udp", Label: "Query"},
			{Port: 25575, Protocol: "tcp", Label: "RCON"},
		},
		variants: []VariantInfo{
			{ID: "public", Name: "Public Branch", Description: "Official Palworld Steam dedicated server", Recommended: true},
		},
		binaryRelPath: "Pal/Binaries/Linux/PalServer-Linux-Shipping",
		readyMarker:   "Running Palworld dedicated server",
		configSchema: []ConfigField{
			{Key: "max_players", Label: "Max Players", Type: "number", Default: "32"},
			{Key: "public_lobby", Label: "Community Server Listing", Type: "bool", Default: "false"},
			{Key: "use_perf_threads", Label: "Use Perf Threads", Type: "bool", Default: "true"},
			{Key: "auto_update_on_start", Label: "Update on Start", Type: "bool", Default: "false"},
		},
		buildLaunch: func(_ *models.Server, cfg map[string]string) ([]string, string) {
			extra := []string{
				"OUTPOST_CFG_PLAYERS=" + cfg["max_players"],
			}
			flags := `"-port=$OUTPOST_PORT" "-players=$OUTPOST_CFG_PLAYERS"`
			if cfg["public_lobby"] == "true" {
				flags += " -publiclobby"
			}
			if cfg["use_perf_threads"] != "false" {
				flags += " -useperfthreads -NoAsyncLoadingThread -UseMultithreadForDS"
			}
			return extra, `exec "$OUTPOST_BINARY" Pal ` + flags
		},
	}}
}

func NewValheimDriver() *SteamCMDDriver {
	return &SteamCMDDriver{def: steamGameDef{
		id:              "valheim",
		name:            "Valheim",
		shortName:       "Valheim",
		description:     "SteamCMD dedicated server for Valheim (Early Access, Linux x86_64).",
		appID:           "896660",
		defaultPort:     2456,
		defaultMemoryMB: 4096,
		protocol:        "udp",
		defaultExtraPorts: []models.PortAllocation{
			{Port: 2457, Protocol: "udp", Label: "Query"},
		},
		variants: []VariantInfo{
			{ID: "public", Name: "Public Branch", Description: "Stable Valheim dedicated server", Recommended: true},
			{ID: "public-test", Name: "Public Test", Description: "Valheim Public Test beta branch"},
		},
		binaryRelPath: "valheim_server.x86_64",
		readyMarker:   "Game server connected",
		configSchema: []ConfigField{
			{Key: "server_name", Label: "Server Name", Type: "text", Default: "Gaksch Outpost Valheim"},
			{Key: "world_name", Label: "World Name", Type: "text", Default: "Dedicated"},
			{Key: "password", Label: "Server Password", Description: "Minimum 5 characters. Leave blank to generate a password on startup.", Type: "password", Default: ""},
			{Key: "public_test_code", Label: "Public Test access code", Description: "Required only for Public Test. Use the code from Valheim’s public testing instructions.", Type: "password", Default: ""},
			{Key: "public", Label: "Public Listing", Type: "select", Default: "0", Options: []SelectOption{
				{Value: "0", Label: "Private (0)"},
				{Value: "1", Label: "Public (1)"},
			}},
			{Key: "crossplay", Label: "Enable Crossplay", Type: "bool", Default: "false"},
			{Key: "auto_update_on_start", Label: "Update on Start", Type: "bool", Default: "false"},
		},
		buildLaunch: func(_ *models.Server, cfg map[string]string) ([]string, string) {
			extra := []string{
				"LD_LIBRARY_PATH=/data/linux64",
				"SteamAppId=892970",
				"OUTPOST_CFG_NAME=" + cfg["server_name"],
				"OUTPOST_CFG_WORLD=" + cfg["world_name"],
				"OUTPOST_CFG_PASS=" + cfg["password"],
				"OUTPOST_CFG_PUBLIC=" + cfg["public"],
			}
			crossplayFlag := ""
			if cfg["crossplay"] == "true" {
				crossplayFlag = " -crossplay"
			}
			return extra, "mkdir -p /data/saves\n" + `exec "$OUTPOST_BINARY" -nographics -batchmode -name "$OUTPOST_CFG_NAME" -port "$OUTPOST_PORT" -world "$OUTPOST_CFG_WORLD" -password "$OUTPOST_CFG_PASS" -public "$OUTPOST_CFG_PUBLIC" -savedir /data/saves` + crossplayFlag
		},
	}}
}

func NewSatisfactoryDriver() *SteamCMDDriver {
	return &SteamCMDDriver{def: steamGameDef{
		id:              "satisfactory",
		name:            "Satisfactory",
		shortName:       "Satisfactory",
		description:     "SteamCMD dedicated server for Satisfactory (Early Access, Linux x86_64).",
		appID:           "1690800",
		defaultPort:     7777,
		defaultMemoryMB: 6144,
		protocol:        "both",
		defaultExtraPorts: []models.PortAllocation{
			{Port: 7778, Protocol: "tcp", Label: "Reliable"},
			{Port: 15777, Protocol: "udp", Label: "Query"},
		},
		variants: []VariantInfo{
			{ID: "public", Name: "Stable", Description: "Official Satisfactory dedicated server", Recommended: true},
			{ID: "experimental", Name: "Experimental", Description: "Satisfactory Experimental branch"},
		},
		binaryRelPath: "FactoryServer.sh",
		readyMarker:   "Engine Initialization Complete",
		configSchema: []ConfigField{
			{Key: "reliable_port", Label: "Reliable Port", Type: "number", Default: "7778"},
			{Key: "auto_update_on_start", Label: "Update on Start", Type: "bool", Default: "false"},
		},
		buildLaunch: func(srv *models.Server, _ map[string]string) ([]string, string) {
			relPort := strconv.Itoa(satisfactoryReliablePort(srv))
			extra := []string{
				"OUTPOST_CFG_RELIABLE_PORT=" + relPort,
			}
			return extra, `exec "$OUTPOST_BINARY" -Port="$OUTPOST_PORT" -ReliablePort="$OUTPOST_CFG_RELIABLE_PORT"`
		},
	}}
}

func NewCS2Driver() *SteamCMDDriver {
	return &SteamCMDDriver{def: steamGameDef{
		id:              "cs2",
		name:            "Counter-Strike 2",
		shortName:       "CS2",
		description:     "SteamCMD dedicated server for Counter-Strike 2 (Early Access, Linux x86_64).",
		appID:           "730",
		defaultPort:     27015,
		defaultMemoryMB: 4096,
		protocol:        "both",
		defaultExtraPorts: []models.PortAllocation{
			{Port: 27020, Protocol: "udp", Label: "SourceTV"},
		},
		variants: []VariantInfo{
			{ID: "public", Name: "Public Branch", Description: "Official Counter-Strike 2 dedicated server", Recommended: true},
		},
		binaryRelPath: "game/bin/linuxsteamrt64/cs2",
		stopCmd:       "quit",
		readyMarker:   "VAC secure mode",
		configSchema: []ConfigField{
			{Key: "hostname", Label: "Server Hostname", Type: "text", Default: "Gaksch Outpost CS2"},
			{Key: "map", Label: "Starting Map", Type: "select", Default: "de_dust2", Options: []SelectOption{
				{Value: "de_dust2", Label: "Dust II (de_dust2)"},
				{Value: "de_mirage", Label: "Mirage (de_mirage)"},
				{Value: "de_inferno", Label: "Inferno (de_inferno)"},
				{Value: "de_nuke", Label: "Nuke (de_nuke)"},
				{Value: "de_ancient", Label: "Ancient (de_ancient)"},
				{Value: "de_anubis", Label: "Anubis (de_anubis)"},
				{Value: "cs_office", Label: "Office (cs_office)"},
			}},
			{Key: "game_mode", Label: "Game Mode", Type: "select", Default: "competitive", Options: []SelectOption{
				{Value: "casual", Label: "Casual"},
				{Value: "competitive", Label: "Competitive"},
				{Value: "wingman", Label: "Wingman"},
				{Value: "deathmatch", Label: "Deathmatch"},
			}},
			{Key: "max_players", Label: "Max Players", Type: "number", Default: "12"},
			{Key: "gslt_token", Label: "Steam GSLT Token", Description: "Required for public Steam server browser", Type: "password", Default: ""},
			{Key: "server_password", Label: "Server Password", Type: "password", Default: ""},
			{Key: "rcon_password", Label: "RCON Password", Type: "password", Default: ""},
			{Key: "auto_update_on_start", Label: "Update on Start", Type: "bool", Default: "false"},
		},
		buildLaunch: func(_ *models.Server, cfg map[string]string) ([]string, string) {
			gt, gm := "0", "1"
			switch cfg["game_mode"] {
			case "casual":
				gt, gm = "0", "0"
			case "wingman":
				gt, gm = "0", "2"
			case "deathmatch":
				gt, gm = "1", "2"
			}
			extra := []string{
				"LD_LIBRARY_PATH=/data/game/bin/linuxsteamrt64:/data/.steam/sdk64",
				"OUTPOST_CFG_HOSTNAME=" + cfg["hostname"],
				"OUTPOST_CFG_MAP=" + cfg["map"],
				"OUTPOST_CFG_MAXPLAYERS=" + cfg["max_players"],
				"OUTPOST_CFG_GAMETYPE=" + gt,
				"OUTPOST_CFG_GAMEMODE=" + gm,
				"OUTPOST_CFG_GSLT=" + cfg["gslt_token"],
				"OUTPOST_CFG_SVPASS=" + cfg["server_password"],
				"OUTPOST_CFG_RCON=" + cfg["rcon_password"],
			}
			script := strings.Join([]string{
				`set -- -dedicated -console -port "$OUTPOST_PORT" -maxplayers "$OUTPOST_CFG_MAXPLAYERS" +game_type "$OUTPOST_CFG_GAMETYPE" +game_mode "$OUTPOST_CFG_GAMEMODE" +map "$OUTPOST_CFG_MAP" +hostname "$OUTPOST_CFG_HOSTNAME"`,
				`if [ -n "$OUTPOST_CFG_SVPASS" ]; then set -- "$@" +sv_password "$OUTPOST_CFG_SVPASS"; fi`,
				`if [ -n "$OUTPOST_CFG_RCON" ]; then set -- "$@" +rcon_password "$OUTPOST_CFG_RCON"; fi`,
				`if [ -n "$OUTPOST_CFG_GSLT" ]; then set -- "$@" +sv_setsteamaccount "$OUTPOST_CFG_GSLT"; fi`,
				`exec "$OUTPOST_BINARY" "$@"`,
			}, "\n")
			return extra, script
		},
	}}
}
