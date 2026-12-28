import React, { useEffect, useRef, useState } from 'react';
import { api, requestErrorMessage } from '../../api';
import type { AuditLog, GameMetadata, PortAllocation, Server, ServerPermission, SystemInfo, User } from '../../types';
import { ConfirmModal, Modal } from '../ui';
import { appendUniqueById } from '../../utils/lists';
import {
  clampCpuLimit,
  clampMemoryMB,
  evaluateResourceWarnings,
  formatMB,
  getClampedRecommended,
  getCpuPresets,
  getMemoryPresets,
  getRecommendedResources,
} from '../../utils/resources';
import { AlertTriangle, Plus, RefreshCw, RotateCcw, Save, Shield, Sparkles, Trash2, Users } from 'lucide-react';

const PERM_GROUPS = [
  {
    title: 'Console & Power',
    perms: [
      { id: 'console.read', label: 'View Console & Stats' },
      { id: 'console.write', label: 'Send Commands' },
      { id: 'power', label: 'Power Controls' },
    ],
  },
  {
    title: 'Files & SFTP',
    perms: [
      { id: 'files.read', label: 'Read Files' },
      { id: 'files.write', label: 'Write & Delete Files' },
      { id: 'sftp', label: 'SFTP Access' },
    ],
  },
  {
    title: 'Administration',
    perms: [
      { id: 'backups', label: 'Backups' },
      { id: 'schedules', label: 'Schedules' },
      { id: 'settings', label: 'Settings & Updates' },
      { id: 'subusers', label: 'Manage Access' },
    ],
  },
];

export function AccessTab({ server, notify }: { server: Server; notify: (msg: string, isError?: boolean) => void }) {
  const [subusers, setSubusers] = useState<ServerPermission[]>([]);
  const [addOpen, setAddOpen] = useState(false);
  const [login, setLogin] = useState('');
  const [selectedPerms, setSelectedPerms] = useState<string[]>(['console.read', 'power']);
  const [revokeUid, setRevokeUid] = useState<string | null>(null);
  const [error, setError] = useState('');
  const [formError, setFormError] = useState('');
  const [busyUserIds, setBusyUserIds] = useState<string[]>([]);
  const latestRef = useRef<ServerPermission[]>([]);
  const chainRef = useRef<Map<string, Promise<void>>>(new Map());
  latestRef.current = subusers;

  const load = () => {
    api
      .listSubusers(server.id)
      .then(setSubusers)
      .catch((e) => setError(e.message));
  };

  useEffect(() => {
    load();
  }, [server.id]);

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError('');
    try {
      await api.addSubuser(server.id, login.trim(), selectedPerms);
      setAddOpen(false);
      setLogin('');
      notify('User added');
      load();
    } catch (err: unknown) {
      setFormError(requestErrorMessage(err, 'Failed to add user') || '');
    }
  };

  const togglePerm = (su: ServerPermission, perm: string) => {
    const userId = su.user_id;
    const prev = chainRef.current.get(userId) ?? Promise.resolve();
    let job: Promise<void> = Promise.resolve();
    job = prev.catch(() => undefined).then(async () => {
      const current = latestRef.current.find((s) => s.user_id === userId);
      const base = current?.permissions ?? [];
      const next = base.includes(perm) ? base.filter((p) => p !== perm) : [...base, perm];
      const optimistic = latestRef.current.map((s) => (s.user_id === userId ? { ...s, permissions: next } : s));
      latestRef.current = optimistic;
      setSubusers(optimistic);
      setBusyUserIds((ids) => (ids.includes(userId) ? ids : [...ids, userId]));
      try {
        const res = await api.updateSubuser(server.id, userId, next);
        const confirmed = latestRef.current.map((s) =>
          s.user_id === userId ? { ...s, permissions: res.permissions } : s,
        );
        latestRef.current = confirmed;
        setSubusers(confirmed);
      } catch (err: unknown) {
        const message = requestErrorMessage(err, 'Failed to update permissions');
        if (message) setError(message);
        try {
          const fresh = await api.listSubusers(server.id);
          latestRef.current = fresh;
          setSubusers(fresh);
        } catch {
          // keep the last list if the refresh also fails
        }
      } finally {
        if (chainRef.current.get(userId) === job) {
          setBusyUserIds((ids) => ids.filter((id) => id !== userId));
        }
      }
    });
    chainRef.current.set(userId, job);
  };

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold text-white">Access</h3>
        <button
          type="button"
          onClick={() => setAddOpen(true)}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
        >
          <Plus className="w-3.5 h-3.5" /> Add User
        </button>
      </div>

      {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}

      <div className="space-y-3">
        {subusers.length === 0 ? (
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-10 text-center text-xs text-neutral-500">
            <Users className="w-6 h-6 mx-auto mb-2 text-neutral-600" />
            No sub-users assigned.
          </div>
        ) : (
          subusers.map((su) => (
            <div
              key={su.user_id}
              className={`bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-4 ${
                busyUserIds.includes(su.user_id) ? 'opacity-70' : ''
              }`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2.5 min-w-0">
                  <Shield className="w-4 h-4 text-neutral-400 shrink-0" />
                  <div className="min-w-0">
                    <div className="text-sm font-semibold text-white truncate">{su.username}</div>
                    <div className="text-xs text-neutral-400 truncate">{su.email}</div>
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => setRevokeUid(su.user_id)}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-red-500/20 text-neutral-300 hover:text-red-300 border border-white/[0.08] text-xs shrink-0"
                >
                  <Trash2 className="w-3.5 h-3.5" /> Remove
                </button>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                {PERM_GROUPS.map((g) => (
                  <div key={g.title} className="bg-[#222226] rounded-xl p-3 border border-white/[0.06] space-y-2">
                    <div className="text-[11px] font-semibold text-neutral-400 uppercase tracking-wider">{g.title}</div>
                    {g.perms.map((p) => (
                      <label key={p.id} className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={su.permissions.includes(p.id)}
                          disabled={busyUserIds.includes(su.user_id)}
                          onChange={() => togglePerm(su, p.id)}
                          className="accent-blue-500"
                        />
                        {p.label}
                      </label>
                    ))}
                  </div>
                ))}
              </div>
            </div>
          ))
        )}
      </div>

      <Modal open={addOpen} onClose={() => setAddOpen(false)} title="Add User" maxWidth="max-w-lg">
        <form onSubmit={handleAdd} className="space-y-4">
          {formError && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{formError}</div>}
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Username or Email</label>
            <input
              required
              value={login}
              onChange={(e) => setLogin(e.target.value)}
              placeholder="username"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            {PERM_GROUPS.flatMap((g) => g.perms).map((p) => (
              <label key={p.id} className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer p-2 rounded-lg bg-[#222226]">
                <input
                  type="checkbox"
                  checked={selectedPerms.includes(p.id)}
                  onChange={(e) =>
                    setSelectedPerms((prev) =>
                      e.target.checked ? [...prev, p.id] : prev.filter((x) => x !== p.id),
                    )
                  }
                  className="accent-blue-500"
                />
                {p.label}
              </label>
            ))}
          </div>
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              Add
            </button>
          </div>
        </form>
      </Modal>

      <ConfirmModal
        open={revokeUid !== null}
        onClose={() => setRevokeUid(null)}
        title="Remove User"
        message="Revoke server access for this user?"
        confirmLabel="Remove"
        danger
        onConfirm={async () => {
          if (!revokeUid) return;
          await api.deleteSubuser(server.id, revokeUid);
          notify('Access removed');
          load();
        }}
      />
    </div>
  );
}

