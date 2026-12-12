import React, { useCallback, useEffect, useState } from 'react';
import { api } from '../../api';
import type { PlayersOverview, Server } from '../../types';
import { Clock, Heart, Loader2, RefreshCw, Shield, Skull, UserPlus, Users, X } from 'lucide-react';

function formatPlaytime(seconds: number): string {
  if (!seconds) return '—';
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (hours >= 24) return `${(hours / 24).toFixed(1)}d`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

function formatLastSeen(iso?: string): string {
  if (!iso) return '—';
  const then = new Date(iso).getTime();
  const days = Math.floor((Date.now() - then) / 86400000);
  if (days <= 0) return 'today';
  if (days === 1) return 'yesterday';
  if (days < 30) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}

function Badge({ children, tone }: { children: React.ReactNode; tone: string }) {
  return <span className={`text-[10px] px-1.5 py-0.5 rounded font-medium ${tone}`}>{children}</span>;
}

export function PlayersTab({ server, notify }: { server: Server; notify: (msg: string, isError?: boolean) => void }) {
  const [data, setData] = useState<PlayersOverview>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<string>();
  const [newPlayer, setNewPlayer] = useState('');
  const [search, setSearch] = useState('');

  const canManage = server.permissions.includes('console.write') || server.permissions.includes('files.write');
  const isJava = server.game === 'minecraft-java';

  const load = useCallback(async () => {
    try {
      setData(await api.getPlayersOverview(server.id));
    } catch (e: unknown) {
      notify(e instanceof Error ? e.message : 'Could not load players', true);
    } finally {
      setLoading(false);
    }
  }, [server.id, notify]);

  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), 15000);
    return () => clearInterval(timer);
  }, [load]);

  async function act(name: string, fn: () => Promise<unknown>, done: string) {
    setBusy(name);
    try {
      await fn();
      notify(done);
      await load();
    } catch (e: unknown) {
      notify(e instanceof Error ? e.message : 'Player action failed', true);
    } finally {
      setBusy(undefined);
    }
  }

  const filtered = (data?.players || []).filter((p) => p.name.toLowerCase().includes(search.trim().toLowerCase()));

  return (
    <div className="space-y-5">
      {/* Stats */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        {[
          { label: data?.history_available ? 'Total Joined' : 'Known Players', value: data?.total_joined ?? '—', icon: <Users className="w-4 h-4" /> },
          { label: 'Online Now', value: data?.online_now.length ?? '—', icon: <Heart className="w-4 h-4" /> },
          { label: 'Whitelisted', value: data?.whitelist.length ?? '—', icon: <Shield className="w-4 h-4" /> },
          isJava
            ? { label: 'Total Playtime', value: data ? formatPlaytime(data.total_playtime_seconds) : '—', icon: <Clock className="w-4 h-4" /> }
            : { label: 'Total Deaths', value: data && data.history_available ? data.total_deaths : '—', icon: <Skull className="w-4 h-4" /> },
        ].map((card) => (
          <div key={card.label} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4">
            <div className="flex items-center gap-2 text-neutral-400 text-[11px] uppercase tracking-wider">{card.icon}{card.label}</div>
            <div className="text-2xl font-semibold text-white mt-1.5">{card.value}</div>
          </div>
        ))}
      </div>

      {!data?.history_available && !loading && (
        <p className="text-[11px] text-neutral-500">
          Bedrock doesn't keep a join-history file, so Known Players shows everyone on the allowlist plus whoever is
          online right now. Java servers show their full join history with per-player stats.
        </p>
      )}

      <div className="grid grid-cols-1 xl:grid-cols-3 gap-5 items-start">
        {/* Roster */}
        <section className="xl:col-span-2 bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex items-center justify-between gap-3">
            <h3 className="text-sm font-semibold text-white">{data?.history_available ? 'Total Joined' : 'Players'}</h3>
            <div className="flex items-center gap-2">
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search players…"
                className="bg-[#222226] border border-white/[0.1] rounded-lg px-2.5 py-1.5 text-xs text-white focus:outline-none focus:border-blue-500 w-36"
              />
              <button type="button" onClick={() => void load()} className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300" aria-label="Refresh players">
                <RefreshCw className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>
          {loading ? (
            <p className="text-xs text-neutral-400 inline-flex items-center gap-2"><Loader2 className="w-3.5 h-3.5 animate-spin" /> Loading players…</p>
          ) : filtered.length === 0 ? (
            <p className="text-xs text-neutral-500">No players found yet. Players appear here after they join{isJava ? '' : ' or are added to the allowlist'}.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-xs">
                <thead>
                  <tr className="text-left text-neutral-500 border-b border-white/[0.06]">
                    <th className="py-2 pr-3 font-medium">Player</th>
                    <th className="py-2 pr-3 font-medium">Status</th>
                    {isJava && <th className="py-2 pr-3 font-medium">Playtime</th>}
                    {isJava && <th className="py-2 pr-3 font-medium">Deaths</th>}
                    {isJava && <th className="py-2 pr-3 font-medium">Sessions</th>}
                    {isJava && <th className="py-2 font-medium">Last seen</th>}
                  </tr>
                </thead>
                <tbody>
                  {filtered.map((p) => (
                    <tr key={p.uuid || p.name} className="border-b border-white/[0.04]">
                      <td className="py-2 pr-3">
                        <span className="inline-flex items-center gap-2">
                          <span className={`w-2 h-2 rounded-full ${p.online ? 'bg-emerald-400' : 'bg-neutral-600'}`} />
                          <span className="font-medium text-white">{p.name}</span>
                        </span>
                      </td>
                      <td className="py-2 pr-3">
                        <span className="inline-flex flex-wrap gap-1">
                          {p.online && <Badge tone="bg-emerald-500/15 text-emerald-300">Online</Badge>}
                          {p.op && <Badge tone="bg-amber-500/15 text-amber-300">OP</Badge>}
                          {p.whitelisted && <Badge tone="bg-blue-500/15 text-blue-300">Whitelisted</Badge>}
                          {p.banned && <Badge tone="bg-red-500/15 text-red-300">Banned</Badge>}
                        </span>
                      </td>
                      {isJava && <td className="py-2 pr-3 text-neutral-300">{formatPlaytime(p.playtime_seconds || 0)}</td>}
                      {isJava && <td className="py-2 pr-3 text-neutral-300">{p.deaths ?? '—'}</td>}
                      {isJava && <td className="py-2 pr-3 text-neutral-300">{p.sessions ?? '—'}</td>}
                      {isJava && <td className="py-2 text-neutral-400">{formatLastSeen(p.last_seen)}</td>}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        {/* Whitelist */}
        <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex items-center justify-between gap-3">
            <h3 className="text-sm font-semibold text-white">Whitelist</h3>
            <label className="inline-flex items-center gap-2 text-xs text-neutral-300 cursor-pointer">
              {data?.whitelist_enabled ? 'On' : 'Off'}
              <input
                type="checkbox"
                checked={!!data?.whitelist_enabled}
                disabled={!canManage || !!busy}
                onChange={(e) => void act('toggle', () => api.minecraftPlayerAction(server.id, { action: 'whitelist_toggle', enabled: e.target.checked }), e.target.checked ? 'Whitelist enabled.' : 'Whitelist disabled.')}
                className="w-4 h-4 accent-blue-500"
              />
            </label>
          </div>
          <p className="text-[11px] text-neutral-500">
            {data?.whitelist_enabled
              ? 'Only whitelisted players can join.'
              : 'Anyone can join. Turn this on to limit the server to the list below.'}
          </p>
          {canManage && (
            <form
              className="flex gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                const name = newPlayer.trim();
                if (!name) return;
                void act('add', () => api.minecraftPlayerAction(server.id, { action: 'whitelist_add', player: name }), `Added ${name} to the whitelist.`).then(() => setNewPlayer(''));
              }}
            >
              <input
                value={newPlayer}
                onChange={(e) => setNewPlayer(e.target.value)}
                placeholder={isJava ? 'Minecraft username' : 'Xbox gamertag'}
                className="flex-1 min-w-0 bg-[#222226] border border-white/[0.1] rounded-lg px-2.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
              />
              <button type="submit" disabled={!!busy || !newPlayer.trim()} className="inline-flex items-center gap-1 px-3 py-2 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
                <UserPlus className="w-3.5 h-3.5" /> Add
              </button>
            </form>
          )}
          {(data?.whitelist.length || 0) === 0 ? (
            <p className="text-xs text-neutral-500">No one is whitelisted yet.</p>
          ) : (
            <ul className="space-y-1.5">
              {data?.whitelist.map((entry) => (
                <li key={entry.name} className="flex items-center justify-between gap-2 rounded-lg bg-[#222226] px-3 py-2 text-xs">
                  <span className="inline-flex items-center gap-2 min-w-0">
                    <span className={`w-2 h-2 rounded-full shrink-0 ${entry.online ? 'bg-emerald-400' : 'bg-neutral-600'}`} />
                    <span className="text-white truncate">{entry.name}</span>
                  </span>
                  {canManage && (
                    <button type="button" disabled={!!busy} aria-label={`Remove ${entry.name} from whitelist`}
                      onClick={() => void act('remove', () => api.minecraftPlayerAction(server.id, { action: 'whitelist_remove', player: entry.name }), `Removed ${entry.name} from the whitelist.`)}
                      className="p-1 rounded hover:bg-white/10 text-neutral-400 hover:text-white disabled:opacity-50">
                      <X className="w-3.5 h-3.5" />
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </div>
  );
}
