import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api';
import { MinecraftQuickControls } from './MinecraftQuickControls';
import { PregenPanel } from './PregenPanel';
import { copyText } from '../../utils/clipboard';
import type { MinecraftPlayersData, Server } from '../../types';
import {
  MC_COLORS,
  type MotdSegment,
  centerMotdLine,
  decodeServerPropertiesMotd,
  encodeServerPropertiesMotd,
  parseMinecraftMotdLine,
  scrambleText,
  stripFormattingCodes,
} from '../../utils/motd';
import {
  AlignCenter,
  Ban,
  Bold,
  Check,
  Copy,
  ImagePlus,
  Italic,
  RotateCcw,
  Save,
  Shield,
  Sparkles,
  Strikethrough,
  Trash2,
  Underline,
  Upload,
  UserPlus,
  Users,
} from 'lucide-react';

const MOTD_PRESETS: { name: string; line1: string; line2: string }[] = [
  {
    name: 'Survival SMP',
    line1: '§b§lOutpost §f§lSMP §8| §7Survival 1.21+',
    line2: '§aOnline 24/7 §8• §eJoin & Explore!',
  },
  {
    name: 'Clean Minimal',
    line1: '§f§lGaksch Outpost §7Server',
    line2: '§7Whitelist enabled §8— §9Welcome back',
  },
  {
    name: 'Modded',
    line1: '§d§lModded Realm §8[§5Fabric / Forge§8]',
    line2: '§7Check modpack version before joining',
  },
  {
    name: 'Maintenance',
    line1: '§c§lServer Under Maintenance',
    line2: '§7Back online shortly §8• §eThank you for waiting',
  },
];

function DefaultServerIconPlaceholder() {
  return (
    <div className="w-16 h-16 rounded-md bg-[#202024] border border-white/[0.08] flex flex-col items-center justify-center shrink-0 select-none overflow-hidden">
      <div className="w-full h-5 bg-[#4f7d3a]" />
      <div className="w-full flex-1 bg-[#6b4d35] flex items-center justify-center">
        <span className="font-mono text-[10px] font-bold text-white/75 tracking-tight">64×64</span>
      </div>
    </div>
  );
}

