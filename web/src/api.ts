import type {
  APIKey,
  AuditLog,
  Backup,
  BackupStorageConfig,
  ConfigField,
  FileEntry,
  GameMetadata,
  InstalledModrinthItem,
  CrossplayPluginStatus,
  CrossplayPreview,
  PlayersOverview,
  PregenStatus,
  InstalledModrinthResponse,
  MinecraftPlayersData,
  ModrinthSearchResponse,
  PendingPowerAction,
  PortAllocation,
  PowerRequestOptions,
  ProxyNetworkInfo,
  ProxyRoute,
  PublicPageConfig,
  PublicPageLink,
  PublicPageView,
  Schedule,
  ScheduleAction,
  ScheduleRun,
  SelfUpdateInfo,
  Server,
  ServerPermission,
  SSHKey,
  SystemInfo,
  User,
  VersionInfo,
} from './types';

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

type UnauthorizedHandler = () => void;
let unauthorizedHandler: UnauthorizedHandler | null = null;

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null) {
  unauthorizedHandler = handler;
}

export function requestErrorMessage(err: unknown, fallback: string): string | null {
  if (err instanceof ApiError && err.status === 401) return null;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

function isCredential401(path: string): boolean {
  const pathname = path.split('?')[0];
  if (pathname.startsWith('/api/public/')) return true;
  return (
    pathname === '/api/auth/login' ||
    pathname === '/api/auth/setup' ||
    pathname === '/api/auth/password' ||
    pathname === '/api/auth/2fa/disable'
  );
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = {
    ...(init?.headers as Record<string, string> | undefined),
  };
  if (init?.body && !(init.body instanceof FormData) && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, {
    credentials: 'include',
    ...init,
    headers,
  });
  const text = await res.text();
  let data: any = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text };
  }
  if (!res.ok) {
    const err = new ApiError(res.status, data?.error || `Request failed (${res.status})`);
    if (err.status === 401 && !isCredential401(path)) {
      unauthorizedHandler?.();
    }
    throw err;
  }
  return data as T;
}

