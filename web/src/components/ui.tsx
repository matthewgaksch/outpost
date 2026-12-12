import React, { useEffect, useId, useState } from 'react';
import type { ServerStatus } from '../types';

export function OutpostLogo({ className = 'w-8 h-8' }: { className?: string }) {
  return (
    <svg viewBox="0 0 40 40" fill="none" className={className} xmlns="http://www.w3.org/2000/svg">
      <rect x="2" y="2" width="36" height="36" rx="10" fill="#1c1c20" stroke="#ffffff" strokeOpacity="0.14" strokeWidth="1.5" />
      <path d="M20 8L30 14V26L20 32L10 26V14L20 8Z" stroke="#ffffff" strokeWidth="1.75" strokeLinejoin="round" />
      <path d="M20 8V20M20 20L30 14M20 20L10 14M20 20V32" stroke="#ffffff" strokeOpacity="0.45" strokeWidth="1.4" strokeLinejoin="round" />
      <circle cx="20" cy="20" r="2.4" fill="#ffffff" />
    </svg>
  );
}

export function StatusBadge({ status }: { status: ServerStatus }) {
  const styles: Record<ServerStatus, { dot: string; label: string; pulse?: boolean }> = {
    running: { dot: 'bg-white', label: 'Online' },
    starting: { dot: 'bg-blue-500', label: 'Starting', pulse: true },
    installing: { dot: 'bg-blue-500', label: 'Installing', pulse: true },
    stopping: { dot: 'bg-blue-500', label: 'Stopping', pulse: true },
    error: { dot: 'bg-red-400', label: 'Error' },
    offline: { dot: 'bg-neutral-600', label: 'Offline' },
  };
  const s = styles[status] || styles.offline;
  return (
    <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-xs font-medium bg-[#1c1c20] text-neutral-200 border border-white/[0.08] shrink-0 whitespace-nowrap">
      <span className={`w-1.5 h-1.5 rounded-full ${s.dot} ${s.pulse ? 'animate-pulse' : ''}`} />
      {s.label}
    </span>
  );
}

export function GameBadge({
  game,
  variant,
  earlyAccess,
}: {
  game: string;
  variant?: string;
  earlyAccess?: boolean;
}) {
  const labels: Record<string, string> = {
    'minecraft-java': 'Minecraft Java',
    'minecraft-bedrock': 'Minecraft Bedrock',
    terraria: 'Terraria',
    palworld: 'Palworld',
    valheim: 'Valheim',
    satisfactory: 'Satisfactory',
    cs2: 'Counter-Strike 2',
  };
  return (
    <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-xs font-medium bg-[#222226] text-neutral-300 border border-white/[0.08] whitespace-nowrap">
      {labels[game] || game}
      {variant ? <span className="text-neutral-400 capitalize">· {variant}</span> : null}
      {earlyAccess ? (
        <span className="text-[10px] px-1 py-0.2 rounded bg-white/[0.08] text-neutral-300">Early Access</span>
      ) : null}
    </span>
  );
}

export function SparklineChart({
  data,
  max,
  color = '#e4e4e7',
  label,
  valueText,
}: {
  data: number[];
  max?: number;
  color?: string;
  label: string;
  valueText: string;
}) {
  const pts = data.length > 1 ? data : [0, ...data];
  const peak = Math.max(max || 1, ...pts, 1);
  const w = 240;
  const h = 56;
  const coords = pts.map((v, i) => {
    const x = (i / Math.max(1, pts.length - 1)) * w;
    const y = h - Math.min(1, Math.max(0, v / peak)) * (h - 6) - 3;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  const linePath = `M ${coords.join(' L ')}`;
  const areaPath = `${linePath} L ${w},${h} L 0,${h} Z`;
  const gradId = `spark-${label.replace(/\W/g, '')}`;

  return (
    <div className="bg-[#18181b] border border-white/[0.08] rounded-xl p-3.5">
      <div className="flex items-center justify-between mb-2">
        <span className="text-xs font-medium text-neutral-400">{label}</span>
        <span className="text-sm font-semibold text-white tabular-nums">{valueText}</span>
      </div>
      <svg viewBox={`0 0 ${w} ${h}`} className="w-full h-14 overflow-visible">
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.2" />
            <stop offset="100%" stopColor={color} stopOpacity="0.0" />
          </linearGradient>
        </defs>
        <path d={areaPath} fill={`url(#${gradId})`} />
        <path d={linePath} fill="none" stroke={color} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </div>
  );
}

export function Modal({
  open,
  onClose,
  title,
  subtitle,
  children,
  maxWidth = 'max-w-2xl',
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  children: React.ReactNode;
  maxWidth?: string;
}) {
  const titleId = useId();
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-2.5 sm:p-4 bg-black/75 backdrop-blur-sm">
      <div role="dialog" aria-labelledby={titleId} className={`w-full ${maxWidth} bg-[#18181b] border border-white/[0.1] rounded-2xl shadow-2xl overflow-hidden max-h-[92vh] flex flex-col`}>
        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-b border-white/[0.08] flex items-center justify-between gap-3">
          <div className="min-w-0">
            <h3 id={titleId} className="text-sm sm:text-base font-semibold text-white truncate">{title}</h3>
            {subtitle && <p className="text-xs text-neutral-400 mt-0.5">{subtitle}</p>}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close dialog"
            className="text-neutral-400 hover:text-white px-2 py-1 rounded-lg hover:bg-white/[0.06] text-sm shrink-0"
          >
            ✕
          </button>
        </div>
        <div className="p-4 sm:p-6 overflow-y-auto">{children}</div>
      </div>
    </div>
  );
}

export function ConfirmModal({
  open,
  onClose,
  onConfirm,
  title,
  message,
  confirmLabel = 'Confirm',
  danger = false,
  confirmText,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
  title: string;
  message: string;
  confirmLabel?: string;
  danger?: boolean;
  confirmText?: string;
}) {
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (open) {
      setTyped('');
      setBusy(false);
      setError('');
    }
  }, [open]);

  if (!open) return null;
  const ready = !confirmText || typed === confirmText;

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!ready || busy) return;
    setBusy(true);
    setError('');
    try {
      await onConfirm();
      onClose();
    } catch (err) {
      const message = err instanceof Error && err.message ? err.message : 'Request failed';
      setError(message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal open={open} onClose={() => { if (!busy) onClose(); }} title={title} maxWidth="max-w-md">
      <form onSubmit={submit} onKeyDown={(event) => {
        if (event.key === 'Escape' && !busy) {
          event.preventDefault();
          onClose();
        }
      }} className="space-y-4">
        <p className="whitespace-pre-wrap break-words text-xs text-neutral-300 leading-relaxed">{message}</p>
        {error && <div role="alert" className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}
        {confirmText && (
          <div>
            <label className="block text-[11px] text-neutral-400 mb-1.5">
              Type <code className="font-mono text-white">{confirmText}</code> to confirm
            </label>
            <input
              autoFocus
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
        )}
        <div className="flex justify-end gap-2 pt-1">
          <button
            type="button"
            autoFocus={!confirmText}
            disabled={busy}
            onClick={onClose}
            className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] text-neutral-300 text-xs border border-white/[0.08]"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={!ready || busy}
            className={`px-4 py-2 rounded-xl font-semibold text-xs disabled:opacity-40 transition ${
              danger
                ? 'bg-red-600 hover:bg-red-500 text-white'
                : 'bg-white hover:bg-neutral-200 text-neutral-950'
            }`}
          >
            {busy ? 'Working...' : confirmLabel}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export interface ToastItem {
  id: number;
  message: string;
  isError?: boolean;
}

export function ToastContainer({ toasts, onDismiss }: { toasts: ToastItem[]; onDismiss: (id: number) => void }) {
  if (toasts.length === 0) return null;
  return (
    <div className="fixed bottom-4 left-4 right-4 sm:left-auto sm:right-4 z-50 flex flex-col gap-2 sm:max-w-sm">
      {toasts.map((t) => (
        <div
          key={t.id}
          onClick={() => onDismiss(t.id)}
          className={`px-4 py-2.5 rounded-xl border shadow-xl text-xs cursor-pointer transition ${
            t.isError
              ? 'bg-[#1f1618] border-red-500/35 text-red-200'
              : 'bg-[#18181b] border-white/[0.14] text-white'
          }`}
        >
          {t.message}
        </div>
      ))}
    </div>
  );
}