const ACTIVITY_PAGE_SIZE = 50;

export function ActivityTab({ server }: { server: Server }) {
  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [error, setError] = useState('');
  const loadingMoreRef = useRef(false);

  const load = () => {
    setLoading(true);
    setError('');
    api
      .listServerActivity(server.id, ACTIVITY_PAGE_SIZE, 0)
      .then((rows) => {
        setLogs(rows || []);
        setHasMore((rows || []).length === ACTIVITY_PAGE_SIZE);
      })
      .catch((e: unknown) => {
        const message = requestErrorMessage(e, 'Failed to load server activity');
        if (message) setError(message);
      })
      .finally(() => setLoading(false));
  };

  const loadMore = () => {
    if (loadingMoreRef.current || !hasMore) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    setError('');
    const offset = logs.length;
    api
      .listServerActivity(server.id, ACTIVITY_PAGE_SIZE, offset)
      .then((rows) => {
        const next = rows || [];
        setLogs((prev) => appendUniqueById(prev, next));
        setHasMore(next.length === ACTIVITY_PAGE_SIZE);
      })
      .catch((e: unknown) => {
        const message = requestErrorMessage(e, 'Failed to load more activity');
        if (message) setError(message);
      })
      .finally(() => {
        loadingMoreRef.current = false;
        setLoadingMore(false);
      });
  };

  useEffect(() => {
    load();
  }, [server.id]);

  return (
    <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl overflow-hidden">
      <div className="px-4 sm:px-6 py-4 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h3 className="text-sm font-semibold text-white">Activity</h3>
          <span className="text-[11px] px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-neutral-400 tabular-nums">
            {logs.length} shown
          </span>
        </div>
        <button
          type="button"
          onClick={load}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} /> Refresh
        </button>
      </div>
      {error && <div className="px-4 sm:px-6 py-3 text-xs text-red-300 bg-red-500/10 border-b border-red-500/20">{error}</div>}
      <div className="divide-y divide-white/[0.05] max-h-[32rem] overflow-y-auto">
        {logs.length === 0 ? (
          <div className="p-8 text-center text-xs text-neutral-500">
            {error ? 'Activity could not be loaded.' : 'No server events recorded.'}
          </div>
        ) : (
          logs.map((log) => (
            <div key={log.id} className="px-4 sm:px-6 py-3 flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">
                <span className="font-mono px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-blue-400">
                  {log.action}
                </span>
                <span className="font-medium text-white">{log.username || 'system'}</span>
                {log.details && <span className="text-neutral-400 font-mono break-all sm:truncate">{log.details}</span>}
              </div>
              <span className="text-neutral-500 tabular-nums shrink-0">
                {new Date(log.created_at).toLocaleString()}
              </span>
            </div>
          ))
        )}
      </div>
      {hasMore && (
        <div className="px-4 sm:px-6 py-3 border-t border-white/[0.06] bg-[#161618] flex justify-center">
          <button
            type="button"
            disabled={loadingMore}
            onClick={loadMore}
            className="px-4 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-45 border border-white/[0.08] text-xs text-neutral-200 transition"
          >
            {loadingMore ? 'Loading more...' : 'Load More Activity'}
          </button>
        </div>
      )}
    </div>
  );
}

