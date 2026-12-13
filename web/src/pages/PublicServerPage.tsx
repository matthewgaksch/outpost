import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError, formatBytes } from '../api';
import { copyText } from '../utils/clipboard';
import type { PublicPageView } from '../types';
import { GameBadge, Modal, OutpostLogo, StatusBadge } from '../components/ui';
import {
  decodeServerPropertiesMotd,
  parseMinecraftMotdLine,
  scrambleText,
  type MotdSegment,
} from '../utils/motd';
import {
  Check,
  Clock,
  Copy,
  Cpu,
  ExternalLink,
  HardDrive,
  KeyRound,
  Loader2,
  Megaphone,
  Play,
  RefreshCw,
} from 'lucide-react';

function formatCountdownMMSS(totalSec: number): string {
  const s = Math.max(0, Math.floor(totalSec));
  const hrs = Math.floor(s / 3600);
  const mins = Math.floor((s % 3600) / 60);
  const secs = s % 60;
  if (hrs > 0) {
    return `${hrs}:${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
  }
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
}

export function PublicServerPage({ slug }: { slug: string }) {
  const [data, setData] = useState<PublicPageView | null>(null);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [copiedAddr, setCopiedAddr] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);
  const [cooldownAnchor, setCooldownAnchor] = useState<{ remaining: number; at: number } | null>(null);
  const pollTimer = useRef<ReturnType<typeof setInterval> | null>(null);
  const pollStopped = useRef(false);
  const pollGen = useRef(0);
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState('');
  const [startNotice, setStartNotice] = useState('');
  const [passcodeOpen, setPasscodeOpen] = useState(false);
  const [passcodeInput, setPasscodeInput] = useState('');
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [obfTick, setObfTick] = useState(0);

  const stopPolling = useCallback(() => {
    pollStopped.current = true;
    if (pollTimer.current) {
      clearInterval(pollTimer.current);
      pollTimer.current = null;
    }
  }, []);

  const fetchPage = useCallback(async () => {
    const gen = pollGen.current;
    try {
      const res = await api.getPublicPage(slug);
      if (gen !== pollGen.current) return;
      setData(res);
      setNotFound(false);
      setLoadError('');
      setCooldownAnchor(
        res.cooldown_remaining_sec > 0 ? { remaining: res.cooldown_remaining_sec, at: Date.now() } : null,
      );
    } catch (e: unknown) {
      if (gen !== pollGen.current) return;
      if (e instanceof ApiError && e.status === 404) {
        setNotFound(true);
        setLoadError('');
        stopPolling();
      } else {
        setLoadError(e instanceof Error && e.message ? e.message : 'Could not load this server page');
      }
    } finally {
      if (gen === pollGen.current) setLoading(false);
    }
  }, [slug, stopPolling]);

  useEffect(() => {
    pollGen.current += 1;
    pollStopped.current = false;
    setData(null);
    setCooldownAnchor(null);
    setLoading(true);
    setNotFound(false);
    setLoadError('');
    void fetchPage();
    pollTimer.current = setInterval(() => {
      if (!pollStopped.current) void fetchPage();
    }, 5000);
    return () => {
      pollGen.current += 1;
      pollStopped.current = true;
      if (pollTimer.current) clearInterval(pollTimer.current);
    };
  }, [fetchPage]);

  useEffect(() => {
    const cooling = Boolean(cooldownAnchor && cooldownAnchor.remaining > 0);
    if (!data?.pending_power && !cooling) return;
    setNowMs(Date.now());
    const id = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(id);
  }, [data?.pending_power?.execute_at, cooldownAnchor]);

  const isJava = data?.game === 'minecraft-java';
  const [motdLine1, motdLine2] = useMemo(
    () => (data?.motd ? decodeServerPropertiesMotd(data.motd) : ['', '']),
    [data?.motd],
  );
  const segs1 = useMemo(() => parseMinecraftMotdLine(motdLine1), [motdLine1]);
  const segs2 = useMemo(() => (isJava ? parseMinecraftMotdLine(motdLine2) : []), [motdLine2, isJava]);
  const hasObfuscated = useMemo(
    () => segs1.some((s) => s.obfuscated) || segs2.some((s) => s.obfuscated),
    [segs1, segs2],
  );

  useEffect(() => {
    if (!hasObfuscated) return;
    const id = setInterval(() => setObfTick((t) => (t + 1) % 10000), 90);
    return () => clearInterval(id);
  }, [hasObfuscated]);

  const brandBar = () => (
    <header className="sticky top-0 z-20 bg-[#161618]/85 backdrop-blur-md border-b border-white/[0.06]">
      <div className="max-w-4xl mx-auto px-4 h-14 flex items-center gap-3">
        <OutpostLogo className="w-8 h-8" />
        <span className="text-sm font-semibold tracking-tight text-white">Gaksch Outpost</span>
      </div>
    </header>
  );

  if (loading && !data && !loadError && !notFound) {
    return (
      <div className="min-h-screen bg-[#111113] text-white flex flex-col">
        {brandBar()}
        <div className="flex-1 flex items-center justify-center text-xs text-neutral-400">
          Loading server status...
        </div>
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="min-h-screen bg-[#111113] text-white flex flex-col">
        {brandBar()}
        <div className="flex-1 flex flex-col items-center justify-center p-6 text-center space-y-4">
          <OutpostLogo className="w-11 h-11" />
          <h1 className="text-lg font-semibold text-white">Public Server Page Not Found</h1>
          <p className="text-xs text-neutral-400 max-w-sm">
            This server landing page either does not exist or has been disabled by the server administrator.
          </p>
        </div>
      </div>
    );
  }

  if (!data) {
    return (
      <div className="min-h-screen bg-[#111113] text-white flex flex-col">
        {brandBar()}
        <div className="flex-1 flex flex-col items-center justify-center p-6 text-center space-y-4">
          <OutpostLogo className="w-11 h-11" />
          <h1 className="text-lg font-semibold text-white">Could not load this server</h1>
          <p className="text-xs text-red-300 max-w-sm">{loadError || 'The public page request failed.'}</p>
          <button
            type="button"
            onClick={() => {
              setLoading(true);
              void fetchPage();
            }}
            className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  const accent = data.accent_color || '#3b82f6';
  const resolvedAddress =
    data.connect_address || (data.port ? `${window.location.hostname}:${data.port}` : '');
  const isOffline = data.status === 'offline' || data.status === 'error';
  const isTransitioning = data.status === 'installing' || data.status === 'starting' || data.status === 'stopping';
  const scheduledRemaining = data.pending_power
    ? Math.max(0, Math.ceil((new Date(data.pending_power.execute_at).getTime() - nowMs) / 1000))
    : 0;
  const cooldownLeft = cooldownAnchor
    ? Math.max(0, cooldownAnchor.remaining - Math.floor((nowMs - cooldownAnchor.at) / 1000))
    : 0;

  const triggerStart = async (passcode?: string) => {
    setStarting(true);
    setStartError('');
    setStartNotice('');
    try {
      await api.publicStartServer(data.slug, passcode);
      setPasscodeOpen(false);
      setPasscodeInput('');
      setStartNotice('Server start initiated! Status will update automatically.');
      await fetchPage();
    } catch (err: any) {
      setStartError(err.message || 'Failed to start server');
    } finally {
      setStarting(false);
    }
  };

  const handleStartClick = () => {
    setStartError('');
    setStartNotice('');
    if (data.has_start_passcode) {
      setPasscodeOpen(true);
    } else {
      triggerStart();
    }
  };

  const copyAddress = async () => {
    if (!resolvedAddress) return;
    setCopyFailed(false);
    try {
      await copyText(resolvedAddress);
      setCopiedAddr(true);
      setTimeout(() => setCopiedAddr(false), 1500);
    } catch {
      setCopiedAddr(false);
      setCopyFailed(true);
    }
  };

  const renderMotdSegs = (segs: MotdSegment[], fallback?: string) => {
    if (segs.length === 0) return <span className="text-[#666666]">{fallback || '\u00A0'}</span>;
    return segs.map((s, idx) => (
      <span
        key={idx}
        style={{
          color: s.color,
          fontWeight: s.bold ? 700 : 400,
          fontStyle: s.italic ? 'italic' : 'normal',
          textDecoration:
            [s.underline ? 'underline' : '', s.strikethrough ? 'line-through' : ''].filter(Boolean).join(' ') || 'none',
          textShadow: '1.5px 1.5px 0 rgba(0, 0, 0, 0.85)',
        }}
      >
        {s.obfuscated ? scrambleText(s.text, obfTick) : s.text}
      </span>
    ));
  };

  return (
    <div className="min-h-screen bg-[#111113] text-white flex flex-col">
      {brandBar()}
      <div className="flex-1 max-w-4xl w-full mx-auto px-4 py-7 sm:py-9 space-y-6 motion-page-in">
        {loadError && (
          <div className="rounded-2xl px-4 py-3 border border-red-500/30 bg-red-500/10 text-xs text-red-200">
            {loadError}
          </div>
        )}
        {data.announcement && (
          <div
            className="rounded-2xl px-4 py-3 border text-xs flex items-center gap-2.5 bg-[#18181b]"
            style={{ borderColor: `${accent}55` }}
          >
            <Megaphone className="w-4 h-4 shrink-0" style={{ color: accent }} />
            <span className="text-neutral-100">{data.announcement}</span>
          </div>
        )}

        {/* Hero Card */}
        <div className="bg-[#18181b] border border-white/[0.08] rounded-3xl overflow-hidden shadow-2xl">
          {data.has_banner ? (
            <div className="h-44 sm:h-56 w-full bg-[#101012] relative">
              <img
                src={api.publicPageBannerUrl(data.slug)}
                alt={data.title}
                className="w-full h-full object-cover"
              />
              <div className="absolute inset-0 bg-gradient-to-t from-[#18181b] via-[#18181b]/30 to-transparent" />
            </div>
          ) : (
            <div
              className="h-24 w-full"
              style={{
                background: `linear-gradient(135deg, ${accent}22 0%, rgba(24,24,27,0) 70%)`,
              }}
            />
          )}

          <div className={`px-4 sm:px-6 pb-5 sm:pb-6 ${data.has_banner ? '-mt-10 relative' : '-mt-12'} space-y-5`}>
            <div className="flex flex-wrap items-end justify-between gap-4">
              <div className="flex items-start sm:items-center gap-3.5 sm:gap-4 min-w-0 flex-1">
                {data.show_motd && data.has_icon ? (
                  <img
                    src={api.publicPageIconUrl(data.slug)}
                    alt="Server icon"
                    className="w-14 h-14 sm:w-16 sm:h-16 rounded-2xl border border-white/[0.15] bg-[#141418] shrink-0 shadow-lg"
                    style={{ imageRendering: 'pixelated' }}
                  />
                ) : (
                  <div
                    className="w-14 h-14 sm:w-16 sm:h-16 rounded-2xl border border-white/[0.12] bg-[#222226] flex items-center justify-center shrink-0 shadow-lg"
                    style={{ boxShadow: `0 0 0 1px ${accent}33` }}
                  >
                    <OutpostLogo className="w-8 h-8 sm:w-9 sm:h-9" />
                  </div>
                )}

                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 sm:gap-2.5">
                    <h1 className="text-xl sm:text-2xl font-semibold text-white break-words">{data.title}</h1>
                    <StatusBadge status={data.status} />
                  </div>
                  {data.subtitle && <p className="text-xs text-neutral-400 mt-1">{data.subtitle}</p>}
                  <div className="flex flex-wrap items-center gap-2 mt-2">
                    <GameBadge game={data.game} variant={data.show_version ? data.variant : undefined} />
                    {data.show_version && data.version && (
                      <span className="text-xs font-mono text-neutral-400">
                        {data.version.toLowerCase() === 'latest' ? 'Latest' : `v${data.version}`}
                      </span>
                    )}
                  </div>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2.5 w-full sm:w-auto">
                {data.allow_start && isOffline && (
                  <button
                    type="button"
                    disabled={starting || cooldownLeft > 0}
                    onClick={handleStartClick}
                    className="inline-flex items-center gap-2 px-5 py-2.5 rounded-xl font-semibold text-xs text-neutral-950 bg-white hover:bg-neutral-200 disabled:opacity-45 transition shadow"
                  >
                    {starting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-4 h-4" />}
                    {cooldownLeft > 0 ? `Wait ${cooldownLeft}s` : data.start_button_label || 'Start Server'}
                    {data.has_start_passcode && <KeyRound className="w-3.5 h-3.5 opacity-70" />}
                  </button>
                )}
                {data.allow_start && isTransitioning && (
                  <div className="inline-flex items-center gap-2 px-4 py-2.5 rounded-xl bg-[#222226] border border-white/[0.1] text-xs text-neutral-200">
                    <Loader2 className="w-3.5 h-3.5 animate-spin" style={{ color: accent }} />
                    {data.status === 'stopping' ? 'Stopping...' : 'Starting Server...'}
                  </div>
                )}
                <button
                  type="button"
                  onClick={fetchPage}
                  title="Refresh status"
                  className="p-2.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                >
                  <RefreshCw className="w-4 h-4" />
                </button>
              </div>
            </div>

            {startError && (
              <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{startError}</div>
            )}
            {startNotice && (
              <div className="p-3 rounded-xl bg-[#222226] border border-white/[0.12] text-neutral-100 text-xs">{startNotice}</div>
            )}

            {data.show_scheduled && data.pending_power && (
              <div
                className="px-4 py-3 rounded-xl border bg-[#222226]/80 text-xs flex items-center gap-2.5"
                style={{ borderColor: `${accent}44` }}
              >
                <Clock className="w-4 h-4 shrink-0" style={{ color: accent }} />
                <span className="text-neutral-200">
                  Server {data.pending_power.action === 'restart' ? 'restart' : 'shutdown'} scheduled in{' '}
                  <code className="font-mono text-white font-semibold">{formatCountdownMMSS(scheduledRemaining)}</code>
                </span>
              </div>
            )}
          </div>
        </div>

        {/* Connect & Stats / MOTD Grid */}
        <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
          {data.show_address && resolvedAddress && (
            <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-neutral-400">Connection Address</span>
                {data.protocol && (
                  <span className="text-[10px] font-mono uppercase px-2 py-0.5 rounded bg-[#222226] border border-white/[0.06] text-neutral-300">
                    {data.protocol}
                  </span>
                )}
              </div>
              <button
                type="button"
                onClick={copyAddress}
                className="w-full flex items-center justify-between gap-2 px-4 py-3 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] font-mono text-sm text-white transition"
              >
                <span className="truncate">{resolvedAddress}</span>
                {copiedAddr ? <Check className="w-4 h-4 text-white shrink-0" /> : <Copy className="w-4 h-4 text-neutral-400 shrink-0" />}
              </button>
              {copyFailed && <p className="text-xs text-red-300">Could not copy the address.</p>}
              {data.connect_hint && <p className="text-xs text-neutral-400">{data.connect_hint}</p>}
              {data.extra_ports && data.extra_ports.length > 0 && (
                <div className="pt-2 border-t border-white/[0.06] space-y-1.5">
                  <div className="text-[10px] uppercase text-neutral-500">Additional Ports</div>
                  {data.extra_ports.map((ep, i) => (
                    <div key={i} className="flex items-center justify-between text-xs font-mono bg-[#222226] px-3 py-1.5 rounded-lg">
                      <span className="text-neutral-200">
                        :{ep.port}/{ep.protocol}
                      </span>
                      {ep.label && <span className="text-neutral-400 text-[11px]">{ep.label}</span>}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {data.show_stats && data.stats && (
            <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-4">
              <div className="text-xs font-medium text-neutral-400">Live Server Performance</div>
              <div className="grid grid-cols-2 gap-3">
                <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
                  <div className="flex items-center gap-1.5 text-[11px] text-neutral-400">
                    <Cpu className="w-3.5 h-3.5" /> CPU
                  </div>
                  <div className="text-lg font-semibold text-white mt-1 tabular-nums">
                    {data.stats.cpu_percent.toFixed(1)}%
                  </div>
                </div>
                <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
                  <div className="flex items-center gap-1.5 text-[11px] text-neutral-400">
                    <HardDrive className="w-3.5 h-3.5" /> Memory
                  </div>
                  <div className="text-lg font-semibold text-white mt-1 tabular-nums">
                    {formatBytes(data.stats.memory_bytes)}
                  </div>
                  <div className="text-[10px] text-neutral-500">of {data.stats.memory_limit_mb} MB</div>
                </div>
              </div>
            </div>
          )}

          {data.show_motd && data.motd && (
            <div className={`bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-3 ${!(data.show_address && data.show_stats) ? 'md:col-span-2' : ''}`}>
              <div className="text-xs font-medium text-neutral-400">Minecraft Server Banner</div>
              <div className="flex items-start gap-3.5 p-3.5 rounded-xl bg-[#111113] border border-white/[0.06]">
                {data.has_icon && (
                  <img
                    src={api.publicPageIconUrl(data.slug)}
                    alt="Server icon"
                    className="w-16 h-16 rounded-md border border-white/[0.1] shrink-0"
                    style={{ imageRendering: 'pixelated' }}
                  />
                )}
                <div className="flex-1 min-w-0 font-mono text-[13px] leading-[1.35]">
                  <div className="flex items-center justify-between gap-2 text-xs text-white font-semibold mb-1">
                    <span className="truncate">{data.title}</span>
                    {data.max_players && (
                      <span
                        className="text-neutral-400 font-normal"
                        aria-label={data.players_online === undefined
                          ? `Player count unavailable, capacity ${data.max_players}`
                          : `${data.players_online} of ${data.max_players} players online`}
                      >
                        {data.players_online ?? '—'}/{data.max_players}
                      </span>
                    )}
                  </div>
                  <div className="whitespace-pre overflow-x-auto">
                    <div className="min-h-[1.35em]">{renderMotdSegs(segs1)}</div>
                    {isJava && motdLine2 && <div className="min-h-[1.35em]">{renderMotdSegs(segs2)}</div>}
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>

        {/* Description / Rules */}
        {data.description && (
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-2.5">
            <h2 className="text-sm font-semibold text-white">About This Server</h2>
            <div className="text-xs text-neutral-300 leading-relaxed whitespace-pre-wrap">{data.description}</div>
          </div>
        )}

        {/* Community Links */}
        {data.links && data.links.length > 0 && (
          <div className="flex flex-wrap gap-2.5">
            {data.links.map((ln, idx) => (
              <a
                key={idx}
                href={ln.url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-2 px-4 py-2.5 rounded-xl bg-[#18181b] hover:bg-[#222226] border border-white/[0.08] text-xs font-medium text-neutral-200 transition"
              >
                {ln.label}
                <ExternalLink className="w-3.5 h-3.5 text-neutral-400" />
              </a>
            ))}
          </div>
        )}
      </div>

      <footer className="py-5 px-4 border-t border-white/[0.06] bg-[#161618]/50">
        <div className="max-w-4xl mx-auto flex flex-wrap items-center justify-between gap-3 text-[11px] text-neutral-500">
          <div>{data.footer_text || ''}</div>
          <a
            href="https://outpost.gaksch.net"
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-2 text-neutral-400 hover:text-white transition"
          >
            <span>Powered by</span>
            <OutpostLogo className="w-4 h-4" />
            <span className="font-semibold text-neutral-200 tracking-tight">Gaksch Outpost</span>
          </a>
        </div>
      </footer>

      {/* Passcode Prompt Modal */}
      <Modal
        open={passcodeOpen}
        onClose={() => setPasscodeOpen(false)}
        title={data.start_button_label || 'Start Server'}
        subtitle="Enter the server start passcode to continue."
        maxWidth="max-w-sm"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            triggerStart(passcodeInput);
          }}
          className="space-y-4"
        >
          <input
            autoFocus
            type="password"
            value={passcodeInput}
            onChange={(e) => setPasscodeInput(e.target.value)}
            placeholder="Passcode"
            className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-xs text-white focus:outline-none focus:border-blue-500"
          />
          {startError && <div className="text-xs text-red-400">{startError}</div>}
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setPasscodeOpen(false)}
              className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] text-neutral-300 text-xs border border-white/[0.08]"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={starting || !passcodeInput.trim()}
              className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs"
            >
              {starting ? 'Starting...' : data.start_button_label || 'Start Server'}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
