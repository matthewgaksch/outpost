import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../api';
import type {
  GameMetadata,
  ModrinthProject,
  PortAllocation,
  Server,
  SystemInfo,
  VersionInfo,
} from '../types';
import { GameIcon, SoftwareIcon, softwareRecommendation } from '../components/GameIcons';
import { httpsUrl } from '../utils/https';
import {
  clampCpuLimit,
  clampMemoryMB,
  evaluateResourceWarnings,
  formatMB,
  getClampedRecommended,
  getCpuPresets,
  getMemoryPresets,
  getRecommendedResources,
} from '../utils/resources';
import { encodeServerPropertiesMotd } from '../utils/motd';
import { isAllowlistedSoftwareVersion } from '../utils/versions';
import {
  AlertTriangle,
  Archive,
  ArrowLeft,
  ArrowRight,
  Check,
  ChevronLeft,
  ChevronRight,
  Coffee,
  Cpu,
  ExternalLink,
  Globe,
  HardDrive,
  Layers,
  Loader2,
  Network,
  Package,
  Plus,
  Rocket,
  Search,
  Sliders,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';

type WizardStepID = 'software' | 'resources' | 'config' | 'plugins' | 'review';

interface QueuedModrinthItem {
  project_id: string;
  title: string;
  slug: string;
  icon_url?: string;
  all_versions: boolean;
}

const MODRINTH_CATEGORIES = [
  { id: '', label: 'All' },
  { id: 'optimization', label: 'Optimization' },
  { id: 'utility', label: 'Utility' },
  { id: 'management', label: 'Management' },
  { id: 'worldgen', label: 'World Gen' },
  { id: 'game-mechanics', label: 'Mechanics' },
  { id: 'adventure', label: 'Adventure' },
];

const MOTD_QUICK_PRESETS = [
  {
    label: 'Survival SMP',
    line1: '§b§lOutpost §f§lSMP §8| §7Survival',
    line2: '§aOnline 24/7 §8• §eJoin & Explore!',
  },
  {
    label: 'Clean Minimal',
    line1: '§f§lGaksch Outpost §7Server',
    line2: '§7Whitelist enabled §8— §9Welcome',
  },
  {
    label: 'Modded Realm',
    line1: '§d§lModded Realm §8[§5Fabric / Forge§8]',
    line2: '§7Check modpack version before joining',
  },
];

function formatDownloads(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(n);
}

function buildPageNumbers(current: number, total: number): (number | 'ellipsis')[] {
  if (total <= 7) {
    return Array.from({ length: total }, (_, i) => i + 1);
  }
  const pages: (number | 'ellipsis')[] = [1];
  const start = Math.max(2, current - 1);
  const end = Math.min(total - 1, current + 1);
  if (start > 2) pages.push('ellipsis');
  for (let p = start; p <= end; p++) pages.push(p);
  if (end < total - 1) pages.push('ellipsis');
  pages.push(total);
  return pages;
}

function isModLoaderVariant(variant: string): boolean {
  return variant === 'fabric' || variant === 'forge';
}

function isPluginVariant(variant: string): boolean {
  return variant === 'paper' || variant === 'purpur';
}

export function CreateServerPage({
  games,
  systemInfo,
  onCancel,
  onCreated,
  notify,
}: {
  games: GameMetadata[];
  systemInfo: SystemInfo | null;
  onCancel: () => void;
  onCreated: (srv: Server) => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const [step, setStep] = useState<WizardStepID>('software');
  const [selectedGameId, setSelectedGameId] = useState('minecraft-java');
  const [crossplay, setCrossplay] = useState(false);
  const [crossplaySoftware, setCrossplaySoftware] = useState<'paper' | 'fabric'>('paper');
  const [variant, setVariant] = useState('paper');
  const [versions, setVersions] = useState<VersionInfo[]>([]);
  const [loadingVersions, setLoadingVersions] = useState(false);
  const [version, setVersion] = useState('');

  // Resources & Runtime
  const [name, setName] = useState('');
  const [memoryMB, setMemoryMB] = useState(2048);
  const [memoryInput, setMemoryInput] = useState('2048');
  const [cpuLimit, setCpuLimit] = useState(2.0);
  const [cpuInput, setCpuInput] = useState('2');
  const [touchedResources, setTouchedResources] = useState(false);
  const [port, setPort] = useState('');
  const [extraPorts, setExtraPorts] = useState<PortAllocation[]>([]);
  const [javaVersion, setJavaVersion] = useState('');
  const [extraArgs, setExtraArgs] = useState('');
  const [maxBackups, setMaxBackups] = useState(0);
  const [maxBackupsInput, setMaxBackupsInput] = useState('0');
  const [startNow, setStartNow] = useState(true);
  const [autoStart, setAutoStart] = useState(false);
  const [autoUpdate, setAutoUpdate] = useState(false);

  const applyMemory = (val: number) => {
    setMemoryMB(val);
    setMemoryInput(String(val));
  };

  const applyCpu = (val: number) => {
    setCpuLimit(val);
    setCpuInput(String(val));
  };

  const applyMaxBackups = (val: number) => {
    setMaxBackups(val);
    setMaxBackupsInput(String(val));
  };

  // Config
  const [configValues, setConfigValues] = useState<Record<string, string>>({});
  const [configFilter, setConfigFilter] = useState('');

  // Optional Modrinth Queue (Minecraft Java)
  const [queuedMods, setQueuedMods] = useState<QueuedModrinthItem[]>([]);
  const [mrQuery, setMrQuery] = useState('');
  const [mrSubmittedQuery, setMrSubmittedQuery] = useState('');
  const [mrCategory, setMrCategory] = useState('');
  const [mrSort, setMrSort] = useState('downloads');
  const [mrAllVersions, setMrAllVersions] = useState(false);
  const [mrPage, setMrPage] = useState(1);
  const [mrPageSize, setMrPageSize] = useState<24 | 48 | 96>(24);
  const [mrHits, setMrHits] = useState<ModrinthProject[]>([]);
  const [mrTotalHits, setMrTotalHits] = useState(0);
  const [mrLoading, setMrLoading] = useState(false);
  const [mrError, setMrError] = useState('');
  const mrReqSeq = useRef(0);
  const prevVariantRef = useRef(variant);

  // Optional Public Landing Page & EULA
  const [enablePublicPage, setEnablePublicPage] = useState(false);
  const [publicSlug, setPublicSlug] = useState('');
  const [publicSubtitle, setPublicSubtitle] = useState('');
  const [publicAllowStart, setPublicAllowStart] = useState(false);
  const [acceptEULA, setAcceptEULA] = useState(false);

  // Deployment
  const [creating, setCreating] = useState(false);
  const [deployStatus, setDeployStatus] = useState('');
  const [error, setError] = useState('');

  const gameMeta = games.find((g) => g.id === selectedGameId) || games[0];
  const isMCJava = gameMeta?.id === 'minecraft-java';
  const isVelocity = gameMeta?.id === 'velocity';
  const isProxyCrossplay = isVelocity && crossplay;
  const crossplayGame = games.find((game) => game.crossplay_version);
  const crossplayVersion = crossplay && isMCJava ? gameMeta?.crossplay_version : undefined;
  const selectedVersion = crossplayVersion || version;
  const needsEULA = gameMeta?.id === 'minecraft-java' || gameMeta?.id === 'minecraft-bedrock';

  const hostMemoryMB = systemInfo?.host_memory_mb || 0;
  const hostCPUs = systemInfo?.host_cpus || systemInfo?.cpus || 0;
  const rawRecommended = getRecommendedResources(gameMeta?.id || '', variant, gameMeta?.default_memory_mb);
  const clampedRecommended = getClampedRecommended(rawRecommended, hostMemoryMB, hostCPUs);

  const steps: { id: WizardStepID; label: string; icon: React.ReactNode }[] = useMemo(() => {
    const base: { id: WizardStepID; label: string; icon: React.ReactNode }[] = [
      { id: 'software', label: 'Game & Software', icon: <Layers className="w-3.5 h-3.5" /> },
      { id: 'resources', label: 'Resources & Runtime', icon: <Cpu className="w-3.5 h-3.5" /> },
      { id: 'config', label: 'Configuration', icon: <Sliders className="w-3.5 h-3.5" /> },
    ];
    if (isMCJava) {
      base.push({
        id: 'plugins',
        label: isModLoaderVariant(variant) ? 'Mods (Optional)' : 'Plugins (Optional)',
        icon: <Package className="w-3.5 h-3.5" />,
      });
    }
    base.push({ id: 'review', label: 'Public Page & Deploy', icon: <Rocket className="w-3.5 h-3.5" /> });
    return base;
  }, [isMCJava, variant]);

  const stepIndex = Math.max(0, steps.findIndex((s) => s.id === step));

  // If game switches away from minecraft-java while on plugins step, move gracefully
  useEffect(() => {
    if (!isMCJava && step === 'plugins') {
      setStep('review');
    }
  }, [isMCJava, step]);

  // Reset defaults when game changes
  useEffect(() => {
    if (!gameMeta) return;
    const defaultVar = gameMeta.variants[0]?.id || '';
    setLoadingVersions(true);
    setVersion('');
    setVersions([]);
    setVariant((prev) => (gameMeta.variants.some((v) => v.id === prev) ? prev : defaultVar));
    const defaults: Record<string, string> = {};
    gameMeta.config_schema.forEach((f) => {
      defaults[f.key] = f.default;
    });
    setConfigValues(defaults);
    setConfigFilter('');
    setExtraPorts(gameMeta.default_extra_ports ? gameMeta.default_extra_ports.map((p) => ({ ...p })) : []);
    setCrossplay(false);
    setJavaVersion('');
    setExtraArgs('');
    setQueuedMods([]);
  }, [gameMeta?.id]);

  // Clear queued plugins/mods if user crosses between plugins <-> mods <-> vanilla
  useEffect(() => {
    const prev = prevVariantRef.current;
    prevVariantRef.current = variant;
    if (prev === variant) return;
    if (queuedMods.length === 0) return;
    const incompatible =
      variant === 'vanilla' ||
      (isPluginVariant(prev) && isModLoaderVariant(variant)) ||
      (isModLoaderVariant(prev) && isPluginVariant(variant));
    if (incompatible) {
      setQueuedMods([]);
    }
  }, [variant, queuedMods.length]);

  // Auto-apply recommended RAM & CPU until user manually customizes them
  useEffect(() => {
    if (!gameMeta || touchedResources) return;
    const rec = getRecommendedResources(gameMeta.id, variant, gameMeta.default_memory_mb);
    const clamped = getClampedRecommended(rec, hostMemoryMB, hostCPUs);
    applyMemory(clamped.memoryMB);
    applyCpu(clamped.cpuCores);
  }, [gameMeta?.id, variant, hostMemoryMB, hostCPUs, touchedResources]);

  const selectVariant = (next: string) => {
    if (next === variant) return;
    setLoadingVersions(true);
    setVersion('');
    setVersions([]);
    setVariant(next);
  };

  // Load versions when game or variant changes
  useEffect(() => {
    if (!gameMeta || !variant || crossplayVersion) return;
    let cancelled = false;
    setLoadingVersions(true);
    setVersion('');
    setVersions([]);
    api
      .listVersions(gameMeta.id, variant)
      .then((res) => {
        if (cancelled) return;
        const list = res.versions || [];
        setVersions(list);
        const first = list[0]?.version || '';
        setVersion(isAllowlistedSoftwareVersion(first, list.map((v) => v.version)) ? first : '');
      })
      .catch(() => {
        if (cancelled) return;
        setVersions([]);
        setVersion('');
      })
      .finally(() => {
        if (!cancelled) setLoadingVersions(false);
      });
    return () => {
      cancelled = true;
    };
  }, [gameMeta?.id, variant, crossplayVersion]);

  // Modrinth search for pre-creation step
  const runModrinthSearch = useCallback(async () => {
    if (!isMCJava || variant === 'vanilla') return;
    const seq = ++mrReqSeq.current;
    setMrLoading(true);
    setMrError('');
    try {
      const res = await api.searchModrinthCatalog({
        game: 'minecraft-java',
        variant,
        version: selectedVersion || versions[0]?.version || '',
        q: mrSubmittedQuery,
        category: mrCategory,
        sort: mrSort,
        limit: mrPageSize,
        offset: (mrPage - 1) * mrPageSize,
        allVersions: mrAllVersions,
      });
      if (seq !== mrReqSeq.current) return;
      if (!res.supported) {
        setMrHits([]);
        setMrTotalHits(0);
        return;
      }
      setMrHits((res.hits || []).filter((hit) => !crossplay || !['geyser', 'floodgate'].includes(hit.slug)));
      setMrTotalHits(res.total_hits || 0);
    } catch (e: any) {
      if (seq !== mrReqSeq.current) return;
      setMrError(e.message || 'Modrinth search failed');
    } finally {
      if (seq === mrReqSeq.current) {
        setMrLoading(false);
      }
    }
  }, [isMCJava, variant, selectedVersion, versions, crossplay, mrSubmittedQuery, mrCategory, mrSort, mrPageSize, mrPage, mrAllVersions]);

  useEffect(() => {
    setMrPage(1);
  }, [variant, selectedVersion, mrSubmittedQuery, mrCategory, mrSort, mrAllVersions, mrPageSize]);

  useEffect(() => {
    if (step === 'plugins' && isMCJava && variant !== 'vanilla') {
      runModrinthSearch();
    }
  }, [step, runModrinthSearch, isMCJava, variant]);

  if (!gameMeta) {
    return <div className="p-8 text-center text-xs text-neutral-400">Loading games catalog...</div>;
  }

  const memPresets = getMemoryPresets(hostMemoryMB, clampedRecommended.memoryMB);
  const cpuPresets = getCpuPresets(hostCPUs, clampedRecommended.cpuCores);
  const warnings = evaluateResourceWarnings({
    memoryMB,
    overheadMB: isMCJava && isModLoaderVariant(variant) ? 1024 : 256,
    cpuLimit,
    gameName: gameMeta.short_name,
    recommended: rawRecommended,
    hostMemoryMB,
    hostCPUs,
    otherAllocatedMemoryMB: systemInfo?.allocated_memory_mb || 0,
  });
  const differsFromRec = memoryMB !== clampedRecommended.memoryMB || cpuLimit !== clampedRecommended.cpuCores;
  const maxSliderMemMB = hostMemoryMB >= 512 ? Math.max(512, Math.floor(hostMemoryMB / 256) * 256) : 0;

  const toggleQueuedMod = (proj: ModrinthProject) => {
    setQueuedMods((prev) => {
      const exists = prev.some((q) => q.project_id === proj.project_id);
      if (exists) {
        return prev.filter((q) => q.project_id !== proj.project_id);
      }
      return [
        ...prev,
        {
          project_id: proj.project_id,
          title: proj.title,
          slug: proj.slug,
          icon_url: proj.icon_url,
          all_versions: mrAllVersions,
        },
      ];
    });
  };

  const versionReady = Boolean(crossplayVersion) || (isAllowlistedSoftwareVersion(
    version,
    versions.map((v) => v.version),
  ) && !loadingVersions);

  const handleDeploy = async () => {
    if (!versionReady || !gameMeta) return;
    const memory = clampMemoryMB(memoryMB);
    const cpu = clampCpuLimit(cpuLimit);
    applyMemory(memory);
    applyCpu(cpu);
    setError('');
    setCreating(true);
    setDeployStatus('Creating server container...');
    const effectiveName = name.trim() || `${gameMeta.short_name} Server`;
    const shouldDeferStart = startNow && queuedMods.length > 0;

    try {
      const srv = await api.createServer({
        name: effectiveName,
        game: gameMeta.id,
        variant,
        version: selectedVersion,
        crossplay,
        port: port ? parseInt(port, 10) : 0,
        extra_ports: extraPorts.filter((p) => p.port > 0),
        memory_mb: memory,
        cpu_limit: cpu,
        max_backups: maxBackups,
        java_version: gameMeta.supports_java && (isVelocity || !crossplay) ? javaVersion : '',
        extra_args: gameMeta.supports_java ? extraArgs : '',
        auto_update: autoUpdate,
        auto_start: autoStart,
        start_now: shouldDeferStart ? false : startNow,
        accept_eula: acceptEULA,
        config: configValues,
      });

      if (queuedMods.length > 0) {
        let installedCount = 0;
        for (let i = 0; i < queuedMods.length; i++) {
          const mod = queuedMods[i];
          setDeployStatus(`Installing ${mod.title} (${i + 1}/${queuedMods.length})...`);
          try {
            await api.installModrinth(srv.id, {
              project_id: mod.project_id,
              all_versions: mod.all_versions,
            });
            installedCount++;
          } catch (modErr: any) {
            notify(`Failed to install ${mod.title}: ${modErr?.message || 'error'}`, true);
          }
        }
        if (installedCount > 0) {
          notify(`Installed ${installedCount} ${isModLoaderVariant(variant) ? 'mod' : 'plugin'}(s) from Modrinth.`);
        }
      }

      if (enablePublicPage) {
        setDeployStatus('Configuring public landing page...');
        try {
          const def = await api.getPublicPageConfig(srv.id);
          await api.updatePublicPageConfig(srv.id, {
            enabled: true,
            slug: (publicSlug.trim().toLowerCase() || def.slug),
            title: def.title || effectiveName,
            subtitle: publicSubtitle.trim(),
            description: def.description || '',
            announcement: def.announcement || '',
            connect_address: def.connect_address || '',
            connect_hint: def.connect_hint || '',
            accent_color: def.accent_color || '#3b82f6',
            show_address: def.show_address,
            show_version: def.show_version,
            show_stats: def.show_stats,
            show_motd: def.show_motd,
            show_scheduled: def.show_scheduled,
            allow_start: publicAllowStart,
            start_button_label: def.start_button_label || 'Start Server',
            start_cooldown_sec: def.start_cooldown_sec ?? 60,
            footer_text: def.footer_text || '',
            links: def.links || [],
          });
        } catch (pubErr: any) {
          notify(`Public page could not be enabled: ${pubErr?.message || 'error'}`, true);
        }
      }

      if (shouldDeferStart) {
        setDeployStatus('Starting server...');
        try {
          await api.power(srv.id, 'start');
        } catch (startErr: any) {
          notify(startErr?.message || 'Server created, but failed to auto-start', true);
        }
      }

      notify(`Server "${srv.name}" created!`);
      onCreated(srv);
    } catch (e: any) {
      setError(e.message || 'Failed to create server');
    } finally {
      setCreating(false);
      setDeployStatus('');
    }
  };

  const filteredSchema = gameMeta.config_schema.filter((f) => {
    if (crossplay && f.key === 'online-mode') return false;
    const q = configFilter.trim().toLowerCase();
    if (!q) return true;
    return f.label.toLowerCase().includes(q) || f.key.toLowerCase().includes(q);
  });

  const mrTotalPages = Math.max(1, Math.ceil(mrTotalHits / mrPageSize));
  const mrStartIdx = mrTotalHits === 0 ? 0 : (mrPage - 1) * mrPageSize + 1;
  const mrEndIdx = mrTotalHits === 0 ? 0 : Math.min(mrTotalHits, (mrPage - 1) * mrPageSize + mrHits.length);
  const mrPageButtons = buildPageNumbers(mrPage, mrTotalPages);

  const prevStep = steps[stepIndex - 1]?.id;
  const nextStep = steps[stepIndex + 1]?.id;

  const minecraftGames = ['minecraft-java', 'minecraft-bedrock', 'velocity']
    .map((id) => games.find((g) => g.id === id))
    .filter((g): g is GameMetadata => Boolean(g));
  const otherGames = games.filter((g) => !minecraftGames.includes(g));

  const renderGameCard = (g: GameMetadata) => (
    <button
      key={g.id}
      type="button"
      onClick={() => {
        setCrossplay(false);
        setSelectedGameId(g.id);
      }}
      className={`text-left p-3.5 rounded-xl border transition ${
        !crossplay && selectedGameId === g.id
          ? 'bg-blue-500/15 border-blue-500 text-white'
          : 'bg-[#222226] border-white/[0.08] hover:border-white/20 text-neutral-300'
      }`}
    >
      <div className="flex items-start gap-2.5">
        <GameIcon game={g.id} size="sm" />
        <div className="flex-1 min-w-0">
          <div className="flex items-center justify-between gap-2">
            <div className="font-semibold text-sm text-white truncate">{g.short_name}</div>
            {g.early_access && (
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-white/[0.08] text-neutral-300 shrink-0">
                Early Access
              </span>
            )}
          </div>
          <div className="text-[11px] text-neutral-400 mt-1 line-clamp-2">{g.description}</div>
          <div className="text-[10px] text-neutral-500 mt-2 uppercase tracking-wider">
            {g.default_port}/{g.protocol === 'both' ? 'TCP + UDP' : g.protocol}
          </div>
        </div>
      </div>
    </button>
  );

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center gap-3 min-w-0">
          <button
            type="button"
            onClick={onCancel}
            className="p-2 rounded-xl bg-[#18181b] hover:bg-[#222226] border border-white/[0.08] text-neutral-300 shrink-0"
          >
            <ArrowLeft className="w-4 h-4" />
          </button>
          <div>
            <h1 className="text-lg sm:text-xl font-semibold tracking-tight text-white">Create New Server</h1>
            <p className="text-xs text-neutral-400">
              Configure game software, compute limits, settings, optional plugins/mods, and public visibility.
            </p>
          </div>
        </div>
      </div>

      {/* Multi-page Stepper */}
      <div className="-mx-4 px-4 sm:mx-0 sm:px-0 flex items-center gap-2 overflow-x-auto pb-1">
        {steps.map((s, idx) => {
          const active = step === s.id;
          const completed = idx < stepIndex;
          return (
            <React.Fragment key={s.id}>
              <button
                type="button"
                onClick={() => {
                  if (idx > stepIndex && !versionReady) return;
                  setStep(s.id);
                }}
                disabled={idx > stepIndex && !versionReady}
                className={`shrink-0 inline-flex items-center gap-2 px-3.5 py-2 rounded-xl text-xs font-medium border transition ${
                  active
                    ? 'bg-blue-500/15 border-blue-500/50 text-blue-300'
                    : completed
                      ? 'bg-[#18181b] border-white/[0.12] text-neutral-200 hover:bg-[#222226]'
                      : 'bg-[#18181b] border-white/[0.06] text-neutral-400 hover:text-white'
                }`}
              >
                <span
                  className={`w-5 h-5 rounded-full flex items-center justify-center text-[11px] font-semibold ${
                    active
                      ? 'bg-blue-500/30 text-blue-200'
                      : completed
                        ? 'bg-white/15 text-white'
                        : 'bg-white/[0.06] text-neutral-400'
                  }`}
                >
                  {completed ? <Check className="w-3 h-3" /> : idx + 1}
                </span>
                {s.icon}
                <span>{s.label}</span>
              </button>
              {idx < steps.length - 1 && <ChevronRight className="w-3.5 h-3.5 text-neutral-600 shrink-0" />}
            </React.Fragment>
          );
        })}
      </div>

      {error && (
        <div className="px-4 py-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>
      )}

      {/* Main Content + Sticky Deployment Summary */}
      <div className="grid grid-cols-1 xl:grid-cols-3 gap-6 items-start">
        <div className="xl:col-span-2 space-y-5">
          {/* STEP 1: GAME & SOFTWARE */}
          {step === 'software' && (
            <div className="motion-tab-in bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-6">
              <div>
                <h2 className="text-sm font-semibold text-white mb-1">Choose Game</h2>
                <p className="text-xs text-neutral-400 mb-3">Select the game server runtime you want to deploy.</p>
                <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-400 mb-2">Minecraft</h3>
                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
                  {minecraftGames.map(renderGameCard)}
                  {crossplayGame && (
                    <button
                      type="button"
                      aria-pressed={crossplay}
                      onClick={() => {
                        setCrossplay(true);
                        setSelectedGameId(crossplayGame.id);
                        setVariant(crossplaySoftware);
                        setQueuedMods((items) => items.filter((item) => !['geyser', 'floodgate'].includes(item.slug)));
                      }}
                      className={`text-left p-3.5 rounded-xl border transition ${crossplay ? 'bg-blue-500/15 border-blue-500 text-white' : 'bg-[#222226] border-white/[0.08] hover:border-white/20 text-neutral-300'}`}
                    >
                      <div className="flex items-start gap-2.5">
                        <Network className="w-4 h-4 mt-0.5 text-blue-300 shrink-0" />
                        <div>
                          <div className="font-semibold text-sm text-white">Java + Bedrock</div>
                          <div className="text-[11px] text-neutral-400 mt-1">One Minecraft world for Java and Bedrock players, powered by Geyser and Floodgate on Paper or Fabric.</div>
                          <div className="text-[10px] text-neutral-500 mt-2 uppercase tracking-wider">25565/TCP</div>
                        </div>
                      </div>
                    </button>
                  )}
                </div>
                <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-400 mt-5 mb-2">More games</h3>
                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
                  {otherGames.map(renderGameCard)}
                </div>
                {gameMeta.early_access && (
                  <div className="mt-3 px-3.5 py-2.5 rounded-xl bg-[#222226] border border-white/[0.08] text-xs text-neutral-300">
                    {gameMeta.early_access_note || 'Early Access — SteamCMD runtime. Not guaranteed.'}
                  </div>
                )}
              </div>

              {isVelocity && (
                <div className="rounded-xl border border-white/[0.08] bg-[#222226] p-4 space-y-2">
                  <label className="flex items-start gap-2.5 cursor-pointer text-xs text-neutral-200">
                    <input
                      type="checkbox"
                      checked={crossplay}
                      onChange={(e) => setCrossplay(e.target.checked)}
                      className="w-4 h-4 mt-0.5 accent-blue-500"
                    />
                    <div>
                      <div className="font-semibold text-white">Enable Bedrock cross-play (Geyser-Velocity + Floodgate)</div>
                      <div className="text-neutral-400 mt-0.5">
                        Installs Geyser and Floodgate on the Velocity proxy and allocates a Bedrock TCP + UDP port automatically.
                      </div>
                    </div>
                  </label>
                </div>
              )}

              {crossplayVersion ? (
                <div className="space-y-3">
                  <div>
                    <h2 className="text-sm font-semibold text-white mb-1">Server Software</h2>
                    <p className="text-xs text-neutral-400 mb-3">Choose what runs the Java side of this cross-play server.</p>
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      {(
                        [
                          { id: 'paper', name: 'Paper', description: 'High-performance plugin server. Geyser and Floodgate run as plugins.' },
                          { id: 'fabric', name: 'Fabric', description: 'Modded server with Fabric Loader. Geyser, Floodgate, and Fabric API run as mods.' },
                        ] as const
                      ).map((option) => (
                        <button
                          key={option.id}
                          type="button"
                          aria-pressed={crossplaySoftware === option.id}
                          onClick={() => {
                            setCrossplaySoftware(option.id);
                            setVariant(option.id);
                          }}
                          className={`text-left p-3 rounded-xl border transition ${
                            crossplaySoftware === option.id
                              ? 'bg-blue-500/15 border-blue-500 text-white'
                              : 'bg-[#222226] border-white/[0.08] hover:border-white/20 text-neutral-300'
                          }`}
                        >
                          <div className="flex items-start gap-2.5">
                            <SoftwareIcon variant={option.id} size="sm" />
                            <div>
                              <div className="text-sm font-medium text-white">{option.name}</div>
                              <div className="text-xs text-neutral-400 mt-0.5">{option.description}</div>
                            </div>
                          </div>
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="rounded-xl border border-white/[0.08] bg-[#222226] p-3.5 text-xs text-neutral-300">
                    <p className="font-medium text-white">{crossplaySoftware === 'fabric' ? 'Fabric' : 'Paper'} {crossplayVersion} · Java 25</p>
                    <p className="mt-1">Outpost installs Geyser and Floodgate{crossplaySoftware === 'fabric' ? ' and Fabric API' : ''} on first start and assigns a Bedrock TCP and UDP port automatically.</p>
                    {queuedMods.length > 0 && (
                      <p className="mt-2 text-amber-300">Heads up: Bedrock players connect through Geyser, which translates the vanilla game. Content from your {queuedMods.length} queued {crossplaySoftware === 'fabric' ? 'mod' : 'plugin'}(s) — custom blocks, items, or mobs — may not work properly for Bedrock players.</p>
                    )}
                  </div>
                </div>
              ) : <>
              <div>
                <h2 className="text-sm font-semibold text-white mb-1">Server Software</h2>
                <p className="text-xs text-neutral-400 mb-3">Pick the engine or mod loader variant.</p>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                  {gameMeta.variants.map((v) => {
                    const rec = softwareRecommendation(v.id);
                    return (
                      <button
                        key={v.id}
                        type="button"
                        onClick={() => selectVariant(v.id)}
                        className={`text-left p-3 rounded-xl border transition ${
                          variant === v.id
                            ? 'bg-blue-500/15 border-blue-500 text-white'
                            : 'bg-[#222226] border-white/[0.08] hover:border-white/20 text-neutral-300'
                        }`}
                      >
                        <div className="flex items-start gap-2.5">
                          <SoftwareIcon variant={v.id} size="sm" />
                          <div className="flex-1 min-w-0">
                            <div className="text-sm font-medium text-white flex flex-wrap items-center gap-1.5">
                              <span>{v.name}</span>
                              {rec ? (
                                <span
                                  className={`text-[10px] px-1.5 py-0.5 rounded ${
                                    rec.tone === 'accent'
                                      ? 'bg-blue-500/20 text-blue-300 border border-blue-500/35'
                                      : 'bg-white/[0.08] text-neutral-300'
                                  }`}
                                >
                                  {rec.label}
                                </span>
                              ) : (
                                v.recommended && (
                                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-white/10 text-neutral-200">
                                    Recommended
                                  </span>
                                )
                              )}
                            </div>
                            <div className="text-xs text-neutral-400 mt-0.5">{v.description}</div>
                          </div>
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>

              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Game Version</label>
                <div className="relative">
                  <select
                    value={versionReady ? version : ''}
                    onChange={(e) => setVersion(e.target.value)}
                    disabled={loadingVersions}
                    className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
                  >
                    {(loadingVersions || !version) && (
                      <option value="">{loadingVersions ? 'Loading versions...' : 'No versions available'}</option>
                    )}
                    {versions.map((v) => (
                      <option key={v.version} value={v.version}>
                        {v.version} {v.type === 'latest' ? '(Latest)' : ''}
                      </option>
                    ))}
                  </select>
                  {loadingVersions && <Loader2 className="w-4 h-4 animate-spin text-blue-400 absolute right-9 top-3" />}
                </div>
              </div>
              </>}
            </div>
          )}

          {/* STEP 2: RESOURCES & RUNTIME */}
          {step === 'resources' && (
            <div className="motion-tab-in space-y-5">
              <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5">
                <div className="rounded-xl bg-[#222226] border border-white/[0.08] p-3.5 space-y-2 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2 text-neutral-300">
                      {hostMemoryMB > 0 || hostCPUs > 0 ? (
                        <>
                          <span className="font-medium text-white">
                            Host Detected: {hostMemoryMB > 0 ? `${formatMB(hostMemoryMB)} RAM` : 'RAM unknown'} ·{' '}
                            {hostCPUs > 0 ? `${hostCPUs} CPU cores` : 'CPUs unknown'}
                          </span>
                          {(systemInfo?.allocated_memory_mb || 0) > 0 && (
                            <span className="text-neutral-400">
                              · Container limits: {formatMB(systemInfo?.allocated_memory_mb || 0)} across{' '}
                              {systemInfo?.total_servers || 0} server{(systemInfo?.total_servers || 0) === 1 ? '' : 's'}
                            </span>
                          )}
                        </>
                      ) : (
                        <span className="text-neutral-400">
                          Docker offline — host RAM/CPU limits could not be detected.
                        </span>
                      )}
                    </div>
                    {differsFromRec && (
                      <button
                        type="button"
                        onClick={() => {
                          applyMemory(clampedRecommended.memoryMB);
                          applyCpu(clampedRecommended.cpuCores);
                          setTouchedResources(false);
                        }}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-blue-500/15 hover:bg-blue-500/25 border border-blue-500/35 text-blue-300 text-[11px] font-medium transition"
                      >
                        <Sparkles className="w-3 h-3" /> Use Recommended
                      </button>
                    )}
                  </div>
                  <div className="text-[11px] text-neutral-400 flex flex-wrap items-center gap-1.5">
                    <span>
                      Recommended for <span className="text-neutral-200 font-medium">{gameMeta.short_name}</span>
                      {variant ? <span className="capitalize"> ({variant})</span> : ''}:{' '}
                      <span className="text-white font-medium">
                        {formatMB(clampedRecommended.memoryMB)} RAM · {clampedRecommended.cpuCores}{' '}
                        {clampedRecommended.cpuCores === 1 ? 'core' : 'cores'}
                      </span>
                    </span>
                    {rawRecommended.note && <span className="text-neutral-500">— {rawRecommended.note}</span>}
                  </div>
                </div>

                <div>
                  <label className="block text-xs font-medium text-neutral-300 mb-1.5">Server Name</label>
                  <input
                    type="text"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={`${gameMeta.short_name} Server`}
                    className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                  />
                </div>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
                  <div>
                    <div className="flex items-center justify-between gap-1 mb-1.5">
                      <label className="flex items-center gap-1.5 text-xs font-medium text-neutral-300">
                        <HardDrive className="w-3.5 h-3.5 text-neutral-400" /> Memory (MB)
                      </label>
                      <span className="text-[10px] text-blue-300">
                        Rec: {formatMB(clampedRecommended.memoryMB)}
                        {maxSliderMemMB > 0 ? ` · Max: ${formatMB(maxSliderMemMB)}` : ''}
                      </span>
                    </div>
                    <input
                      type="number"
                      min={512}
                      step="any"
                      value={memoryInput}
                      onChange={(e) => {
                        const raw = e.target.value;
                        setTouchedResources(true);
                        setMemoryInput(raw);
                        if (raw.trim() === '') return;
                        const parsed = parseInt(raw, 10);
                        if (Number.isFinite(parsed) && parsed > 0) {
                          setMemoryMB(parsed);
                        }
                      }}
                      onBlur={() => {
                        const raw = memoryInput.trim();
                        if (raw === '') {
                          setMemoryInput(String(memoryMB));
                          return;
                        }
                        const parsed = parseInt(raw, 10);
                        if (!Number.isFinite(parsed) || parsed <= 0) {
                          setMemoryInput(String(memoryMB));
                          return;
                        }
                        applyMemory(Math.max(512, parsed));
                      }}
                      className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
                    />
                    {maxSliderMemMB >= 512 && (
                      <input
                        type="range"
                        min={512}
                        max={maxSliderMemMB}
                        step={256}
                        value={Math.min(memoryMB, maxSliderMemMB)}
                        onChange={(e) => {
                          setTouchedResources(true);
                          applyMemory(parseInt(e.target.value, 10));
                        }}
                        className="w-full mt-2 accent-blue-500 cursor-pointer"
                      />
                    )}
                    <div className="flex flex-wrap gap-1.5 mt-2">
                      {memPresets.map((m) => {
                        const isRec = m === clampedRecommended.memoryMB;
                        return (
                          <button
                            key={m}
                            type="button"
                            onClick={() => {
                              setTouchedResources(true);
                              applyMemory(m);
                            }}
                            className={`px-2.5 py-1 rounded-lg text-[11px] border inline-flex items-center gap-1 transition ${
                              memoryMB === m
                                ? 'bg-blue-500/15 border-blue-500 text-blue-300'
                                : 'bg-[#222226] border-white/[0.06] text-neutral-400 hover:text-neutral-200'
                            }`}
                          >
                            {formatMB(m)}
                            {isRec && <span className="text-[9px] text-blue-300 font-semibold">Rec</span>}
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  <div>
                    <div className="flex items-center justify-between gap-1 mb-1.5">
                      <label className="flex items-center gap-1.5 text-xs font-medium text-neutral-300">
                        <Cpu className="w-3.5 h-3.5 text-neutral-400" /> CPU Cores
                      </label>
                      <span className="text-[10px] text-blue-300">
                        Rec: {clampedRecommended.cpuCores}c{hostCPUs > 0 ? ` · Max: ${hostCPUs}c` : ''}
                      </span>
                    </div>
                    <input
                      type="number"
                      min={0.5}
                      step="any"
                      value={cpuInput}
                      onChange={(e) => {
                        const raw = e.target.value;
                        setTouchedResources(true);
                        setCpuInput(raw);
                        if (raw.trim() === '') return;
                        const parsed = parseFloat(raw);
                        if (Number.isFinite(parsed) && parsed > 0) {
                          setCpuLimit(parsed);
                        }
                      }}
                      onBlur={() => {
                        const raw = cpuInput.trim();
                        if (raw === '') {
                          setCpuInput(String(cpuLimit));
                          return;
                        }
                        const parsed = parseFloat(raw);
                        if (!Number.isFinite(parsed) || parsed <= 0) {
                          setCpuInput(String(cpuLimit));
                          return;
                        }
                        applyCpu(Math.max(0.5, parsed));
                      }}
                      className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
                    />
                    {hostCPUs >= 1 && (
                      <input
                        type="range"
                        min={0.5}
                        max={hostCPUs}
                        step={0.5}
                        value={Math.min(cpuLimit, hostCPUs)}
                        onChange={(e) => {
                          setTouchedResources(true);
                          applyCpu(parseFloat(e.target.value));
                        }}
                        className="w-full mt-2 accent-blue-500 cursor-pointer"
                      />
                    )}
                    <div className="flex flex-wrap gap-1.5 mt-2">
                      {cpuPresets.map((c) => {
                        const isRec = c === clampedRecommended.cpuCores;
                        return (
                          <button
                            key={c}
                            type="button"
                            onClick={() => {
                              setTouchedResources(true);
                              applyCpu(c);
                            }}
                            className={`px-2.5 py-1 rounded-lg text-[11px] border inline-flex items-center gap-1 transition ${
                              cpuLimit === c
                                ? 'bg-blue-500/15 border-blue-500 text-blue-300'
                                : 'bg-[#222226] border-white/[0.06] text-neutral-400 hover:text-neutral-200'
                            }`}
                          >
                            {c}c
                            {isRec && <span className="text-[9px] text-blue-300 font-semibold">Rec</span>}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>

                {warnings.length > 0 && (
                  <div className="space-y-2">
                    {warnings.map((w, idx) => (
                      <div
                        key={idx}
                        className={`px-3.5 py-2.5 rounded-xl border text-xs flex items-start gap-2.5 ${
                          w.level === 'danger'
                            ? 'bg-red-500/10 border-red-500/30 text-red-200'
                            : 'bg-amber-500/10 border-amber-500/30 text-amber-200'
                        }`}
                      >
                        <AlertTriangle
                          className={`w-4 h-4 shrink-0 mt-0.5 ${w.level === 'danger' ? 'text-red-400' : 'text-amber-400'}`}
                        />
                        <span>{w.message}</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {/* Network, Java & Retention */}
              <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5">
                <div className="flex items-center gap-2 text-sm font-semibold text-white">
                  <Network className="w-4 h-4 text-neutral-400" /> Networking, Runtime & Backups
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                  <div>
                    <label className="block text-xs font-medium text-neutral-300 mb-1.5">
                      Primary Port ({(gameMeta.protocol === 'both' ? 'TCP + UDP' : gameMeta.protocol.toUpperCase())})
                    </label>
                    <input
                      type="number"
                      value={port}
                      onChange={(e) => setPort(e.target.value)}
                      placeholder={`Auto (${gameMeta.default_port})`}
                      className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                    />
                    {gameMeta.id === 'minecraft-bedrock' && (
                      <p className="mt-2 text-xs text-neutral-400">
                        NetherNet uses TCP to connect and UDP for gameplay. Forward both on the same port.
                        Behind a relay, set its public IP in the game configuration.
                      </p>
                    )}
                  </div>
                  <div>
                    <label className="flex items-center gap-1.5 text-xs font-medium text-neutral-300 mb-1.5">
                      <Archive className="w-3.5 h-3.5 text-neutral-400" /> Max Backups (0 = unlimited)
                    </label>
                    <input
                      type="number"
                      min={0}
                      max={1000}
                      value={maxBackupsInput}
                      onChange={(e) => {
                        const raw = e.target.value;
                        setMaxBackupsInput(raw);
                        if (raw.trim() === '') return;
                        const parsed = parseInt(raw, 10);
                        if (Number.isFinite(parsed) && parsed >= 0) {
                          setMaxBackups(Math.min(1000, parsed));
                        }
                      }}
                      onBlur={() => {
                        const raw = maxBackupsInput.trim();
                        if (raw === '') {
                          setMaxBackupsInput(String(maxBackups));
                          return;
                        }
                        const parsed = parseInt(raw, 10);
                        if (!Number.isFinite(parsed) || parsed < 0) {
                          setMaxBackupsInput(String(maxBackups));
                          return;
                        }
                        applyMaxBackups(Math.max(0, Math.min(1000, parsed)));
                      }}
                      className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
                    />
                  </div>
                </div>

                {gameMeta.supports_java && (
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 pt-2 border-t border-white/[0.06]">
                    <div>
                      <label className="flex items-center gap-1.5 text-xs font-medium text-neutral-300 mb-1.5">
                        <Coffee className="w-3.5 h-3.5 text-neutral-400" /> Java Runtime
                      </label>
                      <select
                        value={crossplay && !isVelocity ? '' : javaVersion}
                        disabled={crossplay && !isVelocity}
                        onChange={(e) => setJavaVersion(e.target.value)}
                        className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
                      >
                        <option value="">Automatic (Recommended)</option>
                        <option value="25">Java 25</option>
                        <option value="21">Java 21</option>
                        <option value="17">Java 17</option>
                        <option value="11">Java 11</option>
                        <option value="8">Java 8</option>
                      </select>
                    </div>
                    <div>
                      <label className="block text-xs font-medium text-neutral-300 mb-1.5">Extra JVM Flags</label>
                      <input
                        value={extraArgs}
                        onChange={(e) => setExtraArgs(e.target.value)}
                        placeholder="-XX:+UseG1GC (optional)"
                        className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 font-mono text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                      />
                    </div>
                  </div>
                )}

                <div className="space-y-2 pt-2 border-t border-white/[0.06]">
                  <div className="flex items-center justify-between">
                    <label className="text-xs font-medium text-neutral-300">Extra Ports (RCON, Voice Chat, Query)</label>
                    <button
                      type="button"
                      onClick={() => setExtraPorts((p) => [...p, { port: 0, protocol: 'tcp', label: '' }])}
                      className="inline-flex items-center gap-1 text-xs text-blue-400 hover:underline"
                    >
                      <Plus className="w-3 h-3" /> Add Port
                    </button>
                  </div>
                  {extraPorts.length === 0 ? (
                    <div className="text-xs text-neutral-500">No extra ports configured.</div>
                  ) : (
                    extraPorts.map((ep, idx) => (
                      <div key={idx} className="grid grid-cols-12 gap-2 items-center">
                        <input
                          type="number"
                          min={1024}
                          max={65535}
                          value={ep.port || ''}
                          onChange={(e) =>
                            setExtraPorts((prev) =>
                              prev.map((x, i) => (i === idx ? { ...x, port: parseInt(e.target.value || '0', 10) } : x)),
                            )
                          }
                          placeholder="Port"
                          className="col-span-6 sm:col-span-4 bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                        <select
                          value={ep.protocol}
                          onChange={(e) =>
                            setExtraPorts((prev) =>
                              prev.map((x, i) =>
                                i === idx ? { ...x, protocol: e.target.value as PortAllocation['protocol'] } : x,
                              ),
                            )
                          }
                          className="col-span-6 sm:col-span-3 bg-[#222226] border border-white/[0.1] rounded-xl px-2.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        >
                          <option value="tcp">TCP</option>
                          <option value="udp">UDP</option>
                          <option value="both">Both</option>
                        </select>
                        <input
                          value={ep.label || ''}
                          onChange={(e) =>
                            setExtraPorts((prev) => prev.map((x, i) => (i === idx ? { ...x, label: e.target.value } : x)))
                          }
                          placeholder="Label (e.g. RCON)"
                          className="col-span-10 sm:col-span-4 bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                        <button
                          type="button"
                          onClick={() => setExtraPorts((prev) => prev.filter((_, i) => i !== idx))}
                          className="col-span-2 sm:col-span-1 p-2 text-neutral-500 hover:text-red-400 flex justify-center"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    ))
                  )}
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 pt-2 border-t border-white/[0.06]">
                  {[
                    { label: 'Start immediately', val: startNow, set: setStartNow },
                    { label: 'Auto-start on boot', val: autoStart, set: setAutoStart },
                    { label: 'Auto-update builds', val: autoUpdate, set: setAutoUpdate },
                  ].map((t) => (
                    <label
                      key={t.label}
                      className="flex items-center gap-2.5 p-3 rounded-xl bg-[#222226] border border-white/[0.08] cursor-pointer"
                    >
                      <input
                        type="checkbox"
                        checked={t.val}
                        onChange={(e) => t.set(e.target.checked)}
                        className="rounded border-neutral-600 accent-blue-500"
                      />
                      <span className="text-xs font-medium text-neutral-200">{t.label}</span>
                    </label>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* STEP 3: CONFIGURATION */}
          {step === 'config' && (
            <div className="motion-tab-in bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5">
              <div className="flex flex-wrap items-center justify-between gap-3 pb-3 border-b border-white/[0.08]">
                <div>
                  <h2 className="text-sm font-semibold text-white">Game Configuration</h2>
                  <p className="text-xs text-neutral-400 mt-0.5">
                    Initial values written to <code className="font-mono text-neutral-300">{gameMeta.config_file}</code>.
                  </p>
                </div>
                {gameMeta.config_schema.length > 6 && (
                  <div className="relative w-full sm:w-56">
                    <Search className="w-3.5 h-3.5 text-neutral-500 absolute left-3 top-2.5" />
                    <input
                      type="text"
                      value={configFilter}
                      onChange={(e) => setConfigFilter(e.target.value)}
                      placeholder="Filter settings..."
                      className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-8 pr-3 py-1.5 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                    />
                  </div>
                )}
              </div>

              {isMCJava && (
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <span className="text-[11px] text-neutral-400">MOTD Presets:</span>
                  {MOTD_QUICK_PRESETS.map((p) => (
                    <button
                      key={p.label}
                      type="button"
                      onClick={() =>
                        setConfigValues((prev) => ({
                          ...prev,
                          motd: encodeServerPropertiesMotd(p.line1, p.line2, true),
                        }))
                      }
                      className="px-2.5 py-1 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-[11px] text-neutral-200"
                    >
                      {p.label}
                    </button>
                  ))}
                </div>
              )}

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                {filteredSchema.map((field) => {
                  const isNumericBool = field.default === '1' || field.default === '0';
                  return (
                    <div key={field.key} className="bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
                      <div className="flex flex-wrap items-center justify-between gap-1 mb-2">
                        <label className="text-xs font-medium text-neutral-200">{field.label}</label>
                        <span className="font-mono text-[10px] text-neutral-500">{field.key}</span>
                      </div>
                      {field.type === 'bool' ? (
                        <select
                          value={configValues[field.key] ?? field.default}
                          onChange={(e) => setConfigValues((p) => ({ ...p, [field.key]: e.target.value }))}
                          className="w-full bg-[#111113] border border-white/[0.1] rounded-lg px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        >
                          <option value={isNumericBool ? '1' : 'true'}>Enabled</option>
                          <option value={isNumericBool ? '0' : 'false'}>Disabled</option>
                        </select>
                      ) : field.type === 'select' ? (
                        <select
                          value={configValues[field.key] ?? field.default}
                          onChange={(e) => setConfigValues((p) => ({ ...p, [field.key]: e.target.value }))}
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
                          type={field.type === 'password' ? 'password' : field.type === 'number' ? 'number' : 'text'}
                          value={configValues[field.key] ?? ''}
                          onChange={(e) => setConfigValues((p) => ({ ...p, [field.key]: e.target.value }))}
                          className="w-full bg-[#111113] border border-white/[0.1] rounded-lg px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* STEP 4: OPTIONAL PLUGINS / MODS (MINECRAFT JAVA) */}
          {step === 'plugins' && isMCJava && (
            <div className="motion-tab-in bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
              {variant === 'vanilla' ? (
                <div className="py-8 text-center space-y-4">
                  <div className="flex justify-center">
                    <SoftwareIcon variant="vanilla" />
                  </div>
                  <div className="space-y-1">
                    <h2 className="text-sm font-semibold text-white">Plugins & Mods Unavailable on Vanilla</h2>
                    <p className="text-xs text-neutral-400 max-w-md mx-auto">
                      Official Vanilla Minecraft cannot load server plugins or mods. Switch to Paper for plugins, Fabric
                      for mods, or continue with Vanilla.
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    <button
                      type="button"
                      onClick={() => selectVariant('paper')}
                      className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs transition"
                    >
                      Switch to Paper (Plugins)
                    </button>
                    <button
                      type="button"
                      onClick={() => selectVariant('fabric')}
                      className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200 font-medium text-xs transition"
                    >
                      Switch to Fabric (Mods)
                    </button>
                  </div>
                </div>
              ) : (
                <>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex items-center gap-3">
                      <SoftwareIcon variant={variant} />
                      <div>
                        <h2 className="text-sm font-semibold text-white">
                          Pre-install Modrinth {isModLoaderVariant(variant) ? 'Mods' : 'Plugins'} (Optional)
                        </h2>
                        <p className="text-xs text-neutral-400 mt-0.5">
                          Queue verified <span className="capitalize text-neutral-200">{variant}</span> (
                          {selectedVersion || 'latest'}) packages to install automatically as soon as your server is created.
                        </p>
                      </div>
                    </div>
                  </div>

                  {queuedMods.length > 0 && (
                    <div className="p-3 rounded-xl bg-blue-500/10 border border-blue-500/25 space-y-2">
                      <div className="flex items-center justify-between text-xs">
                        <span className="font-medium text-blue-200">
                          Queued for installation ({queuedMods.length})
                        </span>
                        <button
                          type="button"
                          onClick={() => setQueuedMods([])}
                          className="text-[11px] text-neutral-400 hover:text-white"
                        >
                          Clear all
                        </button>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {queuedMods.map((q) => (
                          <span
                            key={q.project_id}
                            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-[#18181b] border border-blue-500/35 text-xs text-white"
                          >
                            {q.title}
                            <button
                              type="button"
                              onClick={() => setQueuedMods((prev) => prev.filter((x) => x.project_id !== q.project_id))}
                              className="text-neutral-400 hover:text-red-300"
                            >
                              <X className="w-3 h-3" />
                            </button>
                          </span>
                        ))}
                      </div>
                    </div>
                  )}

                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      setMrPage(1);
                      setMrSubmittedQuery(mrQuery.trim());
                    }}
                    className="flex flex-wrap items-center gap-2.5"
                  >
                    <div className="relative w-full sm:flex-1 sm:min-w-[200px]">
                      <Search className="w-4 h-4 text-neutral-500 absolute left-3.5 top-2.5" />
                      <input
                        type="text"
                        value={mrQuery}
                        onChange={(e) => setMrQuery(e.target.value)}
                        placeholder={`Search Modrinth ${isModLoaderVariant(variant) ? 'mods' : 'plugins'}...`}
                        className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-9 pr-3.5 py-2 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                      />
                    </div>
                    <select
                      value={mrSort}
                      onChange={(e) => setMrSort(e.target.value)}
                      className="flex-1 sm:flex-none bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                    >
                      <option value="downloads">Most Downloaded</option>
                      <option value="relevance">Relevance</option>
                      <option value="updated">Recently Updated</option>
                      <option value="newest">Newest</option>
                    </select>
                    <label className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl bg-[#222226] border border-white/[0.08] text-xs text-neutral-300 cursor-pointer whitespace-nowrap">
                      <input
                        type="checkbox"
                        checked={mrAllVersions}
                        onChange={(e) => setMrAllVersions(e.target.checked)}
                        className="accent-blue-500"
                      />
                      All Minecraft versions
                    </label>
                    <button
                      type="submit"
                      className="w-full sm:w-auto px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs transition"
                    >
                      Search
                    </button>
                  </form>

                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap gap-1.5">
                      {MODRINTH_CATEGORIES.map((c) => (
                        <button
                          key={c.id || 'all'}
                          type="button"
                          onClick={() => setMrCategory(c.id)}
                          className={`px-2.5 py-1 rounded-lg text-[11px] font-medium border transition ${
                            mrCategory === c.id
                              ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                              : 'bg-[#222226] text-neutral-400 hover:text-white border-white/[0.06]'
                          }`}
                        >
                          {c.label}
                        </button>
                      ))}
                    </div>
                    <div className="flex items-center gap-2.5 ml-auto">
                      {!mrLoading && (
                        <span className="text-[11px] text-neutral-400 tabular-nums">
                          {mrTotalHits > 0
                            ? `Showing ${mrStartIdx.toLocaleString()}–${mrEndIdx.toLocaleString()} of ${mrTotalHits.toLocaleString()} results`
                            : '0 results'}
                        </span>
                      )}
                      <select
                        aria-label="Results per page"
                        value={mrPageSize}
                        onChange={(e) => setMrPageSize(Number(e.target.value) as 24 | 48 | 96)}
                        className="bg-[#222226] border border-white/[0.08] rounded-lg px-2 py-1 text-[11px] text-neutral-300 focus:outline-none focus:border-blue-500"
                      >
                        <option value={24}>24 / page</option>
                        <option value={48}>48 / page</option>
                        <option value={96}>96 / page</option>
                      </select>
                    </div>
                  </div>

                  {mrError && (
                    <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{mrError}</div>
                  )}

                  {mrLoading ? (
                    <div className="py-12 text-center text-xs text-neutral-400 flex items-center justify-center gap-2">
                      <Loader2 className="w-4 h-4 animate-spin text-blue-400" /> Searching Modrinth...
                    </div>
                  ) : mrHits.length === 0 ? (
                    <div className="py-12 text-center text-xs text-neutral-500 space-y-2">
                      <p>No compatible items found for Minecraft {selectedVersion || 'selected version'}.</p>
                      {!mrAllVersions && (
                        <button
                          type="button"
                          onClick={() => setMrAllVersions(true)}
                          className="text-blue-400 hover:underline"
                        >
                          Search across all Minecraft versions
                        </button>
                      )}
                    </div>
                  ) : (
                    <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                      {mrHits.map((proj) => {
                        const queued = queuedMods.some((q) => q.project_id === proj.project_id);
                        return (
                          <div
                            key={proj.project_id}
                            className={`rounded-xl p-3.5 border flex flex-col justify-between gap-3 transition ${
                              queued
                                ? 'bg-blue-500/10 border-blue-500/40'
                                : 'bg-[#222226] border-white/[0.06] hover:border-white/[0.14]'
                            }`}
                          >
                            <div className="flex items-start gap-3">
                              {httpsUrl(proj.icon_url) ? (
                                <img
                                  src={httpsUrl(proj.icon_url) || undefined}
                                  alt={proj.title}
                                  className="w-10 h-10 rounded-xl bg-[#18181b] border border-white/[0.08] object-cover shrink-0"
                                />
                              ) : (
                                <div className="w-10 h-10 rounded-xl bg-[#18181b] border border-white/[0.08] flex items-center justify-center shrink-0 text-neutral-400">
                                  <Package className="w-4 h-4" />
                                </div>
                              )}
                              <div className="min-w-0 flex-1">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="text-sm font-semibold text-white truncate">{proj.title}</span>
                                  {proj.recommended && (
                                    <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-blue-500/20 text-blue-300 border border-blue-500/35 shrink-0">
                                      <Sparkles className="w-2.5 h-2.5" /> Recommended
                                    </span>
                                  )}
                                </div>
                                <div className="text-[11px] text-neutral-400 mt-0.5 flex items-center gap-2">
                                  <span>by {proj.author}</span>
                                  <span>·</span>
                                  <span>{formatDownloads(proj.downloads)}</span>
                                </div>
                                <p className="text-xs text-neutral-300 mt-1 line-clamp-2">{proj.description}</p>
                              </div>
                            </div>
                            <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-white/[0.05]">
                              {httpsUrl(proj.project_url) ? (
                                <a
                                  href={httpsUrl(proj.project_url) || undefined}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="inline-flex items-center gap-1 text-[11px] text-neutral-400 hover:text-white"
                                >
                                  Modrinth <ExternalLink className="w-3 h-3" />
                                </a>
                              ) : (
                                <span className="text-[11px] text-neutral-500">Modrinth</span>
                              )}
                              <button
                                type="button"
                                onClick={() => toggleQueuedMod(proj)}
                                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold transition ${
                                  queued
                                    ? 'bg-blue-500/25 text-blue-200 border border-blue-500/45'
                                    : 'bg-white hover:bg-neutral-200 text-neutral-950'
                                }`}
                              >
                                {queued ? <Check className="w-3.5 h-3.5" /> : <Plus className="w-3.5 h-3.5" />}
                                {queued ? 'Queued' : 'Queue'}
                              </button>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {!mrLoading && mrTotalPages > 1 && (
                    <div className="pt-2 flex flex-wrap items-center justify-between gap-2">
                      <button
                        type="button"
                        disabled={mrPage <= 1}
                        onClick={() => setMrPage((p) => Math.max(1, p - 1))}
                        className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 border border-white/[0.08] text-xs text-neutral-200"
                      >
                        <ChevronLeft className="w-3.5 h-3.5" /> Previous
                      </button>
                      <span className="sm:hidden text-xs text-neutral-400 tabular-nums">
                        Page {mrPage} of {mrTotalPages.toLocaleString()}
                      </span>
                      <div className="hidden sm:flex items-center gap-1">
                        {mrPageButtons.map((item, idx) =>
                          item === 'ellipsis' ? (
                            <span key={`e-${idx}`} className="px-2 text-xs text-neutral-500">
                              …
                            </span>
                          ) : (
                            <button
                              key={item}
                              type="button"
                              onClick={() => setMrPage(item)}
                              className={`min-w-[2rem] h-8 px-2 rounded-lg text-xs font-medium tabular-nums border ${
                                item === mrPage
                                  ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                                  : 'bg-[#222226] text-neutral-300 hover:text-white border-white/[0.06]'
                              }`}
                            >
                              {item}
                            </button>
                          ),
                        )}
                      </div>
                      <button
                        type="button"
                        disabled={mrPage >= mrTotalPages}
                        onClick={() => setMrPage((p) => Math.min(mrTotalPages, p + 1))}
                        className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 border border-white/[0.08] text-xs text-neutral-200"
                      >
                        Next <ChevronRight className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  )}
                </>
              )}
            </div>
          )}

          {/* FINAL STEP: PUBLIC PAGE & REVIEW */}
          {step === 'review' && (
            <div className="motion-tab-in space-y-5">
              <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2.5">
                    <Globe className="w-4 h-4 text-neutral-300" />
                    <div>
                      <h2 className="text-sm font-semibold text-white">Public Community Landing Page (Optional)</h2>
                      <p className="text-xs text-neutral-400">
                        Share a zero-login status & join page at <code className="font-mono text-neutral-300">/p/&lt;slug&gt;</code>.
                      </p>
                    </div>
                  </div>
                  <label className="inline-flex items-center gap-2 px-3 py-1.5 rounded-xl bg-[#222226] border border-white/[0.08] text-xs font-medium text-white cursor-pointer">
                    <input
                      type="checkbox"
                      checked={enablePublicPage}
                      onChange={(e) => setEnablePublicPage(e.target.checked)}
                      className="accent-blue-500"
                    />
                    Enable Page
                  </label>
                </div>

                {enablePublicPage && (
                  <div className="space-y-3 pt-2 border-t border-white/[0.06]">
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <div>
                        <label className="block text-xs font-medium text-neutral-300 mb-1.5">URL Slug (Optional)</label>
                        <div className="flex items-center bg-[#222226] border border-white/[0.1] rounded-xl overflow-hidden focus-within:border-blue-500">
                          <span className="px-2.5 text-xs font-mono text-neutral-500 border-r border-white/[0.06]">
                            /p/
                          </span>
                          <input
                            type="text"
                            value={publicSlug}
                            onChange={(e) => setPublicSlug(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ''))}
                            placeholder="auto-generated"
                            className="flex-1 bg-transparent px-3 py-2 font-mono text-xs text-white focus:outline-none"
                          />
                        </div>
                      </div>
                      <div>
                        <label className="block text-xs font-medium text-neutral-300 mb-1.5">Subtitle / Tagline</label>
                        <input
                          type="text"
                          value={publicSubtitle}
                          onChange={(e) => setPublicSubtitle(e.target.value)}
                          placeholder="Private community world"
                          className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white focus:outline-none focus:border-blue-500"
                        />
                      </div>
                    </div>
                    <label className="flex items-center gap-2.5 p-3 rounded-xl bg-[#222226] border border-white/[0.06] text-xs text-neutral-200 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={publicAllowStart}
                        onChange={(e) => setPublicAllowStart(e.target.checked)}
                        className="accent-blue-500"
                      />
                      Allow community members on the public page to start the server when offline
                    </label>
                  </div>
                )}
              </div>

              <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
                <h2 className="text-sm font-semibold text-white">Review Deployment</h2>

                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 text-xs">
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Name</div>
                    <div className="font-semibold text-white mt-0.5 truncate">
                      {name.trim() || `${gameMeta.short_name} Server`}
                    </div>
                  </div>
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Software & Version</div>
                    <div className="font-semibold text-white mt-0.5 capitalize truncate">
                      {isProxyCrossplay ? 'Velocity + Bedrock' : crossplay ? 'Java + Bedrock' : gameMeta.short_name} · {variant} ({selectedVersion || 'latest'})
                    </div>
                  </div>
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Compute</div>
                    <div className="font-semibold text-white mt-0.5 tabular-nums">
                      {formatMB(memoryMB)} RAM · {cpuLimit} {cpuLimit === 1 ? 'core' : 'cores'}
                    </div>
                  </div>
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Port</div>
                    <div className="font-mono text-white mt-0.5">
                      {port ? `${port}/${(gameMeta.protocol === 'both' ? 'TCP + UDP' : gameMeta.protocol.toUpperCase())}` : `Auto (${gameMeta.default_port})`}
                    </div>
                    {crossplay && <div className="text-neutral-300 mt-1">Bedrock · Auto (TCP + UDP)</div>}
                  </div>
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Startup</div>
                    <div className="text-white mt-0.5">
                      {startNow ? 'Start after create' : 'Stay offline'}
                      {autoStart ? ' · Boot start' : ''}
                    </div>
                  </div>
                  <div className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                    <div className="text-neutral-400 text-[11px]">Modrinth Queue</div>
                    <div className="text-white mt-0.5">
                      {queuedMods.length > 0 ? `${queuedMods.length} queued` : 'None'}
                    </div>
                  </div>
                </div>

                {warnings.length > 0 && (
                  <div className="space-y-2">
                    {warnings.map((w, idx) => (
                      <div
                        key={idx}
                        className={`px-3.5 py-2.5 rounded-xl border text-xs flex items-start gap-2.5 ${
                          w.level === 'danger'
                            ? 'bg-red-500/10 border-red-500/30 text-red-200'
                            : 'bg-amber-500/10 border-amber-500/30 text-amber-200'
                        }`}
                      >
                        <AlertTriangle
                          className={`w-4 h-4 shrink-0 mt-0.5 ${w.level === 'danger' ? 'text-red-400' : 'text-amber-400'}`}
                        />
                        <span>{w.message}</span>
                      </div>
                    ))}
                  </div>
                )}

                {needsEULA && (
                  <label className="flex items-center gap-2.5 p-3.5 rounded-xl bg-[#222226] border border-white/[0.08] cursor-pointer text-xs text-neutral-200">
                    <input
                      type="checkbox"
                      checked={acceptEULA}
                      onChange={(e) => setAcceptEULA(e.target.checked)}
                      className="accent-blue-500"
                    />
                    <span>
                      I accept the{' '}
                      <a
                        href="https://aka.ms/MinecraftEULA"
                        target="_blank"
                        rel="noreferrer"
                        className="text-blue-400 hover:underline"
                      >
                        Minecraft End User License Agreement (EULA)
                      </a>
                    </span>
                  </label>
                )}
              </div>
            </div>
          )}

          {/* Bottom Step Navigation Bar */}
          <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl px-4 sm:px-6 py-4 flex flex-wrap items-center justify-between gap-3">
            <button
              type="button"
              onClick={() => (prevStep ? setStep(prevStep) : onCancel())}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] text-neutral-200 text-xs font-medium border border-white/[0.08]"
            >
              <ArrowLeft className="w-3.5 h-3.5" />
              {prevStep ? 'Back' : 'Cancel'}
            </button>

            {nextStep ? (
              <button
                type="button"
                disabled={!versionReady}
                onClick={() => versionReady && setStep(nextStep)}
                className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition ml-auto"
              >
                Next: {steps[stepIndex + 1].label}
                <ArrowRight className="w-3.5 h-3.5" />
              </button>
            ) : (
              <button
                type="button"
                disabled={creating || !versionReady || (needsEULA && !acceptEULA)}
                onClick={handleDeploy}
                className="inline-flex items-center gap-2 px-5 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition ml-auto"
              >
                {creating ? <Loader2 className="w-4 h-4 animate-spin" /> : <Rocket className="w-4 h-4" />}
                {creating ? deployStatus || 'Creating...' : 'Create Server'}
              </button>
            )}
          </div>
        </div>

        {/* Sticky Deployment Summary Sidebar */}
        <aside className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-4 xl:sticky xl:top-6">
          <div className="flex items-center gap-3 pb-3 border-b border-white/[0.08]">
            <GameIcon game={gameMeta.id} size="lg" />
            <div className="min-w-0">
              <div className="text-sm font-semibold text-white truncate">
                {name.trim() || `${gameMeta.short_name} Server`}
              </div>
              <div className="text-xs text-neutral-400 capitalize truncate">
                {crossplay ? 'Java + Bedrock' : gameMeta.short_name} · {variant} ({selectedVersion || 'latest'})
              </div>
            </div>
          </div>

          <div className="space-y-2.5 text-xs">
            <div className="flex items-center justify-between text-neutral-400">
              <span>Memory</span>
              <span className="font-mono text-white">{formatMB(memoryMB)}</span>
            </div>
            <div className="flex items-center justify-between text-neutral-400">
              <span>CPU Limit</span>
              <span className="font-mono text-white">
                {cpuLimit} {cpuLimit === 1 ? 'core' : 'cores'}
              </span>
            </div>
            <div className="flex items-center justify-between text-neutral-400">
              <span>Host Capacity</span>
              <span className="font-mono text-neutral-200">
                {hostMemoryMB > 0 ? formatMB(hostMemoryMB) : '—'} · {hostCPUs > 0 ? `${hostCPUs}c` : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between text-neutral-400">
              <span>Port</span>
              <span className="font-mono text-neutral-200">
                {port ? `${port}/${(gameMeta.protocol === 'both' ? 'TCP + UDP' : gameMeta.protocol.toUpperCase())}` : `Auto (${gameMeta.default_port})`}
              </span>
            </div>
            {isMCJava && (
              <div className="flex items-center justify-between text-neutral-400">
                <span>{isModLoaderVariant(variant) ? 'Mods Queued' : 'Plugins Queued'}</span>
                <span className="font-mono text-neutral-200">{queuedMods.length}</span>
              </div>
            )}
            <div className="flex items-center justify-between text-neutral-400">
              <span>Public Page</span>
              <span className="text-neutral-200">{enablePublicPage ? 'Enabled' : 'Off'}</span>
            </div>
          </div>

          {warnings.length > 0 && (
            <div className="pt-2 border-t border-white/[0.06] text-[11px] text-amber-300 flex items-center gap-1.5">
              <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
              {warnings.length} resource {warnings.length === 1 ? 'warning' : 'warnings'}
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