export function MinecraftToolsTab({
  server,
  notify,
}: {
  server: Server;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const isJava = server.game === 'minecraft-java';
  const canWriteFiles = server.permissions.includes('files.write');
  const canWriteConsole = server.permissions.includes('console.write');
  const isRunning = server.status === 'running' || server.status === 'starting';

  // MOTD state
  const [configValues, setConfigValues] = useState<Record<string, string>>({});
  const [line1, setLine1] = useState('');
  const [line2, setLine2] = useState('');
  const [previewTitle, setPreviewTitle] = useState(server.name);
  const [hexColor, setHexColor] = useState('#3b82f6');
  const [activeLine, setActiveLine] = useState<1 | 2>(1);
  const [savingMotd, setSavingMotd] = useState(false);
  const [copiedRaw, setCopiedRaw] = useState(false);
  const [obfTick, setObfTick] = useState(0);
  const line1Ref = useRef<HTMLInputElement>(null);
  const line2Ref = useRef<HTMLInputElement>(null);

  // Icon state
  const [iconBust, setIconBust] = useState(() => Date.now());
  const [hasServerIcon, setHasServerIcon] = useState(true);
  const [iconLoadFailed, setIconLoadFailed] = useState(false);
  const [draftIconDataUrl, setDraftIconDataUrl] = useState<string | null>(null);
  const [sourceImage, setSourceImage] = useState<HTMLImageElement | null>(null);
  const [fitMode, setFitMode] = useState<'cover' | 'contain'>('cover');
  const [pixelated, setPixelated] = useState(false);
  const [uploadingIcon, setUploadingIcon] = useState(false);
  const [removingIcon, setRemovingIcon] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);

  // Players & access state
  const [players, setPlayers] = useState<MinecraftPlayersData | null>(null);
  const [loadingPlayers, setLoadingPlayers] = useState(false);
  const [playerTab, setPlayerTab] = useState<'whitelist' | 'ops' | 'bans'>('whitelist');
  const [playerInput, setPlayerInput] = useState('');
  const [opLevel, setOpLevel] = useState(4);
  const [banReason, setBanReason] = useState('');
  const [playerBusy, setPlayerBusy] = useState(false);

  const loadConfig = useCallback(async () => {
    try {
      const res = await api.getConfig(server.id);
      const vals = res.values || {};
      setConfigValues(vals);
      const rawMotd = vals.motd || vals['server-name'] || 'A Gaksch Outpost Minecraft Server';
      const [l1, l2] = decodeServerPropertiesMotd(rawMotd);
      setLine1(l1);
      setLine2(isJava ? l2 : '');
    } catch (e: any) {
      notify(e.message || 'Failed to load server configuration', true);
    }
  }, [server.id, isJava]);

  const loadPlayers = useCallback(async () => {
    if (!isJava) return;
    setLoadingPlayers(true);
    try {
      const data = await api.getMinecraftPlayers(server.id);
      setPlayers(data);
    } catch {
      setPlayers(null);
    } finally {
      setLoadingPlayers(false);
    }
  }, [server.id, isJava]);

  useEffect(() => {
    setPreviewTitle(server.name);
    setDraftIconDataUrl(null);
    setSourceImage(null);
    setHasServerIcon(true);
    setIconLoadFailed(false);
    setIconBust(Date.now());
    loadConfig();
    loadPlayers();
  }, [server.id, loadConfig, loadPlayers]);

  useEffect(() => {
    let cancelled = false;
    const url = api.serverIconUrl(server.id, iconBust);
    fetch(url, { credentials: 'include' })
      .then((res) => {
        if (cancelled) return;
        if (res.status === 404) {
          setHasServerIcon(false);
          setIconLoadFailed(false);
          return;
        }
        if (!res.ok) {
          setIconLoadFailed(true);
          return;
        }
        setHasServerIcon(true);
        setIconLoadFailed(false);
      })
      .catch(() => {
        if (!cancelled) setIconLoadFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [server.id, iconBust]);

  const segs1 = useMemo(() => parseMinecraftMotdLine(line1), [line1]);
  const segs2 = useMemo(() => (isJava ? parseMinecraftMotdLine(line2) : []), [line2, isJava]);
  const hasObfuscated = useMemo(
    () => segs1.some((s) => s.obfuscated) || segs2.some((s) => s.obfuscated),
    [segs1, segs2],
  );

  useEffect(() => {
    if (!hasObfuscated) return;
    const id = setInterval(() => setObfTick((t) => (t + 1) % 10000), 90);
    return () => clearInterval(id);
  }, [hasObfuscated]);

  // Render 64x64 preview canvas whenever sourceImage, fitMode, or pixelated changes
  useEffect(() => {
    if (!sourceImage || !canvasRef.current) return;
    const canvas = canvasRef.current;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    ctx.clearRect(0, 0, 64, 64);
    ctx.imageSmoothingEnabled = !pixelated;
    ctx.imageSmoothingQuality = pixelated ? 'low' : 'high';

    const iw = sourceImage.naturalWidth || sourceImage.width;
    const ih = sourceImage.naturalHeight || sourceImage.height;
    if (!iw || !ih) return;

    if (fitMode === 'cover') {
      const scale = Math.max(64 / iw, 64 / ih);
      const dw = iw * scale;
      const dh = ih * scale;
      ctx.drawImage(sourceImage, (64 - dw) / 2, (64 - dh) / 2, dw, dh);
    } else {
      const scale = Math.min(64 / iw, 64 / ih);
      const dw = iw * scale;
      const dh = ih * scale;
      ctx.drawImage(sourceImage, (64 - dw) / 2, (64 - dh) / 2, dw, dh);
    }
    setDraftIconDataUrl(canvas.toDataURL('image/png'));
  }, [sourceImage, fitMode, pixelated]);

  const insertToken = (code: string) => {
    const ref = activeLine === 2 && isJava ? line2Ref.current : line1Ref.current;
    const current = activeLine === 2 && isJava ? line2 : line1;
    const setFn = activeLine === 2 && isJava ? setLine2 : setLine1;

    if (!ref) {
      setFn(current + code);
      return;
    }
    const start = ref.selectionStart ?? current.length;
    const end = ref.selectionEnd ?? current.length;
    const next = current.slice(0, start) + code + current.slice(end);
    setFn(next);
    requestAnimationFrame(() => {
      ref.focus();
      ref.setSelectionRange(start + code.length, start + code.length);
    });
  };

  const encodedMotd = encodeServerPropertiesMotd(line1, line2, isJava);
  const motdKey = isJava ? 'motd' : 'server-name';

  const handleSaveMotd = async () => {
    setSavingMotd(true);
    try {
      const latest = await api.getConfig(server.id);
      const merged = { ...(latest.values || configValues), [motdKey]: encodedMotd };
      const res = await api.updateConfig(server.id, merged);
      setConfigValues(res.values || merged);
      notify(isRunning ? 'MOTD saved to config (restart server to apply live)' : 'MOTD saved.');
    } catch (e: any) {
      notify(e.message || 'Failed to save MOTD', true);
    } finally {
      setSavingMotd(false);
    }
  };

  const copyRawMotd = async () => {
    try {
      await copyText(`${motdKey}=${encodedMotd}`);
      setCopiedRaw(true);
      setTimeout(() => setCopiedRaw(false), 1500);
    } catch (e: unknown) {
      setCopiedRaw(false);
      notify(e instanceof Error ? e.message : 'Could not copy MOTD', true);
    }
  };

  const handleSelectIconFile = (file: File | undefined | null) => {
    if (!file) return;
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => {
      setSourceImage(img);
      URL.revokeObjectURL(url);
    };
    img.onerror = () => {
      URL.revokeObjectURL(url);
      notify('Could not decode selected image file', true);
    };
    img.src = url;
  };

  const handleUploadIcon = async () => {
    if (!canvasRef.current || !sourceImage) return;
    setUploadingIcon(true);
    try {
      const blob = await new Promise<Blob | null>((resolve) => canvasRef.current?.toBlob(resolve, 'image/png'));
      if (!blob) throw new Error('Failed to generate PNG icon');
      await api.uploadServerIcon(server.id, blob, 'server-icon.png');
      setDraftIconDataUrl(null);
      setSourceImage(null);
      setHasServerIcon(true);
      setIconLoadFailed(false);
      setIconBust(Date.now());
      notify(isRunning ? 'Server icon saved (restart server to refresh client cache)' : 'Server icon saved.');
    } catch (e: any) {
      notify(e.message || 'Failed to upload server icon', true);
    } finally {
      setUploadingIcon(false);
    }
  };

  const handleRemoveIcon = async () => {
    setRemovingIcon(true);
    try {
      await api.deleteServerIcon(server.id);
      setDraftIconDataUrl(null);
      setSourceImage(null);
      setHasServerIcon(false);
      setIconLoadFailed(false);
      setIconBust(Date.now());
      notify('Server icon removed.');
    } catch (e: any) {
      notify(e.message || 'Failed to delete server icon', true);
    } finally {
      setRemovingIcon(false);
    }
  };

  const runPlayerAction = async (body: Parameters<typeof api.minecraftPlayerAction>[1], successMsg: string) => {
    setPlayerBusy(true);
    try {
      const updated = await api.minecraftPlayerAction(server.id, body);
      setPlayers(updated);
      notify(successMsg);
      return true;
    } catch (e: any) {
      notify(e.message || 'Player action failed', true);
      return false;
    } finally {
      setPlayerBusy(false);
    }
  };

  const handlePlayerSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const player = playerInput.trim();
    if (!player) return;
    if (playerTab === 'whitelist') {
      if (await runPlayerAction({ action: 'whitelist_add', player }, `Added ${player} to whitelist`)) {
        setPlayerInput('');
      }
    } else if (playerTab === 'ops') {
      if (await runPlayerAction({ action: 'op_add', player, level: opLevel }, `Granted OP to ${player}`)) {
        setPlayerInput('');
      }
    } else {
      if (await runPlayerAction({ action: 'ban_add', player, reason: banReason.trim() }, `Banned ${player}`)) {
        setPlayerInput('');
        setBanReason('');
      }
    }
  };

  const renderPreviewSegments = (segs: MotdSegment[], fallbackText?: string) => {
    if (segs.length === 0) {
      return <span className="text-[#666666]">{fallbackText || '\u00A0'}</span>;
    }
    return segs.map((s, idx) => (
      <span
        key={idx}
        style={{
          color: s.color,
          fontWeight: s.bold ? 700 : 400,
          fontStyle: s.italic ? 'italic' : 'normal',
          textDecoration: [s.underline ? 'underline' : '', s.strikethrough ? 'line-through' : '']
            .filter(Boolean)
            .join(' ') || 'none',
          textShadow: '1.5px 1.5px 0 rgba(0, 0, 0, 0.85)',
        }}
      >
        {s.obfuscated ? scrambleText(s.text, obfTick) : s.text}
      </span>
    ));
  };

  const activeIconSrc =
    draftIconDataUrl || (hasServerIcon && !iconLoadFailed ? api.serverIconUrl(server.id, iconBust) : null);
  const maxPlayers = configValues['max-players'] || '20';

  return (
    <div className="space-y-5">
      {isJava && <PregenPanel server={server} notify={notify} />}
      {/* Section 1: MOTD Designer + Server Icon */}
      <div className="grid grid-cols-1 xl:grid-cols-3 gap-5">
        {/* MOTD Designer */}
        <div className={`${isJava ? 'xl:col-span-2' : 'xl:col-span-3'} bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5`}>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h3 className="text-sm font-semibold text-white">MOTD Designer & Live Preview</h3>
              <p className="text-xs text-neutral-400 mt-0.5">
                {isJava
                  ? 'Design your two-line Multiplayer server list banner with Minecraft color & formatting codes.'
                  : 'Customize the server name shown in the Minecraft Bedrock server list.'}
              </p>
            </div>
            {canWriteFiles && (
              <button
                type="button"
                disabled={savingMotd}
                onClick={handleSaveMotd}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition"
              >
                <Save className="w-3.5 h-3.5" /> {savingMotd ? 'Saving...' : 'Save MOTD'}
              </button>
            )}
          </div>

          {/* Authentic Minecraft Multiplayer Server List Preview */}
          <div className="rounded-xl bg-[#0c0c0e] border border-white/[0.1] p-3.5 sm:p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-neutral-500">
              <span className="uppercase tracking-wider font-medium">Multiplayer Screen Preview</span>
              <input
                type="text"
                value={previewTitle}
                onChange={(e) => setPreviewTitle(e.target.value)}
                aria-label="Preview server list entry title"
                className="bg-transparent border-b border-white/[0.08] focus:border-blue-500 text-left sm:text-right text-neutral-400 focus:text-white text-[11px] px-1 py-0.5 focus:outline-none w-full sm:w-44"
              />
            </div>

            <div className="flex items-start gap-3.5 p-3 rounded-lg bg-[#141418] border border-white/[0.06]">
              {isJava &&
                (activeIconSrc ? (
                  <img
                    src={activeIconSrc}
                    alt="Server icon"
                    onError={() => {
                      if (!draftIconDataUrl) setIconLoadFailed(true);
                    }}
                    className="w-16 h-16 rounded-md border border-white/[0.1] shrink-0 bg-[#101012]"
                    style={{ imageRendering: 'pixelated' }}
                  />
                ) : (
                  <DefaultServerIconPlaceholder />
                ))}

              <div className="flex-1 min-w-0">
                <div className="flex items-center justify-between gap-2">
                  <div className="font-mono text-sm font-semibold text-white truncate" style={{ textShadow: '1.5px 1.5px 0 rgba(0,0,0,0.85)' }}>
                    {previewTitle || server.name}
                  </div>
                  <div className="flex items-center gap-2 shrink-0 font-mono text-xs text-neutral-300">
                    <span>
                      <span className="text-neutral-300">0</span>
                      <span className="text-neutral-500">/{maxPlayers}</span>
                    </span>
                    <span className="inline-flex items-end gap-[2px] h-3.5" title="Connection Ping">
                      <span className="w-[2.5px] h-1 bg-emerald-400" />
                      <span className="w-[2.5px] h-1.5 bg-emerald-400" />
                      <span className="w-[2.5px] h-2 bg-emerald-400" />
                      <span className="w-[2.5px] h-2.5 bg-emerald-400" />
                      <span className="w-[2.5px] h-3 bg-emerald-400" />
                    </span>
                  </div>
                </div>

                <div className="mt-1.5 font-mono text-[13px] leading-[1.35] whitespace-pre overflow-x-auto">
                  <div className="min-h-[1.35em]">{renderPreviewSegments(segs1, 'Line 1')}</div>
                  {isJava && <div className="min-h-[1.35em]">{renderPreviewSegments(segs2, '')}</div>}
                </div>
              </div>
            </div>
          </div>

          {/* Formatting Toolbar */}
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-1.5">
              {MC_COLORS.map((c) => (
                <button
                  key={c.code}
                  type="button"
                  disabled={!canWriteFiles}
                  onClick={() => insertToken(`§${c.code}`)}
                  title={`${c.name} (§${c.code})`}
                  className="w-6 h-6 rounded-md border border-white/[0.15] hover:scale-110 transition flex items-center justify-center disabled:opacity-40"
                  style={{ backgroundColor: c.hex }}
                >
                  <span
                    className="font-mono text-[10px] font-bold"
                    style={{ color: ['0', '1', '2', '3', '4', '5', '8', '9'].includes(c.code) ? '#ffffff' : '#000000' }}
                  >
                    {c.code}
                  </span>
                </button>
              ))}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§l')}
                title="Bold (§l)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <Bold className="w-3.5 h-3.5" /> Bold
              </button>
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§o')}
                title="Italic (§o)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <Italic className="w-3.5 h-3.5" /> Italic
              </button>
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§n')}
                title="Underline (§n)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <Underline className="w-3.5 h-3.5" /> Underline
              </button>
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§m')}
                title="Strikethrough (§m)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <Strikethrough className="w-3.5 h-3.5" /> Strike
              </button>
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§k')}
                title="Obfuscated / Magic (§k)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <Sparkles className="w-3.5 h-3.5" /> Magic
              </button>
              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => insertToken('§r')}
                title="Reset Formatting (§r)"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <RotateCcw className="w-3.5 h-3.5" /> Reset
              </button>

              {isJava && (
                <div className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-[#222226] border border-white/[0.08]">
                  <input
                    type="color"
                    value={hexColor}
                    onChange={(e) => setHexColor(e.target.value)}
                    disabled={!canWriteFiles}
                    className="w-5 h-5 bg-transparent border-0 cursor-pointer"
                  />
                  <button
                    type="button"
                    disabled={!canWriteFiles}
                    onClick={() => insertToken(`&${hexColor.toUpperCase()}`)}
                    className="font-mono text-[11px] text-neutral-200 hover:text-white"
                  >
                    + {hexColor.toUpperCase()}
                  </button>
                </div>
              )}

              <button
                type="button"
                disabled={!canWriteFiles}
                onClick={() => {
                  if (activeLine === 2 && isJava) {
                    setLine2((v) => centerMotdLine(v));
                  } else {
                    setLine1((v) => centerMotdLine(v));
                  }
                }}
                title="Center active line with leading spaces"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
              >
                <AlignCenter className="w-3.5 h-3.5" /> Center Line {activeLine}
              </button>
            </div>
          </div>

          {/* Line Inputs */}
          <div className="space-y-2.5">
            <div>
              <div className="flex items-center justify-between mb-1">
                <label className="text-xs font-medium text-neutral-300">
                  {isJava ? 'Line 1' : 'Server Name / MOTD'}
                </label>
                <span className="text-[10px] font-mono text-neutral-500">
                  {stripFormattingCodes(line1).length} visible chars
                </span>
              </div>
              <input
                ref={line1Ref}
                type="text"
                disabled={!canWriteFiles}
                value={line1}
                onFocus={() => setActiveLine(1)}
                onChange={(e) => setLine1(e.target.value)}
                placeholder="§b§lMy Server §8| §7Survival"
                className={`w-full bg-[#222226] border rounded-xl px-3.5 py-2 font-mono text-xs text-white focus:outline-none ${
                  activeLine === 1 ? 'border-blue-500/60' : 'border-white/[0.1]'
                }`}
              />
            </div>

            {isJava && (
              <div>
                <div className="flex items-center justify-between mb-1">
                  <label className="text-xs font-medium text-neutral-300">Line 2</label>
                  <span className="text-[10px] font-mono text-neutral-500">
                    {stripFormattingCodes(line2).length} visible chars
                  </span>
                </div>
                <input
                  ref={line2Ref}
                  type="text"
                  disabled={!canWriteFiles}
                  value={line2}
                  onFocus={() => setActiveLine(2)}
                  onChange={(e) => setLine2(e.target.value)}
                  placeholder="§aJoin & Explore!"
                  className={`w-full bg-[#222226] border rounded-xl px-3.5 py-2 font-mono text-xs text-white focus:outline-none ${
                    activeLine === 2 ? 'border-blue-500/60' : 'border-white/[0.1]'
                  }`}
                />
              </div>
            )}
          </div>

          {/* Presets & Raw Property Preview */}
          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-white/[0.06]">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] text-neutral-500 mr-1">Presets:</span>
              {MOTD_PRESETS.map((p) => (
                <button
                  key={p.name}
                  type="button"
                  disabled={!canWriteFiles}
                  onClick={() => {
                    setLine1(p.line1);
                    if (isJava) setLine2(p.line2);
                  }}
                  className="px-2.5 py-1 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.06] text-[11px] text-neutral-300 disabled:opacity-40"
                >
                  {p.name}
                </button>
              ))}
            </div>
            <button
              type="button"
              onClick={copyRawMotd}
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.06] font-mono text-[11px] text-neutral-300"
            >
              {copiedRaw ? <Check className="w-3 h-3 text-white" /> : <Copy className="w-3 h-3" />}
              Copy {motdKey}=
            </button>
          </div>
          <div className="bg-[#111113] border border-white/[0.06] rounded-xl px-3 py-2 font-mono text-[11px] text-neutral-400 truncate">
            {motdKey}={encodedMotd}
          </div>
        </div>

        {/* Server Icon Editor (Minecraft Java) */}
        {isJava && (
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4 flex flex-col justify-between">
            <div className="space-y-4">
              <div>
                <h3 className="text-sm font-semibold text-white">Server Icon</h3>
                <p className="text-xs text-neutral-400 mt-0.5">
                  Saved as <code className="font-mono text-neutral-300">server-icon.png</code> (64×64 PNG).
                </p>
              </div>

              <div className="flex items-center gap-4 bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
                {activeIconSrc ? (
                  <img
                    src={activeIconSrc}
                    alt="Current or draft server icon"
                    onError={() => {
                      if (!draftIconDataUrl) setIconLoadFailed(true);
                    }}
                    className="w-16 h-16 rounded-lg border border-white/[0.12] bg-[#101012] shrink-0"
                    style={{ imageRendering: 'pixelated' }}
                  />
                ) : (
                  <DefaultServerIconPlaceholder />
                )}
                <div className="text-xs space-y-1 min-w-0">
                  <div className="font-medium text-white">
                    {sourceImage
                      ? 'Draft Preview (Unsaved)'
                      : iconLoadFailed
                        ? 'Icon preview unavailable'
                        : hasServerIcon
                          ? 'Active server-icon.png'
                          : 'No custom icon'}
                  </div>
                  <div className="text-neutral-400 text-[11px]">
                    Any PNG, JPG, WebP, GIF, or SVG is automatically resized to 64×64.
                  </div>
                </div>
              </div>

              <canvas ref={canvasRef} width={64} height={64} className="hidden" />

              <div
                onDragOver={(e) => {
                  e.preventDefault();
                  setDragOver(true);
                }}
                onDragLeave={() => setDragOver(false)}
                onDrop={(e) => {
                  e.preventDefault();
                  setDragOver(false);
                  if (!canWriteFiles) return;
                  handleSelectIconFile(e.dataTransfer.files?.[0]);
                }}
                onClick={() => canWriteFiles && fileInputRef.current?.click()}
                className={`border-2 border-dashed rounded-xl p-5 text-center cursor-pointer transition ${
                  dragOver
                    ? 'border-blue-500 bg-blue-500/10'
                    : 'border-white/[0.12] hover:border-white/[0.25] bg-[#222226]/60'
                } ${!canWriteFiles ? 'opacity-50 pointer-events-none' : ''}`}
              >
                <input
                  ref={fileInputRef}
                  type="file"
                  accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml"
                  className="hidden"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = '';
                    handleSelectIconFile(file);
                  }}
                />
                <ImagePlus className="w-6 h-6 text-neutral-400 mx-auto mb-2" />
                <div className="text-xs font-medium text-neutral-200">Click or drop an image here</div>
                <div className="text-[11px] text-neutral-500 mt-0.5">Previewed live in the Multiplayer card</div>
              </div>

              {sourceImage && (
                <div className="space-y-2.5 bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                  <div className="flex items-center justify-between text-xs">
                    <span className="text-neutral-400">Fit Mode</span>
                    <div className="flex gap-1">
                      {(['cover', 'contain'] as const).map((m) => (
                        <button
                          key={m}
                          type="button"
                          onClick={() => setFitMode(m)}
                          className={`px-2 py-1 rounded text-[11px] capitalize border ${
                            fitMode === m
                              ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                              : 'bg-[#18181b] text-neutral-400 border-white/[0.08]'
                          }`}
                        >
                          {m === 'cover' ? 'Crop' : 'Fit'}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="flex items-center justify-between text-xs">
                    <span className="text-neutral-400">Scaling</span>
                    <div className="flex gap-1">
                      <button
                        type="button"
                        onClick={() => setPixelated(false)}
                        className={`px-2 py-1 rounded text-[11px] border ${
                          !pixelated
                            ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                            : 'bg-[#18181b] text-neutral-400 border-white/[0.08]'
                        }`}
                      >
                        Smooth
                      </button>
                      <button
                        type="button"
                        onClick={() => setPixelated(true)}
                        className={`px-2 py-1 rounded text-[11px] border ${
                          pixelated
                            ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                            : 'bg-[#18181b] text-neutral-400 border-white/[0.08]'
                        }`}
                      >
                        Pixelated
                      </button>
                    </div>
                  </div>
                </div>
              )}
            </div>

            {canWriteFiles && (
              <div className="flex items-center gap-2 pt-2">
                <button
                  type="button"
                  disabled={!sourceImage || uploadingIcon}
                  onClick={handleUploadIcon}
                  className="flex-1 inline-flex items-center justify-center gap-1.5 px-3.5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-35 text-neutral-950 font-semibold text-xs transition"
                >
                  <Upload className="w-3.5 h-3.5" /> {uploadingIcon ? 'Uploading...' : 'Save Icon'}
                </button>
                <button
                  type="button"
                  disabled={!hasServerIcon || removingIcon}
                  onClick={handleRemoveIcon}
                  title="Remove server-icon.png"
                  className="inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-xl bg-[#222226] hover:bg-red-950/60 disabled:opacity-35 text-neutral-300 hover:text-red-300 border border-white/[0.08] text-xs transition"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Section 2: Players & Access Lists (Java) + Quick Server Controls */}
      <div className="grid grid-cols-1 xl:grid-cols-2 gap-5">
        {isJava && (
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h3 className="text-sm font-semibold text-white">Players & Access Lists</h3>
                <p className="text-xs text-neutral-400 mt-0.5">
                  {isRunning
                    ? 'Changes are executed live via console commands.'
                    : 'Server is offline — changes update whitelist.json, ops.json, and banned-players.json directly.'}
                </p>
              </div>
              <label className="inline-flex items-center gap-2 text-xs text-neutral-200 cursor-pointer bg-[#222226] px-3 py-1.5 rounded-xl border border-white/[0.08]">
                <input
                  type="checkbox"
                  disabled={playerBusy || !(isRunning ? canWriteConsole || canWriteFiles : canWriteFiles)}
                  checked={Boolean(players?.whitelist_enabled)}
                  onChange={(e) =>
                    runPlayerAction(
                      { action: 'whitelist_toggle', enabled: e.target.checked },
                      `Whitelist ${e.target.checked ? 'enabled' : 'disabled'}`,
                    )
                  }
                  className="accent-blue-500"
                />
                Whitelist
              </label>
            </div>

            <div className="flex flex-wrap sm:flex-nowrap gap-1.5 p-1 rounded-xl bg-[#111113] border border-white/[0.08]">
              {[
                { id: 'whitelist' as const, label: `Whitelist (${players?.whitelist.length ?? 0})`, icon: <Users className="w-3.5 h-3.5" /> },
                { id: 'ops' as const, label: `Operators (${players?.ops.length ?? 0})`, icon: <Shield className="w-3.5 h-3.5" /> },
                { id: 'bans' as const, label: `Bans (${players?.banned_players.length ?? 0})`, icon: <Ban className="w-3.5 h-3.5" /> },
              ].map((st) => (
                <button
                  key={st.id}
                  type="button"
                  onClick={() => setPlayerTab(st.id)}
                  className={`flex-1 whitespace-nowrap inline-flex items-center justify-center gap-1.5 py-2 px-2.5 rounded-lg text-xs font-medium transition ${
                    playerTab === st.id
                      ? 'bg-blue-500/20 text-blue-300 border border-blue-500/35'
                      : 'text-neutral-400 hover:text-white border border-transparent'
                  }`}
                >
                  {st.icon}
                  {st.label}
                </button>
              ))}
            </div>

            <form onSubmit={handlePlayerSubmit} className="space-y-2">
              <div className="flex flex-wrap gap-2">
                <input
                  type="text"
                  value={playerInput}
                  onChange={(e) => setPlayerInput(e.target.value)}
                  placeholder="Minecraft username (e.g. Notch)"
                  className="flex-1 min-w-[160px] bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                />
                {playerTab === 'ops' && !isRunning && (
                  <select
                    value={opLevel}
                    onChange={(e) => setOpLevel(parseInt(e.target.value, 10))}
                    className="bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                  >
                    <option value={4}>Level 4 (Owner)</option>
                    <option value={3}>Level 3 (Admin)</option>
                    <option value={2}>Level 2 (Command)</option>
                    <option value={1}>Level 1 (Bypass)</option>
                  </select>
                )}
                {playerTab === 'bans' && (
                  <input
                    type="text"
                    value={banReason}
                    onChange={(e) => setBanReason(e.target.value)}
                    placeholder="Reason (optional)"
                    className="flex-1 min-w-[140px] bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                  />
                )}
                <button
                  type="submit"
                  disabled={playerBusy || !playerInput.trim() || !(isRunning ? canWriteConsole : canWriteFiles)}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-35 text-neutral-950 font-semibold text-xs"
                >
                  <UserPlus className="w-3.5 h-3.5" />
                  {playerTab === 'whitelist' ? 'Add' : playerTab === 'ops' ? 'Op' : 'Ban'}
                </button>
                {playerTab === 'bans' && isRunning && (
                  <button
                    type="button"
                    disabled={playerBusy || !playerInput.trim() || !canWriteConsole}
                    onClick={async () => {
                      const p = playerInput.trim();
                      if (await runPlayerAction({ action: 'kick', player: p, reason: banReason.trim() }, `Kicked ${p}`)) {
                        setPlayerInput('');
                        setBanReason('');
                      }
                    }}
                    className="px-3 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 text-neutral-200 border border-white/[0.08] text-xs"
                  >
                    Kick
                  </button>
                )}
              </div>
            </form>

            <div className="space-y-1.5 max-h-60 overflow-y-auto pr-1">
              {loadingPlayers ? (
                <div className="text-xs text-neutral-500 py-4 text-center">Loading player lists...</div>
              ) : playerTab === 'whitelist' ? (
                (players?.whitelist || []).length === 0 ? (
                  <div className="text-xs text-neutral-500 py-4 text-center">Whitelist is empty.</div>
                ) : (
                  players!.whitelist.map((entry) => (
                    <div key={entry.name} className="flex items-center justify-between bg-[#222226] border border-white/[0.06] rounded-xl px-3.5 py-2 text-xs">
                      <div className="min-w-0">
                        <div className="font-medium text-white truncate">{entry.name}</div>
                        <div className="font-mono text-[10px] text-neutral-500 truncate">{entry.uuid}</div>
                      </div>
                      <button
                        type="button"
                        disabled={playerBusy || !(isRunning ? canWriteConsole : canWriteFiles)}
                        onClick={() => runPlayerAction({ action: 'whitelist_remove', player: entry.name }, `Removed ${entry.name} from whitelist`)}
                        className="text-neutral-400 hover:text-red-300 text-[11px] px-2 py-1 rounded hover:bg-white/[0.05] disabled:opacity-40"
                      >
                        Remove
                      </button>
                    </div>
                  ))
                )
              ) : playerTab === 'ops' ? (
                (players?.ops || []).length === 0 ? (
                  <div className="text-xs text-neutral-500 py-4 text-center">No operators configured.</div>
                ) : (
                  players!.ops.map((entry) => (
                    <div key={entry.name} className="flex items-center justify-between bg-[#222226] border border-white/[0.06] rounded-xl px-3.5 py-2 text-xs">
                      <div className="min-w-0">
                        <div className="font-medium text-white truncate">
                          {entry.name}{' '}
                          <span className="ml-1.5 font-mono text-[10px] px-1.5 py-0.5 rounded bg-[#18181b] text-neutral-300 border border-white/[0.08]">
                            Lvl {entry.level}
                          </span>
                        </div>
                        <div className="font-mono text-[10px] text-neutral-500 truncate">{entry.uuid}</div>
                      </div>
                      <button
                        type="button"
                        disabled={playerBusy || !(isRunning ? canWriteConsole : canWriteFiles)}
                        onClick={() => runPlayerAction({ action: 'op_remove', player: entry.name }, `Removed OP from ${entry.name}`)}
                        className="text-neutral-400 hover:text-red-300 text-[11px] px-2 py-1 rounded hover:bg-white/[0.05] disabled:opacity-40"
                      >
                        Deop
                      </button>
                    </div>
                  ))
                )
              ) : (players?.banned_players || []).length === 0 ? (
                <div className="text-xs text-neutral-500 py-4 text-center">No banned players.</div>
              ) : (
                players!.banned_players.map((entry) => (
                  <div key={entry.name || entry.uuid} className="flex items-center justify-between gap-2 bg-[#222226] border border-white/[0.06] rounded-xl px-3.5 py-2 text-xs">
                    <div className="min-w-0">
                      <div className="font-medium text-white truncate">{entry.name}</div>
                      <div className="text-[11px] text-neutral-400 truncate">{entry.reason || 'Banned'}</div>
                    </div>
                    <button
                      type="button"
                      disabled={playerBusy || !(isRunning ? canWriteConsole : canWriteFiles) || !entry.name}
                      onClick={() => entry.name && runPlayerAction({ action: 'ban_remove', player: entry.name }, `Pardoned ${entry.name}`)}
                      className="text-neutral-400 hover:text-white text-[11px] px-2 py-1 rounded hover:bg-white/[0.05] disabled:opacity-40 shrink-0"
                    >
                      Pardon
                    </button>
                  </div>
                ))
              )}
            </div>
          </div>
        )}

        <MinecraftQuickControls key={server.id} server={server} notify={notify} />
      </div>
    </div>
  );
}
