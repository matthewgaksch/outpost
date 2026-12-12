import React, { useCallback, useEffect, useState } from 'react';
import { api } from '../../api';
import type { PregenStatus, Server } from '../../types';
import { Download, Loader2, Pause, Play, RefreshCw, XOctagon } from 'lucide-react';

const CHUNKY_PROJECT_ID = 'fALzjamp'; // Chunky on Modrinth (GPL-3.0, installed at the user's request)

const RADIUS_PRESETS = [500, 1000, 2500, 5000];

function estimateChunks(shape: string, radius: number): number {
  const rc = radius / 16;
  if (shape === 'circle' || shape === 'ellipse') return Math.round(Math.PI * rc * rc);
  const side = Math.ceil(rc * 2);
  return side * side;
}

export function PregenPanel({ server, notify }: { server: Server; notify: (msg: string, isError?: boolean) => void }) {
  const [status, setStatus] = useState<PregenStatus>();
  const [busy, setBusy] = useState<string>();
  const [world, setWorld] = useState('world');
  const [shape, setShape] = useState('square');
  const [centerX, setCenterX] = useState('0');
  const [centerZ, setCenterZ] = useState('0');
  const [radius, setRadius] = useState('1000');

  const load = useCallback(async () => {
    try {
      setStatus(await api.getPregen(server.id));
    } catch {
      setStatus(previous => previous?.task?.state === 'running'
        ? { ...previous, task: { ...previous.task, state: 'unknown' } } : previous);
    }
  }, [server.id]);

  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), 5000);
    return () => clearInterval(timer);
  }, [load]);

  async function act(name: string, fn: () => Promise<unknown>, done?: string) {
    setBusy(name);
    try {
      await fn();
      if (done) notify(done);
      await load();
    } catch (e: unknown) {
      notify(e instanceof Error ? e.message : 'Pre-generation request failed', true);
    } finally {
      setBusy(undefined);
    }
  }

  const radiusNum = parseInt(radius, 10) || 0;
  const chunks = radiusNum > 0 ? estimateChunks(shape, radiusNum) : 0;
  const task = status?.task;
  const taskActive = task && (['running', 'paused', 'unknown'].includes(task.state));

  return (
    <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h3 className="text-sm font-semibold text-white">Pre-generate Chunks</h3>
          <p className="text-xs text-neutral-400 mt-0.5">
            Generate world chunks ahead of time with{' '}
            <a href="https://modrinth.com/plugin/chunky" target="_blank" rel="noreferrer" className="text-blue-300 hover:underline">Chunky</a>{' '}
            so exploring doesn't lag the server. Best run with no players online — it is CPU and disk heavy.
          </p>
        </div>
        <button type="button" onClick={() => void load()} className="p-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300 shrink-0" aria-label="Refresh pre-generation status">
          <RefreshCw className="w-3.5 h-3.5" />
        </button>
      </div>

      {!status ? (
        <p className="text-xs text-neutral-400 inline-flex items-center gap-2"><Loader2 className="w-3.5 h-3.5 animate-spin" /> Checking Chunky…</p>
      ) : !status.supported ? (
        <p className="p-3 rounded-xl bg-[#222226] border border-white/[0.08] text-xs text-neutral-300">{status.reason}</p>
      ) : !status.installed ? (
        <div className="space-y-3">
          <p className="text-xs text-neutral-400">Chunky isn't installed on this server yet. Outpost can install the build that matches your {server.variant} server from Modrinth (verified by checksum). Restart the server afterwards to load it.</p>
          {server.permissions.includes('files.write') && (
            <button type="button" disabled={!!busy}
              onClick={() => void act('install', () => api.installModrinth(server.id, { project_id: CHUNKY_PROJECT_ID }), 'Chunky installed. Restart the server to load it.')}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
              {busy === 'install' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Download className="w-3.5 h-3.5" />}
              Install Chunky
            </button>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          {task && (
            <div className="p-3.5 rounded-xl bg-[#222226] border border-white/[0.06] space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <span className="font-medium text-white capitalize">{task.state === 'unknown' ? 'Status unknown · last saved progress' : task.state}</span>
                <span className="text-neutral-400">{task.world} · {task.shape} · center {task.center_x}, {task.center_z} · radius {task.radius.toLocaleString()}</span>
              </div>
              <div className="h-2 rounded-full bg-white/[0.08] overflow-hidden">
                <div className="h-full bg-blue-500 transition-all" style={{ width: `${Math.min(100, Math.max(0, task.percent))}%` }} />
              </div>
              <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-neutral-400">
                <span>{task.percent.toFixed(2)}%</span>
                {task.processed ? <span>{task.processed.toLocaleString()} chunks</span> : null}
                {task.rate ? <span>{task.rate.toFixed(1)} chunks/s</span> : null}
                {task.eta ? <span>ETA {task.eta}</span> : null}
              </div>
              {taskActive && (
                <div className="flex flex-wrap gap-2 pt-1">
                  {task.state === 'running' && (
                    <button type="button" disabled={!!busy} onClick={() => void act('pause', () => api.controlPregen(server.id, 'pause'), 'Pre-generation paused. Progress is saved by Chunky.')}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#2c2c31] hover:bg-[#3a3a41] disabled:opacity-50 text-white text-xs font-medium">
                      <Pause className="w-3.5 h-3.5" /> Pause
                    </button>
                  )}
                  {(task.state === 'paused' || task.state === 'unknown') && (
                    <button type="button" disabled={!!busy || !status.server_running} onClick={() => void act('continue', () => api.controlPregen(server.id, 'continue'), 'Pre-generation resumed.')}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
                      <Play className="w-3.5 h-3.5" /> Resume
                    </button>
                  )}
                  <button type="button" disabled={!!busy} onClick={() => void act('cancel', () => api.controlPregen(server.id, 'cancel'), 'Pre-generation cancelled. Already-generated chunks are kept.')}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-red-500/15 hover:bg-red-500/25 border border-red-500/30 disabled:opacity-50 text-red-200 text-xs font-medium">
                    <XOctagon className="w-3.5 h-3.5" /> Cancel task
                  </button>
                </div>
              )}
            </div>
          )}

          {!taskActive && (
            <div className="space-y-3">
              <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
                <label className="space-y-1.5">
                  <span className="block text-xs font-medium text-neutral-300">World</span>
                  <select value={world} onChange={(e) => setWorld(e.target.value)} className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500">
                    <option value="world">Overworld</option>
                    <option value="world_nether">Nether</option>
                    <option value="world_the_end">The End</option>
                  </select>
                </label>
                <label className="space-y-1.5">
                  <span className="block text-xs font-medium text-neutral-300">Shape</span>
                  <select value={shape} onChange={(e) => setShape(e.target.value)} className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500">
                    <option value="square">Square</option>
                    <option value="circle">Circle</option>
                    <option value="rectangle">Rectangle</option>
                    <option value="diamond">Diamond</option>
                  </select>
                </label>
                <label className="space-y-1.5">
                  <span className="block text-xs font-medium text-neutral-300">Center X / Z</span>
                  <span className="flex gap-2">
                    <input value={centerX} onChange={(e) => setCenterX(e.target.value)} inputMode="numeric" className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500" aria-label="Center X" />
                    <input value={centerZ} onChange={(e) => setCenterZ(e.target.value)} inputMode="numeric" className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500" aria-label="Center Z" />
                  </span>
                </label>
                <label className="space-y-1.5">
                  <span className="block text-xs font-medium text-neutral-300">Radius (blocks)</span>
                  <input value={radius} onChange={(e) => setRadius(e.target.value)} inputMode="numeric" className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500" />
                </label>
              </div>
              <div className="flex flex-wrap gap-2">
                {RADIUS_PRESETS.map((preset) => (
                  <button key={preset} type="button" onClick={() => setRadius(String(preset))}
                    className={`px-2.5 py-1 rounded-lg text-[11px] border ${radiusNum === preset ? 'bg-blue-500/20 border-blue-500/40 text-blue-200' : 'bg-[#222226] border-white/[0.08] text-neutral-300 hover:border-white/20'}`}>
                    {preset.toLocaleString()}
                  </button>
                ))}
              </div>
              <p className="text-[11px] text-neutral-500">
                ≈ {chunks.toLocaleString()} chunks. Larger areas can take hours and add gigabytes to the world and its backups.
                {radiusNum > 5000 && <span className="text-amber-300"> This is a very large area — consider pre-generating in stages.</span>}
              </p>
              <button type="button" disabled={!!busy || !status.server_running || radiusNum < 16}
                onClick={() => void act('start', () => api.startPregen(server.id, { world, shape, center_x: parseInt(centerX, 10) || 0, center_z: parseInt(centerZ, 10) || 0, radius: radiusNum }), 'Pre-generation started.')}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 text-xs font-semibold">
                {busy === 'start' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Play className="w-3.5 h-3.5" />}
                Start pre-generation
              </button>
              {!status.server_running && <p className="text-[11px] text-amber-300">Start the server first — Chunky generates chunks inside the running server.</p>}
            </div>
          )}
          {task?.state === 'finished' && <p role="status" className="text-xs text-emerald-300">Last task finished. You can start a new one any time.</p>}
        </div>
      )}
    </section>
  );
}
