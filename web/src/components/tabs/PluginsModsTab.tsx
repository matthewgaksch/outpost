import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, formatBytes } from '../../api';
import { httpsUrl } from '../../utils/https';
import type { InstalledModrinthItem, ModrinthProject, Server } from '../../types';
import { ConfirmModal } from '../ui';
import { SoftwareIcon } from '../GameIcons';
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Download,
  ExternalLink,
  Loader2,
  Package,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
} from 'lucide-react';

const CATEGORIES = [
  { id: '', label: 'All' },
  { id: 'optimization', label: 'Optimization' },
  { id: 'utility', label: 'Utility' },
  { id: 'management', label: 'Management' },
  { id: 'worldgen', label: 'World Gen' },
  { id: 'game-mechanics', label: 'Mechanics' },
  { id: 'adventure', label: 'Adventure' },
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

export function PluginsModsTab({
  server,
  onGoSoftware,
  notify,
}: {
  server: Server;
  onGoSoftware?: () => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const isModLoader = server.variant === 'fabric' || server.variant === 'forge';
  const itemPlural = isModLoader ? 'Mods' : 'Plugins';
  const itemSingular = isModLoader ? 'Mod' : 'Plugin';
  const canWrite = server.permissions.includes('files.write');

  const [subTab, setSubTab] = useState<'browse' | 'installed'>('browse');
  const [query, setQuery] = useState('');
  const [submittedQuery, setSubmittedQuery] = useState('');
  const [category, setCategory] = useState('');
  const [sort, setSort] = useState('downloads');
  const [allVersions, setAllVersions] = useState(false);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState<24 | 48 | 96>(24);

  const [supported, setSupported] = useState(true);
  const [unsupportedReason, setUnsupportedReason] = useState('');
  const [targetDir, setTargetDir] = useState(isModLoader ? 'mods' : 'plugins');
  const [hits, setHits] = useState<ModrinthProject[]>([]);
  const [totalHits, setTotalHits] = useState(0);
  const [loadingSearch, setLoadingSearch] = useState(true);
  const [searchError, setSearchError] = useState('');

  const [installed, setInstalled] = useState<InstalledModrinthItem[]>([]);
  const [installedFilter, setInstalledFilter] = useState('');
  const [loadingInstalled, setLoadingInstalled] = useState(true);
  const [installingId, setInstallingId] = useState<string | null>(null);
  const [removeTarget, setRemoveTarget] = useState<InstalledModrinthItem | null>(null);

  const reqSeqRef = useRef(0);
  const browseTopRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setPage(1);
  }, [server.id, submittedQuery, category, sort, allVersions, pageSize]);

  const loadInstalled = useCallback(async () => {
    setLoadingInstalled(true);
    try {
      const res = await api.listInstalledModrinth(server.id);
      setSupported(res.supported);
      if (!res.supported && res.reason) {
        setUnsupportedReason(res.reason);
      }
      if (res.target_dir) {
        setTargetDir(res.target_dir);
      }
      setInstalled(res.items || []);
    } catch (e: any) {
      notify(e.message || 'Failed to load installed list', true);
    } finally {
      setLoadingInstalled(false);
    }
  }, [server.id]);

  const runSearch = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoadingSearch(true);
    setSearchError('');
    try {
      const res = await api.searchModrinth(server.id, {
        q: submittedQuery,
        category,
        sort,
        limit: pageSize,
        offset: (page - 1) * pageSize,
        allVersions,
      });
      if (seq !== reqSeqRef.current) return;
      setSupported(res.supported);
      if (!res.supported) {
        setUnsupportedReason(res.reason || 'Unsupported software variant');
        setHits([]);
        setTotalHits(0);
        return;
      }
      setTargetDir(res.target_dir);
      setHits(res.hits || []);
      setTotalHits(res.total_hits || 0);
    } catch (e: any) {
      if (seq !== reqSeqRef.current) return;
      setSearchError(e.message || 'Modrinth search failed');
    } finally {
      if (seq === reqSeqRef.current) {
        setLoadingSearch(false);
      }
    }
  }, [server.id, submittedQuery, category, sort, pageSize, page, allVersions]);

  const totalPages = Math.max(1, Math.ceil(totalHits / pageSize));
  const startIdx = totalHits === 0 ? 0 : (page - 1) * pageSize + 1;
  const endIdx = totalHits === 0 ? 0 : Math.min(totalHits, (page - 1) * pageSize + hits.length);
  const pageButtons = useMemo(() => buildPageNumbers(page, totalPages), [page, totalPages]);
  const filteredInstalled = useMemo(() => {
    const q = installedFilter.trim().toLowerCase();
    if (!q) return installed;
    return installed.filter(
      (item) =>
        item.title.toLowerCase().includes(q) ||
        item.filename.toLowerCase().includes(q) ||
        (item.version_number || '').toLowerCase().includes(q),
    );
  }, [installed, installedFilter]);

  const goToPage = (nextPage: number) => {
    const clamped = Math.max(1, Math.min(totalPages, nextPage));
    if (clamped === page) return;
    setPage(clamped);
    browseTopRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  useEffect(() => {
    loadInstalled();
  }, [loadInstalled]);

  useEffect(() => {
    runSearch();
  }, [runSearch]);

  const handleInstall = async (projectId: string, title: string) => {
    setInstallingId(projectId);
    try {
      const res = await api.installModrinth(server.id, {
        project_id: projectId,
        all_versions: allVersions,
      });
      setInstalled(res.items || []);
      setHits((prev) =>
        prev.map((h) =>
          h.project_id === projectId
            ? {
                ...h,
                installed: true,
                installed_filename: res.item.filename,
                installed_version: res.item.version_number,
              }
            : h,
        ),
      );
      notify(`Installed ${title} (${res.item.version_number}) into /${targetDir}. Restart server to apply.`);
    } catch (e: any) {
      notify(e.message || `Failed to install ${title}`, true);
    } finally {
      setInstallingId(null);
    }
  };

  const handleRemove = async (item: InstalledModrinthItem) => {
    try {
      const res = await api.removeModrinth(server.id, item.filename);
      setInstalled(res.items || []);
      setHits((prev) =>
        prev.map((h) =>
          (item.project_id && h.project_id === item.project_id) || h.installed_filename === item.filename
            ? { ...h, installed: false, installed_filename: '', installed_version: '' }
            : h,
        ),
      );
      notify(`Removed ${item.filename}`);
    } catch (e: any) {
      notify(e.message || 'Failed to remove file', true);
    }
  };

  if (!supported) {
    return (
      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-8 text-center space-y-4">
        <div className="flex justify-center">
          <SoftwareIcon variant={server.variant} />
        </div>
        <div className="space-y-1">
          <h3 className="text-sm font-semibold text-white">Plugins & Mods Unavailable on {server.variant}</h3>
          <p className="text-xs text-neutral-400 max-w-md mx-auto">
            {unsupportedReason ||
              'Vanilla Minecraft does not load plugins or mods. Switch to Paper, Purpur, Fabric, or Forge in the Software tab.'}
          </p>
        </div>
        {onGoSoftware && (
          <button
            type="button"
            onClick={onGoSoftware}
            className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs transition"
          >
            Switch Software
          </button>
        )}
      </div>
    );
  }

  return (
    <div className="space-y-5">
      {/* Header Card */}
      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-start sm:items-center gap-3 min-w-0">
          <SoftwareIcon variant={server.variant} />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-semibold text-white">Modrinth {itemPlural}</h3>
              <span className="text-[11px] font-mono px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-neutral-300">
                /{targetDir}
              </span>
            </div>
            <p className="text-xs text-neutral-400 mt-0.5">
              Browse, search, and install verified server {itemPlural.toLowerCase()} from Modrinth for{' '}
              <span className="capitalize text-neutral-200">{server.variant}</span> ({server.version}).
            </p>
          </div>
        </div>

        <div className="w-full sm:w-auto flex items-center gap-1.5 p-1 rounded-xl bg-[#111113] border border-white/[0.08]">
          <button
            type="button"
            onClick={() => setSubTab('browse')}
            className={`flex-1 sm:flex-none text-center px-3.5 py-1.5 rounded-lg text-xs font-medium transition ${
              subTab === 'browse'
                ? 'bg-blue-500/20 text-blue-300 border border-blue-500/35'
                : 'text-neutral-400 hover:text-white border border-transparent'
            }`}
          >
            Browse & Recommended
          </button>
          <button
            type="button"
            onClick={() => setSubTab('installed')}
            className={`flex-1 sm:flex-none text-center px-3.5 py-1.5 rounded-lg text-xs font-medium transition ${
              subTab === 'installed'
                ? 'bg-blue-500/20 text-blue-300 border border-blue-500/35'
                : 'text-neutral-400 hover:text-white border border-transparent'
            }`}
          >
            Installed ({installed.length})
          </button>
        </div>
      </div>

      {subTab === 'browse' ? (
        <div ref={browseTopRef} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setPage(1);
              setSubmittedQuery(query.trim());
            }}
            className="flex flex-wrap items-center gap-2.5"
          >
            <div className="relative w-full sm:flex-1 sm:min-w-[220px]">
              <Search className="w-4 h-4 text-neutral-500 absolute left-3.5 top-2.5" />
              <input
                type="text"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={`Search Modrinth ${itemPlural.toLowerCase()} (e.g. Chunky, Spark, LuckPerms, Lithium)...`}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-9 pr-3.5 py-2 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>

            <select
              value={sort}
              onChange={(e) => setSort(e.target.value)}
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
                checked={allVersions}
                onChange={(e) => setAllVersions(e.target.checked)}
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

          {/* Category Filter Pills & Result Count + Per Page */}
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex flex-wrap gap-1.5">
              {CATEGORIES.map((c) => (
                <button
                  key={c.id || 'all'}
                  type="button"
                  onClick={() => setCategory(c.id)}
                  className={`px-2.5 py-1 rounded-lg text-[11px] font-medium border transition ${
                    category === c.id
                      ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                      : 'bg-[#222226] text-neutral-400 hover:text-white border-white/[0.06]'
                  }`}
                >
                  {c.label}
                </button>
              ))}
            </div>
            <div className="flex items-center gap-2.5 ml-auto">
              {!loadingSearch && (
                <span className="text-[11px] text-neutral-400 tabular-nums">
                  {totalHits > 0
                    ? `Showing ${startIdx.toLocaleString()}–${endIdx.toLocaleString()} of ${totalHits.toLocaleString()} results`
                    : '0 results'}
                </span>
              )}
              <select
                aria-label="Results per page"
                value={pageSize}
                onChange={(e) => setPageSize(Number(e.target.value) as 24 | 48 | 96)}
                className="bg-[#222226] border border-white/[0.08] rounded-lg px-2 py-1 text-[11px] text-neutral-300 focus:outline-none focus:border-blue-500"
              >
                <option value={24}>24 / page</option>
                <option value={48}>48 / page</option>
                <option value={96}>96 / page</option>
              </select>
            </div>
          </div>

          {searchError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{searchError}</div>
          )}

          {loadingSearch ? (
            <div className="py-12 text-center text-xs text-neutral-400 flex items-center justify-center gap-2">
              <Loader2 className="w-4 h-4 animate-spin text-blue-400" />
              Searching Modrinth...
            </div>
          ) : hits.length === 0 ? (
            <div className="py-12 text-center text-xs text-neutral-500 space-y-2">
              <p>No compatible {itemPlural.toLowerCase()} matched your filters for Minecraft {server.version}.</p>
              {!allVersions && (
                <button
                  type="button"
                  onClick={() => setAllVersions(true)}
                  className="text-blue-400 hover:text-blue-300 underline"
                >
                  Search across all Minecraft versions
                </button>
              )}
            </div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
              {hits.map((proj) => {
                const busy = installingId === proj.project_id;
                return (
                  <div
                    key={proj.project_id}
                    className="bg-[#222226] border border-white/[0.06] hover:border-white/[0.14] rounded-xl p-4 flex flex-col justify-between gap-3 transition"
                  >
                    <div className="flex items-start gap-3">
                      {httpsUrl(proj.icon_url) ? (
                        <img
                          src={httpsUrl(proj.icon_url) || undefined}
                          alt={proj.title}
                          className="w-11 h-11 rounded-xl bg-[#18181b] border border-white/[0.08] object-cover shrink-0"
                        />
                      ) : (
                        <div className="w-11 h-11 rounded-xl bg-[#18181b] border border-white/[0.08] flex items-center justify-center shrink-0 text-neutral-400">
                          <Package className="w-5 h-5" />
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
                          <span>{formatDownloads(proj.downloads)} downloads</span>
                        </div>
                        <p className="text-xs text-neutral-300 mt-1.5 line-clamp-2">{proj.description}</p>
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

                      {proj.installed ? (
                        <div className="flex items-center gap-2 min-w-0">
                          <span className="inline-flex items-center gap-1 text-[11px] px-2.5 py-1 rounded-lg bg-[#18181b] border border-white/[0.08] text-neutral-200 max-w-[180px] truncate">
                            <Check className="w-3 h-3 text-white shrink-0" />
                            <span className="truncate">
                              {proj.installed_version ? `Installed (${proj.installed_version})` : 'Installed'}
                            </span>
                          </span>
                          {canWrite && (
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => handleInstall(proj.project_id, proj.title)}
                              title="Reinstall or update to latest compatible version"
                              className="p-1.5 rounded-lg bg-[#18181b] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300 disabled:opacity-40 shrink-0"
                            >
                              {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
                            </button>
                          )}
                        </div>
                      ) : (
                        canWrite && (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => handleInstall(proj.project_id, proj.title)}
                            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs transition shrink-0"
                          >
                            {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Download className="w-3.5 h-3.5" />}
                            {busy ? 'Installing...' : `Install ${itemSingular}`}
                          </button>
                        )
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          {!loadingSearch && totalPages > 1 && (
            <div className="pt-2 flex flex-wrap items-center justify-between gap-2">
              <button
                type="button"
                disabled={page <= 1}
                onClick={() => goToPage(page - 1)}
                className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 border border-white/[0.08] text-xs text-neutral-200 transition"
              >
                <ChevronLeft className="w-3.5 h-3.5" /> Previous
              </button>

              <span className="sm:hidden text-xs text-neutral-400 tabular-nums">
                Page {page} of {totalPages.toLocaleString()}
              </span>

              <div className="hidden sm:flex items-center gap-1">
                {pageButtons.map((item, idx) =>
                  item === 'ellipsis' ? (
                    <span key={`e-${idx}`} className="px-2 text-xs text-neutral-500">
                      …
                    </span>
                  ) : (
                    <button
                      key={item}
                      type="button"
                      onClick={() => goToPage(item)}
                      className={`min-w-[2rem] h-8 px-2 rounded-lg text-xs font-medium tabular-nums border transition ${
                        item === page
                          ? 'bg-blue-500/20 text-blue-300 border-blue-500/40'
                          : 'bg-[#222226] text-neutral-300 hover:text-white hover:bg-[#2c2c31] border-white/[0.06]'
                      }`}
                    >
                      {item}
                    </button>
                  ),
                )}
              </div>

              <button
                type="button"
                disabled={page >= totalPages}
                onClick={() => goToPage(page + 1)}
                className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-35 border border-white/[0.08] text-xs text-neutral-200 transition"
              >
                Next <ChevronRight className="w-3.5 h-3.5" />
              </button>
            </div>
          )}

          <div className="pt-2 border-t border-white/[0.06] flex flex-wrap items-center justify-between gap-2 text-[11px] text-neutral-500">
            <span>Files are verified via SHA-512 and saved into /{targetDir}. Restart server after changes.</span>
            <a
              href="https://modrinth.com"
              target="_blank"
              rel="noopener noreferrer"
              className="text-neutral-400 hover:text-white inline-flex items-center gap-1"
            >
              Powered by Modrinth <ExternalLink className="w-3 h-3" />
            </a>
          </div>
        </div>
      ) : (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-5 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h4 className="text-sm font-semibold text-white">
              Installed in <code className="font-mono text-neutral-300">/{targetDir}</code>
            </h4>
            <div className="flex items-center gap-2 ml-auto">
              {installed.length > 8 && (
                <div className="relative">
                  <Search className="w-3.5 h-3.5 text-neutral-500 absolute left-2.5 top-2" />
                  <input
                    type="text"
                    value={installedFilter}
                    onChange={(e) => setInstalledFilter(e.target.value)}
                    placeholder="Filter installed..."
                    className="w-36 sm:w-48 bg-[#222226] border border-white/[0.08] rounded-xl pl-8 pr-3 py-1.5 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                  />
                </div>
              )}
              <button
                type="button"
                onClick={loadInstalled}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${loadingInstalled ? 'animate-spin' : ''}`} /> Refresh
              </button>
            </div>
          </div>

          {loadingInstalled ? (
            <div className="py-10 text-center text-xs text-neutral-400">Loading installed {itemPlural.toLowerCase()}...</div>
          ) : filteredInstalled.length === 0 ? (
            <div className="py-10 text-center text-xs text-neutral-500 space-y-2">
              <p>{installed.length > 0 ? 'No installed files match your filter.' : `No .jar files found in /${targetDir} yet.`}</p>
              {installed.length === 0 && (
                <button
                  type="button"
                  onClick={() => setSubTab('browse')}
                  className="text-blue-400 hover:text-blue-300 underline"
                >
                  Browse Modrinth {itemPlural}
                </button>
              )}
            </div>
          ) : (
            <div className="space-y-2">
              {filteredInstalled.map((item) => {
                const updating = Boolean(item.project_id && installingId === item.project_id);
                return (
                  <div
                    key={item.filename}
                    className="flex flex-wrap items-center justify-between gap-3 bg-[#222226] border border-white/[0.06] rounded-xl p-3.5 text-xs"
                  >
                    <div className="flex items-center gap-3 min-w-0 flex-1">
                      {httpsUrl(item.icon_url) ? (
                        <img
                          src={httpsUrl(item.icon_url) || undefined}
                          alt={item.title}
                          className="w-9 h-9 rounded-lg bg-[#18181b] border border-white/[0.08] object-cover shrink-0"
                        />
                      ) : (
                        <div className="w-9 h-9 rounded-lg bg-[#18181b] border border-white/[0.08] flex items-center justify-center shrink-0 text-neutral-400">
                          <Package className="w-4 h-4" />
                        </div>
                      )}
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-semibold text-white truncate">{item.title}</span>
                          {item.version_number && (
                            <span className="font-mono text-[10px] px-1.5 py-0.5 rounded bg-[#18181b] border border-white/[0.08] text-neutral-300">
                              {item.version_number}
                            </span>
                          )}
                          {!item.managed && (
                            <span className="text-[10px] px-1.5 py-0.5 rounded bg-white/[0.06] text-neutral-400">
                              Manual JAR
                            </span>
                          )}
                        </div>
                        <div className="font-mono text-[11px] text-neutral-400 truncate mt-0.5">
                          {item.filename} · {formatBytes(item.size_bytes)}
                        </div>
                      </div>
                    </div>

                    <div className="flex items-center gap-2">
                      {httpsUrl(item.project_url) && (
                        <a
                          href={httpsUrl(item.project_url) || undefined}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="p-2 rounded-lg bg-[#18181b] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                          title="View on Modrinth"
                        >
                          <ExternalLink className="w-3.5 h-3.5" />
                        </a>
                      )}
                      {canWrite && item.managed && item.project_id && (
                        <button
                          type="button"
                          disabled={updating}
                          onClick={() => handleInstall(item.project_id!, item.title)}
                          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#18181b] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200 disabled:opacity-40"
                        >
                          {updating ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
                          Update
                        </button>
                      )}
                      {canWrite && (
                        <button
                          type="button"
                          onClick={() => setRemoveTarget(item)}
                          className="p-2 rounded-lg bg-[#18181b] hover:bg-red-950/60 border border-white/[0.08] text-neutral-400 hover:text-red-300 transition"
                          title={`Remove ${item.filename}`}
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      <ConfirmModal
        open={Boolean(removeTarget)}
        onClose={() => setRemoveTarget(null)}
        onConfirm={() => (removeTarget ? handleRemove(removeTarget) : undefined)}
        title={`Remove ${itemSingular}`}
        message={`Delete ${removeTarget?.filename || ''} from /${targetDir}?`}
        confirmLabel="Remove"
        danger
      />
    </div>
  );
}
