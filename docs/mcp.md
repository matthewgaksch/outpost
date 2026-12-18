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
| `admin` | Also creating servers, managing regular users, backup storage and panel updates. Administrators only |

The agent acts as the key's owner. A sub-user's key can only reach the
servers shared with them and only with the permissions granted there, exactly
as in the web panel. Agents only see the tools their key can use.

Use a separate key per agent so you can revoke one without the others.

Some changes always need someone signed in to the panel, so no API key can
make them: changing any user's password or role, creating an administrator,
two-factor settings, SSH keys and API keys. A leaked key therefore cannot be
turned into a login. The endpoint accepts only API keys, never a browser
session or login token.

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
curl -s https://outpost.example.com/api/mcp -H "Authorization: Bearer opk_YOUR_KEY" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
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

Tools that delete or overwrite data are marked destructive, so clients that
honour MCP tool annotations ask before running them. Every tool call goes
through the same checks and audit log as the web panel; changes show the key
owner as the actor.

## Security notes

- The endpoint accepts `opk_` API keys only. A browser session cookie or
  login token cannot drive it, and requests from another site's pages are
  refused.
- Changes keep running if the agent's client times out or disconnects, so an
  update or backup is never left half done. Check the result with the matching
  list or get tool.
- Power actions return as soon as they are queued; `get_server` shows when the
  server is up or down.
- The audit log names the key's owner as the actor; it does not say which key
  made the change.
- Revoking a key in **Settings → API Keys** cuts off the agent at once.
- An agent can do anything its key allows. Give agents `read` keys unless
  they need to change things, and avoid `admin` keys for unattended agents.
