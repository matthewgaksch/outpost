export interface PortAllocation {
  port: number;
  protocol: 'tcp' | 'udp' | 'both';
  label?: string;
}

export interface User {
  id: string;
  username: string;
  email: string;
  role: 'admin' | 'user';
  totp_enabled?: boolean;
  created_at: string;
}

export interface SSHKey {
  id: string;
  user_id: string;
  name: string;
  public_key: string;
  fingerprint: string;
  created_at: string;
}

export interface APIKey {
  id: string;
  user_id: string;
  name: string;
  key_prefix: string;
  scopes: string[];
  last_used_at?: string;
  created_at: string;
}

export interface BackupStorageConfig {
  enabled: boolean;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  access_key: string;
  secret_key?: string;
  has_secret_key: boolean;
  keep_local: boolean;
}

export interface SystemInfo {
  version: string;
  commit?: string;
  install_mode?: 'docker' | 'binary' | 'manual' | string;
  hostname: string;
  os: string;
  arch: string;
  cpus: number;
  host_cpus?: number;
  host_memory_bytes?: number;
  host_memory_mb?: number;
  allocated_memory_mb?: number;
  running_allocated_memory_mb?: number;
  allocated_cpus?: number;
  data_dir: string;
  public_host: string;
  docker_host: string;
  docker_connected: boolean;
  docker_version?: string;
  docker_os?: string;
  docker_arch?: string;
  audit_write_failures?: number;
  sftp_enabled: boolean;
  sftp_host: string;
  sftp_port: number;
  total_servers: number;
  running_servers: number;
}

export interface SelfUpdateInfo {
  current_version: string;
  latest_version: string;
  update_available: boolean;
  no_releases_yet?: boolean;
  release_url?: string;
  release_notes?: string;
  published_at?: string;
  install_mode: 'docker' | 'binary' | 'manual' | string;
  can_auto_apply: boolean;
  update_command: string;
  checked_at: string;
}

export interface VariantInfo {
  id: string;
  name: string;
  description: string;
  recommended?: boolean;
}

export interface SelectOption {
  value: string;
  label: string;
}

export interface ConfigField {
  key: string;
  label: string;
  description?: string;
  type: 'text' | 'number' | 'bool' | 'select' | 'password';
  default: string;
  options?: SelectOption[];
}

export interface GameMetadata {
  id: string;
  name: string;
  short_name: string;
  description: string;
  default_port: number;
  default_memory_mb?: number;
  default_extra_ports?: PortAllocation[];
  protocol: string;
  config_file: string;
  supports_java?: boolean;
  crossplay_version?: string;
  early_access?: boolean;
  early_access_note?: string;
  variants: VariantInfo[];
  config_schema: ConfigField[];
}

export interface VersionInfo {
  version: string;
  type?: string;
}

export interface ContainerStats {
  cpu_percent: number;
  memory_bytes: number;
  memory_limit: number;
  memory_charged_bytes?: number;
  memory_anon_bytes?: number;
  memory_file_bytes?: number;
  memory_swap_bytes?: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  timestamp: string;
}

export type ServerStatus = 'offline' | 'installing' | 'starting' | 'running' | 'stopping' | 'error';

export interface PendingPowerAction {
  action: 'stop' | 'restart';
  execute_at: string;
  delay_seconds: number;
  message: string;
  final_message?: string;
  command_prefix?: string;
}

export interface PowerRequestOptions {
  delay_seconds?: number;
  message?: string;
  final_message?: string;
  command_prefix?: string;
  announce_intervals?: number[];
}

export interface MCWhitelistEntry {
  uuid: string;
  name: string;
}

export interface MCOpEntry {
  uuid: string;
  name: string;
  level: number;
  bypassesPlayerLimit: boolean;
}

export interface MCBanEntry {
  uuid?: string;
  name?: string;
  ip?: string;
  created: string;
  source: string;
  expires: string;
  reason: string;
}

export interface MinecraftPlayersData {
  whitelist_enabled: boolean;
  whitelist: MCWhitelistEntry[];
  ops: MCOpEntry[];
  banned_players: MCBanEntry[];
  banned_ips: MCBanEntry[];
}

export interface Server {
  id: string;
  short_id: string;
  name: string;
  game: string;
  variant: string;
  version: string;
  installed_build: string;
  latest_build: string;
  auto_update: boolean;
  auto_start: boolean;
  port: number;
  protocol: string;
  extra_ports?: PortAllocation[];
  geyser_port?: number;
  proxy_id?: string;
  proxy_name?: string;
  /** Set when a configuration change only applies after the next start. */
  restart_reason?: string;
  bind_loopback?: boolean;
  memory_mb: number;
  memory_overhead_mb?: number;
  cpu_limit: number;
  max_backups?: number;
  java_version: string;
  extra_args: string;
  restart_policy?: '' | 'on-failure' | 'unless-stopped' | string;
  status: ServerStatus;
  owner_id: string;
  created_at: string;
  stats?: ContainerStats;
  disk_bytes: number;
  disk_pending?: boolean;
  has_ready_backup?: boolean;
  permissions: string[];
  pending_power?: PendingPowerAction | null;
}

export interface ProxyRoute {
  id: string;
  proxy_id: string;
  name: string;
  backend_server_id?: string;
  target_address?: string;
  domains: string[];
  is_default: boolean;
  sort_order: number;
  created_at: string;
  updated_at: string;
  backend_name?: string;
  backend_variant?: string;
  backend_version?: string;
  backend_port?: number;
  backend_status?: ServerStatus;
  bind_loopback?: boolean;
  backend_restart_reason?: string;
}

