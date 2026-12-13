import React, { useCallback, useEffect, useId, useRef, useState } from 'react';
import { api } from '../../api';
import type { ProxyNetworkInfo, ProxyRoute, Server, User } from '../../types';
import { ConfirmModal, StatusBadge } from '../ui';
import {
  ArrowDown,
  ArrowUp,
  Check,
  Edit3,
  Globe,
  KeyRound,
  Link2,
  Loader2,
  Network,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Server as ServerIcon,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react';

function parseDomainInput(raw: string): string[] {
  return raw
    .split(/[,\s]+/)
    .map((d) => d.trim().toLowerCase())
    .filter(Boolean);
}

export function ProxyNetworkTab({
  server,
  user,
  onUpdated,
  notify,
}: {
  server: Server;
  user: User;
  onUpdated: (s: Server) => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const isAdmin = user.role === 'admin';
  const [info, setInfo] = useState<ProxyNetworkInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  // Add route form state
  const [mode, setMode] = useState<'local' | 'external'>('local');
  const [routeName, setRouteName] = useState('');
  const [backendId, setBackendId] = useState('');
  const [targetAddress, setTargetAddress] = useState('');
  const [domainsInput, setDomainsInput] = useState('');
  const [isDefault, setIsDefault] = useState(false);
  const [bindLoopback, setBindLoopback] = useState(true);
  const [submitting, setSubmitting] = useState(false);

  // Inline edit & delete confirmation state
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editName, setEditName] = useState('');
  const [editTarget, setEditTarget] = useState('');
  const [editDomains, setEditDomains] = useState('');
  const [editDefault, setEditDefault] = useState(false);
  const [savingEdit, setSavingEdit] = useState(false);
  const [confirmDeleteRoute, setConfirmDeleteRoute] = useState<ProxyRoute | null>(null);

  // Geyser / Floodgate actions
  const [enablingGeyser, setEnablingGeyser] = useState(false);
  const [syncingKey, setSyncingKey] = useState(false);

  const reqIdRef = useRef(0);
  const formId = useId();
  const [powerBusy, setPowerBusy] = useState<string | null>(null);
  const [reordering, setReordering] = useState(false);

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setError('');
    try {
      const data = await api.getProxyNetwork(server.id);
      if (reqId !== reqIdRef.current) return;
      setInfo(data);
      setBackendId((prev) => {
        if (prev && data.eligible_backends.some((b) => b.id === prev)) return prev;
        return data.eligible_backends[0]?.id || '';
      });
    } catch (e: any) {
      if (reqId !== reqIdRef.current) return;
      setError(e?.message || 'Failed to load proxy network');
    } finally {
      if (reqId === reqIdRef.current) {
        setLoading(false);
      }
    }
  }, [server.id]);

  // Restart reminders are stored by the panel, so refresh both the network view
  // and this server's header after any change.
  const refreshAll = useCallback(async () => {
    await load();
    try {
      onUpdated(await api.getServer(server.id));
    } catch {
      // The network view already shows the reminder; the header catches up on its next refresh.
    }
  }, [load, onUpdated, server.id]);

  useEffect(() => {
    setInfo(null);
    setLoading(true);
    setError('');
    setRouteName('');
    setBackendId('');
    setTargetAddress('');
    setDomainsInput('');
    setIsDefault(false);
    setBindLoopback(true);
    setEditingId(null);
    setConfirmDeleteRoute(null);
    void load();
  }, [load, server.id]);

  const handleAddRoute = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!isAdmin) return;
    setSubmitting(true);
    setError('');
    try {
      await api.addProxyRoute(server.id, {
        name: routeName.trim().toLowerCase(),
        backend_server_id: mode === 'local' ? backendId : undefined,
        target_address: mode === 'external' ? targetAddress.trim() : undefined,
        domains: parseDomainInput(domainsInput),
        is_default: isDefault,
        bind_loopback: mode === 'local' ? bindLoopback : undefined,
      });
      setRouteName('');
      setTargetAddress('');
      setDomainsInput('');
      setIsDefault(false);
      notify('Proxy route added. Restart the proxy and newly linked backend to apply.');
      await refreshAll();
    } catch (err: any) {
      setError(err?.message || 'Failed to add proxy route');
    } finally {
      setSubmitting(false);
    }
  };

  const startEdit = (route: ProxyRoute) => {
    setEditingId(route.id);
    setEditName(route.name);
    setEditTarget(route.target_address || '');
    setEditDomains((route.domains || []).join(', '));
    setEditDefault(route.is_default);
  };

  const handleSaveEdit = async (route: ProxyRoute) => {
    setSavingEdit(true);
    setError('');
    try {
      await api.updateProxyRoute(server.id, route.id, {
        name: editName.trim().toLowerCase(),
        target_address: route.backend_server_id ? undefined : editTarget.trim(),
        domains: parseDomainInput(editDomains),
        is_default: editDefault,
      });
      setEditingId(null);
      notify('Route updated. Restart the proxy to apply changes.');
      await refreshAll();
    } catch (err: any) {
      setError(err?.message || 'Failed to update route');
    } finally {
      setSavingEdit(false);
    }
  };

  const handleDeleteRoute = async () => {
    if (!confirmDeleteRoute) return;
    const route = confirmDeleteRoute;
    await api.deleteProxyRoute(server.id, route.id);
    setConfirmDeleteRoute(null);
    notify(`Removed route "${route.name}".`);
    await refreshAll();
  };

  const handleEnableGeyser = async () => {
    setEnablingGeyser(true);
    setError('');
    try {
      const updated = await api.enableCrossplay(server.id, true);
      onUpdated(updated);
      notify(`Bedrock cross-play enabled on port ${updated.geyser_port}. Restart the proxy and Paper backends.`);
      await load();
    } catch (err: any) {
      setError(err?.message || 'Failed to enable Geyser on proxy');
    } finally {
      setEnablingGeyser(false);
    }
  };

  const handleSyncFloodgate = async () => {
    setSyncingKey(true);
    setError('');
    try {
      const res = await api.syncProxyFloodgate(server.id);
      if (res.missing_key) {
        notify('Floodgate key.pem has not been generated yet. Start the Velocity proxy once, then sync again.', true);
      } else if (res.synced.length === 0) {
        notify('No linked Paper or Purpur backends found to sync.');
      } else {
        notify(`Synced Floodgate key to: ${res.synced.join(', ')}`);
      }
      await refreshAll();
    } catch (err: any) {
      setError(err?.message || 'Failed to sync Floodgate key');
    } finally {
      setSyncingKey(false);
    }
  };

  const handlePower = async (id: string, name: string, action: 'start' | 'restart') => {
    setPowerBusy(id);
    setError('');
    try {
      await api.power(id, action);
      notify(action === 'start' ? `Starting ${name}.` : `Restarting ${name}.`);
      await refreshAll();
    } catch (err: any) {
      setError(err?.message || `Failed to ${action} ${name}`);
    } finally {
      setPowerBusy(null);
    }
  };

  const moveRoute = async (index: number, delta: -1 | 1) => {
    const current = info?.routes || [];
    const target = index + delta;
    if (target < 0 || target >= current.length) return;
    const ids = current.map((r) => r.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    setReordering(true);
    setError('');
    try {
      await api.reorderProxyRoutes(server.id, ids);
      await refreshAll();
    } catch (err: any) {
      setError(err?.message || 'Failed to reorder routes');
    } finally {
      setReordering(false);
    }
  };

  if (loading) {
    return <div className="p-8 text-center text-xs text-neutral-400">Loading proxy network...</div>;
  }

  const routes = info?.routes || [];
  const eligible = info?.eligible_backends || [];
  const geyserPort = server.geyser_port || info?.geyser_port || 0;
  const pendingRestarts: { key: string; name: string; reason: string; status?: string; canPower: boolean }[] = [];
  if (info?.restart_reason) {
    pendingRestarts.push({
      key: server.id,
      name: `${server.name} (this proxy)`,
      reason: info.restart_reason,
      status: server.status,
      canPower: (server.permissions || []).includes('power'),
    });
  }
  for (const r of routes) {
    if (r.backend_server_id && r.backend_restart_reason) {
      pendingRestarts.push({
        key: r.backend_server_id,
        name: r.backend_name || r.backend_server_id,
        reason: r.backend_restart_reason,
        status: r.backend_status,
        canPower: isAdmin,
      });
    }
  }
  const powerActionFor = (status?: string): 'start' | 'restart' | null => {
    if (status === 'running' || status === 'starting') return 'restart';
    if (!status || status === 'offline' || status === 'error') return 'start';
    return null;
  };

  return (
    <div className="space-y-6">
      {error && (
        <div role="alert" className="p-3.5 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">
          {error}
        </div>
      )}

      {pendingRestarts.length > 0 && (
        <div role="status" className="p-3.5 rounded-xl bg-amber-500/10 border border-amber-500/30 text-amber-100 text-xs space-y-2">
          <div className="font-semibold text-amber-200">Restart needed to apply proxy changes</div>
          <ul className="space-y-1.5">
            {pendingRestarts.map((p) => {
              const action = powerActionFor(p.status);
              const busy = powerBusy === p.key;
              return (
                <li key={p.key} className="flex flex-wrap items-center justify-between gap-2">
                  <span>
                    <span className="font-medium text-white">{p.name}</span>
                    <span className="text-amber-200/80"> — {p.reason}</span>
                  </span>
                  {p.canPower && action && (
                    <button
                      type="button"
                      disabled={busy || powerBusy !== null}
                      onClick={() => void handlePower(p.key, p.name.replace(' (this proxy)', ''), action)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-500/40 text-amber-100 disabled:opacity-50"
                    >
                      {busy ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : action === 'start' ? (
                        <Play className="w-3 h-3" />
                      ) : (
                        <RotateCw className="w-3 h-3" />
                      )}
                      {action === 'start' ? 'Start' : 'Restart'}
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
          <div className="text-amber-200/70">
            Servers that are offline pick up the change the next time they start.
          </div>
        </div>
      )}

      {!isAdmin && (
        <div className="p-3 rounded-xl bg-[#18181b] border border-white/[0.08] text-xs text-neutral-400">
          Read-only view — only administrators can add, edit, or remove proxy routes or sync Floodgate keys.
        </div>
      )}

      {/* Security & Network Isolation Summary */}
      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 flex flex-wrap items-start justify-between gap-4">
        <div className="flex items-start gap-3">
          <div className="w-9 h-9 rounded-xl bg-blue-500/15 border border-blue-500/30 flex items-center justify-center shrink-0">
            <ShieldCheck className="w-4 h-4 text-blue-400" />
          </div>
          <div className="space-y-1 text-xs">
            <div className="font-semibold text-white">Private Proxy Bridge &amp; Modern Forwarding</div>
            <p className="text-neutral-400 max-w-2xl">
              Each linked Outpost backend gets its own private Docker network shared only with this proxy, so
              backends cannot reach each other. Backends run with{' '}
              <code className="font-mono text-neutral-200">online-mode=false</code> and bind to{' '}
              <code className="font-mono text-neutral-200">127.0.0.1</code> by default. Never port-forward backend ports externally.
            </p>
            <p className="text-amber-200/90 max-w-2xl">
              All backends share one forwarding secret, and anyone with file access to a backend can read it. Only give
              file access on backends to people you would trust with the whole network.
            </p>
          </div>
        </div>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
        >
          <RefreshCw className="w-3.5 h-3.5" /> Refresh
        </button>
      </div>

      {/* Configured Routes */}
      <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
        <div className="flex items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-white">Backend Servers &amp; Forced Hosts</h3>
            <p className="text-xs text-neutral-400 mt-0.5">
              Route <code className="font-mono text-neutral-300">/server &lt;name&gt;</code> and custom hostnames to local Outpost servers or external hosts.
            </p>
          </div>
        </div>

        {routes.length === 0 ? (
          <div className="rounded-xl bg-[#222226] border border-white/[0.06] p-5 text-center text-xs text-neutral-400">
            No backend routes configured yet. Add your Lobby, SMP, or modded servers below.
          </div>
        ) : (
          <div className="space-y-2.5">
            {routes.map((r, index) => {
              const isEditing = editingId === r.id;
              return (
                <div
                  key={r.id}
                  className="rounded-xl bg-[#222226] border border-white/[0.08] p-3.5 space-y-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-2 min-w-0">
                      <span className="font-mono text-sm font-semibold text-white">{r.name}</span>
                      {r.is_default && (
                        <span className="text-[10px] px-2 py-0.5 rounded-full bg-blue-500/20 border border-blue-500/40 text-blue-300 font-medium">
                          Default / Try
                        </span>
                      )}
                      {r.backend_server_id ? (
                        <span className="inline-flex items-center gap-1.5 text-xs text-neutral-300 bg-[#18181b] border border-white/[0.06] px-2.5 py-0.5 rounded-lg">
                          <ServerIcon className="w-3 h-3 text-neutral-400" />
                          <span>{r.backend_name || r.backend_server_id}</span>
                          {r.backend_variant && (
                            <span className="text-neutral-500 capitalize">({r.backend_variant} {r.backend_version})</span>
                          )}
                          {r.bind_loopback && (
                            <span className="text-[10px] font-mono text-emerald-300">127.0.0.1</span>
                          )}
                        </span>
                      ) : (
                        <span className="inline-flex items-center gap-1.5 text-xs font-mono text-neutral-300 bg-[#18181b] border border-white/[0.06] px-2.5 py-0.5 rounded-lg">
                          <Globe className="w-3 h-3 text-neutral-400" />
                          {r.target_address}
                        </span>
                      )}
                      {r.backend_status && <StatusBadge status={r.backend_status} />}
                      {r.backend_restart_reason && (
                        <span
                          title={r.backend_restart_reason}
                          className="text-[10px] px-2 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/35 text-amber-200 font-medium"
                        >
                          Restart needed
                        </span>
                      )}
                    </div>

                    {isAdmin && !isEditing && (
                      <div className="flex items-center gap-1.5">
                        {routes.length > 1 && (
                          <>
                            <button
                              type="button"
                              aria-label={`Move route ${r.name} up`}
                              title="Move up"
                              disabled={reordering || index === 0}
                              onClick={() => void moveRoute(index, -1)}
                              className="p-1.5 rounded-lg bg-[#18181b] hover:bg-white/[0.06] border border-white/[0.08] text-neutral-300 disabled:opacity-30"
                            >
                              <ArrowUp className="w-3 h-3" />
                            </button>
                            <button
                              type="button"
                              aria-label={`Move route ${r.name} down`}
                              title="Move down"
                              disabled={reordering || index === routes.length - 1}
                              onClick={() => void moveRoute(index, 1)}
                              className="p-1.5 rounded-lg bg-[#18181b] hover:bg-white/[0.06] border border-white/[0.08] text-neutral-300 disabled:opacity-30"
                            >
                              <ArrowDown className="w-3 h-3" />
                            </button>
                          </>
                        )}
                        <button
                          type="button"
                          onClick={() => startEdit(r)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[#18181b] hover:bg-white/[0.06] border border-white/[0.08] text-xs text-neutral-200"
                        >
                          <Edit3 className="w-3 h-3" /> Edit
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmDeleteRoute(r)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[#18181b] hover:bg-red-500/15 border border-white/[0.08] hover:border-red-500/30 text-xs text-neutral-300 hover:text-red-300"
                        >
                          <Trash2 className="w-3 h-3" /> Remove
                        </button>
                      </div>
                    )}
                  </div>

                  {!isEditing ? (
                    <div className="flex flex-wrap items-center gap-1.5 text-xs">
                      <span className="text-neutral-500">Forced hosts:</span>
                      {r.domains && r.domains.length > 0 ? (
                        r.domains.map((dom) => (
                          <span
                            key={dom}
                            className="font-mono text-[11px] px-2 py-0.5 rounded bg-[#18181b] border border-white/[0.08] text-neutral-200"
                          >
                            {dom}
                          </span>
                        ))
                      ) : (
                        <span className="text-neutral-500">None (reachable via /server {r.name})</span>
                      )}
                    </div>
                  ) : (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-2 border-t border-white/[0.06]">
                      <div>
                        <label htmlFor={`${formId}-edit-name-${r.id}`} className="block text-[11px] text-neutral-400 mb-1">Route Name</label>
                        <input
                          id={`${formId}-edit-name-${r.id}`}
                          value={editName}
                          onChange={(e) => setEditName(e.target.value)}
                          className="w-full bg-[#18181b] border border-white/[0.1] rounded-lg px-3 py-1.5 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                      </div>
                      {!r.backend_server_id && (
                        <div>
                          <label htmlFor={`${formId}-edit-target-${r.id}`} className="block text-[11px] text-neutral-400 mb-1">Target Address (host:port)</label>
                          <input
                            id={`${formId}-edit-target-${r.id}`}
                            value={editTarget}
                            onChange={(e) => setEditTarget(e.target.value)}
                            className="w-full bg-[#18181b] border border-white/[0.1] rounded-lg px-3 py-1.5 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                          />
                        </div>
                      )}
                      <div className={!r.backend_server_id ? 'sm:col-span-2' : ''}>
                        <label htmlFor={`${formId}-edit-domains-${r.id}`} className="block text-[11px] text-neutral-400 mb-1">Forced-Host Domains (comma-separated)</label>
                        <input
                          id={`${formId}-edit-domains-${r.id}`}
                          value={editDomains}
                          onChange={(e) => setEditDomains(e.target.value)}
                          placeholder="smp.example.com"
                          className="w-full bg-[#18181b] border border-white/[0.1] rounded-lg px-3 py-1.5 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                      </div>
                      <div className="sm:col-span-2 flex flex-wrap items-center justify-between gap-3">
                        <label className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
                          <input
                            type="checkbox"
                            checked={editDefault}
                            onChange={(e) => setEditDefault(e.target.checked)}
                            className="accent-blue-500"
                          />
                          Default / Fallback server
                        </label>
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() => setEditingId(null)}
                            className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-[#18181b] border border-white/[0.08] text-xs text-neutral-300"
                          >
                            <X className="w-3 h-3" /> Cancel
                          </button>
                          <button
                            type="button"
                            disabled={savingEdit}
                            onClick={() => void handleSaveEdit(r)}
                            className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
                          >
                            {savingEdit ? <Loader2 className="w-3 h-3 animate-spin" /> : <Check className="w-3 h-3" />}
                            Save Route
                          </button>
                        </div>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Add Route Form */}
      {isAdmin && (
        <form onSubmit={handleAddRoute} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h3 className="text-sm font-semibold text-white">Add Backend Route</h3>
            <div className="inline-flex rounded-xl bg-[#222226] p-1 border border-white/[0.08] text-xs">
              <button
                type="button"
                onClick={() => setMode('local')}
                className={`px-3 py-1 rounded-lg transition ${
                  mode === 'local' ? 'bg-blue-500/20 text-blue-300 font-medium' : 'text-neutral-400 hover:text-white'
                }`}
              >
                Local Outpost Server
              </button>
              <button
                type="button"
                onClick={() => setMode('external')}
                className={`px-3 py-1 rounded-lg transition ${
                  mode === 'external' ? 'bg-blue-500/20 text-blue-300 font-medium' : 'text-neutral-400 hover:text-white'
                }`}
              >
                External Address
              </button>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label htmlFor={`${formId}-name`} className="block text-xs font-medium text-neutral-300 mb-1.5">Route Name (/server &lt;name&gt;)</label>
              <input
                id={`${formId}-name`}
                required
                value={routeName}
                onChange={(e) => setRouteName(e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, ''))}
                placeholder="lobby, smp, cobbleverse"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>

            {mode === 'local' ? (
              <div>
                <label htmlFor={`${formId}-backend`} className="block text-xs font-medium text-neutral-300 mb-1.5">Target Outpost Server</label>
                {eligible.length === 0 ? (
                  <div className="rounded-xl bg-[#222226] border border-white/[0.08] px-3.5 py-2 text-xs text-neutral-400">
                    No unlinked Paper, Purpur, or Fabric servers available.
                  </div>
                ) : (
                  <select
                    id={`${formId}-backend`}
                    value={backendId}
                    onChange={(e) => setBackendId(e.target.value)}
                    className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                  >
                    {eligible.map((b) => (
                      <option key={b.id} value={b.id}>
                        {b.name} ({b.variant} {b.version} · :{b.port})
                      </option>
                    ))}
                  </select>
                )}
              </div>
            ) : (
              <div>
                <label htmlFor={`${formId}-target`} className="block text-xs font-medium text-neutral-300 mb-1.5">External Target (host:port)</label>
                <input
                  id={`${formId}-target`}
                  required
                  value={targetAddress}
                  onChange={(e) => setTargetAddress(e.target.value)}
                  placeholder="192.0.2.10:25565"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                />
              </div>
            )}

            <div className="sm:col-span-2">
              <label htmlFor={`${formId}-domains`} className="block text-xs font-medium text-neutral-300 mb-1.5">Forced-Host Domains (comma-separated, optional)</label>
              <input
                id={`${formId}-domains`}
                value={domainsInput}
                onChange={(e) => setDomainsInput(e.target.value)}
                placeholder="play.example.com, smp.example.com"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-5 pt-1">
            <label className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
              <input
                type="checkbox"
                checked={isDefault}
                onChange={(e) => setIsDefault(e.target.checked)}
                className="accent-blue-500"
              />
              Set as default fallback server (Lobby)
            </label>
            {mode === 'local' && (
              <label className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
                <input
                  type="checkbox"
                  checked={bindLoopback}
                  onChange={(e) => setBindLoopback(e.target.checked)}
                  className="accent-blue-500"
                />
                Bind backend to 127.0.0.1 only (recommended)
              </label>
            )}
          </div>

          <div>
            <button
              type="submit"
              disabled={submitting || (mode === 'local' && !backendId)}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs"
            >
              {submitting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
              Add Route
            </button>
          </div>
        </form>
      )}

      {/* Bedrock Cross-Play & Floodgate Key Sync */}
      <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex items-start gap-3">
            <div className="w-8 h-8 rounded-xl bg-white/[0.06] border border-white/[0.08] flex items-center justify-center shrink-0">
              <Network className="w-4 h-4 text-neutral-200" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-white">Bedrock Cross-Play (Geyser-Velocity + Floodgate)</h3>
              <p className="text-xs text-neutral-400 mt-0.5">
                Terminate Bedrock connections once on Velocity and forward Floodgate auth to Paper/Purpur backends without changing backend{' '}
                <code className="font-mono text-neutral-300">online-mode=false</code>. When the proxy starts, Outpost copies its
                Floodgate key to linked backends automatically and flags any running backend that needs a restart.
              </p>
            </div>
          </div>
        </div>

        {geyserPort > 0 ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-[#222226] border border-white/[0.08] p-3.5 text-xs">
              <div className="space-y-1">
                <div className="text-white font-medium">
                  Geyser-Velocity active on port <code className="font-mono text-blue-300">{geyserPort}</code> (TCP + UDP)
                </div>
                <div className="text-neutral-400">
                  Floodgate key:{' '}
                  {info?.has_floodgate_key ? (
                    <span className="text-emerald-300 font-medium">Generated (plugins/floodgate/key.pem)</span>
                  ) : (
                    <span className="text-amber-300">Pending first proxy start</span>
                  )}
                </div>
              </div>
              {isAdmin && (
                <button
                  type="button"
                  disabled={syncingKey}
                  onClick={() => void handleSyncFloodgate()}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-xs"
                >
                  {syncingKey ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <KeyRound className="w-3.5 h-3.5" />}
                  Sync Key Now
                </button>
              )}
            </div>
          </div>
        ) : (
          isAdmin && (
            <div>
              <button
                type="button"
                disabled={enablingGeyser}
                onClick={() => void handleEnableGeyser()}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-xs"
              >
                {enablingGeyser ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Link2 className="w-3.5 h-3.5" />}
                Enable Geyser-Velocity on Proxy
              </button>
            </div>
          )
        )}
      </section>

      <ConfirmModal
        open={!!confirmDeleteRoute}
        title="Remove Proxy Route"
        message={
          confirmDeleteRoute?.backend_server_id
            ? `Remove route "${confirmDeleteRoute.name}"? This unlinks backend "${confirmDeleteRoute.backend_name || confirmDeleteRoute.backend_server_id}", restores online-mode=true, disables Velocity modern forwarding (and removes managed FabricProxy-Lite if Fabric), and removes it on next proxy restart.`
            : `Remove external proxy route "${confirmDeleteRoute?.name || ''}"? Restart Velocity to apply.`
        }
        confirmLabel="Remove Route"
        danger
        onClose={() => setConfirmDeleteRoute(null)}
        onConfirm={handleDeleteRoute}
      />
    </div>
  );
}
