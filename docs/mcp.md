# Connecting AI agents (MCP)

Outpost serves the [Model Context Protocol](https://modelcontextprotocol.io)
at `/api/mcp`. Agents such as Claude Code, Claude Desktop, Cursor or Codex
can then list servers, change settings, run console commands, manage files,
backups and schedules, and administer the panel.

The endpoint uses MCP's Streamable HTTP transport in stateless mode: each
request is a POST with one JSON-RPC message, and each reply is plain JSON.
There is no event stream.

## 1. Create an API key

In the panel open **Settings → API Keys → Create Key** and copy the
`opk_…` key. The scopes decide what the agent may do:

| Scope | Allows |
| --- | --- |
| `read` | List and inspect servers, read files, the console, backups and schedules |
| `write` | Also power actions, console commands, settings, files, backups and schedules |
| `admin` | Also creating servers, changing resource limits, viewing host details, managing regular users and backup storage, and checking for panel updates. Administrators only |

The agent acts as the key's owner. A sub-user's key can only reach the
servers shared with them and only with the permissions granted there, exactly
as in the web panel. The tool list reflects the key's scopes and the owner's
role. Outpost checks access to the selected server on each call.

An administrator's `write` key can rename a server or change automatic
startup. Changing ports, resource limits, retention, JVM flags or restart
policy requires `admin` scope. Deleting a server or wiping its files on
reinstall requires server ownership or an administrator with `admin` scope.

Use a separate key per agent so you can revoke one without the others.
Only a signed-in administrator can create, edit or delete administrator
accounts. Changes to passwords, roles, two-factor settings, SSH keys and
API keys also require an interactive session.

## 2. Add Outpost to your agent

Replace the URL with your panel's address. Use HTTPS whenever the panel is
reached over a network: the key is sent with every request.

Claude Code:

```bash
claude mcp add --transport http outpost https://outpost.example.com/api/mcp --header "Authorization: Bearer opk_YOUR_KEY"
```

Clients configured with JSON (Claude Desktop, Cursor and others):

```json
{
  "mcpServers": {
    "outpost": {
      "type": "http",
      "url": "https://outpost.example.com/api/mcp",
      "headers": { "Authorization": "Bearer opk_YOUR_KEY" }
    }
  }
}
```

Codex (`~/.codex/config.toml`):

```toml
[mcp_servers.outpost]
url = "https://outpost.example.com/api/mcp"
bearer_token_env_var = "OUTPOST_API_KEY"
```

To check the endpoint by hand:

```bash
curl -s https://outpost.example.com/api/mcp -H "Authorization: Bearer ${OUTPOST_API_KEY:?Set OUTPOST_API_KEY}" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

## Tools

| Area | Tools |
| --- | --- |
| Panel | `get_system_info`, `list_games`, `list_game_versions` |
| Servers | `list_servers`, `get_server`, `create_server`, `update_server`, `delete_server`, `power_server`, `send_console_command`, `get_server_console`, `get_server_activity`, `check_server_update`, `apply_server_update`, `switch_server_software`, `reinstall_server` |
| Game settings | `get_server_config`, `update_server_config`, `get_players`, `minecraft_player_action` |
| Plugins and mods | `search_modrinth`, `list_installed_modrinth`, `install_modrinth`, `remove_installed_modrinth` |
| Files | `list_files`, `read_file`, `write_file`, `make_directory`, `rename_file`, `delete_files`, `compress_files`, `extract_archive`, `download_url_to_server` |
| Backups | `list_backups`, `create_backup`, `restore_backup`, `lock_backup`, `delete_backup` |
| Schedules | `list_schedules`, `create_schedule`, `update_schedule`, `delete_schedule`, `run_schedule`, `list_schedule_runs` |
| Access | `list_subusers`, `add_subuser`, `update_subuser`, `remove_subuser`, `get_public_page`, `update_public_page` |
| Administration | `list_users`, `create_user`, `update_user`, `delete_user`, `list_audit_logs`, `get_backup_storage`, `update_backup_storage`, `check_panel_update` |

Treat destructive tool annotations as client hints. Configure your agent to
ask before deleting or overwriting data. Use the exact argument names and
types in the tool schema. Outpost rejects undeclared fields, including
unknown fields inside schedule steps and port definitions.

## Security notes

- The endpoint accepts `opk_` API keys only. A browser session cookie or
  login token cannot drive it, and requests from another site's pages are
  refused.
- Changes keep running if the agent's client times out or disconnects, so an
  update or backup is never left half done. Check the result with the matching
  list or get tool.
- Power actions return as soon as they are queued; `get_server` shows when the
  server is up or down.
- The audit log identifies the key's owner. It omits the individual key.
- Revoking a key in **Settings → API Keys** blocks subsequent tool calls,
  including console reads in the same batch. Work already admitted may finish.
- An agent can do anything its key allows. Give agents `read` keys unless
  they need to change things, and avoid `admin` keys for unattended agents.
