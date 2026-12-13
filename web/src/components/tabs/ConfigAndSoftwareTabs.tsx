import React, { useEffect, useRef, useState } from 'react';
import { api } from '../../api';
import type { ConfigField, CrossplayPluginStatus, CrossplayPreview, GameMetadata, Server, VersionInfo } from '../../types';
import { isAllowlistedSoftwareVersion } from '../../utils/versions';
import { SoftwareIcon, softwareRecommendation } from '../GameIcons';
import { ArrowUpCircle, CheckCircle2, FileCode2, Loader2, RefreshCw, Save } from 'lucide-react';

export function ConfigTab({
  server,
  gameMeta,
  onOpenRawFile,
}: {
  server: Server;
  gameMeta?: GameMetadata;
  onOpenRawFile: (path: string) => void;
}) {
  const [schema, setSchema] = useState<ConfigField[]>([]);
  const [values, setValues] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [savedMsg, setSavedMsg] = useState('');
  const [error, setError] = useState('');

  const canWrite = server.permissions.includes('files.write');

  useEffect(() => {
    setLoading(true);
    api
      .getConfig(server.id)
      .then((res) => {
        setSchema(res.schema || []);
        setValues(res.values || {});
      })
      .catch((e) => setError(e.message))
      .finally(() => setLoading(false));
  }, [server.id]);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setSavedMsg('');
    setError('');
    try {
      const res = await api.updateConfig(server.id, values);
      setValues(res.values);
      setSavedMsg('Saved.');
      setTimeout(() => setSavedMsg(''), 3000);
    } catch (err: any) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return <div className="p-8 text-center text-xs text-neutral-400">Loading...</div>;
  }

  return (
    <form onSubmit={handleSave} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3 pb-4 border-b border-white/[0.08]">
        <div className="flex items-center gap-2.5">
          <h3 className="text-sm font-semibold text-white">Configuration</h3>
          <code className="font-mono text-xs text-neutral-400">{gameMeta?.config_file || 'server.properties'}</code>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => onOpenRawFile('/' + (gameMeta?.config_file || 'server.properties'))}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
          >
            <FileCode2 className="w-3.5 h-3.5" /> Raw File
          </button>
          {canWrite && (
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              <Save className="w-3.5 h-3.5" /> {saving ? 'Saving...' : 'Save'}
            </button>
          )}
        </div>
      </div>

      {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}
      {savedMsg && (
        <div className="p-3 rounded-xl bg-[#222226] border border-white/[0.12] text-white text-xs flex items-center gap-2">
          <CheckCircle2 className="w-4 h-4" /> {savedMsg}
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {schema.map((field) => {
          const val = values[field.key] ?? field.default;
          const isNumericBool = field.default === '1' || field.default === '0';
          return (
            <div key={field.key} className="bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-1 mb-2">
                <label className="text-xs font-medium text-neutral-200">{field.label}</label>
                <span className="font-mono text-[10px] text-neutral-500">{field.key}</span>
              </div>

              {field.type === 'bool' ? (
                <select
                  disabled={!canWrite}
                  value={val}
                  onChange={(e) => setValues((p) => ({ ...p, [field.key]: e.target.value }))}
                  className="w-full bg-[#111113] border border-white/[0.1] rounded-lg px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                >
                  <option value={isNumericBool ? '1' : 'true'}>Enabled</option>
                  <option value={isNumericBool ? '0' : 'false'}>Disabled</option>
                </select>
              ) : field.type === 'select' ? (
                <select
                  disabled={!canWrite}
                  value={val}
                  onChange={(e) => setValues((p) => ({ ...p, [field.key]: e.target.value }))}
                  className="w-full bg-[#111113] border border-white/[0.1] rounded-lg px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                >
                  {field.options?.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  disabled={!canWrite}
                  type={field.type === 'password' ? 'password' : field.type === 'number' ? 'number' : 'text'}
                  value={val}
                  onChange={(e) => setValues((p) => ({ ...p, [field.key]: e.target.value }))}
                  className="w-full bg-[#111113] border border-white/[0.1] rounded-lg px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                />
              )}
            </div>
          );
        })}
      </div>
    </form>
  );
}

export function SoftwareTab({
  server,
  gameMeta,
  onUpdated,
}: {
  server: Server;
  gameMeta?: GameMetadata;
  onUpdated: (s: Server) => void;
}) {
  const [variant, setVariant] = useState(server.variant);
  const [version, setVersion] = useState(server.version);
  const [versions, setVersions] = useState<VersionInfo[]>([]);
  const [loadingVers, setLoadingVers] = useState(false);
  const [checking, setChecking] = useState(false);
  const [applying, setApplying] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<{ installed: string; latest: string; available: boolean } | null>(null);
  const [msg, setMsg] = useState('');
  const [error, setError] = useState('');

  const canManage = server.permissions.includes('settings');
  const versReq = useRef(0);

  useEffect(() => {
    setVariant(server.variant);
    setVersion(server.version);
  }, [server.id, server.variant, server.version]);

  useEffect(() => {
    if (!gameMeta || server.geyser_port) return;
    const req = ++versReq.current;
    setLoadingVers(true);
    api
      .listVersions(server.game, variant)
      .then((res) => {
        if (req !== versReq.current) return;
        const list = res.versions || [];
        setVersions(list);
        setVersion((current) => (list.some((v) => v.version === current) ? current : list[0]?.version || ''));
      })
      .catch(() => {
        if (req !== versReq.current) return;
        setVersions([]);
        setVersion('');
      })
      .finally(() => {
        if (req === versReq.current) setLoadingVers(false);
      });
  }, [server.game, server.geyser_port, variant, gameMeta?.id]);

  const checkUpdates = async () => {
    setChecking(true);
    setError('');
    try {
      const res = await api.checkUpdate(server.id);
      setUpdateInfo({
        installed: res.installed_build,
        latest: res.latest_build,
        available: res.update_available,
      });
    } catch (e: any) {
      setError(e.message);
    } finally {
      setChecking(false);
    }
  };

  const applyUpdate = async () => {
    setApplying(true);
    setError('');
    try {
      const updated = await api.applyUpdate(server.id);
      onUpdated(updated);
      setMsg('Updated to latest build.');
      setUpdateInfo(null);
    } catch (e: any) {
      setError(e.message);
    } finally {
      setApplying(false);
    }
  };

  const versionChoices = versions.map((v) => v.version);
  const versionAllowed = isAllowlistedSoftwareVersion(version, versionChoices);

  const handleSwitch = async (e: React.FormEvent) => {
    e.preventDefault();
    if (loadingVers || switching || !versionAllowed) return;
    setSwitching(true);
    setError('');
    try {
      const updated = await api.switchSoftware(server.id, variant, version);
      onUpdated(updated);
      setMsg('Software updated. Restart to apply.');
    } catch (e: any) {
      setError(e.message);
    } finally {
      setSwitching(false);
    }
  };

  const toggleAutoUpdate = async () => {
    try {
      const updated = await api.updateServer(server.id, { auto_update: !server.auto_update });
      onUpdated(updated);
    } catch (e: any) {
      setError(e.message);
    }
  };

  return (
    <div className="space-y-5">
    <div className="grid grid-cols-1 xl:grid-cols-2 gap-5">
      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-semibold text-white">{server.geyser_port ? 'Cross-play updates' : 'Updates'}</h3>
          {canManage && (
            <button
              type="button"
              onClick={checkUpdates}
              disabled={checking}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${checking ? 'animate-spin' : ''}`} /> Check
            </button>
          )}
        </div>

        <div className="grid grid-cols-2 gap-3 text-xs">
          <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
            <div className="text-neutral-400">Software</div>
            <div className="font-semibold text-white capitalize mt-0.5">{server.variant} ({server.version})</div>
          </div>
          <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
            <div className="text-neutral-400">Build</div>
            <div className="font-mono text-neutral-200 mt-0.5 truncate">{server.installed_build || 'Pending'}</div>
          </div>
        </div>

        {updateInfo && (
          <div className="p-3.5 rounded-xl border border-white/[0.1] bg-[#222226] text-xs flex flex-wrap items-center justify-between gap-3">
            <div className="text-neutral-200">
              {updateInfo.available ? (
                <>
                  {updateInfo.installed ? 'Update available' : 'Build available'} <code className="font-mono text-blue-400">{updateInfo.latest}</code>
                </>
              ) : (
                <>Up to date ({updateInfo.latest || 'latest'})</>
              )}
            </div>
            {updateInfo.available && canManage && (
              <button
                type="button"
                disabled={applying}
                onClick={applyUpdate}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 text-neutral-950 font-semibold"
              >
                {applying ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <ArrowUpCircle className="w-3.5 h-3.5" />}
              {updateInfo.installed ? 'Update' : 'Install build'}
              </button>
            )}
          </div>
        )}

        <label className="flex items-center justify-between p-3.5 rounded-xl bg-[#222226] border border-white/[0.06] cursor-pointer">
          <span className="text-xs font-medium text-neutral-200">Automatic updates</span>
          <input
            type="checkbox"
            disabled={!canManage}
            checked={server.auto_update}
            onChange={toggleAutoUpdate}
            className="w-4 h-4 accent-blue-500"
          />
        </label>

        {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}
        {msg && <div className="p-3 rounded-xl bg-[#222226] border border-white/[0.12] text-white text-xs">{msg}</div>}
      </div>

      {server.geyser_port ? (
        <CrossplayPluginsPanel key={server.id} server={server} canManage={canManage} />
      ) : null}
      {(!server.geyser_port || server.game === 'velocity') && (
      <form onSubmit={handleSwitch} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
        <h3 className="text-sm font-semibold text-white">Change Software or Version</h3>

        <div>
          <label className="block text-xs font-medium text-neutral-300 mb-2">Software</label>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            {gameMeta?.variants.map((v) => {
              const rec = softwareRecommendation(v.id);
              const active = variant === v.id;
              return (
                <button
                  key={v.id}
                  type="button"
                  disabled={!canManage}
                  onClick={() => {
                    if (v.id === variant) return;
                    setLoadingVers(true);
                    setVersions([]);
                    setVariant(v.id);
                  }}
                  className={`text-left p-2.5 rounded-xl border transition flex items-start gap-2.5 disabled:opacity-50 ${
                    active
                      ? 'bg-blue-500/15 border-blue-500 text-white'
                      : 'bg-[#222226] border-white/[0.08] hover:border-white/20 text-neutral-300'
                  }`}
                >
                  <SoftwareIcon variant={v.id} size="sm" />
                  <div className="min-w-0 flex-1">
                    <div className="text-xs font-medium text-white flex flex-wrap items-center gap-1.5">
                      <span>{v.name}</span>
                      {(rec || v.recommended) && (
                        <span
                          className={`text-[10px] px-1.5 py-0.5 rounded ${
                            rec?.tone === 'accent'
                              ? 'bg-blue-500/20 text-blue-300 border border-blue-500/35'
                              : 'bg-white/[0.08] text-neutral-300'
                          }`}
                        >
                          {rec ? rec.label : 'Recommended'}
                        </span>
                      )}
                    </div>
                    <div className="text-[11px] text-neutral-400 mt-0.5 line-clamp-1">{v.description}</div>
                  </div>
                </button>
              );
            })}
          </div>
        </div>

        <div>
          <label className="block text-xs font-medium text-neutral-300 mb-1.5">Version</label>
          <select
            disabled={!canManage || loadingVers}
            value={versionChoices.includes(version) ? version : ''}
            onChange={(e) => setVersion(e.target.value)}
            className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
          >
            {(loadingVers || !versionChoices.includes(version)) && (
              <option value="">{loadingVers ? 'Loading versions...' : 'Select a version'}</option>
            )}
            {versions.map((v) => (
              <option key={v.version} value={v.version}>
                {v.version}
              </option>
            ))}
          </select>
        </div>

        {canManage && (
          <button
            type="submit"
            disabled={switching || loadingVers || !versionAllowed}
            className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition"
          >
            {switching ? 'Applying...' : 'Apply'}
          </button>
        )}
      </form>
      )}
    </div>
    {(server.game === 'minecraft-java' || server.game === 'velocity') && !server.geyser_port && (
      server.proxy_id ? (
        <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-2">
          <h3 className="text-sm font-semibold text-white">Bedrock cross-play (Geyser)</h3>
          <p className="text-xs text-neutral-400">
            This server is linked behind Velocity proxy{' '}
            <span className="text-neutral-200 font-medium">{server.proxy_name || server.proxy_id.slice(0, 8)}</span>.
            Enable Geyser-Velocity on that proxy&apos;s <span className="text-neutral-200 font-medium">Network</span> tab instead of installing standalone Geyser here.
          </p>
        </section>
      ) : (
        <CrossplayEnablePanel key={`enable-${server.id}`} server={server} canManage={canManage} onUpdated={onUpdated} />
      )
    )}
    </div>
  );
}

function CrossplayEnablePanel({
  server,
  canManage,
  onUpdated,
}: {
  server: Server;
  canManage: boolean;
  onUpdated: (s: Server) => void;
}) {
  const [preview, setPreview] = useState<CrossplayPreview>();
  const [busy, setBusy] = useState<'preview' | 'enable'>();
  const [acknowledged, setAcknowledged] = useState(false);
  const [error, setError] = useState('');
  const [enabledPort, setEnabledPort] = useState(0);

  async function runPreview() {
    setBusy('preview');
    setError('');
    try {
      setPreview(await api.previewCrossplayEnable(server.id));
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : 'Could not check cross-play compatibility');
    } finally {
      setBusy(undefined);
    }
  }

  async function runEnable() {
    setBusy('enable');
    setError('');
    try {
      const updated = await api.enableCrossplay(server.id, acknowledged);
      setEnabledPort(updated.geyser_port || 0);
      onUpdated(updated);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : 'Could not enable Bedrock cross-play');
    } finally {
      setBusy(undefined);
    }
  }

  const hasContent = (preview?.content.length || 0) > 0;

  return (
    <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
      <h3 className="text-sm font-semibold text-white">Bedrock cross-play (Geyser)</h3>
      <p className="text-xs text-neutral-400">
        {server.game === 'velocity'
          ? 'Let Minecraft Bedrock players on mobile, console, and Windows join through this Velocity proxy. Outpost installs Geyser-Velocity and Floodgate-Velocity and reserves a Bedrock port.'
          : `Let Minecraft Bedrock players on mobile, console, and Windows join this Java server. Outpost installs Geyser and Floodgate${server.variant === 'fabric' ? ' and Fabric API as mods' : ' as plugins'}, reserves a Bedrock port, and keeps them updated. It takes effect the next time the server restarts.`}
      </p>
      {enabledPort > 0 ? (
        <p role="status" className="p-3 rounded-xl bg-[#222226] border border-white/[0.12] text-white text-xs">
          Bedrock cross-play is enabled on port {enabledPort} (TCP + UDP). Restart the server to start Geyser.
        </p>
      ) : (
        <>
          {!preview && canManage && (
            <button type="button" onClick={() => void runPreview()} disabled={!!busy}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-50 border border-white/[0.08] text-xs text-neutral-200">
              {busy === 'preview' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
              Check compatibility
            </button>
          )}
          {preview && !preview.eligible && (
            <p role="status" className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/25 text-amber-200 text-xs">{preview.reason}</p>
          )}
          {preview?.eligible && (
            <div className="space-y-3">
              {hasContent && (
                <div className="p-3.5 rounded-xl bg-amber-500/10 border border-amber-500/25 text-xs space-y-2">
                  <p className="text-amber-200 font-medium">This server has mods or plugins installed — modded servers may not work properly with Geyser.</p>
                  <p className="text-amber-200/80">Geyser translates the vanilla game for Bedrock players. Custom blocks, items, and mobs from this content will be missing or broken for them, even though Java players are unaffected:</p>
                  <ul className="list-disc pl-5 text-amber-200/90 space-y-0.5">
                    {preview.content.map((item) => (
                      <li key={`${item.kind}-${item.name}`}><span className="font-mono">{item.name}</span> <span className="text-amber-200/60">({item.kind})</span></li>
                    ))}
                  </ul>
                  <label className="flex items-start gap-2 text-amber-100 cursor-pointer pt-1">
                    <input type="checkbox" checked={acknowledged} onChange={(e) => setAcknowledged(e.target.checked)} className="w-4 h-4 mt-0.5 accent-amber-500" />
                    <span>I understand Bedrock players may not be able to use this modded content properly.</span>
                  </label>
                </div>
              )}
              {canManage && (
                <button type="button" onClick={() => void runEnable()} disabled={!!busy || (hasContent && !acknowledged)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
                  {busy === 'enable' && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                  {busy === 'enable' ? 'Enabling…' : 'Add Bedrock cross-play'}
                </button>
              )}
            </div>
          )}
        </>
      )}
      {error && <p role="alert" className="p-3 rounded-xl bg-red-500/10 text-red-300 text-xs">{error}</p>}
    </section>
  );
}

function CrossplayPluginsPanel({ server, canManage }: { server: Server; canManage: boolean }) {
  const [info, setInfo] = useState<CrossplayPluginStatus>();
  const [busy, setBusy] = useState<'check' | 'apply'>();
  const [error, setError] = useState('');
  const [applied, setApplied] = useState(false);
  const installing = info?.plugins.every((plugin) => !plugin.installed);

  async function run(action: 'check' | 'apply') {
    setBusy(action);
    setError('');
    setApplied(false);
    try {
      const result = await (action === 'check' ? api.checkCrossplayPlugins(server.id) : api.applyCrossplayPlugins(server.id));
      setInfo(result);
      setApplied(action === 'apply');
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : 'Could not manage cross-play plugins');
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
      <div className="flex items-center justify-between gap-3">
        <h3 className="text-sm font-semibold text-white">Cross-play plugins</h3>
        {canManage && (
          <button type="button" onClick={() => void run('check')} disabled={!!busy}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-50 border border-white/[0.08] text-xs text-neutral-200">
            <RefreshCw className={`w-3.5 h-3.5 ${busy === 'check' ? 'animate-spin' : ''}`} /> Check plugins
          </button>
        )}
      </div>
      <p className="text-xs text-neutral-400">Geyser and Floodgate · Bedrock port {server.geyser_port} (TCP + UDP)</p>
      {info && (
        <>
          <ul className="space-y-2 text-xs">
            {info.plugins.map((plugin) => (
              <li key={plugin.project} className="flex flex-wrap justify-between gap-2 rounded-xl bg-[#222226] px-3 py-2">
                <span className="font-medium text-white">{plugin.project}</span>
                <span className="text-neutral-300">{plugin.installed || 'Pending first start'}{plugin.installed !== plugin.latest && ` → ${plugin.latest}`}</span>
              </li>
            ))}
          </ul>
          {canManage && info.update_available && (
            <>
              <button type="button" onClick={() => void run('apply')} disabled={!!busy}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
                {busy === 'apply' && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {busy === 'apply' ? 'Applying plugins…' : installing ? 'Install plugins' : 'Update plugins'}
              </button>
              <p className="text-xs text-neutral-400">A running server restarts to apply the plugins.</p>
            </>
          )}
          {!info.update_available && <p role="status" className="text-xs text-neutral-300">{applied ? 'Plugins updated.' : 'Plugins are up to date.'}</p>}
        </>
      )}
      {error && <p role="alert" className="p-3 rounded-xl bg-red-500/10 text-red-300 text-xs">{error}</p>}
    </section>
  );
}