export const api = {
  // Auth & Setup
  setupStatus: () => request<{ needs_setup: boolean }>('/api/auth/setup-status'),
  setup: (body: { username: string; email: string; password: string }) =>
    request<{ user: User; token: string }>('/api/auth/setup', { method: 'POST', body: JSON.stringify(body) }),
  login: (body: { login: string; password: string; totp_code?: string }) =>
    request<{ user?: User; token?: string; requires_2fa?: boolean }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  me: () => request<User>('/api/auth/me'),
  changePassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>('/api/auth/password', {
      method: 'PUT',
      body: JSON.stringify({ current_password, new_password }),
    }),
  setup2FA: () => request<{ secret: string; otpauth_url: string }>('/api/auth/2fa/setup', { method: 'POST' }),
  enable2FA: (code: string) =>
    request<{ user: User; recovery_codes: string[] }>('/api/auth/2fa/enable', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  disable2FA: (password: string, code: string) =>
    request<{ user: User }>('/api/auth/2fa/disable', {
      method: 'POST',
      body: JSON.stringify({ password, code }),
    }),
  listSSHKeys: () => request<SSHKey[]>('/api/auth/ssh-keys'),
  addSSHKey: (name: string, public_key: string) =>
    request<SSHKey>('/api/auth/ssh-keys', { method: 'POST', body: JSON.stringify({ name, public_key }) }),
  deleteSSHKey: (id: string) => request<{ ok: boolean }>(`/api/auth/ssh-keys/${id}`, { method: 'DELETE' }),
  listAPIKeys: () => request<APIKey[]>('/api/auth/api-keys'),
  createAPIKey: (name: string, scopes: string[]) =>
    request<{ key: APIKey; token: string }>('/api/auth/api-keys', {
      method: 'POST',
      body: JSON.stringify({ name, scopes }),
    }),
  deleteAPIKey: (id: string) => request<{ ok: boolean }>(`/api/auth/api-keys/${id}`, { method: 'DELETE' }),

  // System & Games
  systemInfo: () => request<SystemInfo>('/api/system/info'),
  checkSystemUpdate: (force = false) =>
    request<SelfUpdateInfo>(`/api/system/update${force ? '?force=1' : ''}`),
  applySystemUpdate: () =>
    request<{ ok: boolean; version: string; restarting: boolean }>('/api/system/update/apply', {
      method: 'POST',
    }),
  securityOverview: () => request<{
    sessions: number; failed: number; api_calls: number; consoles: number;
    local_socket: boolean; local_required: boolean; public_listener: boolean;
    checksum: string; sftp_active?: number; sftp_total?: number; access_changes?: number;
  }>('/api/system/security'),
  listAuditLogs: (limit = 50, offset = 0) => request<AuditLog[]>(`/api/system/audit-logs?limit=${limit}&offset=${offset}`),
  getBackupStorage: () => request<BackupStorageConfig>('/api/system/backup-storage'),
  updateBackupStorage: (cfg: Partial<BackupStorageConfig>) =>
    request<BackupStorageConfig>('/api/system/backup-storage', { method: 'PUT', body: JSON.stringify(cfg) }),
  testBackupStorage: (cfg: Partial<BackupStorageConfig>) =>
    request<{ ok: boolean }>('/api/system/backup-storage/test', { method: 'POST', body: JSON.stringify(cfg) }),
  listGames: () => request<{ games: GameMetadata[]; permissions: string[] }>('/api/games'),
  listVersions: (game: string, variant: string) =>
    request<{ versions: VersionInfo[] }>(`/api/games/${encodeURIComponent(game)}/versions?variant=${encodeURIComponent(variant)}`),

  // Users
  listUsers: () => request<User[]>('/api/users'),
  createUser: (body: { username: string; email: string; password: string; role: 'admin' | 'user' }) =>
    request<User>('/api/users', { method: 'POST', body: JSON.stringify(body) }),
  updateUser: (id: string, body: Partial<{ username: string; email: string; password: string; role: 'admin' | 'user' }>) =>
    request<User>(`/api/users/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteUser: (id: string) => request<{ ok: boolean }>(`/api/users/${id}`, { method: 'DELETE' }),

  // Servers
  listServers: () => request<Server[]>('/api/servers?summary=1'),
  getServer: (id: string) => request<Server>(`/api/servers/${id}`),
  createServer: (body: {
    name: string;
    game: string;
    variant: string;
    version: string;
    port?: number;
    extra_ports?: PortAllocation[];
    crossplay?: boolean;
    bind_loopback?: boolean;
    memory_mb: number;
    memory_overhead_mb?: number;
    cpu_limit: number;
    max_backups?: number;
    java_version?: string;
    extra_args?: string;
    restart_policy?: string;
    auto_update: boolean;
    auto_start: boolean;
    start_now: boolean;
    accept_eula?: boolean;
    config?: Record<string, string>;
  }) => request<Server>('/api/servers', { method: 'POST', body: JSON.stringify(body) }),
  updateServer: (
    id: string,
    body: Partial<{
      name: string;
      port: number;
      enable_nethernet: boolean;
      extra_ports: PortAllocation[];
      bind_loopback: boolean;
      memory_mb: number;
      memory_overhead_mb: number;
      cpu_limit: number;
      max_backups: number;
      java_version: string;
      extra_args: string;
      restart_policy: string;
      auto_update: boolean;
      auto_start: boolean;
    }>,
  ) => request<Server>(`/api/servers/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteServer: (id: string) => request<{ ok: boolean }>(`/api/servers/${id}`, { method: 'DELETE' }),
  listServerActivity: (id: string, limit = 50, offset = 0) =>
    request<AuditLog[]>(`/api/servers/${id}/activity?limit=${limit}&offset=${offset}`),
  reinstallServer: (id: string, body: { wipe_files: boolean; start_now: boolean }) =>
    request<Server>(`/api/servers/${id}/reinstall`, { method: 'POST', body: JSON.stringify(body) }),

  // Power, Console & Updates
  power: (id: string, action: 'start' | 'stop' | 'restart' | 'kill' | 'cancel', options?: PowerRequestOptions) =>
    request<{ action: string; pending?: PendingPowerAction; cancelled?: boolean }>(`/api/servers/${id}/power`, {
      method: 'POST',
      body: JSON.stringify({ action, ...(options || {}) }),
    }),
  sendCommand: (id: string, command: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/command`, { method: 'POST', body: JSON.stringify({ command }) }),
  getMinecraftQuickControls: (id: string) =>
    request<{ cheats_enabled: boolean }>(`/api/servers/${id}/minecraft/quick-controls`),
  getMinecraftGameRules: (id: string, signal?: AbortSignal) =>
    request<{ rules: Record<string, boolean> }>(`/api/servers/${id}/minecraft/game-rules`, { signal }),
  setMinecraftQuickCheats: (id: string, enabled: boolean) =>
    request<{ cheats_enabled: boolean }>(`/api/servers/${id}/minecraft/quick-controls`, {
      method: 'PUT',
      body: JSON.stringify({ cheats_enabled: enabled }),
    }),
  sendMinecraftQuickAction: (id: string, action: string, value: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/minecraft/quick-controls`, {
      method: 'POST',
      body: JSON.stringify({ action, value, confirmed: true }),
    }),
  checkUpdate: (id: string) =>
    request<{ installed_build: string; latest_build: string; update_available: boolean }>(
      `/api/servers/${id}/update/check`,
      { method: 'POST' },
    ),
  applyUpdate: (id: string) => request<Server>(`/api/servers/${id}/update/apply`, { method: 'POST' }),
  checkCrossplayPlugins: (id: string) =>
    request<CrossplayPluginStatus>(`/api/servers/${id}/crossplay/check`, { method: 'POST' }),
  applyCrossplayPlugins: (id: string) =>
    request<CrossplayPluginStatus>(`/api/servers/${id}/crossplay/apply`, { method: 'POST' }),
  previewCrossplayEnable: (id: string) =>
    request<CrossplayPreview>(`/api/servers/${id}/crossplay/preview`, { method: 'POST' }),
  enableCrossplay: (id: string, acknowledgeContentWarning: boolean) =>
    request<Server>(`/api/servers/${id}/crossplay/enable`, {
      method: 'POST',
      body: JSON.stringify({ acknowledge_content_warning: acknowledgeContentWarning }),
    }),
  getProxyNetwork: (id: string) => request<ProxyNetworkInfo>(`/api/servers/${id}/proxy/network`),
  addProxyRoute: (
    id: string,
    body: {
      name: string;
      backend_server_id?: string;
      target_address?: string;
      domains: string[];
      is_default: boolean;
      bind_loopback?: boolean;
    },
  ) => request<ProxyRoute>(`/api/servers/${id}/proxy/routes`, { method: 'POST', body: JSON.stringify(body) }),
  updateProxyRoute: (
    id: string,
    rid: string,
    body: Partial<{
      name: string;
      target_address: string;
      domains: string[];
      is_default: boolean;
      sort_order: number;
    }>,
  ) => request<ProxyRoute>(`/api/servers/${id}/proxy/routes/${rid}`, { method: 'PUT', body: JSON.stringify(body) }),
  reorderProxyRoutes: (id: string, routeIds: string[]) =>
    request<{ ok: boolean }>(`/api/servers/${id}/proxy/route-order`, {
      method: 'PUT',
      body: JSON.stringify({ route_ids: routeIds }),
    }),
  deleteProxyRoute: (id: string, rid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/proxy/routes/${rid}`, { method: 'DELETE' }),
  syncProxyFloodgate: (id: string) =>
    request<{ synced: string[]; missing_key: boolean }>(`/api/servers/${id}/proxy/sync-floodgate`, { method: 'POST' }),
  getPregen: (id: string) => request<PregenStatus>(`/api/servers/${id}/pregen`),
  startPregen: (id: string, body: { world: string; shape: string; center_x: number; center_z: number; radius: number }) =>
    request<{ ok: boolean }>(`/api/servers/${id}/pregen/start`, { method: 'POST', body: JSON.stringify(body) }),
  controlPregen: (id: string, action: 'pause' | 'continue' | 'cancel') =>
    request<{ ok: boolean }>(`/api/servers/${id}/pregen/control`, { method: 'POST', body: JSON.stringify({ action }) }),
  switchSoftware: (id: string, variant: string, version: string) =>
    request<Server>(`/api/servers/${id}/software`, {
      method: 'POST',
      body: JSON.stringify({ variant, version }),
    }),

  // Visual Config
  getConfig: (id: string) => request<{ schema: ConfigField[]; values: Record<string, string> }>(`/api/servers/${id}/config`),
  updateConfig: (id: string, values: Record<string, string>) =>
    request<{ values: Record<string, string> }>(`/api/servers/${id}/config`, {
      method: 'PUT',
      body: JSON.stringify({ values }),
    }),

  // Minecraft Tools
  serverIconUrl: (id: string, bust?: number) => `/api/servers/${id}/icon${bust ? `?t=${bust}` : ''}`,
  uploadServerIcon: async (id: string, file: Blob, filename = 'server-icon.png') => {
    const fd = new FormData();
    fd.append('icon', file, filename);
    return request<{ ok: boolean; width: number; height: number }>(`/api/servers/${id}/icon`, {
      method: 'PUT',
      body: fd,
    });
  },
  deleteServerIcon: (id: string) => request<{ ok: boolean }>(`/api/servers/${id}/icon`, { method: 'DELETE' }),
  getPlayersOverview: (id: string) => request<PlayersOverview>(`/api/servers/${id}/players`),
  getMinecraftPlayers: (id: string) => request<MinecraftPlayersData>(`/api/servers/${id}/minecraft/players`),
  minecraftPlayerAction: (
    id: string,
    body: {
      action:
        | 'whitelist_toggle'
        | 'whitelist_add'
        | 'whitelist_remove'
        | 'op_add'
        | 'op_remove'
        | 'ban_add'
        | 'ban_remove'
        | 'kick';
      player?: string;
      enabled?: boolean;
      level?: number;
      reason?: string;
    },
  ) =>
    request<MinecraftPlayersData>(`/api/servers/${id}/minecraft/players`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  // Modrinth Plugins & Mods
  searchModrinthCatalog: (params: {
    game: string;
    variant: string;
    version?: string;
    q?: string;
    category?: string;
    sort?: string;
    limit?: number;
    offset?: number;
    allVersions?: boolean;
  }) => {
    const qs = new URLSearchParams();
    qs.set('game', params.game);
    qs.set('variant', params.variant);
    if (params.version) qs.set('version', params.version);
    if (params.q) qs.set('q', params.q);
    if (params.category) qs.set('category', params.category);
    if (params.sort) qs.set('sort', params.sort);
    if (params.limit) qs.set('limit', String(params.limit));
    if (params.offset) qs.set('offset', String(params.offset));
    if (params.allVersions) qs.set('all_versions', '1');
    return request<ModrinthSearchResponse>(`/api/modrinth/search?${qs.toString()}`);
  },
  searchModrinth: (
    id: string,
    params: { q?: string; category?: string; sort?: string; limit?: number; offset?: number; allVersions?: boolean },
  ) => {
    const qs = new URLSearchParams();
    if (params.q) qs.set('q', params.q);
    if (params.category) qs.set('category', params.category);
    if (params.sort) qs.set('sort', params.sort);
    if (params.limit) qs.set('limit', String(params.limit));
    if (params.offset) qs.set('offset', String(params.offset));
    if (params.allVersions) qs.set('all_versions', '1');
    return request<ModrinthSearchResponse>(`/api/servers/${id}/modrinth/search?${qs.toString()}`);
  },
  listInstalledModrinth: (id: string) =>
    request<InstalledModrinthResponse>(`/api/servers/${id}/modrinth/installed`),
  installModrinth: (id: string, body: { project_id: string; version_id?: string; all_versions?: boolean }) =>
    request<{ ok: boolean; item: InstalledModrinthItem; items: InstalledModrinthItem[] }>(
      `/api/servers/${id}/modrinth/install`,
      { method: 'POST', body: JSON.stringify(body) },
    ),
  removeModrinth: (id: string, filename: string) =>
    request<{ ok: boolean; items: InstalledModrinthItem[] }>(
      `/api/servers/${id}/modrinth/installed?filename=${encodeURIComponent(filename)}`,
      { method: 'DELETE' },
    ),

  // Files
  listFiles: (id: string, path = '') =>
    request<{ path: string; entries: FileEntry[] }>(`/api/servers/${id}/files?path=${encodeURIComponent(path)}`),
  readFile: (id: string, path: string) =>
    request<{ path: string; content: string }>(`/api/servers/${id}/files/content?path=${encodeURIComponent(path)}`),
  writeFile: (id: string, path: string, content: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/content`, {
      method: 'PUT',
      body: JSON.stringify({ path, content }),
    }),
  uploadFiles: (id: string, dirPath: string, files: FileList | File[]) => {
    const fd = new FormData();
    Array.from(files).forEach((f) => fd.append('files', f));
    return request<{ uploaded: number }>(`/api/servers/${id}/files/upload?path=${encodeURIComponent(dirPath)}`, {
      method: 'POST',
      body: fd,
    });
  },
  pullFile: (id: string, path: string, url: string, filename?: string) =>
    request<{ path: string; size_bytes: number }>(`/api/servers/${id}/files/pull`, {
      method: 'POST',
      body: JSON.stringify({ path, url, filename }),
    }),
  mkdir: (id: string, path: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/mkdir`, { method: 'POST', body: JSON.stringify({ path }) }),
  renameFile: (id: string, from: string, to: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/rename`, { method: 'POST', body: JSON.stringify({ from, to }) }),
  deleteFiles: (id: string, paths: string[]) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/delete`, { method: 'POST', body: JSON.stringify({ paths }) }),
  compressFiles: (id: string, paths: string[], destination: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/compress`, {
      method: 'POST',
      body: JSON.stringify({ paths, destination }),
    }),
  extractArchive: (id: string, path: string, destination: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/files/extract`, {
      method: 'POST',
      body: JSON.stringify({ path, destination }),
    }),

  // Backups
  listBackups: (id: string) => request<Backup[]>(`/api/servers/${id}/backups`),
  createBackup: (id: string, name: string, notes: string) =>
    request<Backup & { warning?: string }>(`/api/servers/${id}/backups`, { method: 'POST', body: JSON.stringify({ name, notes }) }),
  restoreBackup: (id: string, bid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/backups/${bid}/restore`, { method: 'POST' }),
  lockBackup: (id: string, bid: string, locked: boolean) =>
    request<Backup>(`/api/servers/${id}/backups/${bid}/lock`, { method: 'POST', body: JSON.stringify({ locked }) }),
  deleteBackup: (id: string, bid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/backups/${bid}`, { method: 'DELETE' }),

  // Schedules
  listSchedules: (id: string) => request<Schedule[]>(`/api/servers/${id}/schedules`),
  createSchedule: (
    id: string,
    body: { name: string; cron_expr: string; actions: ScheduleAction[]; enabled: boolean },
  ) => request<Schedule>(`/api/servers/${id}/schedules`, { method: 'POST', body: JSON.stringify(body) }),
  updateSchedule: (
    id: string,
    sid: string,
    body: Partial<{ name: string; cron_expr: string; actions: ScheduleAction[]; enabled: boolean }>,
  ) => request<Schedule>(`/api/servers/${id}/schedules/${sid}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteSchedule: (id: string, sid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/schedules/${sid}`, { method: 'DELETE' }),
  runSchedule: (id: string, sid: string) =>
    request<ScheduleRun>(`/api/servers/${id}/schedules/${sid}/run`, { method: 'POST' }),
  listScheduleRuns: (id: string, sid: string) =>
    request<ScheduleRun[]>(`/api/servers/${id}/schedules/${sid}/runs`),

  // Sub-users
  listSubusers: (id: string) => request<ServerPermission[]>(`/api/servers/${id}/subusers`),
  addSubuser: (id: string, login: string, permissions: string[]) =>
    request<ServerPermission>(`/api/servers/${id}/subusers`, {
      method: 'POST',
      body: JSON.stringify({ login, permissions }),
    }),
  updateSubuser: (id: string, uid: string, permissions: string[]) =>
    request<{ permissions: string[] }>(`/api/servers/${id}/subusers/${uid}`, {
      method: 'PUT',
      body: JSON.stringify({ permissions }),
    }),
  deleteSubuser: (id: string, uid: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/subusers/${uid}`, { method: 'DELETE' }),

  // Public Landing Pages
  getPublicPageConfig: (id: string) => request<PublicPageConfig>(`/api/servers/${id}/public-page`),
  updatePublicPageConfig: (
    id: string,
    body: {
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
      start_passcode?: string;
      clear_passcode?: boolean;
      footer_text: string;
      links: PublicPageLink[];
    },
  ) =>
    request<PublicPageConfig>(`/api/servers/${id}/public-page`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  uploadPublicBanner: (id: string, file: File | Blob) => {
    const fd = new FormData();
    fd.append('banner', file, 'banner.png');
    return request<{ ok: boolean; has_banner: boolean }>(`/api/servers/${id}/public-page/banner`, {
      method: 'PUT',
      body: fd,
    });
  },
  deletePublicBanner: (id: string) =>
    request<{ ok: boolean }>(`/api/servers/${id}/public-page/banner`, { method: 'DELETE' }),
  getPublicPage: (slug: string) => request<PublicPageView>(`/api/public/pages/${encodeURIComponent(slug)}`),
  publicPageIconUrl: (slug: string, bust?: number) =>
    `/api/public/pages/${encodeURIComponent(slug)}/icon${bust ? `?t=${bust}` : ''}`,
  publicPageBannerUrl: (slug: string, bust?: number) =>
    `/api/public/pages/${encodeURIComponent(slug)}/banner${bust ? `?t=${bust}` : ''}`,
  adminPublicBannerUrl: (id: string, bust?: number) =>
    `/api/servers/${id}/public-page/banner${bust ? `?t=${bust}` : ''}`,
  publicStartServer: (slug: string, passcode?: string) =>
    request<{ status: string }>(`/api/public/pages/${encodeURIComponent(slug)}/start`, {
      method: 'POST',
      body: JSON.stringify({ passcode: passcode || '' }),
    }),
};

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  const val = bytes / Math.pow(1024, idx);
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}
