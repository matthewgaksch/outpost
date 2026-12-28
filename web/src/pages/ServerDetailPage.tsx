import React, { useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../api';
import type { ContainerStats, GameMetadata, PendingPowerAction, PowerRequestOptions, Server, ServerStatus, SystemInfo, User } from '../types';
import { GameBadge, StatusBadge } from '../components/ui';
import { GameIcon } from '../components/GameIcons';
const ConsoleTab = React.lazy(() => import('../components/tabs/ConsoleTab').then(module => ({ default: module.ConsoleTab })));
const FilesTab = React.lazy(() => import('../components/tabs/FilesTab').then(module => ({ default: module.FilesTab })));
const ConfigTab = React.lazy(() => import('../components/tabs/ConfigAndSoftwareTabs').then(module => ({ default: module.ConfigTab })));
const SoftwareTab = React.lazy(() => import('../components/tabs/ConfigAndSoftwareTabs').then(module => ({ default: module.SoftwareTab })));
const MinecraftToolsTab = React.lazy(() => import('../components/tabs/MinecraftToolsTab').then(module => ({ default: module.MinecraftToolsTab })));
const PlayersTab = React.lazy(() => import('../components/tabs/PlayersTab').then(module => ({ default: module.PlayersTab })));
const PluginsModsTab = React.lazy(() => import('../components/tabs/PluginsModsTab').then(module => ({ default: module.PluginsModsTab })));
const ProxyNetworkTab = React.lazy(() => import('../components/tabs/ProxyNetworkTab').then(module => ({ default: module.ProxyNetworkTab })));
const PublicPageTab = React.lazy(() => import('../components/tabs/PublicPageTab').then(module => ({ default: module.PublicPageTab })));
const BackupsTab = React.lazy(() => import('../components/tabs/BackupsAndSchedulesTabs').then(module => ({ default: module.BackupsTab })));
const SchedulesTab = React.lazy(() => import('../components/tabs/BackupsAndSchedulesTabs').then(module => ({ default: module.SchedulesTab })));
const AccessTab = React.lazy(() => import('../components/tabs/AccessAndSettingsTabs').then(module => ({ default: module.AccessTab })));
const ActivityTab = React.lazy(() => import('../components/tabs/AccessAndSettingsTabs').then(module => ({ default: module.ActivityTab })));
const ServerSettingsTab = React.lazy(() => import('../components/tabs/AccessAndSettingsTabs').then(module => ({ default: module.ServerSettingsTab })));
import { Activity, Archive, ArrowLeft, CalendarClock, FolderOpen, Globe, Layers, Network, Package, Settings, Sliders, Terminal, Users, Wrench } from 'lucide-react';

type TabID = 'console' | 'network' | 'files' | 'config' | 'plugins' | 'tools' | 'players' | 'public' | 'software' | 'backups' | 'schedules' | 'access' | 'activity' | 'settings';

function allowedTabIds(server: Server): TabID[] {
  const perms = server.permissions || [];
  const items: { id: TabID; ok: boolean }[] = [
    { id: 'console', ok: perms.includes('console.read') },
    { id: 'network', ok: server.game === 'velocity' && perms.includes('settings') },
    { id: 'files', ok: perms.includes('files.read') },
    { id: 'config', ok: perms.includes('files.read') },
    { id: 'plugins', ok: (server.game === 'minecraft-java' || server.game === 'velocity') && perms.includes('files.read') },
    { id: 'tools', ok: (server.game === 'minecraft-java' || server.game === 'minecraft-bedrock') && perms.includes('files.read') },
    { id: 'players', ok: (server.game === 'minecraft-java' || server.game === 'minecraft-bedrock') && perms.includes('files.read') },
    { id: 'public', ok: perms.includes('settings') },
    { id: 'software', ok: perms.includes('settings') },
    { id: 'backups', ok: perms.includes('backups') },
    { id: 'schedules', ok: perms.includes('schedules') },
    { id: 'access', ok: perms.includes('subusers') },
    { id: 'activity', ok: true },
    { id: 'settings', ok: perms.includes('settings') },
  ];
  return items.filter((item) => item.ok).map((item) => item.id);
}

export function ServerDetailPage({
  serverId,
  initialTab,
  games,
  systemInfo,
  user,
  onTabChange,
  onBack,
  onDeleted,
  notify,
}: {
  serverId: string;
  initialTab?: string;
  games: GameMetadata[];
  systemInfo: SystemInfo | null;
  user: User;
  onTabChange: (tab: TabID) => void;
  onBack: () => void;
  onDeleted: () => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const [server, setServer] = useState<Server | null>(null);
  const [tab, setTab] = useState<TabID>((initialTab as TabID) || 'console');
  const [logs, setLogs] = useState<string[]>([]);
  const [stats, setStats] = useState<ContainerStats | null>(null);
  const [cpuHistory, setCpuHistory] = useState<number[]>([]);
  const [memHistory, setMemHistory] = useState<number[]>([]);
  const [rawFileToOpen, setRawFileToOpen] = useState<string | null>(null);
  const [wsConnected, setWsConnected] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loadAttempt, setLoadAttempt] = useState(0);
  const wsRef = useRef<WebSocket | null>(null);

  useEffect(() => {
    let cancelled = false;
    setServer(null);
    setLoadError(null);
    setRawFileToOpen(null);
    setLogs([]);
    setStats(null);
    setCpuHistory([]);
    setMemHistory([]);
    setWsConnected(false);
    api
      .getServer(serverId)
      .then((srv) => {
        if (cancelled || srv.id !== serverId) return;
        setServer(srv);
      })
      .catch((e: unknown) => {
        if (cancelled) return;
        if (e instanceof ApiError && e.status === 401) return;
        setLoadError(e instanceof Error && e.message ? e.message : 'Failed to load server');
      });
    return () => {
      cancelled = true;
    };
  }, [serverId, loadAttempt]);

  useEffect(() => {
    if (!server || server.id !== serverId || tab !== 'console') return;
    let stopped = false;
    let busy = false;
    const timer = window.setInterval(async () => {
      if (document.hidden || busy) return;
      busy = true;
      try {
        const fresh = await api.getServer(serverId);
        if (!stopped) setServer(prev => prev && prev.id === serverId ? {
          ...prev, disk_pending: fresh.disk_pending, disk_bytes: fresh.disk_bytes,
        } : prev);
      } catch { /* Retry on the next interval. */ } finally { busy = false; }
    }, server.disk_pending ? 1500 : 61000);
    return () => { stopped = true; window.clearInterval(timer); };
  }, [server, serverId, tab]);

  useEffect(() => {
    if (!server || server.id !== serverId) return;
    const allowed = allowedTabIds(server);
    if (allowed.length === 0 || allowed.includes(tab)) return;
    const next = allowed[0];
    setTab(next);
    onTabChange(next);
  }, [server, tab, serverId, onTabChange]);

  const canReadConsole = Boolean(server && server.id === serverId && server.permissions.includes('console.read'));

  useEffect(() => {
    if (!canReadConsole) return;

    let cancelled = false;
    let retryMs = 1000;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let active: WebSocket | null = null;

    const connect = () => {
      if (cancelled) return;
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const ws = new WebSocket(`${proto}//${window.location.host}/ws/servers/${serverId}`);
      active = ws;
      wsRef.current = ws;

      ws.onopen = () => {
        if (cancelled || wsRef.current !== ws) return;
        setWsConnected(true);
        retryMs = 1000;
      };

      ws.onmessage = (ev) => {
        if (cancelled || wsRef.current !== ws) return;
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === 'init') {
            setLogs(msg.logs || []);
            if (msg.stats) setStats(msg.stats);
            setServer((prev) =>
              prev && prev.id === serverId
                ? {
                    ...prev,
                    status: (msg.status as ServerStatus) || prev.status,
                    pending_power: (msg.pending as PendingPowerAction | null | undefined) ?? null,
                  }
                : prev,
            );
          } else if (msg.type === 'console' && msg.line) {
            setLogs((prev) => [...prev.slice(-499), msg.line]);
          } else if (msg.type === 'status' && msg.status) {
            setServer((prev) => (prev && prev.id === serverId ? { ...prev, status: msg.status as ServerStatus } : prev));
          } else if (msg.type === 'pending_power') {
            setServer((prev) =>
              prev && prev.id === serverId
                ? { ...prev, pending_power: (msg.pending as PendingPowerAction | null | undefined) ?? null }
                : prev,
            );
          } else if (msg.type === 'stats' && msg.stats) {
            const st: ContainerStats = msg.stats;
            setStats(st);
            setCpuHistory((prev) => [...prev.slice(-29), st.cpu_percent]);
            setMemHistory((prev) => [...prev.slice(-29), st.memory_bytes]);
          }
        } catch {
          // ignore malformed frame
        }
      };

      ws.onclose = () => {
        if (wsRef.current !== ws) return;
        setWsConnected(false);
        if (active === ws) active = null;
        if (!cancelled) {
          timer = setTimeout(connect, retryMs);
          retryMs = Math.min(10000, retryMs * 2);
        }
      };
    };

    connect();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
      const ws = active;
      if (ws && wsRef.current === ws) {
        wsRef.current = null;
      }
      ws?.close();
    };
  }, [serverId, canReadConsole]);

  if (!server || server.id !== serverId) {
    if (loadError) {
      return (
        <div className="p-10 text-center space-y-4">
          <p className="text-sm text-red-300">{loadError}</p>
          <div className="flex items-center justify-center gap-2">
            <button
              type="button"
              onClick={onBack}
              className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
            >
              Back
            </button>
            <button
              type="button"
              onClick={() => setLoadAttempt((n) => n + 1)}
              className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              Retry
            </button>
          </div>
        </div>
      );
    }
    return <div className="p-10 text-center text-xs text-neutral-400">Loading...</div>;
  }

  const gameMeta = games.find((g) => g.id === server.game);
  const perms = server.permissions || [];

  const allTabs: { id: TabID; label: string; icon: React.ReactNode; visible: boolean }[] = [
    { id: 'console', label: 'Console', icon: <Terminal className="w-3.5 h-3.5" />, visible: perms.includes('console.read') },
    { id: 'network', label: 'Network', icon: <Network className="w-3.5 h-3.5" />, visible: server.game === 'velocity' && perms.includes('settings') },
    { id: 'files', label: 'Files', icon: <FolderOpen className="w-3.5 h-3.5" />, visible: perms.includes('files.read') },
    { id: 'config', label: 'Config', icon: <Sliders className="w-3.5 h-3.5" />, visible: perms.includes('files.read') },
    {
      id: 'plugins',
      label: server.variant === 'fabric' || server.variant === 'forge' ? 'Mods' : server.variant === 'vanilla' ? 'Plugins & Mods' : 'Plugins',
      icon: <Package className="w-3.5 h-3.5" />,
      visible: (server.game === 'minecraft-java' || server.game === 'velocity') && perms.includes('files.read'),
    },
    {
      id: 'tools',
      label: 'Tools',
      icon: <Wrench className="w-3.5 h-3.5" />,
      visible: (server.game === 'minecraft-java' || server.game === 'minecraft-bedrock') && perms.includes('files.read'),
    },
    {
      id: 'players',
      label: 'Players',
      icon: <Users className="w-3.5 h-3.5" />,
      visible: (server.game === 'minecraft-java' || server.game === 'minecraft-bedrock') && perms.includes('files.read'),
    },
    { id: 'public', label: 'Public Page', icon: <Globe className="w-3.5 h-3.5" />, visible: perms.includes('settings') },
    { id: 'software', label: 'Software', icon: <Layers className="w-3.5 h-3.5" />, visible: perms.includes('settings') },
    { id: 'backups', label: 'Backups', icon: <Archive className="w-3.5 h-3.5" />, visible: perms.includes('backups') },
    { id: 'schedules', label: 'Schedules', icon: <CalendarClock className="w-3.5 h-3.5" />, visible: perms.includes('schedules') },
    { id: 'access', label: 'Access', icon: <Users className="w-3.5 h-3.5" />, visible: perms.includes('subusers') },
    { id: 'activity', label: 'Activity', icon: <Activity className="w-3.5 h-3.5" />, visible: true },
    { id: 'settings', label: 'Settings', icon: <Settings className="w-3.5 h-3.5" />, visible: perms.includes('settings') },
  ];
  const visibleTabs = allTabs.filter((t) => t.visible);
  const allowedIds = visibleTabs.map((t) => t.id);
  const activeTab: TabID = allowedIds.includes(tab) ? tab : allowedIds[0] || 'console';

  const handleSendCommand = (cmd: string) => {
    if (server.id !== serverId) return;
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'command', command: cmd }));
      return;
    }
    // Console traffic belongs to the live socket. A close handler that cleared
    // the ref must not send the same command over HTTP.
    if (canReadConsole) return;
    api.sendCommand(serverId, cmd).catch((e) => notify(e.message, true));
  };

  const handlePower = async (action: 'start' | 'stop' | 'restart' | 'kill' | 'cancel', options?: PowerRequestOptions) => {
    if (server.id !== serverId) return;
    try {
      const res = await api.power(serverId, action, options);
      if (action === 'cancel') {
        setServer((prev) => (prev ? { ...prev, pending_power: null } : prev));
        notify('Scheduled power action cancelled.');
      } else if (res.pending) {
        setServer((prev) => (prev ? { ...prev, pending_power: res.pending } : prev));
        notify(
          action === 'restart'
            ? 'Server restart scheduled with announcement.'
            : 'Server shutdown scheduled with announcement.',
        );
      }
    } catch (e: any) {
      notify(e.message || `Power action ${action} failed`, true);
    }
  };

  const selectTab = (next: TabID) => {
    setRawFileToOpen(null);
    setTab(next);
    onTabChange(next);
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center gap-3 min-w-0 flex-1">
          <button
            type="button"
            onClick={onBack}
            className="p-2 rounded-xl bg-[#18181b] hover:bg-[#222226] border border-white/[0.08] text-neutral-300 shrink-0"
          >
            <ArrowLeft className="w-4 h-4" />
          </button>
          <GameIcon game={server.game} size="lg" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2 sm:gap-2.5">
              <h1 className="text-lg sm:text-xl font-semibold text-white truncate">{server.name}</h1>
              <StatusBadge status={server.status} />
            </div>
            <div className="flex flex-wrap items-center gap-2 mt-1">
              <GameBadge game={server.game} variant={server.variant} earlyAccess={gameMeta?.early_access} />
              <span className="text-xs font-mono text-neutral-400">
                {server.version.toLowerCase() === 'latest' ? 'Latest' : `v${server.version}`}
              </span>
              <span className="text-xs text-neutral-600">·</span>
              <span className="text-xs font-mono text-neutral-400">{server.short_id}</span>
              {server.restart_reason && (
                <>
                  <span className="text-xs text-neutral-600">·</span>
                  <span
                    title={server.restart_reason}
                    className="text-[11px] px-2 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/35 text-amber-200"
                  >
                    Restart to apply: {server.restart_reason}
                  </span>
                </>
              )}
              {server.proxy_id && (
                <>
                  <span className="text-xs text-neutral-600">·</span>
                  <span className="text-[11px] px-2 py-0.5 rounded-full bg-blue-500/15 border border-blue-500/30 text-blue-300">
                    Behind proxy: {server.proxy_name || server.proxy_id.slice(0, 8)}
                  </span>
                </>
              )}
            </div>
          </div>
        </div>
      </div>

      {/* Tab Navigation */}
      <div className="-mx-4 px-4 sm:mx-0 sm:px-0 flex items-center gap-1.5 overflow-x-auto pb-2 border-b border-white/[0.08]">
        {visibleTabs.map((t) => (
          <button
            key={t.id}
            type="button"
            onClick={() => selectTab(t.id)}
            className={`shrink-0 inline-flex items-center gap-2 px-3.5 py-2 rounded-xl text-xs font-medium whitespace-nowrap transition ${
              activeTab === t.id
                ? 'bg-blue-500/15 text-blue-400 border border-blue-500/30'
                : 'text-neutral-400 hover:text-white hover:bg-white/[0.04] border border-transparent'
            }`}
          >
            {t.icon}
            {t.label}
          </button>
        ))}
      </div>

      <div key={activeTab} className="motion-tab-in">
      <React.Suspense fallback={<p role="status" className="p-6 text-sm text-neutral-400">Loading server tools…</p>}>
      {activeTab === 'console'  && (
        <ConsoleTab
          server={server}
          systemInfo={systemInfo}
          logs={logs}
          stats={stats}
          cpuHistory={cpuHistory}
          memHistory={memHistory}
          wsConnected={wsConnected}
          onSendCommand={handleSendCommand}
          onPower={handlePower}
        />
      )}
      {activeTab === 'network' && (
        <ProxyNetworkTab
          server={server}
          user={user}
          onUpdated={setServer}
          notify={notify}
        />
      )}
      {activeTab === 'files' && (
        <FilesTab
          server={server}
          routeId={serverId}
          systemInfo={systemInfo}
          user={user}
          initialEditPath={rawFileToOpen}
          notify={notify}
        />
      )}
      {activeTab === 'config' && (
        <ConfigTab
          server={server}
          gameMeta={gameMeta}
          onOpenRawFile={(path) => {
            setRawFileToOpen(path);
            setTab('files');
            onTabChange('files');
          }}
        />
      )}
      {activeTab === 'plugins' && (
        <PluginsModsTab
          server={server}
          onGoSoftware={perms.includes('settings') ? () => selectTab('software') : undefined}
          notify={notify}
        />
      )}
      {activeTab === 'tools' && <MinecraftToolsTab server={server} notify={notify} />}
      {activeTab === 'players' && <PlayersTab server={server} notify={notify} />}
      {activeTab === 'public' && <PublicPageTab server={server} notify={notify} />}
      {activeTab === 'software' && <SoftwareTab server={server} gameMeta={gameMeta} onUpdated={setServer} />}
      {activeTab === 'backups' && <BackupsTab server={server} notify={notify} />}
      {activeTab === 'schedules' && <SchedulesTab server={server} notify={notify} />}
      {activeTab === 'access' && <AccessTab server={server} notify={notify} />}
      {activeTab === 'activity' && <ActivityTab server={server} />}
      {activeTab === 'settings' && (
        <ServerSettingsTab
          key={server.id}
          routeId={serverId}
          server={server}
          gameMeta={gameMeta}
          systemInfo={systemInfo}
          user={user}
          onUpdated={setServer}
          onDeleted={onDeleted}
          notify={notify}
        />
      )}
      </React.Suspense>
      </div>
    </div>
  );
}
