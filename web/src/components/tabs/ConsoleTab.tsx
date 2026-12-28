import React, { useEffect, useRef, useState } from 'react';
import { formatBytes } from '../../api';
import { memoryRows } from '../../utils/resources';
import { copyText } from '../../utils/clipboard';
import type { ContainerStats, PowerRequestOptions, Server, SystemInfo } from '../../types';
import { ConfirmModal, Modal, SparklineChart } from '../ui';
import { Check, Clock, Copy, Play, RotateCw, Send, Skull, Square, Terminal, X } from 'lucide-react';

const ANSI_RE = /\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*(?:\x07|\x1b\\)/g;

function stripAnsi(line: string): string {
  return line.replace(ANSI_RE, '');
}

function formatCountdownPreview(template: string, totalSeconds: number): string {
  const clean = template.replace(/\r/g, '').replace(/\n/g, ' ').trim();
  if (!clean) return '';
  const totalSec = Math.max(0, Math.round(totalSeconds));
  const mins = Math.floor(totalSec / 60);
  const remSec = totalSec % 60;
  const minUnit = mins === 1 ? 'minute' : 'minutes';
  const secUnit = totalSec === 1 ? 'second' : 'seconds';
  const remSecUnit = remSec === 1 ? 'second' : 'seconds';
  const secText = `${totalSec} ${secUnit}`;
  let human = secText;
  if (mins > 0) {
    human = remSec === 0 ? `${mins} ${minUnit}` : `${mins} ${minUnit} ${remSec} ${remSecUnit}`;
  }
  return clean
    .replace(/\{time\}/g, human)
    .replace(/\{seconds\}/g, String(totalSec))
    .replace(/\{minutes\}(?:\s+minutes?)?/gi, human);
}