export interface EligibleProxyBackend {
  id: string;
  name: string;
  variant: string;
  version: string;
  port: number;
  status: ServerStatus;
}

export interface ProxyNetworkInfo {
  routes: ProxyRoute[];
  eligible_backends: EligibleProxyBackend[];
  geyser_port?: number;
  has_floodgate_key: boolean;
  network_name: string;
  restart_reason?: string;
}

export interface CrossplayPluginStatus {
  plugins: { project: string; installed: string; latest: string }[];
  update_available: boolean;
}

export interface PlayerOverviewEntry {
  name: string;
  uuid?: string;
  xuid?: string;
  online: boolean;
  whitelisted: boolean;
  op: boolean;
  banned: boolean;
  playtime_seconds?: number;
  deaths?: number;
  sessions?: number;
  last_seen?: string;
}

export interface PlayersOverview {
  game: string;
  history_available: boolean;
  whitelist_enabled: boolean;
  whitelist: PlayerOverviewEntry[];
  players: PlayerOverviewEntry[];
  online_now: string[];
  total_joined: number;
  total_playtime_seconds: number;
  total_deaths: number;
}

export interface PregenTask {
  state: string;
  world: string;
  shape: string;
  center_x: number;
  center_z: number;
  radius: number;
  percent: number;
  processed?: number;
  eta?: string;
  rate?: number;
  updated_at: string;
}

export interface PregenStatus {
  supported: boolean;
  reason?: string;
  installed: boolean;
  server_running: boolean;
  task?: PregenTask;
}

export interface CrossplayPreview {
  eligible: boolean;
  reason?: string;
  platform?: string;
  content: { name: string; kind: string }[];
}

export interface FileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mode: string;
  updated_at: string;
}

export interface Backup {
  id: string;
  server_id: string;
  name: string;
  notes: string;
  storage?: 'local' | 's3' | 'both';
  remote_key?: string;
  size_bytes: number;
  sha256: string;
  status: 'creating' | 'ready' | 'failed';
  locked: boolean;
  created_at: string;
}

export interface ScheduleAction {
  type: 'command' | 'backup' | 'restart' | 'start' | 'stop' | 'update';
  payload: string;
  delay_seconds: number;
}

export interface Schedule {
  id: string;
  server_id: string;
  name: string;
  cron_expr: string;
  actions: ScheduleAction[];
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  created_at: string;
}

export interface ScheduleRun {
  id: string;
  schedule_id: string;
  status: 'running' | 'success' | 'skipped' | 'failed';
  output: string;
  started_at: string;
  finished_at?: string;
}

export interface ServerPermission {
  server_id: string;
  user_id: string;
  username: string;
  email: string;
  permissions: string[];
}

export interface AuditLog {
  id: string;
  user_id: string;
  username?: string;
  server_id: string;
  server_name?: string;
  action: string;
  details: string;
  created_at: string;
}

export interface PublicPageLink {
  label: string;
  url: string;
}

export interface PublicPageConfig {
  server_id: string;
  enabled: boolean;
  slug: string;
  title: string;
  subtitle: string;
  description: string;
  announcement: string;
  connect_address: string;
  connect_hint: string;
  accent_color: string;
  show_address: boolean;
  show_version: boolean;
  show_stats: boolean;
  show_motd: boolean;
  show_scheduled: boolean;
  allow_start: boolean;
  start_button_label: string;
  start_cooldown_sec: number;
  has_start_passcode: boolean;
  has_banner: boolean;
  footer_text: string;
  links: PublicPageLink[];
  updated_at?: string;
}

export interface PublicPageView {
  slug: string;
  enabled: boolean;
  title: string;
  subtitle: string;
  description: string;
  announcement: string;
  accent_color: string;
  game: string;
  game_name: string;
  variant?: string;
  version?: string;
  status: ServerStatus;
  has_banner: boolean;
  has_icon?: boolean;
  show_address: boolean;
  show_version: boolean;
  show_stats: boolean;
  show_motd: boolean;
  show_scheduled: boolean;
  connect_address?: string;
  connect_hint?: string;
  port?: number;
  protocol?: string;
  extra_ports?: PortAllocation[];
  stats?: {
    cpu_percent: number;
    memory_bytes: number;
    memory_limit_mb: number;
  };
  motd?: string;
  max_players?: string;
  players_online?: number;
  pending_power?: {
    action: 'stop' | 'restart';
    execute_at: string;
  } | null;
  allow_start: boolean;
  start_button_label: string;
  has_start_passcode: boolean;
  start_cooldown_sec: number;
  cooldown_remaining_sec: number;
  footer_text: string;
  links: PublicPageLink[];
}

export interface ModrinthProject {
  project_id: string;
  slug: string;
  title: string;
  description: string;
  author: string;
  icon_url?: string;
  project_type: string;
  downloads: number;
  categories: string[];
  latest_version?: string;
  recommended: boolean;
  project_url: string;
  installed: boolean;
  installed_filename?: string;
  installed_version?: string;
}

export interface ModrinthSearchResponse {
  supported: boolean;
  target_dir: string;
  item_label: string;
  mc_version?: string;
  reason?: string;
  hits: ModrinthProject[];
  total_hits: number;
  offset: number;
  limit: number;
}

export interface InstalledModrinthItem {
  filename: string;
  size_bytes: number;
  updated_at: string;
  target_dir: string;
  project_id?: string;
  slug?: string;
  title: string;
  icon_url?: string;
  version_id?: string;
  version_number?: string;
  project_url?: string;
  managed: boolean;
}

export interface InstalledModrinthResponse {
  supported: boolean;
  target_dir: string;
  item_label: string;
  reason?: string;
  items: InstalledModrinthItem[];
}
