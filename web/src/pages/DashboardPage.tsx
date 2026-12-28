import React, { useState } from 'react';
import { api, formatBytes } from '../api';
import { copyText } from '../utils/clipboard';
import type { GameMetadata, Server, SystemInfo, User } from '../types';
import { GameBadge, StatusBadge } from '../components/ui';
import { GameIcon } from '../components/GameIcons';
import { AlertTriangle, ArrowRight, Check, Copy, Cpu, HardDrive, Play, Plus, Server as ServerIcon, Square } from 'lucide-react';

export function DashboardPage({
  servers,
  serversError = '',
  games,
  systemInfo,
  user,
  onCreateServer,
  onSelectServer,
  onRefresh,
  notify,
}: {
  servers: Server[];
  serversError?: string;
  games: GameMetadata[];
  systemInfo: SystemInfo | null;
  user: User;
  onCreateServer: () => void;
  onSelectServer: (id: string) => void;
  onRefresh: () => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const runningCount = servers.filter((s) => s.status === 'running').length;
  const isAdmin = user.role === 'admin';

  const quickPower = async (e: React.MouseEvent, srv: Server) => {
    e.stopPropagation();
    const action = srv.status === 'offline' || srv.status === 'error' ? 'start' : 'stop';
    try {
      await api.power(srv.id, action);
      setTimeout(onRefresh, 400);
    } catch (err: any) {
      notify(err.message || `Failed to ${action} server`, true);
    }
  };

  const copyAddr = (e: React.MouseEvent, srv: Server) => {
    e.stopPropagation();
    const host = systemInfo?.public_host || window.location.hostname;
    void (async () => {
      try {
        await copyText(`${host}:${srv.port}`);
        setCopiedId(srv.id);
        setTimeout(() => setCopiedId(null), 1500);
      } catch (err: unknown) {
        setCopiedId(null);
        notify(err instanceof Error ? err.message : 'Could not copy address', true);
      }
    })();
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-xl font-semibold tracking-tight text-white">Servers</h1>
        {isAdmin && (
          <button
            type="button"
            onClick={onCreateServer}
            className="inline-flex items-center gap-2 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs transition"
          >
            <Plus className="w-4 h-4" /> New Server
          </button>
        )}
      </div>

      {serversError && (
        <div className="px-4 py-3 rounded-xl bg-red-500/10 border border-red-500/25 text-xs text-red-200">
          {serversError}
        </div>
      )}

      {systemInfo && !systemInfo.docker_connected && (
        <div className="px-4 py-3 rounded-xl bg-[#18181b] border border-white/[0.12] flex items-center gap-3 text-xs text-neutral-300">
          <AlertTriangle className="w-4 h-4 text-neutral-400 shrink-0" />
          <span>Docker daemon unreachable. Start Docker to run containers.</span>
        </div>
      )}

      {/* Summary Strip */}
      <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-3.5 sm:p-4">
          <div className="text-[11px] text-neutral-400">Servers</div>
          <div className="text-xl sm:text-2xl font-bold text-white mt-1 tabular-nums">{servers.length}</div>
        </div>
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-3.5 sm:p-4">
          <div className="text-[11px] text-neutral-400">Online</div>
          <div className="text-xl sm:text-2xl font-bold text-white mt-1 tabular-nums">{runningCount}</div>
        </div>
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-3.5 sm:p-4">
          <div className="text-[11px] text-neutral-400">Docker</div>
          <div className="text-sm font-semibold mt-2 flex items-center gap-2">
            <span className={`w-2 h-2 rounded-full shrink-0 ${systemInfo?.docker_connected ? 'bg-white' : 'bg-neutral-600'}`} />
            <span className="text-neutral-200 truncate">
              {systemInfo?.docker_connected ? (systemInfo.docker_version ? `v${systemInfo.docker_version}` : 'Connected') : 'Offline'}
            </span>
          </div>
        </div>
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-3.5 sm:p-4">
          <div className="text-[11px] text-neutral-400">SFTP</div>
          <div className="text-sm font-semibold text-neutral-200 mt-2">
            {systemInfo?.sftp_enabled ? `:${systemInfo.sftp_port}` : 'Disabled'}
          </div>
        </div>
      </div>

      {/* Servers Grid */}
      {servers.length === 0 ? (
        <div className="bg-[#18181b] border border-dashed border-white/[0.12] rounded-2xl p-12 text-center">
          <ServerIcon className="w-8 h-8 text-neutral-600 mx-auto mb-3" />
          <div className="text-sm font-medium text-neutral-200">
            {serversError ? 'Servers could not be loaded' : 'No servers yet'}
          </div>
          {isAdmin && !serversError && (
            <button
              type="button"
              onClick={onCreateServer}
              className="mt-4 inline-flex items-center gap-2 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              <Plus className="w-4 h-4" /> New Server
            </button>
          )}
        </div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,320px),1fr))] gap-4">
          {servers.map((srv) => {
            const addr = `${systemInfo?.public_host || window.location.hostname}:${srv.port}`;
            const hasUpdate = srv.latest_build && srv.installed_build && srv.latest_build !== srv.installed_build;
            const canPower = srv.permissions.includes('power');
            const gameMeta = games.find((g) => g.id === srv.game);
            return (
              <div
                key={srv.id}
                onClick={() => onSelectServer(srv.id)}
                className="group bg-[#18181b] hover:bg-[#1f1f24] border border-white/[0.08] hover:border-blue-500/40 rounded-2xl p-4 sm:p-5 cursor-pointer transition duration-200 ease-out hover:-translate-y-0.5 hover:shadow-lg hover:shadow-black/30 flex flex-col justify-between gap-4"
              >
                <div className="space-y-3">
                  <div className="flex items-center justify-between gap-2.5">
                    <div className="flex items-center gap-3 min-w-0 flex-1">
                      <GameIcon game={srv.game} size="lg" />
                      <h3 className="text-sm sm:text-base font-semibold text-white truncate flex-1 min-w-0 transition">
                        {srv.name}
                      </h3>
                    </div>
                    <StatusBadge status={srv.status} />
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    <GameBadge game={srv.game} variant={srv.variant} earlyAccess={gameMeta?.early_access} />
                    <span className="text-[11px] px-2 py-0.5 rounded bg-[#222226] text-neutral-300 border border-white/[0.06] font-mono whitespace-nowrap">
                      {srv.version}
                    </span>
                    {hasUpdate && (
                      <span className="text-[10px] px-2 py-0.5 rounded bg-blue-500/15 text-blue-400 border border-blue-500/30 whitespace-nowrap">
                        Update
                      </span>
                    )}
                  </div>

                  {srv.has_ready_backup === false && (
                    <div className="flex items-center gap-2 text-xs font-medium text-amber-300">
                      <AlertTriangle className="w-4 h-4 shrink-0" aria-hidden="true" />
                      No successful backups available
                    </div>
                  )}

                  <button
                    type="button"
                    onClick={(e) => copyAddr(e, srv)}
                    className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-xl bg-[#111113] border border-white/[0.06] font-mono text-xs text-neutral-300 hover:border-white/20"
                  >
                    <span className="truncate">{addr}</span>
                    {copiedId === srv.id ? (
                      <Check className="w-3.5 h-3.5 text-white shrink-0" />
                    ) : (
                      <Copy className="w-3.5 h-3.5 text-neutral-500 shrink-0" />
                    )}
                  </button>
                </div>

                <div className="pt-3 border-t border-white/[0.06] flex flex-wrap items-center justify-between gap-2 text-xs text-neutral-400">
                  <div className="flex items-center gap-3 tabular-nums">
                    <span className="inline-flex items-center gap-1 whitespace-nowrap">
                      <Cpu className="w-3.5 h-3.5 text-neutral-500 shrink-0" />
                      {srv.stats ? `${srv.stats.cpu_percent.toFixed(0)}%` : `${srv.cpu_limit}c`}
                    </span>
                    <span className="inline-flex items-center gap-1 whitespace-nowrap">
                      <HardDrive className="w-3.5 h-3.5 text-neutral-500 shrink-0" />
                      {srv.stats ? `Working set ${formatBytes(srv.stats.memory_bytes)}` : `${srv.memory_mb} MB`}
                    </span>
                  </div>

                  <div className="flex items-center gap-2">
                    {canPower && (
                      <button
                        type="button"
                        onClick={(e) => quickPower(e, srv)}
                        className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200 transition"
                        title={srv.status === 'offline' || srv.status === 'error' ? 'Start' : 'Stop'}
                      >
                        {srv.status === 'offline' || srv.status === 'error' ? (
                          <Play className="w-3.5 h-3.5" />
                        ) : (
                          <Square className="w-3.5 h-3.5" />
                        )}
                      </button>
                    )}
                    <span className="p-2 rounded-lg bg-[#222226] text-neutral-300 group-hover:text-white">
                      <ArrowRight className="w-3.5 h-3.5" />
                    </span>
                  </div>
                </div>
                {srv.stats?.memory_charged_bytes != null && (
                  <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-neutral-400 tabular-nums">
                    {srv.stats.memory_anon_bytes != null && <span>Anon {formatBytes(srv.stats.memory_anon_bytes)}</span>}
                    {srv.stats.memory_file_bytes != null && <span>Cache {formatBytes(srv.stats.memory_file_bytes)}</span>}
                    <span>Charged {formatBytes(srv.stats.memory_charged_bytes)}</span>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

    </div>
  );
}