function formatMMSS(totalSec: number): string {
  const s = Math.max(0, Math.floor(totalSec));
  const hrs = Math.floor(s / 3600);
  const mins = Math.floor((s % 3600) / 60);
  const secs = s % 60;
  if (hrs > 0) {
    return `${hrs}:${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
  }
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
}

function defaultCommandPrefix(game: string): string {
  if (game === 'minecraft-java' || game === 'minecraft-bedrock' || game === 'terraria' || game === 'cs2') {
    return 'say';
  }
  return '';
}

export function ConsoleTab({
  server,
  systemInfo,
  logs,
  stats,
  cpuHistory,
  memHistory,
  wsConnected,
  onSendCommand,
  onPower,
}: {
  server: Server;
  systemInfo: SystemInfo | null;
  logs: string[];
  stats: ContainerStats | null;
  cpuHistory: number[];
  memHistory: number[];
  wsConnected: boolean;
  onSendCommand: (cmd: string) => void;
  onPower: (action: 'start' | 'stop' | 'restart' | 'kill' | 'cancel', options?: PowerRequestOptions) => void | Promise<void>;
}) {
  const [cmdInput, setCmdInput] = useState('');
  const [history, setHistory] = useState<string[]>([]);
  const [histIdx, setHistIdx] = useState(-1);
  const [autoScroll, setAutoScroll] = useState(true);
  const [copiedAddr, setCopiedAddr] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const [confirmKill, setConfirmKill] = useState(false);
  const [powerModal, setPowerModal] = useState<'stop' | 'restart' | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const logContainerRef = useRef<HTMLDivElement>(null);
  const terminalActiveRef = useRef(false);
  const logEndRef = useRef<HTMLDivElement>(null);

  const canWriteConsole = server.permissions.includes('console.write');
  const canPower = server.permissions.includes('power');
  const isRunning = server.status === 'running' || server.status === 'starting';
  const host = systemInfo?.public_host || window.location.hostname;
  const address = `${host}:${server.port}`;

  useEffect(() => {
    if (autoScroll) {
      logEndRef.current?.scrollIntoView({ behavior: 'auto' });
    }
  }, [logs, autoScroll]);

  useEffect(() => {
    if (!server.pending_power) return;
    setNowMs(Date.now());
    const id = setInterval(() => setNowMs(Date.now()), 500);
    return () => clearInterval(id);
  }, [server.pending_power?.execute_at]);

  const remainingSeconds = server.pending_power
    ? Math.max(0, Math.ceil((new Date(server.pending_power.execute_at).getTime() - nowMs) / 1000))
    : 0;

  useEffect(() => {
    const onMouseDown = (e: MouseEvent) => {
      const el = logContainerRef.current;
      terminalActiveRef.current = Boolean(el && e.target instanceof Node && el.contains(e.target));
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'a') {
        return;
      }

      const active = document.activeElement;
      if (
        active instanceof HTMLInputElement ||
        active instanceof HTMLTextAreaElement ||
        active instanceof HTMLSelectElement ||
        (active instanceof HTMLElement && active.isContentEditable)
      ) {
        return;
      }

      const el = logContainerRef.current;
      if (!el) return;

      const sel = window.getSelection();
      const hasFocusInTerminal = active instanceof Node && el.contains(active);
      const hasSelectionInTerminal = Boolean(
        sel && !sel.isCollapsed && sel.anchorNode && el.contains(sel.anchorNode),
      );
      if (!hasFocusInTerminal && !terminalActiveRef.current && !hasSelectionInTerminal) {
        return;
      }

      e.preventDefault();
      if (!sel) return;
      const range = document.createRange();
      range.selectNodeContents(el);
      sel.removeAllRanges();
      sel.addRange(range);
    };

    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  const submitCmd = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = cmdInput.trim();
    if (!trimmed || !canWriteConsole) return;
    onSendCommand(trimmed);
    setHistory((prev) => [trimmed, ...prev.slice(0, 49)]);
    setHistIdx(-1);
    setCmdInput('');
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      const next = Math.min(histIdx + 1, history.length - 1);
      if (next >= 0 && history[next]) {
        setHistIdx(next);
        setCmdInput(history[next]);
      }
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      const next = histIdx - 1;
      if (next < 0) {
        setHistIdx(-1);
        setCmdInput('');
      } else {
        setHistIdx(next);
        setCmdInput(history[next] || '');
      }
    }
  };

  const copyAddr = async () => {
    setCopyFailed(false);
    try {
      await copyText(address);
      setCopiedAddr(true);
      setTimeout(() => setCopiedAddr(false), 1500);
    } catch {
      setCopiedAddr(false);
      setCopyFailed(true);
    }
  };

  const quickCommands =
    server.game === 'terraria'
      ? ['help', 'playing', 'save', 'dawn', 'noon']
      : server.game === 'cs2'
        ? ['status', 'maps *', 'stats']
        : server.game.startsWith('minecraft')
          ? ['list', 'tps', 'save-all']
          : [];

  return (
    <div className="grid grid-cols-1 xl:grid-cols-3 gap-5">
      {/* Terminal */}
      <div className="xl:col-span-2 flex flex-col bg-[#131316] border border-white/[0.08] rounded-2xl overflow-hidden">
        <div className="px-4 py-3 border-b border-white/[0.08] bg-[#18181b] flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-medium text-neutral-300">
            <Terminal className="w-4 h-4 text-neutral-400" />
            Console
            <span className="inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded bg-[#222226] text-neutral-400 border border-white/[0.06]">
              <span className={`w-1.5 h-1.5 rounded-full ${wsConnected ? 'bg-white' : 'bg-blue-500 animate-pulse'}`} />
              {wsConnected ? 'Live' : 'Reconnecting'}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
            <label className="flex items-center gap-1.5 text-[11px] text-neutral-400 cursor-pointer mr-2">
              <input
                type="checkbox"
                checked={autoScroll}
                onChange={(e) => setAutoScroll(e.target.checked)}
                className="accent-blue-500"
              />
              Auto-scroll
            </label>
            {canPower && (
              <>
                <button
                  type="button"
                  disabled={server.status !== 'offline' && server.status !== 'error'}
                  onClick={() => onPower('start')}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-35 text-neutral-950 text-xs font-semibold transition"
                >
                  <Play className="w-3.5 h-3.5" /> Start
                </button>
                <button
                  type="button"
                  disabled={server.status === 'offline'}
                  onClick={() => setPowerModal('restart')}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 text-neutral-200 border border-white/[0.08] text-xs font-medium transition"
                >
                  <RotateCw className="w-3.5 h-3.5" /> Restart
                </button>
                <button
                  type="button"
                  disabled={server.status === 'offline'}
                  onClick={() => setPowerModal('stop')}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 text-neutral-200 border border-white/[0.08] text-xs font-medium transition"
                >
                  <Square className="w-3.5 h-3.5" /> Stop
                </button>
                <button
                  type="button"
                  disabled={server.status === 'offline'}
                  onClick={() => setConfirmKill(true)}
                  title="Force Kill"
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-red-950/60 disabled:opacity-35 text-neutral-400 hover:text-red-300 border border-white/[0.08] text-xs transition"
                >
                  <Skull className="w-3.5 h-3.5" />
                </button>
              </>
            )}
          </div>
        </div>

        {server.pending_power && (
          <div className="px-4 py-2.5 border-b border-blue-500/25 bg-blue-500/10 flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex items-center gap-2.5 min-w-0">
              <Clock className="w-3.5 h-3.5 text-blue-400 shrink-0" />
              <span className="font-medium text-white">
                {server.pending_power.action === 'restart' ? 'Scheduled Restart' : 'Scheduled Stop'} in{' '}
                <code className="font-mono text-blue-300">{formatMMSS(remainingSeconds)}</code>
              </span>
              {server.pending_power.message && (
                <span className="text-neutral-300 truncate min-w-0 flex-1">
                  · {formatCountdownPreview(server.pending_power.message, remainingSeconds)}
                </span>
              )}
            </div>
            {canPower && (
              <button
                type="button"
                onClick={() => onPower('cancel')}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.1] text-neutral-200 text-[11px] font-medium"
              >
                <X className="w-3 h-3" /> Cancel
              </button>
            )}
          </div>
        )}

        <div
          ref={logContainerRef}
          tabIndex={0}
          className="h-[340px] sm:h-[430px] overflow-y-auto p-3.5 sm:p-4 font-mono text-[12px] leading-relaxed text-neutral-200 space-y-0.5 select-text focus:outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-blue-500/40"
        >
          {logs.length === 0 ? (
            <div className="text-neutral-500">Server offline.</div>
          ) : (
            logs.map((rawLine, i) => {
              const line = stripAnsi(rawLine);
              return (
                <div
                  key={i}
                  className={`whitespace-pre-wrap break-all ${
                    line.includes('ERROR') || line.includes('FATAL') || line.includes('failed')
                      ? 'text-red-400'
                      : line.startsWith('[Outpost]') || line.startsWith('[Docker]')
                        ? 'text-neutral-400'
                        : 'text-neutral-200'
                  }`}
                >
                  {line}
                </div>
              );
            })
          )}
          <div ref={logEndRef} />
        </div>

        <form onSubmit={submitCmd} className="p-3 border-t border-white/[0.08] bg-[#18181b] space-y-2">
          <div className="flex gap-2">
            <input
              type="text"
              value={cmdInput}
              onChange={(e) => setCmdInput(e.target.value)}
              onKeyDown={handleKeyDown}
              disabled={!isRunning || !canWriteConsole}
              placeholder={
                !canWriteConsole
                  ? 'Read-only console'
                  : isRunning
                    ? 'Send command...'
                    : 'Server offline'
              }
              className="min-w-0 flex-1 bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500 disabled:opacity-50"
            />
            <button
              type="submit"
              disabled={!isRunning || !canWriteConsole || !cmdInput.trim()}
              className="shrink-0 inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-35 text-neutral-950 font-semibold text-xs transition"
            >
              <Send className="w-3.5 h-3.5" /> Send
            </button>
          </div>
          {canWriteConsole && isRunning && quickCommands.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {quickCommands.map((qc) => (
                <button
                  key={qc}
                  type="button"
                  onClick={() => onSendCommand(qc)}
                  className="px-2 py-0.5 rounded-md bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.06] text-[11px] font-mono text-neutral-300"
                >
                  {qc}
                </button>
              ))}
            </div>
          )}
        </form>
      </div>

      {/* Side Stats & Connection */}
      <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-1 gap-4 content-start">
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 space-y-3">
          <div className="text-xs font-medium text-neutral-400">{server.geyser_port ? 'Java address' : 'Address'}</div>
          <button
            type="button"
            onClick={copyAddr}
            className="w-full flex items-center justify-between px-3.5 py-2.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] font-mono text-xs text-white transition"
          >
            <span className="truncate">{address}</span>
            {copiedAddr ? <Check className="w-3.5 h-3.5 text-white shrink-0" /> : <Copy className="w-3.5 h-3.5 text-neutral-400 shrink-0" />}
          </button>
          {copyFailed && <div className="text-[11px] text-red-300">Could not copy the address.</div>}
          {!!server.geyser_port && (
            <div>
              <div className="text-xs font-medium text-neutral-400 mb-2">Bedrock address</div>
              <div className="select-all rounded-xl bg-[#222226] border border-white/[0.08] px-3.5 py-2.5 font-mono text-xs text-white break-all">
                {host}:{server.geyser_port}
              </div>
            </div>
          )}
          <div className="grid grid-cols-2 gap-2 text-xs pt-1">
            <div className="bg-[#222226] rounded-lg p-2.5 border border-white/[0.05]">
              <div className="text-[10px] text-neutral-500 uppercase">Protocol</div>
              <div className="font-medium text-neutral-200 uppercase mt-0.5">{server.protocol}</div>
            </div>
            <div className="bg-[#222226] rounded-lg p-2.5 border border-white/[0.05]">
              <div className="text-[10px] text-neutral-500 uppercase">Disk</div>
              <div className="font-medium text-neutral-200 mt-0.5">{server.disk_pending && !server.disk_bytes ? 'Calculating…' : formatBytes(server.disk_bytes)}</div>
            </div>
          </div>
          {server.extra_ports && server.extra_ports.length > 0 && (
            <div className="pt-2 border-t border-white/[0.06] space-y-1.5">
              <div className="text-[10px] text-neutral-500 uppercase">Extra Ports</div>
              {server.extra_ports.map((ep, i) => (
                <div key={i} className="flex items-center justify-between text-xs font-mono bg-[#222226] px-2.5 py-1.5 rounded-lg">
                  <span className="text-neutral-300">
                    :{ep.port}/{ep.protocol}
                  </span>
                  {ep.label && <span className="text-neutral-500 text-[11px]">{ep.label}</span>}
                </div>
              ))}
            </div>
          )}
        </div>

        <SparklineChart
          label="CPU"
          valueText={stats ? `${stats.cpu_percent.toFixed(1)}%` : '0.0%'}
          data={cpuHistory}
          max={Math.max(100, server.cpu_limit * 100)}
          color="#3b82f6"
        />

        <SparklineChart
          label="Working set"
          valueText={stats ? formatBytes(stats.memory_bytes) : '0 B'}
          data={memHistory}
          max={stats?.memory_limit || server.memory_mb * 1024 * 1024}
          color="#e4e4e7"
        />

        {stats && (
          <details className="bg-[#18181b] border border-white/[0.08] rounded-xl p-3.5 text-xs">
            <summary className="cursor-pointer font-medium text-neutral-200">Memory breakdown</summary>
            <dl className="mt-3 space-y-2">
              {memoryRows(stats).map(([label, value]) => (
                <div key={label} className="flex flex-wrap justify-between gap-1">
                  <dt className="text-neutral-400">{label}</dt>
                  <dd className="tabular-nums text-white">{value == null ? 'Unavailable' : formatBytes(value)}</dd>
                </div>
              ))}
            </dl>
            <p className="mt-3 text-neutral-400 leading-relaxed">
              The working set includes active cache. Charged RAM also includes inactive cache and kernel memory.
            </p>
          </details>
        )}

        <div className="bg-[#18181b] border border-white/[0.08] rounded-xl p-3.5 grid grid-cols-2 gap-3 text-xs">
          <div>
            <div className="text-neutral-400 text-[11px]">Net RX</div>
            <div className="font-semibold text-white mt-0.5 tabular-nums">
              {stats ? formatBytes(stats.net_rx_bytes) : '0 B'}
            </div>
          </div>
          <div>
            <div className="text-neutral-400 text-[11px]">Net TX</div>
            <div className="font-semibold text-white mt-0.5 tabular-nums">
              {stats ? formatBytes(stats.net_tx_bytes) : '0 B'}
            </div>
          </div>
        </div>
      </div>

      <ConfirmModal
        open={confirmKill}
        onClose={() => setConfirmKill(false)}
        onConfirm={() => onPower('kill')}
        title="Force Kill Server"
        message="Are you sure you want to kill the server process?"
        confirmLabel="Kill Process"
        danger
      />

      <PowerActionModal
        action={powerModal}
        defaultPrefix={defaultCommandPrefix(server.game)}
        onClose={() => setPowerModal(null)}
        onConfirm={(action, options) => onPower(action, options)}
      />
    </div>
  );
}

const DELAY_PRESETS = [
  { label: '30s', value: 30, unit: 'seconds' as const },
  { label: '1m', value: 1, unit: 'minutes' as const },
  { label: '2m', value: 2, unit: 'minutes' as const },
  { label: '5m', value: 5, unit: 'minutes' as const },
  { label: '10m', value: 10, unit: 'minutes' as const },
  { label: '15m', value: 15, unit: 'minutes' as const },
  { label: '30m', value: 30, unit: 'minutes' as const },
];

function PowerActionModal({
  action,
  defaultPrefix,
  onClose,
  onConfirm,
}: {
  action: 'stop' | 'restart' | null;
  defaultPrefix: string;
  onClose: () => void;
  onConfirm: (action: 'stop' | 'restart', options?: PowerRequestOptions) => void | Promise<void>;
}) {
  const [mode, setMode] = useState<'immediate' | 'scheduled'>('immediate');
  const [delayVal, setDelayVal] = useState(5);
  const [delayUnit, setDelayUnit] = useState<'minutes' | 'seconds'>('minutes');
  const [message, setMessage] = useState('Server shutdown in {minutes}');
  const [finalMessage, setFinalMessage] = useState('Server is shutting down now!');
  const [commandPrefix, setCommandPrefix] = useState(defaultPrefix);
  const [busy, setBusy] = useState(false);

  const msgInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!action) return;
    setMode('immediate');
    setDelayVal(5);
    setDelayUnit('minutes');
    setCommandPrefix(defaultPrefix);
    if (action === 'stop') {
      setMessage('Server shutdown in {minutes}');
      setFinalMessage('Server is shutting down now!');
    } else {
      setMessage('Server restarting in {minutes}');
      setFinalMessage('Server is restarting now!');
    }
    setBusy(false);
  }, [action, defaultPrefix]);

  if (!action) return null;

  const isStop = action === 'stop';
  const totalSeconds = Math.max(1, Math.min(86400, delayUnit === 'minutes' ? delayVal * 60 : delayVal));

  const insertToken = (token: string) => {
    const el = msgInputRef.current;
    if (!el) {
      setMessage((prev) => prev + token);
      return;
    }
    const start = el.selectionStart ?? message.length;
    const end = el.selectionEnd ?? message.length;
    const next = message.slice(0, start) + token + message.slice(end);
    setMessage(next);
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + token.length, start + token.length);
    });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    try {
      if (mode === 'immediate') {
        await onConfirm(action);
      } else {
        await onConfirm(action, {
          delay_seconds: totalSeconds,
          message,
          final_message: finalMessage,
          command_prefix: commandPrefix,
        });
      }
      onClose();
    } finally {
      setBusy(false);
    }
  };

  const initialPreview = formatCountdownPreview(message, totalSeconds);
  const thirtySecPreview = formatCountdownPreview(message, 30);

  return (
    <Modal
      open={Boolean(action)}
      onClose={onClose}
      title={isStop ? 'Stop Server' : 'Restart Server'}
      subtitle={
        isStop
          ? 'Are you sure you want to stop the server?'
          : 'Are you sure you want to restart the server?'
      }
      maxWidth="max-w-lg"
    >
      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="grid grid-cols-2 gap-2 p-1 rounded-xl bg-[#111113] border border-white/[0.08]">
          <button
            type="button"
            onClick={() => setMode('immediate')}
            className={`py-2 px-3 rounded-lg text-xs font-medium transition ${
              mode === 'immediate'
                ? 'bg-blue-500/20 text-blue-300 border border-blue-500/40'
                : 'text-neutral-400 hover:text-white border border-transparent'
            }`}
          >
            Immediate
          </button>
          <button
            type="button"
            onClick={() => setMode('scheduled')}
            className={`py-2 px-3 rounded-lg text-xs font-medium transition ${
              mode === 'scheduled'
                ? 'bg-blue-500/20 text-blue-300 border border-blue-500/40'
                : 'text-neutral-400 hover:text-white border border-transparent'
            }`}
          >
            Scheduled & Announce
          </button>
        </div>

        {mode === 'immediate' ? (
          <p className="text-xs text-neutral-300 leading-relaxed">
            {isStop
              ? 'This sends a graceful stop command to save world data and shut down the server immediately.'
              : 'This gracefully stops the server, saves world data, and immediately boots it back up.'}
          </p>
        ) : (
          <div className="space-y-4">
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">Countdown Delay</label>
              <div className="flex flex-wrap gap-1.5 mb-2">
                {DELAY_PRESETS.map((p) => {
                  const active = delayVal === p.value && delayUnit === p.unit;
                  return (
                    <button
                      key={p.label}
                      type="button"
                      onClick={() => {
                        setDelayVal(p.value);
                        setDelayUnit(p.unit);
                      }}
                      className={`px-2.5 py-1 rounded-lg text-xs font-mono border transition ${
                        active
                          ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                          : 'bg-[#222226] text-neutral-300 border-white/[0.08] hover:bg-[#2c2c31]'
                      }`}
                    >
                      {p.label}
                    </button>
                  );
                })}
              </div>
              <div className="grid grid-cols-2 gap-2">
                <input
                  type="number"
                  min={1}
                  max={delayUnit === 'minutes' ? 1440 : 86400}
                  value={delayVal}
                  onChange={(e) => setDelayVal(Math.max(1, parseInt(e.target.value || '1', 10)))}
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                />
                <select
                  value={delayUnit}
                  onChange={(e) => setDelayUnit(e.target.value as 'minutes' | 'seconds')}
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                >
                  <option value="minutes">Minutes</option>
                  <option value="seconds">Seconds</option>
                </select>
              </div>
            </div>

            <div>
              <div className="flex flex-wrap items-center justify-between gap-1.5 mb-1.5">
                <label className="text-xs font-medium text-neutral-300">Announcement Message</label>
                <div className="flex items-center gap-1">
                  {['{minutes}', '{seconds}', '{time}'].map((tok) => (
                    <button
                      key={tok}
                      type="button"
                      onClick={() => insertToken(tok)}
                      className="px-1.5 py-0.5 rounded bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] font-mono text-[10px] text-neutral-300"
                    >
                      {tok}
                    </button>
                  ))}
                </div>
              </div>
              <input
                ref={msgInputRef}
                type="text"
                value={message}
                onChange={(e) => setMessage(e.target.value)}
                placeholder={isStop ? 'Server shutdown in {minutes}' : 'Server restarting in {minutes}'}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Final Warning (Optional)</label>
                <input
                  type="text"
                  value={finalMessage}
                  onChange={(e) => setFinalMessage(e.target.value)}
                  placeholder="Optional final message"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                />
              </div>
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Console Command Prefix</label>
                <input
                  type="text"
                  value={commandPrefix}
                  onChange={(e) => setCommandPrefix(e.target.value)}
                  placeholder="say (blank = log only)"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                />
              </div>
            </div>

            {message.trim() && (
              <div className="bg-[#111113] border border-white/[0.08] rounded-xl p-3 space-y-1.5 text-[11px]">
                <div className="text-neutral-500 uppercase text-[10px] font-medium">Announcement Preview</div>
                <div className="font-mono text-neutral-200">
                  <span className="text-neutral-500">Now: </span>
                  {commandPrefix.trim() ? `${commandPrefix.trim()} ` : ''}
                  {initialPreview}
                </div>
                {totalSeconds > 30 && (
                  <div className="font-mono text-neutral-400">
                    <span className="text-neutral-500">At 30s: </span>
                    {commandPrefix.trim() ? `${commandPrefix.trim()} ` : ''}
                    {thirtySecPreview}
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        <div className="flex justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] text-neutral-300 text-xs border border-white/[0.08]"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={busy}
            className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs disabled:opacity-40 transition"
          >
            {busy
              ? 'Working...'
              : mode === 'immediate'
                ? isStop
                  ? 'Stop Now'
                  : 'Restart Now'
                : isStop
                  ? 'Schedule Stop'
                  : 'Schedule Restart'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