export function ServerSettingsTab({
  server,
  routeId,
  gameMeta,
  systemInfo,
  user,
  onUpdated,
  onDeleted,
  notify,
}: {
  server: Server;
  routeId: string;
  gameMeta?: GameMetadata;
  systemInfo?: SystemInfo | null;
  user: User;
  onUpdated: (s: Server) => void;
  onDeleted: () => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const [name, setName] = useState(server.name);
  const [enableNetherNet, setEnableNetherNet] = useState(false);
  const [port, setPort] = useState(server.port);
  const [portInput, setPortInput] = useState(String(server.port));
  const [extraPorts, setExtraPorts] = useState<PortAllocation[]>(server.extra_ports || []);
  const [memoryMB, setMemoryMB] = useState(server.memory_mb);
  const [memoryInput, setMemoryInput] = useState(String(server.memory_mb));
  const [cpuLimit, setCpuLimit] = useState(server.cpu_limit);
  const [cpuInput, setCpuInput] = useState(String(server.cpu_limit));
  const [maxBackups, setMaxBackups] = useState(server.max_backups || 0);
  const [maxBackupsInput, setMaxBackupsInput] = useState(String(server.max_backups || 0));
  const [javaVersion, setJavaVersion] = useState(server.java_version);
  const [extraArgs, setExtraArgs] = useState(server.extra_args);
  const [bindLoopback, setBindLoopback] = useState(Boolean(server.bind_loopback));
  const [memoryOverheadMB, setMemoryOverheadMB] = useState(server.memory_overhead_mb || 0);
  const [memoryOverheadInput, setMemoryOverheadInput] = useState(String(server.memory_overhead_mb || 0));
  const [restartPolicy, setRestartPolicy] = useState(server.restart_policy || '');
  const [autoStart, setAutoStart] = useState(server.auto_start);
  const [saving, setSaving] = useState(false);
  const [reinstallOpen, setReinstallOpen] = useState(false);
  const [reinstallWipe, setReinstallWipe] = useState(false);
  const [reinstallStart, setReinstallStart] = useState(true);
  const [reinstalling, setReinstalling] = useState(false);
  const [reinstallError, setReinstallError] = useState('');
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [error, setError] = useState('');

  const applyMemory = (val: number) => {
    setMemoryMB(val);
    setMemoryInput(String(val));
  };

  const applyCpu = (val: number) => {
    setCpuLimit(val);
    setCpuInput(String(val));
  };

  useEffect(() => {
    setName(server.name);
    setEnableNetherNet(false);
    setPort(server.port);
    setPortInput(String(server.port));
    setExtraPorts(server.extra_ports || []);
    applyMemory(server.memory_mb);
    applyCpu(server.cpu_limit);
    const mb = server.max_backups || 0;
    setMaxBackups(mb);
    setMaxBackupsInput(String(mb));
    setJavaVersion(server.java_version);
    setExtraArgs(server.extra_args);
    setBindLoopback(Boolean(server.bind_loopback));
    const ov = server.memory_overhead_mb || 0;
    setMemoryOverheadMB(ov);
    setMemoryOverheadInput(String(ov));
    setRestartPolicy(server.restart_policy || '');
    setAutoStart(server.auto_start);
    setError('');
  }, [
    server.id,
    server.name,
    server.port,
    server.protocol,
    server.bind_loopback,
    server.memory_mb,
    server.memory_overhead_mb,
    server.cpu_limit,
    server.max_backups,
    server.java_version,
    server.extra_args,
    server.restart_policy,
    server.auto_start,
    JSON.stringify(server.extra_ports || []),
  ]);

  const isAdmin = user.role === 'admin';
  const canDelete = isAdmin || server.owner_id === user.id;

  const hostMemoryMB = systemInfo?.host_memory_mb || 0;
  const hostCPUs = systemInfo?.host_cpus || systemInfo?.cpus || 0;
  const otherAllocatedMemoryMB = Math.max(0, (systemInfo?.allocated_memory_mb || 0) - server.memory_mb - (server.memory_overhead_mb || 256));
  const rawRecommended = getRecommendedResources(server.game, server.variant, gameMeta?.default_memory_mb);
  const clampedRecommended = getClampedRecommended(rawRecommended, hostMemoryMB, hostCPUs);
  const memPresets = getMemoryPresets(hostMemoryMB, clampedRecommended.memoryMB);
  const cpuPresets = getCpuPresets(hostCPUs, clampedRecommended.cpuCores);
  const resourceWarnings = evaluateResourceWarnings({
    overheadMB: memoryOverheadMB || 256,
    memoryMB,
    cpuLimit,
    gameName: gameMeta?.short_name || server.game,
    recommended: rawRecommended,
    hostMemoryMB,
    hostCPUs,
    otherAllocatedMemoryMB,
  });
  const differsFromRec = memoryMB !== clampedRecommended.memoryMB || cpuLimit !== clampedRecommended.cpuCores;

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (server.id !== routeId) return;
    setSaving(true);
    setError('');
    const memory = clampMemoryMB(memoryMB);
    const cpu = clampCpuLimit(cpuLimit);
    applyMemory(memory);
    applyCpu(cpu);
    try {
      const cleanedExtra = extraPorts.filter((ep) => ep.port > 0);
      const containerChanged =
        isAdmin &&
        (port !== server.port ||
          bindLoopback !== Boolean(server.bind_loopback) ||
          memory !== server.memory_mb ||
          memoryOverheadMB !== (server.memory_overhead_mb || 0) ||
          cpu !== server.cpu_limit ||
          javaVersion !== server.java_version ||
          extraArgs !== server.extra_args ||
          restartPolicy !== (server.restart_policy || '') ||
          JSON.stringify(cleanedExtra) !== JSON.stringify(server.extra_ports || []));

      const payload: Parameters<typeof api.updateServer>[1] = {
        name,
        auto_start: autoStart,
      };
      if (isAdmin) {
        if (enableNetherNet && server.game === 'minecraft-bedrock' && server.protocol === 'udp' && server.status === 'offline') {
          payload.enable_nethernet = true;
        }
        payload.port = port;
        payload.extra_ports = cleanedExtra;
        payload.bind_loopback = server.game === 'velocity' ? false : bindLoopback;
        payload.memory_mb = memory;
        payload.memory_overhead_mb = memoryOverheadMB;
        payload.cpu_limit = cpu;
        payload.max_backups = maxBackups;
        payload.java_version = javaVersion;
        payload.extra_args = extraArgs;
        payload.restart_policy = restartPolicy;
      }
      const updated = await api.updateServer(routeId, payload);
      onUpdated(updated);
      if (containerChanged && server.status !== 'offline') {
        notify('Settings saved. Restart the server to apply container changes.');
      } else {
        notify('Settings saved');
      }
    } catch (err: any) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  };

  const handleReinstall = async (e: React.FormEvent) => {
    e.preventDefault();
    if (server.id !== routeId) return;
    setReinstalling(true);
    setReinstallError('');
    try {
      const updated = await api.reinstallServer(routeId, {
        wipe_files: reinstallWipe,
        start_now: reinstallStart,
      });
      onUpdated(updated);
      setReinstallOpen(false);
      notify('Server reinstall queued');
    } catch (err: any) {
      setReinstallError(err.message || 'Reinstall failed');
    } finally {
      setReinstalling(false);
    }
  };

  return (
    <div className="space-y-6">
      <form noValidate onSubmit={handleSave} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
        <h3 className="text-sm font-semibold text-white">Resources & Startup</h3>

        {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}

        {isAdmin && (
          <div className="rounded-xl bg-[#222226] border border-white/[0.08] p-3.5 space-y-1.5 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2 text-neutral-300">
                {hostMemoryMB > 0 || hostCPUs > 0 ? (
                  <>
                    <span className="font-medium text-white">
                      Host Detected: {hostMemoryMB > 0 ? `${formatMB(hostMemoryMB)} RAM` : 'RAM unknown'} · {hostCPUs > 0 ? `${hostCPUs} CPU cores` : 'CPUs unknown'}
                    </span>
                    {otherAllocatedMemoryMB > 0 && (
                      <span className="text-neutral-400">· Other servers: {formatMB(otherAllocatedMemoryMB)}</span>
                    )}
                  </>
                ) : (
                  <span className="text-neutral-400">Docker offline — host RAM/CPU limits could not be detected.</span>
                )}
              </div>
              {differsFromRec && (
                <button
                  type="button"
                  onClick={() => {
                    applyMemory(clampedRecommended.memoryMB);
                    applyCpu(clampedRecommended.cpuCores);
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-blue-500/15 hover:bg-blue-500/25 border border-blue-500/35 text-blue-300 text-[11px] font-medium transition"
                >
                  <Sparkles className="w-3 h-3" /> Use Recommended
                </button>
              )}
            </div>
            <div className="text-[11px] text-neutral-400">
              Recommended for <span className="text-neutral-200 font-medium">{gameMeta?.short_name || server.game}</span>
              {server.variant ? <span className="capitalize"> ({server.variant})</span> : ''}:{' '}
              <span className="text-white font-medium">
                {formatMB(clampedRecommended.memoryMB)} RAM · {clampedRecommended.cpuCores} {clampedRecommended.cpuCores === 1 ? 'core' : 'cores'}
              </span>
              {rawRecommended.note && <span className="text-neutral-500"> — {rawRecommended.note}</span>}
            </div>
          </div>
        )}

        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Name</label>
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Port ({server.protocol === 'both' ? 'TCP + UDP' : server.protocol.toUpperCase()})</label>
            <input
              type="number"
              min={1}
              max={65535}
              disabled={!isAdmin}
              value={portInput}
              onChange={(e) => {
                const raw = e.target.value;
                setPortInput(raw);
                if (raw.trim() === '') return;
                const parsed = parseInt(raw, 10);
                if (Number.isFinite(parsed) && parsed > 0) {
                  setPort(Math.min(65535, parsed));
                }
              }}
              onBlur={() => {
                const raw = portInput.trim();
                if (raw === '') {
                  setPortInput(String(port));
                  return;
                }
                const parsed = parseInt(raw, 10);
                if (!Number.isFinite(parsed) || parsed <= 0) {
                  setPortInput(String(port));
                  return;
                }
                const clamped = Math.max(1, Math.min(65535, parsed));
                setPort(clamped);
                setPortInput(String(clamped));
              }}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            />
            {server.game === 'minecraft-bedrock' && server.protocol === 'udp' && isAdmin && (
              <div className="mt-2 space-y-1 text-xs text-neutral-400">
                {server.status === 'offline' ? (
                  <label className="flex items-center gap-2 text-neutral-200">
                    <input type="checkbox" checked={enableNetherNet} onChange={(e) => setEnableNetherNet(e.target.checked)} />
                    Enable NetherNet (TCP + UDP) on next start
                  </label>
                ) : <p>Stop the server to enable NetherNet.</p>}
                <p>Release any existing TCP relay on this host port before switching. Keep external forwarding for both protocols.</p>
              </div>
            )}
          </div>
          <div>
            <div className="flex items-center justify-between gap-1 mb-1.5">
              <label className="text-xs font-medium text-neutral-300">Memory (MB)</label>
              <span className="text-[10px] text-blue-300">Rec: {formatMB(clampedRecommended.memoryMB)}</span>
            </div>
            <input
              type="number"
              min={512}
              step="any"
              disabled={!isAdmin}
              value={memoryInput}
              onChange={(e) => {
                const raw = e.target.value;
                setMemoryInput(raw);
                if (raw.trim() === '') return;
                const parsed = parseInt(raw, 10);
                if (Number.isFinite(parsed) && parsed > 0) {
                  setMemoryMB(parsed);
                }
              }}
              onBlur={() => {
                const raw = memoryInput.trim();
                if (raw === '') {
                  setMemoryInput(String(memoryMB));
                  return;
                }
                const parsed = parseInt(raw, 10);
                if (!Number.isFinite(parsed) || parsed <= 0) {
                  setMemoryInput(String(memoryMB));
                  return;
                }
                applyMemory(Math.max(512, parsed));
              }}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            />
            {isAdmin && hostMemoryMB >= 512 && (
              <input
                type="range"
                min={512}
                max={Math.max(512, Math.floor(hostMemoryMB / 256) * 256)}
                step={256}
                value={Math.min(memoryMB, Math.max(512, Math.floor(hostMemoryMB / 256) * 256))}
                onChange={(e) => applyMemory(parseInt(e.target.value, 10))}
                className="w-full mt-2 accent-blue-500 cursor-pointer"
              />
            )}
            {isAdmin && (
              <div className="flex flex-wrap gap-1.5 mt-1.5">
                {memPresets.map((m) => (
                  <button
                    key={m}
                    type="button"
                    onClick={() => applyMemory(m)}
                    className={`px-2 py-0.5 rounded text-[11px] border inline-flex items-center gap-1 ${
                      memoryMB === m
                        ? 'bg-blue-500/15 border-blue-500 text-blue-400'
                        : 'bg-[#222226] border-white/[0.06] text-neutral-400 hover:text-neutral-200'
                    }`}
                  >
                    {formatMB(m)}
                    {m === clampedRecommended.memoryMB && (
                      <span className="text-[9px] text-blue-300 font-semibold">Rec</span>
                    )}
                  </button>
                ))}
              </div>
            )}
          </div>
          <div>
            <div className="flex items-center justify-between gap-1 mb-1.5">
              <label className="text-xs font-medium text-neutral-300">CPU Cores</label>
              <span className="text-[10px] text-blue-300">Rec: {clampedRecommended.cpuCores}c</span>
            </div>
            <input
              type="number"
              min={0.5}
              step="any"
              disabled={!isAdmin}
              value={cpuInput}
              onChange={(e) => {
                const raw = e.target.value;
                setCpuInput(raw);
                if (raw.trim() === '') return;
                const parsed = parseFloat(raw);
                if (Number.isFinite(parsed) && parsed > 0) {
                  setCpuLimit(parsed);
                }
              }}
              onBlur={() => {
                const raw = cpuInput.trim();
                if (raw === '') {
                  setCpuInput(String(cpuLimit));
                  return;
                }
                const parsed = parseFloat(raw);
                if (!Number.isFinite(parsed) || parsed <= 0) {
                  setCpuInput(String(cpuLimit));
                  return;
                }
                applyCpu(Math.max(0.5, parsed));
              }}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            />
            {isAdmin && hostCPUs >= 1 && (
              <input
                type="range"
                min={0.5}
                max={hostCPUs}
                step={0.5}
                value={Math.min(cpuLimit, hostCPUs)}
                onChange={(e) => applyCpu(parseFloat(e.target.value))}
                className="w-full mt-2 accent-blue-500 cursor-pointer"
              />
            )}
            {isAdmin && (
              <div className="flex flex-wrap gap-1.5 mt-1.5">
                {cpuPresets.map((c) => (
                  <button
                    key={c}
                    type="button"
                    onClick={() => applyCpu(c)}
                    className={`px-2 py-0.5 rounded text-[11px] border inline-flex items-center gap-1 ${
                      cpuLimit === c
                        ? 'bg-blue-500/15 border-blue-500 text-blue-400'
                        : 'bg-[#222226] border-white/[0.06] text-neutral-400 hover:text-neutral-200'
                    }`}
                  >
                    {c}c
                    {c === clampedRecommended.cpuCores && (
                      <span className="text-[9px] text-blue-300 font-semibold">Rec</span>
                    )}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Max Backups (0 = unlimited)</label>
            <input
              type="number"
              min={0}
              max={1000}
              disabled={!isAdmin}
              value={maxBackupsInput}
              onChange={(e) => {
                const raw = e.target.value;
                setMaxBackupsInput(raw);
                if (raw.trim() === '') return;
                const parsed = parseInt(raw, 10);
                if (Number.isFinite(parsed) && parsed >= 0) {
                  setMaxBackups(Math.min(1000, parsed));
                }
              }}
              onBlur={() => {
                const raw = maxBackupsInput.trim();
                if (raw === '') {
                  setMaxBackupsInput(String(maxBackups));
                  return;
                }
                const parsed = parseInt(raw, 10);
                if (!Number.isFinite(parsed) || parsed < 0) {
                  setMaxBackupsInput(String(maxBackups));
                  return;
                }
                const clamped = Math.max(0, Math.min(1000, parsed));
                setMaxBackups(clamped);
                setMaxBackupsInput(String(clamped));
              }}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            />
          </div>

          {gameMeta?.supports_java && (
            <>
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Java Version</label>
                <select
                  disabled={!isAdmin || (!!server.geyser_port && server.game !== 'velocity')}
                  value={javaVersion}
                  onChange={(e) => setJavaVersion(e.target.value)}
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
                >
                  <option value="">Automatic</option>
                  <option value="25">Java 25</option>
                  <option value="21">Java 21</option>
                  <option value="17">Java 17</option>
                  <option value="11">Java 11</option>
                  <option value="8">Java 8</option>
                </select>
              </div>
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">JVM Flags</label>
                <input
                  disabled={!isAdmin}
                  value={extraArgs}
                  onChange={(e) => setExtraArgs(e.target.value)}
                  placeholder="Optional"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 font-mono text-xs text-white placeholder:text-neutral-500 disabled:opacity-50 focus:outline-none focus:border-blue-500"
                />
              </div>
            </>
          )}

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">
              Container Memory Overhead (MiB, 0 = auto)
            </label>
            <input
              type="number"
              min={0}
              max={8192}
              disabled={!isAdmin}
              value={memoryOverheadInput}
              onChange={(e) => {
                const raw = e.target.value;
                setMemoryOverheadInput(raw);
                if (raw.trim() === '') return;
                const parsed = parseInt(raw, 10);
                if (Number.isFinite(parsed) && parsed >= 0) {
                  setMemoryOverheadMB(parsed === 0 ? 0 : Math.min(8192, Math.max(256, parsed)));
                }
              }}
              onBlur={() => {
                const raw = memoryOverheadInput.trim();
                if (raw === '') {
                  setMemoryOverheadInput(String(memoryOverheadMB));
                  return;
                }
                const parsed = parseInt(raw, 10);
                if (!Number.isFinite(parsed) || parsed <= 0) {
                  setMemoryOverheadMB(0);
                  setMemoryOverheadInput('0');
                  return;
                }
                const clamped = Math.min(8192, Math.max(256, parsed));
                setMemoryOverheadMB(clamped);
                setMemoryOverheadInput(String(clamped));
              }}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            />
            <p className="text-[11px] text-neutral-500 mt-1">
              Extra container memory above the JVM heap. 0 uses the default of 256 MiB; new Fabric and Forge servers start at 1024 MiB.
            </p>
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Crash Restart Policy</label>
            <select
              disabled={!isAdmin}
              value={restartPolicy}
              onChange={(e) => setRestartPolicy(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
            >
              <option value="">None (manual / Auto-Start only)</option>
              <option value="on-failure">On failure (up to 5 retries)</option>
              <option value="unless-stopped">Unless stopped</option>
            </select>
          </div>
        </div>

        <div className="space-y-2 pt-2 border-t border-white/[0.06]">
          <div className="flex items-center justify-between">
            <label className="text-xs font-medium text-neutral-300">Extra Ports</label>
            {isAdmin && (
              <button
                type="button"
                onClick={() => setExtraPorts((p) => [...p, { port: 0, protocol: 'tcp', label: '' }])}
                className="inline-flex items-center gap-1 text-xs text-blue-400 hover:underline"
              >
                <Plus className="w-3 h-3" /> Add Port
              </button>
            )}
          </div>
          {extraPorts.length === 0 ? (
            <div className="text-xs text-neutral-500">No extra ports configured.</div>
          ) : (
            extraPorts.map((ep, idx) => (
              <div key={idx} className="grid grid-cols-12 gap-2 items-center">
                <input
                  type="number"
                  disabled={!isAdmin || ep.port === server.geyser_port}
                  value={ep.port || ''}
                  onChange={(e) =>
                    setExtraPorts((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, port: parseInt(e.target.value || '0', 10) } : x)),
                    )
                  }
                  placeholder="Port"
                  className="col-span-6 sm:col-span-4 bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
                />
                <select
                  disabled={!isAdmin || ep.port === server.geyser_port}
                  value={ep.protocol}
                  onChange={(e) =>
                    setExtraPorts((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, protocol: e.target.value as PortAllocation['protocol'] } : x)),
                    )
                  }
                  className="col-span-6 sm:col-span-3 bg-[#222226] border border-white/[0.1] rounded-xl px-2.5 py-2 text-xs text-white disabled:opacity-50 focus:outline-none focus:border-blue-500"
                >
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                  <option value="both">Both</option>
                </select>
                <input
                  disabled={!isAdmin}
                  value={ep.label || ''}
                  onChange={(e) =>
                    setExtraPorts((prev) => prev.map((x, i) => (i === idx ? { ...x, label: e.target.value } : x)))
                  }
                  placeholder="Label"
                  className={`${isAdmin ? 'col-span-10 sm:col-span-4' : 'col-span-12 sm:col-span-5'} bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white disabled:opacity-50 focus:outline-none focus:border-blue-500`}
                />
                {isAdmin && ep.port !== server.geyser_port && (
                  <button
                    type="button"
                    onClick={() => setExtraPorts((prev) => prev.filter((_, i) => i !== idx))}
                    className="col-span-2 sm:col-span-1 p-2 text-neutral-500 hover:text-red-400 flex justify-center"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                )}
              </div>
            ))
          )}
        </div>

        <div className="space-y-2.5 pt-1">
          <label className="flex items-center gap-2.5 text-xs text-neutral-200 cursor-pointer">
            <input type="checkbox" checked={autoStart} onChange={(e) => setAutoStart(e.target.checked)} className="accent-blue-500" />
            Auto-start on boot
          </label>
          {server.game !== 'velocity' && (
            <label className="flex items-center gap-2.5 text-xs text-neutral-200 cursor-pointer">
              <input
                type="checkbox"
                disabled={!isAdmin}
                checked={bindLoopback}
                onChange={(e) => setBindLoopback(e.target.checked)}
                className="accent-blue-500"
              />
              <span>
                Bind port to <code className="font-mono text-neutral-300">127.0.0.1</code> only (recommended for Velocity backends)
              </span>
            </label>
          )}
        </div>

        {isAdmin && resourceWarnings.length > 0 && (
          <div className="space-y-2">
            {resourceWarnings.map((w, idx) => (
              <div
                key={idx}
                className={`px-3.5 py-2.5 rounded-xl border text-xs flex items-start gap-2.5 ${
                  w.level === 'danger'
                    ? 'bg-red-500/10 border-red-500/30 text-red-200'
                    : 'bg-amber-500/10 border-amber-500/30 text-amber-200'
                }`}
              >
                <AlertTriangle
                  className={`w-4 h-4 shrink-0 mt-0.5 ${w.level === 'danger' ? 'text-red-400' : 'text-amber-400'}`}
                />
                <span>{w.message}</span>
              </div>
            ))}
          </div>
        )}

        <div className="pt-2">
          <button
            type="submit"
            disabled={saving}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
          >
            <Save className="w-3.5 h-3.5" /> {saving ? 'Saving...' : 'Save'}
          </button>
        </div>
      </form>

      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 flex flex-wrap items-center justify-between gap-4">
        <div>
          <h4 className="text-sm font-semibold text-white">Reinstall Server</h4>
          <p className="text-xs text-neutral-400 mt-0.5">Re-downloads server binaries and recreates the container.</p>
        </div>
        <button
          type="button"
          onClick={() => {
            setReinstallWipe(false);
            setReinstallStart(true);
            setReinstallError('');
            setReinstallOpen(true);
          }}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] text-neutral-200 border border-white/[0.1] font-semibold text-xs transition"
        >
          <RotateCcw className="w-3.5 h-3.5" /> Reinstall
        </button>
      </div>

      {canDelete && (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 flex flex-wrap items-center justify-between gap-4">
          <div>
            <h4 className="text-sm font-semibold text-white">Delete Server</h4>
            <p className="text-xs text-neutral-400 mt-0.5">Permanently removes this server, files, and backups.</p>
          </div>
          <button
            type="button"
            onClick={() => setDeleteOpen(true)}
            className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-red-600 text-neutral-200 hover:text-white border border-white/[0.1] font-semibold text-xs transition"
          >
            Delete Server
          </button>
        </div>
      )}

      <Modal open={reinstallOpen} onClose={() => setReinstallOpen(false)} title="Reinstall Server" maxWidth="max-w-md">
        <form onSubmit={handleReinstall} className="space-y-4">
          {reinstallError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">
              {reinstallError}
            </div>
          )}
          <p className="text-xs text-neutral-300 leading-relaxed">
            This stops the server if running and triggers a fresh binary installation.
          </p>
          {canDelete && (
            <label className="flex items-center gap-2.5 p-3 rounded-xl bg-[#222226] border border-white/[0.08] cursor-pointer text-xs text-neutral-200">
              <input
                type="checkbox"
                checked={reinstallWipe}
                onChange={(e) => setReinstallWipe(e.target.checked)}
                className="accent-blue-500"
              />
              <span>Wipe all server files first (irreversible)</span>
            </label>
          )}
          <label className="flex items-center gap-2.5 p-3 rounded-xl bg-[#222226] border border-white/[0.08] cursor-pointer text-xs text-neutral-200">
            <input
              type="checkbox"
              checked={reinstallStart}
              onChange={(e) => setReinstallStart(e.target.checked)}
              className="accent-blue-500"
            />
            <span>Start server after reinstall</span>
          </label>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setReinstallOpen(false)}
              className="px-4 py-2 rounded-xl bg-[#222226] text-neutral-300 text-xs border border-white/[0.08]"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={reinstalling}
              className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-xs"
            >
              {reinstalling ? 'Working...' : 'Reinstall'}
            </button>
          </div>
        </form>
      </Modal>

      <ConfirmModal
        open={deleteOpen}
        onClose={() => setDeleteOpen(false)}
        title="Delete Server"
        message={`This will permanently delete "${server.name}", its container, files, and backups.`}
        confirmLabel="Delete Server"
        confirmText={server.name}
        danger
        onConfirm={async () => {
          if (server.id !== routeId) return;
          await api.deleteServer(routeId);
          notify('Server deleted');
          onDeleted();
        }}
      />
    </div>
  );
}
