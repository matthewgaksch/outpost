import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../../api';
import { copyText } from '../../utils/clipboard';
import type { PublicPageConfig, PublicPageLink, Server } from '../../types';
import {
  Check,
  Copy,
  ExternalLink,
  Globe,
  ImagePlus,
  KeyRound,
  Link2,
  Play,
  Plus,
  Save,
  Trash2,
} from 'lucide-react';

const ACCENT_PRESETS = ['#3b82f6', '#10b981', '#8b5cf6', '#f59e0b', '#ef4444', '#ec4899', '#e4e4e7'];

export function PublicPageTab({
  server,
  notify,
}: {
  server: Server;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const isMinecraft = server.game === 'minecraft-java' || server.game === 'minecraft-bedrock';

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [cfg, setCfg] = useState<PublicPageConfig | null>(null);

  const [enabled, setEnabled] = useState(false);
  const [slug, setSlug] = useState(server.short_id);
  const [title, setTitle] = useState(server.name);
  const [subtitle, setSubtitle] = useState('');
  const [description, setDescription] = useState('');
  const [announcement, setAnnouncement] = useState('');
  const [connectAddress, setConnectAddress] = useState('');
  const [connectHint, setConnectHint] = useState('');
  const [accentColor, setAccentColor] = useState('#3b82f6');
  const [showAddress, setShowAddress] = useState(true);
  const [showVersion, setShowVersion] = useState(true);
  const [showStats, setShowStats] = useState(false);
  const [showMotd, setShowMotd] = useState(true);
  const [showScheduled, setShowScheduled] = useState(true);
  const [allowStart, setAllowStart] = useState(false);
  const [startButtonLabel, setStartButtonLabel] = useState('Start Server');
  const [startCooldownSec, setStartCooldownSec] = useState(60);
  const [startPasscode, setStartPasscode] = useState('');
  const [hasPasscode, setHasPasscode] = useState(false);
  const [clearPasscode, setClearPasscode] = useState(false);
  const [hasBanner, setHasBanner] = useState(false);
  const [bannerPreviewUrl, setBannerPreviewUrl] = useState<string | null>(null);
  const [bannerLoadFailed, setBannerLoadFailed] = useState(false);
  const [bannerBust, setBannerBust] = useState(() => Date.now());
  const [bannerBusy, setBannerBusy] = useState(false);
  const bannerObjectUrl = useRef<string | null>(null);
  const [footerText, setFooterText] = useState('');
  const [links, setLinks] = useState<PublicPageLink[]>([]);

  const bannerInputRef = useRef<HTMLInputElement>(null);

  const applyConfig = useCallback((data: PublicPageConfig) => {
    setCfg(data);
    setEnabled(data.enabled);
    setSlug(data.slug);
    setTitle(data.title);
    setSubtitle(data.subtitle || '');
    setDescription(data.description || '');
    setAnnouncement(data.announcement || '');
    setConnectAddress(data.connect_address || '');
    setConnectHint(data.connect_hint || '');
    setAccentColor(data.accent_color || '#3b82f6');
    setShowAddress(data.show_address);
    setShowVersion(data.show_version);
    setShowStats(data.show_stats);
    setShowMotd(data.show_motd);
    setShowScheduled(data.show_scheduled);
    setAllowStart(data.allow_start);
    setStartButtonLabel(data.start_button_label || 'Start Server');
    setStartCooldownSec(data.start_cooldown_sec ?? 60);
    setHasPasscode(Boolean(data.has_start_passcode));
    setStartPasscode('');
    setClearPasscode(false);
    setHasBanner(Boolean(data.has_banner));
    setBannerLoadFailed(false);
    if (!data.has_banner && bannerObjectUrl.current) {
      URL.revokeObjectURL(bannerObjectUrl.current);
      bannerObjectUrl.current = null;
      setBannerPreviewUrl(null);
    }
    setFooterText(data.footer_text || '');
    setLinks(data.links || []);
  }, []);

  useEffect(() => {
    setLoading(true);
    api
      .getPublicPageConfig(server.id)
      .then(applyConfig)
      .catch((e) => notify(e.message || 'Failed to load public page settings', true))
      .finally(() => setLoading(false));
  }, [server.id, applyConfig]);

  useEffect(() => {
    return () => {
      if (bannerObjectUrl.current) URL.revokeObjectURL(bannerObjectUrl.current);
    };
  }, []);

  const publicUrl = `${window.location.origin}/p/${slug.trim().toLowerCase() || server.short_id}`;

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      const saved = await api.updatePublicPageConfig(server.id, {
        enabled,
        slug: slug.trim().toLowerCase(),
        title: title.trim(),
        subtitle: subtitle.trim(),
        description,
        announcement: announcement.trim(),
        connect_address: connectAddress.trim(),
        connect_hint: connectHint.trim(),
        accent_color: accentColor,
        show_address: showAddress,
        show_version: showVersion,
        show_stats: showStats,
        show_motd: showMotd,
        show_scheduled: showScheduled,
        allow_start: allowStart,
        start_button_label: startButtonLabel.trim() || 'Start Server',
        start_cooldown_sec: startCooldownSec,
        start_passcode: startPasscode.trim() || undefined,
        clear_passcode: clearPasscode,
        footer_text: footerText.trim(),
        links: links.filter((l) => l.label.trim() !== '' || l.url.trim() !== ''),
      });
      applyConfig(saved);
      notify('Public landing page saved.');
    } catch (err: any) {
      notify(err.message || 'Failed to save public page settings', true);
    } finally {
      setSaving(false);
    }
  };

  const handleBannerUpload = async (file: File | null | undefined) => {
    if (!file) return;
    setBannerBusy(true);
    try {
      await api.uploadPublicBanner(server.id, file);
      const nextUrl = URL.createObjectURL(file);
      if (bannerObjectUrl.current) URL.revokeObjectURL(bannerObjectUrl.current);
      bannerObjectUrl.current = nextUrl;
      setBannerPreviewUrl(nextUrl);
      setBannerLoadFailed(false);
      setHasBanner(true);
      setBannerBust(Date.now());
      notify('Banner image uploaded.');
    } catch (err: any) {
      notify(err.message || 'Banner upload failed', true);
    } finally {
      setBannerBusy(false);
    }
  };

  const handleBannerDelete = async () => {
    setBannerBusy(true);
    try {
      await api.deletePublicBanner(server.id);
      if (bannerObjectUrl.current) URL.revokeObjectURL(bannerObjectUrl.current);
      bannerObjectUrl.current = null;
      setBannerPreviewUrl(null);
      setBannerLoadFailed(false);
      setHasBanner(false);
      setBannerBust(Date.now());
      notify('Banner image removed.');
    } catch (err: any) {
      notify(err.message || 'Failed to remove banner', true);
    } finally {
      setBannerBusy(false);
    }
  };

  const copyPublicUrl = async () => {
    try {
      await copyText(publicUrl);
      setCopiedUrl(true);
      setTimeout(() => setCopiedUrl(false), 1500);
    } catch (err: unknown) {
      setCopiedUrl(false);
      notify(err instanceof Error ? err.message : 'Could not copy public URL', true);
    }
  };

  if (loading) {
    return <div className="p-8 text-center text-xs text-neutral-400">Loading public page configuration...</div>;
  }

  const savedSlug = cfg?.slug || server.short_id;
  const savedUrl = `${window.location.origin}/p/${savedSlug}`;

  return (
    <form onSubmit={handleSave} className="space-y-5">
      {/* Top Status & Public URL Bar */}
      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-start gap-3">
            <div className="p-2.5 rounded-xl bg-[#222226] border border-white/[0.08] text-neutral-200 shrink-0">
              <Globe className="w-5 h-5" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-white">Public Community Landing Page</h3>
              <p className="text-xs text-neutral-400 mt-0.5">
                Share a public status & join page for members without granting panel login or admin access.
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2.5 sm:gap-3">
            <label className="inline-flex items-center gap-2.5 px-3.5 py-2 rounded-xl bg-[#222226] border border-white/[0.08] text-xs font-medium text-white cursor-pointer">
              <input
                type="checkbox"
                checked={enabled}
                onChange={(e) => setEnabled(e.target.checked)}
                className="w-4 h-4 accent-blue-500"
              />
              Enable Public Page
            </label>
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition"
            >
              <Save className="w-3.5 h-3.5" /> {saving ? 'Saving...' : 'Save Changes'}
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 pt-2 border-t border-white/[0.06]">
          <div className="flex-1 min-w-[220px] flex items-center justify-between gap-2 bg-[#111113] border border-white/[0.08] rounded-xl px-3.5 py-2 text-xs font-mono">
            <span className="truncate text-neutral-200">{publicUrl}</span>
            <button
              type="button"
              onClick={copyPublicUrl}
              className="inline-flex items-center gap-1 text-neutral-400 hover:text-white shrink-0"
            >
              {copiedUrl ? <Check className="w-3.5 h-3.5 text-white" /> : <Copy className="w-3.5 h-3.5" />}
            </button>
          </div>
          {cfg?.enabled && (
            <a
              href={savedUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs font-medium text-neutral-200"
            >
              <ExternalLink className="w-3.5 h-3.5" /> Open Public Page
            </a>
          )}
        </div>
      </div>

      <div className="grid grid-cols-1 xl:grid-cols-2 gap-5">
        {/* Identity & Copy */}
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <h4 className="text-sm font-semibold text-white">Identity & Content</h4>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">URL Slug</label>
              <div className="flex items-center bg-[#222226] border border-white/[0.1] rounded-xl overflow-hidden focus-within:border-blue-500">
                <span className="px-2.5 text-xs font-mono text-neutral-500 border-r border-white/[0.06]">/p/</span>
                <input
                  type="text"
                  value={slug}
                  onChange={(e) => setSlug(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ''))}
                  placeholder={server.short_id}
                  className="flex-1 bg-transparent px-3 py-2 font-mono text-xs text-white focus:outline-none"
                />
              </div>
            </div>
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">Page Title</label>
              <input
                type="text"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder={server.name}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Subtitle / Tagline</label>
            <input
              type="text"
              value={subtitle}
              onChange={(e) => setSubtitle(e.target.value)}
              placeholder="Private community survival world — whitelist only"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Top Announcement Notice (Optional)</label>
            <input
              type="text"
              value={announcement}
              onChange={(e) => setAnnouncement(e.target.value)}
              placeholder="Weekend event starts Friday 8 PM!"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">About / Rules / Notes</label>
            <textarea
              rows={5}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Write server rules, modpack links, event schedules, or welcome notes..."
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-xs text-white leading-relaxed focus:outline-none focus:border-blue-500"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Custom Footer Text</label>
            <input
              type="text"
              value={footerText}
              onChange={(e) => setFooterText(e.target.value)}
              placeholder="Hosted for friends on Gaksch Outpost"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
            />
          </div>
        </div>

        {/* Appearance & Visibility */}
        <div className="space-y-5">
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
            <h4 className="text-sm font-semibold text-white">Appearance & Banner</h4>

            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-2">Accent Color</label>
              <div className="flex flex-wrap items-center gap-2">
                {ACCENT_PRESETS.map((hex) => (
                  <button
                    key={hex}
                    type="button"
                    onClick={() => setAccentColor(hex)}
                    className={`w-7 h-7 rounded-lg border-2 transition ${
                      accentColor.toLowerCase() === hex.toLowerCase() ? 'border-white scale-110' : 'border-white/15'
                    }`}
                    style={{ backgroundColor: hex }}
                  />
                ))}
                <div className="flex items-center gap-1.5 bg-[#222226] border border-white/[0.1] rounded-xl px-2.5 py-1">
                  <input
                    type="color"
                    value={accentColor}
                    onChange={(e) => setAccentColor(e.target.value)}
                    className="w-5 h-5 bg-transparent border-0 cursor-pointer"
                  />
                  <input
                    type="text"
                    value={accentColor}
                    onChange={(e) => setAccentColor(e.target.value)}
                    className="w-20 bg-transparent font-mono text-xs text-white focus:outline-none"
                  />
                </div>
              </div>
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <label className="text-xs font-medium text-neutral-300">Hero Banner Image (Optional)</label>
                {hasBanner && (
                  <button
                    type="button"
                    disabled={bannerBusy}
                    onClick={handleBannerDelete}
                    className="inline-flex items-center gap-1 text-[11px] text-neutral-400 hover:text-red-300"
                  >
                    <Trash2 className="w-3 h-3" /> Remove Banner
                  </button>
                )}
              </div>

              {hasBanner && (
                <div className="rounded-xl overflow-hidden border border-white/[0.08] bg-[#111113] h-32">
                  {bannerLoadFailed ? (
                    <div className="w-full h-full flex items-center justify-center text-[11px] text-neutral-400 px-4 text-center">
                      Banner saved. Preview could not be loaded.
                    </div>
                  ) : (
                    <img
                      src={bannerPreviewUrl || api.adminPublicBannerUrl(server.id, bannerBust)}
                      alt="Public page banner"
                      onError={() => setBannerLoadFailed(true)}
                      className="w-full h-full object-cover"
                    />
                  )}
                </div>
              )}

              <div className="flex flex-wrap items-center gap-2">
                <input
                  ref={bannerInputRef}
                  type="file"
                  accept="image/png,image/jpeg,image/gif"
                  className="hidden"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = '';
                    void handleBannerUpload(file);
                  }}
                />
                <button
                  type="button"
                  disabled={bannerBusy}
                  onClick={() => bannerInputRef.current?.click()}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200 disabled:opacity-40"
                >
                  <ImagePlus className="w-3.5 h-3.5" /> {bannerBusy ? 'Uploading...' : hasBanner ? 'Replace Banner' : 'Upload Banner'}
                </button>
                <span className="text-[11px] text-neutral-500">PNG, JPEG, or GIF (scaled up to 1600px wide)</span>
              </div>
            </div>
          </div>

          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
            <h4 className="text-sm font-semibold text-white">Connection & Visibility</h4>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Connect Address Override</label>
                <input
                  type="text"
                  value={connectAddress}
                  onChange={(e) => setConnectAddress(e.target.value)}
                  placeholder={`Auto (${window.location.hostname}:${server.port})`}
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                />
              </div>
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">How-to-Join Note (Optional)</label>
                <input
                  type="text"
                  value={connectHint}
                  onChange={(e) => setConnectHint(e.target.value)}
                  placeholder="Paste into Multiplayer -> Direct Connection"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                />
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 pt-1">
              {[
                { label: 'Show Connect Address & Ports', checked: showAddress, set: setShowAddress },
                { label: 'Show Game & Version', checked: showVersion, set: setShowVersion },
                { label: 'Show Live CPU & RAM Stats', checked: showStats, set: setShowStats },
                { label: 'Show Scheduled Countdown', checked: showScheduled, set: setShowScheduled },
                ...(isMinecraft ? [{ label: 'Show MOTD & Server Icon', checked: showMotd, set: setShowMotd }] : []),
              ].map((item) => (
                <label
                  key={item.label}
                  className="flex items-center justify-between p-3 rounded-xl bg-[#222226] border border-white/[0.06] cursor-pointer text-xs text-neutral-200"
                >
                  <span>{item.label}</span>
                  <input
                    type="checkbox"
                    checked={item.checked}
                    onChange={(e) => item.set(e.target.checked)}
                    className="w-4 h-4 accent-blue-500"
                  />
                </label>
              ))}
            </div>
          </div>
        </div>
      </div>

      {/* Public Start Control & Community Links */}
      <div className="grid grid-cols-1 xl:grid-cols-2 gap-5">
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Play className="w-4 h-4 text-neutral-300" />
              <h4 className="text-sm font-semibold text-white">Public Server Start Control</h4>
            </div>
            <label className="inline-flex items-center gap-2 text-xs text-neutral-200 cursor-pointer bg-[#222226] px-3 py-1.5 rounded-xl border border-white/[0.08]">
              <input
                type="checkbox"
                checked={allowStart}
                onChange={(e) => setAllowStart(e.target.checked)}
                className="w-4 h-4 accent-blue-500"
              />
              Allow Public Start
            </label>
          </div>
          <p className="text-xs text-neutral-400">
            Allow community members to wake up this server when it is offline — without exposing Stop, Restart, Kill, Console, or Files.
          </p>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">Start Button Label</label>
              <input
                type="text"
                value={startButtonLabel}
                onChange={(e) => setStartButtonLabel(e.target.value)}
                placeholder="Start Server"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">Start Cooldown (seconds)</label>
              <input
                type="number"
                min={0}
                max={3600}
                value={startCooldownSec}
                onChange={(e) => setStartCooldownSec(Math.max(0, Math.min(3600, parseInt(e.target.value || '0', 10))))}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div>
            <div className="flex items-center justify-between mb-1.5">
              <label className="text-xs font-medium text-neutral-300 flex items-center gap-1.5">
                <KeyRound className="w-3.5 h-3.5 text-neutral-400" />
                Optional Start Passcode
              </label>
              {hasPasscode && !clearPasscode && (
                <button
                  type="button"
                  onClick={() => {
                    setClearPasscode(true);
                    setStartPasscode('');
                  }}
                  className="text-[11px] text-neutral-400 hover:text-red-300"
                >
                  Clear Saved Passcode
                </button>
              )}
            </div>
            <input
              type="password"
              value={startPasscode}
              onChange={(e) => {
                setStartPasscode(e.target.value);
                if (e.target.value) setClearPasscode(false);
              }}
              placeholder={
                clearPasscode
                  ? 'Passcode will be removed on Save'
                  : hasPasscode
                    ? 'Leave blank to keep existing passcode'
                    : 'Leave blank to allow anyone with link to start'
              }
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
            />
          </div>
        </div>

        {/* Community Links */}
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Link2 className="w-4 h-4 text-neutral-300" />
              <h4 className="text-sm font-semibold text-white">Community Links</h4>
            </div>
            <button
              type="button"
              disabled={links.length >= 10}
              onClick={() => setLinks((prev) => [...prev, { label: '', url: '' }])}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-40 border border-white/[0.08] text-xs text-neutral-200"
            >
              <Plus className="w-3.5 h-3.5" /> Add Link
            </button>
          </div>

          {links.length === 0 ? (
            <div className="text-xs text-neutral-500 py-6 text-center bg-[#222226]/50 border border-white/[0.06] rounded-xl">
              No community links added yet (Discord, Wiki, Modpack, Rules, etc.).
            </div>
          ) : (
            <div className="space-y-2.5">
              {links.map((ln, idx) => (
                <div key={idx} className="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
                  <input
                    type="text"
                    value={ln.label}
                    onChange={(e) =>
                      setLinks((prev) => prev.map((item, i) => (i === idx ? { ...item, label: e.target.value } : item)))
                    }
                    placeholder="Label (e.g. Discord)"
                    className="w-full sm:w-40 bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                  />
                  <div className="flex items-center gap-2 flex-1 min-w-0">
                    <input
                      type="url"
                      value={ln.url}
                      onChange={(e) =>
                        setLinks((prev) => prev.map((item, i) => (i === idx ? { ...item, url: e.target.value } : item)))
                      }
                      placeholder="https://discord.gg/..."
                      className="flex-1 min-w-0 bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
                    />
                    <button
                      type="button"
                      onClick={() => setLinks((prev) => prev.filter((_, i) => i !== idx))}
                      className="p-2 rounded-xl bg-[#222226] hover:bg-red-950/60 border border-white/[0.08] text-neutral-400 hover:text-red-300 shrink-0"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </form>
  );
}
