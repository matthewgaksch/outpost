package api

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"slices"

	"github.com/matthewgaksch/outpost/internal/auth"
)

// mcpTool describes one MCP tool. A REST tool names the panel route it calls:
// {placeholders} in Path and the names in Query are filled from arguments of
// the same name, and every other argument is sent as a field of the JSON body.
type mcpTool struct {
	Name        string
	Title       string
	Description string
	Method      string
	Path        string
	Query       []string
	Props       map[string]any
	Required    []string
	// Level is the API key scope the tool needs: read, write or admin.
	// The route itself still checks the caller's permissions on the server.
	Level       string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	Native      func(s *Server, ctx context.Context, caller *mcpCaller, args map[string]any) (string, error)
}

var routeParam = regexp.MustCompile(`\{([a-z_]+)\}`)

func (t *mcpTool) pathParams() []string {
	var out []string
	for _, m := range routeParam.FindAllStringSubmatch(t.Path, -1) {
		out = append(out, m[1])
	}
	return out
}

func (t *mcpTool) isRouteParam(name string) bool {
	return slices.Contains(t.pathParams(), name) || slices.Contains(t.Query, name)
}

func (t *mcpTool) required() []string {
	out := append([]string{}, t.pathParams()...)
	for _, r := range t.Required {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

func (t *mcpTool) inputSchema() map[string]any {
	props := map[string]any{}
	for k, v := range t.Props {
		props[k] = v
	}
	for _, p := range t.pathParams() {
		if _, ok := props[p]; !ok {
			props[p] = str(paramDescriptions[p])
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if req := t.required(); len(req) > 0 {
		schema["required"] = req
	}
	return schema
}

func (t *mcpTool) descriptor() map[string]any {
	return map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": t.inputSchema(),
		"annotations": map[string]any{
			"title":           t.Title,
			"readOnlyHint":    t.ReadOnly,
			"destructiveHint": t.Destructive,
			"idempotentHint":  t.Idempotent,
			"openWorldHint":   t.OpenWorld,
		},
	}
}

var paramDescriptions = map[string]string{
	"server_id":   "Server ID (the \"id\" field from list_servers).",
	"backup_id":   "Backup ID from list_backups.",
	"schedule_id": "Schedule ID from list_schedules.",
	"user_id":     "User ID from list_users or list_subusers.",
	"game":        "Game ID from list_games, for example minecraft-java.",
}

// Validate the schema subset used by the tool catalog before passing any
// arguments to REST. Go's JSON struct decoder also accepts case aliases.
func validMCPInput(schema map[string]any, value any) bool {
	switch schema["type"] {
	case "string":
		v, ok := value.(string)
		choices, limited := schema["enum"].([]string)
		return ok && (!limited || slices.Contains(choices, v))
	case "integer", "number":
		v, ok := value.(float64)
		return ok && (schema["type"] == "number" || math.Trunc(v) == v && math.Abs(v) < 1<<53)
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "array":
		items, ok := value.([]any)
		if !ok {
			return false
		}
		itemSchema, _ := schema["items"].(map[string]any)
		for _, item := range items {
			if !validMCPInput(itemSchema, item) {
				return false
			}
		}
		return true
	case "object":
		obj, ok := value.(map[string]any)
		if !ok {
			return false
		}
		required, _ := schema["required"].([]string)
		for _, k := range required {
			if _, exists := obj[k]; !exists {
				return false
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, v := range obj {
			field, ok := props[k].(map[string]any)
			if !ok {
				field, _ = schema["additionalProperties"].(map[string]any)
			}
			if !validMCPInput(field, v) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func number(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func enum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}
func array(desc string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": items}
}
func object(desc string, props map[string]any, required ...string) map[string]any {
	o := map[string]any{"type": "object", "description": desc, "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}
func stringMap(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc, "additionalProperties": map[string]any{"type": "string"}}
}

var portAllocationSchema = object("A published port.", map[string]any{
	"port":     integer("Host port, 1-65535."),
	"protocol": enum("Transport protocol.", "tcp", "udp", "both"),
	"label":    str("Optional label shown in the panel."),
}, "port", "protocol")

var scheduleActionSchema = object("One step of a schedule. Steps run in order.", map[string]any{
	"type":          enum("What the step does.", "command", "backup", "restart", "start", "stop", "update"),
	"payload":       str("Console command, for type command."),
	"delay_seconds": integer("Seconds to wait before this step, 0-86400."),
}, "type")

var permissionSchema = enum("A per-server permission.", auth.AllPermissions...)

var mcpToolList = []*mcpTool{
	// --- Panel ---
	{
		Name: "get_system_info", Title: "Get system info",
		Description: "Outpost version, Docker connection, SFTP address and server counts. Admin-scoped keys also get host CPU, memory and allocation totals.",
		Method:      http.MethodGet, Path: "/api/system/info",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "list_games", Title: "List games",
		Description: "Games and software variants Outpost can host, with the per-server permission names.",
		Method:      http.MethodGet, Path: "/api/games",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "list_game_versions", Title: "List game versions",
		Description: "Versions available for a game and variant. Contacts the game's download service.",
		Method:      http.MethodGet, Path: "/api/games/{game}/versions", Query: []string{"variant"},
		Props: map[string]any{"variant": str("Software variant, for example paper, fabric or vanilla.")},
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true, OpenWorld: true,
	},

	// --- Servers ---
	{
		Name: "list_servers", Title: "List servers",
		Description: "Servers the API key's owner can access, with status, ports, resources and the permissions the owner holds on each.",
		Method:      http.MethodGet, Path: "/api/servers",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "get_server", Title: "Get server",
		Description: "One server's details and current status.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "create_server", Title: "Create server",
		Description: "Create a game server. Administrators only. Use list_games and list_game_versions to pick game, variant and version. Minecraft servers need accept_eula true.",
		Method:      http.MethodPost, Path: "/api/servers",
		Props: map[string]any{
			"name":               str("Display name."),
			"game":               str("Game ID from list_games."),
			"variant":            str("Software variant."),
			"version":            str("Game version, or latest."),
			"port":               integer("Primary host port. Omit to pick a free one."),
			"extra_ports":        array("Additional published ports.", portAllocationSchema),
			"crossplay":          boolean("Minecraft Java only: add Geyser and Floodgate for Bedrock players."),
			"bind_loopback":      boolean("Publish ports on 127.0.0.1 only."),
			"memory_mb":          integer("Memory for the game, 512-262144 MB."),
			"memory_overhead_mb": integer("Extra container memory above memory_mb, 0 for automatic."),
			"cpu_limit":          number("CPU cores, 0.25-128."),
			"max_backups":        integer("Backups to keep, 0 for unlimited."),
			"java_version":       enum("Minecraft Java: Java version, or empty for automatic.", "", "8", "11", "17", "21", "25"),
			"extra_args":         str("Extra JVM or launch arguments."),
			"restart_policy":     enum("Docker restart policy.", "", "on-failure", "unless-stopped"),
			"auto_update":        boolean("Update the game automatically."),
			"auto_start":         boolean("Start when the panel starts."),
			"start_now":          boolean("Start the server once it is created."),
			"accept_eula":        boolean("Accept the game's EULA (required for Minecraft)."),
			"config":             stringMap("Initial game settings, for example server.properties keys."),
		},
		Required: []string{"name", "game"},
		Level:    auth.ScopeAdmin, OpenWorld: true,
	},
	{
		Name: "update_server", Title: "Update server settings",
		Description: "Change a server's name, ports, resources and startup options. Only fields you pass change. Ports, resources, retention, Java version and launch arguments need admin scope. Some changes apply on the next restart.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}",
		Props: map[string]any{
			"name":               str("Display name."),
			"port":               integer("Primary host port."),
			"extra_ports":        array("Replaces the additional published ports.", portAllocationSchema),
			"bind_loopback":      boolean("Publish ports on 127.0.0.1 only."),
			"memory_mb":          integer("Memory for the game, 512-262144 MB."),
			"memory_overhead_mb": integer("Extra container memory, 0 for automatic or 256-8192."),
			"cpu_limit":          number("CPU cores, 0.25-128."),
			"max_backups":        integer("Backups to keep, 0-1000 (0 is unlimited)."),
			"java_version":       str("Minecraft Java: 8, 11, 17, 21, 25, or empty for automatic."),
			"extra_args":         str("Extra JVM or launch arguments."),
			"restart_policy":     enum("Docker restart policy.", "", "on-failure", "unless-stopped"),
			"auto_update":        boolean("Update the game automatically."),
			"auto_start":         boolean("Start when the panel starts."),
		},
		Level: auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "delete_server", Title: "Delete server",
		Description: "Permanently delete a server with its world files, backups and schedules. A running server is shut down and removed too. Cannot be undone. Only the owner or an administrator.",
		Method:      http.MethodDelete, Path: "/api/servers/{server_id}",
		Level: auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "power_server", Title: "Start, stop or restart server",
		Description: "Start, stop, restart or kill a server, or cancel a pending delayed stop or restart. Stop and restart can be delayed with in-game countdown announcements. Kill force-stops without saving. Start, stop and restart return before the server has changed state; call get_server to follow the status.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/power",
		Props: map[string]any{
			"action":             enum("Power action.", "start", "stop", "restart", "kill", "cancel"),
			"delay_seconds":      integer("Stop or restart: seconds to wait first, 0-86400."),
			"message":            str("Countdown announcement; {time}, {minutes} and {seconds} are replaced with the time left."),
			"final_message":      str("Announcement sent just before the action."),
			"command_prefix":     str("Console command that broadcasts announcements, for example say. Needs console.write."),
			"announce_intervals": array("Seconds before the action at which to announce.", integer("Seconds.")),
		},
		Required: []string{"action"},
		Level:    auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "send_console_command", Title: "Send console command",
		Description: "Send one command to the running server's console, as if typed there. Use get_server_console afterwards to see the output.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/command",
		Props:    map[string]any{"command": str("The console command, without a leading slash for Minecraft.")},
		Required: []string{"command"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "get_server_console", Title: "Get server console",
		Description: "Recent console output, current status and resource usage of a server.",
		Props: map[string]any{
			"server_id": str(paramDescriptions["server_id"]),
			"lines":     integer("How many recent lines to return, 1-1000. Default 200."),
		},
		Required: []string{"server_id"},
		Level:    auth.ScopeRead, ReadOnly: true, Idempotent: true,
		Native: mcpServerConsole,
	},
	{
		Name: "get_server_activity", Title: "Get server activity",
		Description: "The server's audit trail: who changed what and when.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/activity", Query: []string{"limit", "offset"},
		Props: map[string]any{
			"limit":  integer("Entries to return."),
			"offset": integer("Entries to skip."),
		},
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "check_server_update", Title: "Check for game update",
		Description: "Check whether a newer build of the server's game software is available.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/update/check",
		Level: auth.ScopeWrite, ReadOnly: true, Idempotent: true, OpenWorld: true,
	},
	{
		Name: "apply_server_update", Title: "Apply game update",
		Description: "Install the latest build of the server's game software. A running server is stopped and started again.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/update/apply",
		Level: auth.ScopeWrite, OpenWorld: true,
	},
	{
		Name: "switch_server_software", Title: "Switch server software",
		Description: "Change the server's software variant or version, for example from vanilla to paper. Back up first: downgrades can damage worlds.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/software",
		Props: map[string]any{
			"variant": str("New software variant."),
			"version": str("New version, or latest."),
		},
		Required: []string{"variant", "version"},
		Level:    auth.ScopeWrite, Destructive: true, OpenWorld: true,
	},
	{
		Name: "reinstall_server", Title: "Reinstall server",
		Description: "Reinstall the game software. With wipe_files the world and all files are deleted first, which only the owner or an administrator can do and cannot be undone.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/reinstall",
		Props: map[string]any{
			"wipe_files": boolean("Delete all server files before reinstalling."),
			"start_now":  boolean("Start the server after reinstalling."),
		},
		Level: auth.ScopeWrite, Destructive: true, OpenWorld: true,
	},

	// --- Game settings ---
	{
		Name: "get_server_config", Title: "Get game settings",
		Description: "The game's settings (for example server.properties) with the fields the panel knows how to edit.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/config",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "update_server_config", Title: "Update game settings",
		Description: "Change game settings by key, for example {\"motd\": \"Hello\", \"max-players\": \"20\"}. Keys not passed are kept. Most changes apply on the next restart.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}/config",
		Props:    map[string]any{"values": stringMap("Settings to change, all values as strings.")},
		Required: []string{"values"},
		Level:    auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "minecraft_player_action", Title: "Manage Minecraft players",
		Description: "Manage the whitelist, operators and bans, or kick a player. Works through the console while the server runs and through the list files while it is stopped.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/minecraft/players",
		Props: map[string]any{
			"action":  enum("What to do.", "whitelist_toggle", "whitelist_add", "whitelist_remove", "op_add", "op_remove", "ban_add", "ban_remove", "kick"),
			"player":  str("Player name. Not needed for whitelist_toggle."),
			"enabled": boolean("whitelist_toggle: turn the whitelist on or off."),
			"level":   integer("op_add: operator level 1-4."),
			"reason":  str("ban_add and kick: reason shown to the player."),
		},
		Required: []string{"action"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "get_players", Title: "Get players",
		Description: "Online players and known players with their whitelist, operator and ban state.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/players",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "search_modrinth", Title: "Search Modrinth",
		Description: "Search Modrinth for plugins or mods that fit this server's software and version.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/modrinth/search", Query: []string{"q", "category", "sort", "limit", "offset", "all_versions"},
		Props: map[string]any{
			"q":            str("Search text."),
			"category":     str("Modrinth category."),
			"sort":         enum("Sort order.", "relevance", "downloads", "newest", "updated"),
			"limit":        integer("Results to return, up to 100. Default 20."),
			"offset":       integer("Results to skip."),
			"all_versions": boolean("Include projects without a build for this exact game version."),
		},
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true, OpenWorld: true,
	},
	{
		Name: "list_installed_modrinth", Title: "List installed plugins and mods",
		Description: "Plugins or mods installed on the server.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/modrinth/installed",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "install_modrinth", Title: "Install plugin or mod",
		Description: "Download a verified Modrinth project into the server's plugins or mods folder. Takes effect on the next restart.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/modrinth/install",
		Props: map[string]any{
			"project_id":   str("Modrinth project ID from search_modrinth."),
			"version_id":   str("Specific version ID. Omit for the newest compatible one."),
			"all_versions": boolean("Allow a version not marked for this game version."),
		},
		Required: []string{"project_id"},
		Level:    auth.ScopeWrite, OpenWorld: true,
	},
	{
		Name: "remove_installed_modrinth", Title: "Remove plugin or mod",
		Description: "Delete an installed plugin or mod file. Takes effect on the next restart.",
		Method:      http.MethodDelete, Path: "/api/servers/{server_id}/modrinth/installed", Query: []string{"filename"},
		Props:    map[string]any{"filename": str("File name from list_installed_modrinth.")},
		Required: []string{"filename"},
		Level:    auth.ScopeWrite, Destructive: true,
	},

	// --- Files ---
	{
		Name: "list_files", Title: "List files",
		Description: "List a folder in the server's files.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/files", Query: []string{"path"},
		Props: map[string]any{"path": str("Folder relative to the server root. Empty for the root.")},
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "read_file", Title: "Read file",
		Description: "Read a text file from the server's files (up to 2 MB).",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/files/content", Query: []string{"path"},
		Props:    map[string]any{"path": str("File path relative to the server root.")},
		Required: []string{"path"},
		Level:    auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "write_file", Title: "Write file",
		Description: "Create or replace a text file in the server's files (up to 2 MB). Replaces the whole file.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}/files/content",
		Props: map[string]any{
			"path":    str("File path relative to the server root."),
			"content": str("The complete new file content."),
		},
		Required: []string{"path", "content"},
		Level:    auth.ScopeWrite, Destructive: true, Idempotent: true,
	},
	{
		Name: "make_directory", Title: "Make directory",
		Description: "Create a folder, with any missing parent folders.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/mkdir",
		Props:    map[string]any{"path": str("Folder path relative to the server root.")},
		Required: []string{"path"},
		Level:    auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "rename_file", Title: "Rename or move file",
		Description: "Rename or move a file or folder within the server's files.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/rename",
		Props: map[string]any{
			"from": str("Current path."),
			"to":   str("New path."),
		},
		Required: []string{"from", "to"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "delete_files", Title: "Delete files",
		Description: "Delete files or folders (folders with everything in them). Cannot be undone.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/delete",
		Props:    map[string]any{"paths": array("Paths relative to the server root.", str("Path."))},
		Required: []string{"paths"},
		Level:    auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "compress_files", Title: "Compress files",
		Description: "Pack files or folders into a .zip or .tar.gz archive inside the server's files.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/compress",
		Props: map[string]any{
			"paths":       array("Paths to include.", str("Path.")),
			"destination": str("Archive path to create. A .zip name makes a zip; anything else makes a .tar.gz."),
		},
		Required: []string{"paths", "destination"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "extract_archive", Title: "Extract archive",
		Description: "Extract a .zip or .tar.gz archive inside the server's files.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/extract",
		Props: map[string]any{
			"path":        str("Archive path."),
			"destination": str("Folder to extract into."),
		},
		Required: []string{"path"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "download_url_to_server", Title: "Download URL into server files",
		Description: "Download a file from a public http(s) URL into the server's files, up to 512 MB.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/files/pull",
		Props: map[string]any{
			"url":      str("Public http or https URL."),
			"path":     str("Destination folder relative to the server root."),
			"filename": str("File name to save as. Omit to use the name from the URL."),
		},
		Required: []string{"url"},
		Level:    auth.ScopeWrite, OpenWorld: true,
	},

	// --- Backups ---
	{
		Name: "list_backups", Title: "List backups",
		Description: "The server's backups, newest first.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/backups",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "create_backup", Title: "Create backup",
		Description: "Back up the server's files now. A running Minecraft or Terraria server is saved first; other running games must be stopped. Returns when the backup is finished.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/backups",
		Props: map[string]any{
			"name":  str("Backup name."),
			"notes": str("Notes."),
		},
		Level: auth.ScopeWrite,
	},
	{
		Name: "restore_backup", Title: "Restore backup",
		Description: "Replace the server's current files with a backup. The server is stopped first. Everything changed since the backup is lost; consider create_backup first.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/backups/{backup_id}/restore",
		Level: auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "lock_backup", Title: "Lock or unlock backup",
		Description: "A locked backup is kept by retention and cannot be deleted.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/backups/{backup_id}/lock",
		Props:    map[string]any{"locked": boolean("true to lock, false to unlock.")},
		Required: []string{"locked"},
		Level:    auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "delete_backup", Title: "Delete backup",
		Description: "Permanently delete a backup, locally and in remote storage. Cannot be undone.",
		Method:      http.MethodDelete, Path: "/api/servers/{server_id}/backups/{backup_id}",
		Level: auth.ScopeWrite, Destructive: true,
	},

	// --- Schedules ---
	{
		Name: "list_schedules", Title: "List schedules",
		Description: "The server's schedules with their steps and next run time. Times are UTC.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/schedules",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "create_schedule", Title: "Create schedule",
		Description: "Create a schedule that runs steps on a cron expression in UTC, for example \"0 4 * * *\" for 04:00 daily. Runs must be at least a minute apart.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/schedules",
		Props: map[string]any{
			"name":      str("Schedule name."),
			"cron_expr": str("Five-field cron expression in UTC, or a descriptor like @daily."),
			"actions":   array("Steps to run in order.", scheduleActionSchema),
			"enabled":   boolean("Whether the schedule runs."),
		},
		Required: []string{"name", "cron_expr", "actions"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "update_schedule", Title: "Update schedule",
		Description: "Change a schedule. Only fields you pass change; actions replaces all steps.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}/schedules/{schedule_id}",
		Props: map[string]any{
			"name":      str("Schedule name."),
			"cron_expr": str("Five-field cron expression in UTC."),
			"actions":   array("Replacement steps.", scheduleActionSchema),
			"enabled":   boolean("Whether the schedule runs."),
		},
		Level: auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "delete_schedule", Title: "Delete schedule",
		Description: "Delete a schedule. A run waiting on a delay is cancelled.",
		Method:      http.MethodDelete, Path: "/api/servers/{server_id}/schedules/{schedule_id}",
		Level: auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "run_schedule", Title: "Run schedule now",
		Description: "Run a schedule's steps now and return the result. Waits for any delays in the schedule.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/schedules/{schedule_id}/run",
		Level: auth.ScopeWrite,
	},
	{
		Name: "list_schedule_runs", Title: "List schedule runs",
		Description: "Recent runs of a schedule with their output.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/schedules/{schedule_id}/runs",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},

	// --- Access ---
	{
		Name: "list_subusers", Title: "List sub-users",
		Description: "Users who share access to the server and their permissions.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/subusers",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "add_subuser", Title: "Add sub-user",
		Description: "Give an existing Outpost user access to the server. You can only grant permissions you hold.",
		Method:      http.MethodPost, Path: "/api/servers/{server_id}/subusers",
		Props: map[string]any{
			"login":       str("The user's username or email."),
			"permissions": array("Permissions to grant.", permissionSchema),
		},
		Required: []string{"login", "permissions"},
		Level:    auth.ScopeWrite,
	},
	{
		Name: "update_subuser", Title: "Update sub-user",
		Description: "Replace a sub-user's permissions on the server.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}/subusers/{user_id}",
		Props:    map[string]any{"permissions": array("The complete new permission list.", permissionSchema)},
		Required: []string{"permissions"},
		Level:    auth.ScopeWrite, Idempotent: true,
	},
	{
		Name: "remove_subuser", Title: "Remove sub-user",
		Description: "Remove a user's access to the server.",
		Method:      http.MethodDelete, Path: "/api/servers/{server_id}/subusers/{user_id}",
		Level: auth.ScopeWrite, Destructive: true,
	},
	{
		Name: "get_public_page", Title: "Get public page settings",
		Description: "Settings of the server's public landing page.",
		Method:      http.MethodGet, Path: "/api/servers/{server_id}/public-page",
		Level: auth.ScopeRead, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "update_public_page", Title: "Update public page",
		Description: "Replace the public landing page settings. Pass every field you want kept: fields left out are reset. Call get_public_page first.",
		Method:      http.MethodPut, Path: "/api/servers/{server_id}/public-page",
		Props: map[string]any{
			"enabled":            boolean("Publish the page."),
			"slug":               str("URL slug: 2-48 lowercase letters, digits or hyphens."),
			"title":              str("Page title."),
			"subtitle":           str("Subtitle."),
			"description":        str("Description."),
			"announcement":       str("Announcement banner text."),
			"connect_address":    str("Address players connect to."),
			"connect_hint":       str("Connection instructions."),
			"accent_color":       str("Hex color like #3b82f6."),
			"show_address":       boolean("Show the connect address."),
			"show_version":       boolean("Show the game version."),
			"show_stats":         boolean("Show resource usage."),
			"show_motd":          boolean("Show the MOTD and icon."),
			"show_scheduled":     boolean("Show pending restarts."),
			"allow_start":        boolean("Let visitors start the server."),
			"start_button_label": str("Start button text."),
			"start_cooldown_sec": integer("Seconds between public starts, 0-3600."),
			"start_passcode":     str("New passcode required to start. Omit to keep the current one."),
			"clear_passcode":     boolean("Remove the start passcode."),
			"footer_text":        str("Footer text."),
			"links": array("Community links, up to 10.", object("A link.", map[string]any{
				"label": str("Link text."),
				"url":   str("http or https URL."),
			}, "label", "url")),
		},
		Level: auth.ScopeWrite, Idempotent: true,
	},

	// --- Administration ---
	{
		Name: "list_users", Title: "List users",
		Description: "All Outpost user accounts. Administrators only.",
		Method:      http.MethodGet, Path: "/api/users",
		Level: auth.ScopeAdmin, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "create_user", Title: "Create user",
		Description: "Create a regular Outpost user account. Administrators only. Creating another administrator needs a signed-in session and cannot be done with an API key.",
		Method:      http.MethodPost, Path: "/api/users",
		Props: map[string]any{
			"username": str("Username."),
			"email":    str("Email address."),
			"password": str("Initial password, at least 8 characters."),
		},
		Required: []string{"username", "email", "password"},
		Level:    auth.ScopeAdmin,
	},
	{
		Name: "update_user", Title: "Update user",
		Description: "Change a regular user's username or email. Administrators only. Passwords and roles can only be changed from a signed-in session, not with an API key.",
		Method:      http.MethodPut, Path: "/api/users/{user_id}",
		Props: map[string]any{
			"username": str("New username."),
			"email":    str("New email address."),
		},
		Level: auth.ScopeAdmin, Idempotent: true,
	},
	{
		Name: "delete_user", Title: "Delete user",
		Description: "Delete a regular user account. Administrators only. Cannot be undone.",
		Method:      http.MethodDelete, Path: "/api/users/{user_id}",
		Level: auth.ScopeAdmin, Destructive: true,
	},
	{
		Name: "list_audit_logs", Title: "List audit logs",
		Description: "Panel-wide audit log. Administrators only.",
		Method:      http.MethodGet, Path: "/api/system/audit-logs", Query: []string{"limit", "offset"},
		Props: map[string]any{
			"limit":  integer("Entries to return."),
			"offset": integer("Entries to skip."),
		},
		Level: auth.ScopeAdmin, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "get_backup_storage", Title: "Get backup storage settings",
		Description: "Remote S3-compatible backup storage settings. The secret key is never returned. Administrators only.",
		Method:      http.MethodGet, Path: "/api/system/backup-storage",
		Level: auth.ScopeAdmin, ReadOnly: true, Idempotent: true,
	},
	{
		Name: "update_backup_storage", Title: "Update backup storage settings",
		Description: "Configure remote S3-compatible backup storage. Omit secret_key to keep the stored one. Administrators only.",
		Method:      http.MethodPut, Path: "/api/system/backup-storage",
		Props: map[string]any{
			"enabled":    boolean("Upload backups to remote storage."),
			"endpoint":   str("https endpoint of the S3-compatible service."),
			"region":     str("Region, or auto."),
			"bucket":     str("Bucket name."),
			"prefix":     str("Key prefix inside the bucket."),
			"access_key": str("Access key ID."),
			"secret_key": str("Secret access key. Omit to keep the stored one."),
			"keep_local": boolean("Also keep a local copy of each backup."),
		},
		Level: auth.ScopeAdmin, Idempotent: true, OpenWorld: true,
	},
	{
		Name: "check_panel_update", Title: "Check for Outpost update",
		Description: "Check whether a newer Outpost release is available. Administrators only.",
		Method:      http.MethodGet, Path: "/api/system/update",
		Level: auth.ScopeAdmin, ReadOnly: true, Idempotent: true, OpenWorld: true,
	},
}

var mcpTools = func() map[string]*mcpTool {
	m := make(map[string]*mcpTool, len(mcpToolList))
	for _, t := range mcpToolList {
		if _, dup := m[t.Name]; dup {
			panic("duplicate MCP tool " + t.Name)
		}
		m[t.Name] = t
	}
	return m
}()
