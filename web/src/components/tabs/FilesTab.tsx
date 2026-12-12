import React, { useEffect, useRef, useState } from 'react';
import { api, formatBytes, requestErrorMessage } from '../../api';
import type { FileEntry, Server, SystemInfo, User } from '../../types';
import { ConfirmModal, Modal } from '../ui';
import { copyText } from '../../utils/clipboard';
import {
  Archive,
  Check,
  Copy,
  Download,
  Edit3,
  File,
  FilePlus,
  Folder,
  FolderPlus,
  KeyRound,
  Link2,
  PackageOpen,
  PenLine,
  RefreshCw,
  Save,
  Search,
  Trash2,
  Upload,
} from 'lucide-react';

export function FilesTab({
  server,
  routeId,
  systemInfo,
  user,
  initialEditPath,
  notify,
}: {
  server: Server;
  routeId: string;
  systemInfo: SystemInfo | null;
  user: User;
  initialEditPath?: string | null;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const [cwd, setCwd] = useState('');
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [error, setError] = useState('');

  const [editPath, setEditPath] = useState<string | null>(null);
  const [editContent, setEditContent] = useState('');
  const [initialContent, setInitialContent] = useState('');
  const [saving, setSaving] = useState(false);

  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [newFileOpen, setNewFileOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [pullOpen, setPullOpen] = useState(false);
  const [pullUrl, setPullUrl] = useState('');
  const [pullName, setPullName] = useState('');
  const [pulling, setPulling] = useState(false);
  const [filter, setFilter] = useState('');
  const [modalError, setModalError] = useState('');
  const [renameTarget, setRenameTarget] = useState<string | null>(null);
  const [renameVal, setRenameVal] = useState('');
  const [deleteConfirmPaths, setDeleteConfirmPaths] = useState<string[] | null>(null);
  const [copiedSftp, setCopiedSftp] = useState(false);
  const serverIdRef = useRef(routeId);
  serverIdRef.current = routeId;
  const dirSeq = useRef(0);
  const editSeq = useRef(0);

  const canWrite = server.permissions.includes('files.write');
  const canSftp = server.permissions.includes('sftp');
  const boundToRoute = server.id === routeId;

  const loadDir = async (dir: string) => {
    if (!boundToRoute) return;
    const seq = ++dirSeq.current;
    const id = routeId;
    setLoading(true);
    setError('');
    try {
      const res = await api.listFiles(id, dir);
      if (seq !== dirSeq.current || serverIdRef.current !== id) return;
      setCwd(dir);
      setEntries(res.entries || []);
      setSelected([]);
      setFilter('');
    } catch (e: unknown) {
      if (seq !== dirSeq.current || serverIdRef.current !== id) return;
      const message = requestErrorMessage(e, 'Failed to list directory');
      if (message) setError(message);
    } finally {
      if (seq === dirSeq.current && serverIdRef.current === id) setLoading(false);
    }
  };

  const openEditor = async (path: string) => {
    if (server.id !== routeId) return;
    const seq = ++editSeq.current;
    const id = routeId;
    setError('');
    try {
      const res = await api.readFile(id, path);
      if (seq !== editSeq.current || serverIdRef.current !== id) return;
      setEditPath(path);
      setEditContent(res.content);
      setInitialContent(res.content);
    } catch (e: unknown) {
      if (seq !== editSeq.current || serverIdRef.current !== id) return;
      const message = requestErrorMessage(e, 'Cannot open file');
      if (message) setError(message);
    }
  };

  useEffect(() => {
    setEditPath(null);
    setEditContent('');
    setInitialContent('');
    void loadDir('');
  }, [routeId]);

  useEffect(() => {
    if (initialEditPath) {
      void openEditor(initialEditPath);
    }
  }, [initialEditPath, routeId]);

  const saveEditor = async () => {
    if (!editPath || !canWrite || saving || server.id !== routeId) return;
    const id = routeId;
    setSaving(true);
    try {
      await api.writeFile(id, editPath, editContent);
      if (serverIdRef.current !== id) return;
      setInitialContent(editContent);
      notify(`Saved ${editPath}`);
      await loadDir(cwd);
    } catch (e: unknown) {
      if (serverIdRef.current !== id) return;
      const message = requestErrorMessage(e, 'Save failed');
      if (message) setError(message);
    } finally {
      if (serverIdRef.current === id) setSaving(false);
    }
  };

  useEffect(() => {
    if (editPath === null) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        saveEditor();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [editPath, editContent, canWrite, saving]);

  const handleUpload = async (fileList: FileList | File[] | null) => {
    const files = fileList ? Array.from(fileList) : [];
    if (files.length === 0 || !canWrite || server.id !== routeId) return;
    const id = routeId;
    setError('');
    setUploading(true);
    try {
      const res = await api.uploadFiles(id, cwd, files);
      if (serverIdRef.current !== id) return;
      notify(`Uploaded ${res.uploaded} file(s)`);
      await loadDir(cwd);
    } catch (e: unknown) {
      if (serverIdRef.current !== id) return;
      const message = requestErrorMessage(e, 'Upload failed');
      if (message) setError(message);
    } finally {
      if (serverIdRef.current === id) setUploading(false);
    }
  };

  const joinCwd = (name: string) => {
    const clean = cwd.replace(/\/+$/, '');
    return clean ? `${clean}/${name}` : `/${name}`;
  };

  const handleCreateFolder = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newName.trim() || server.id !== routeId) return;
    setModalError('');
    try {
      await api.mkdir(routeId, joinCwd(newName.trim()));
      setNewFolderOpen(false);
      setNewName('');
      loadDir(cwd);
    } catch (err: any) {
      setModalError(err.message || 'Failed to create folder');
    }
  };

  const handleCreateFile = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newName.trim() || server.id !== routeId) return;
    setModalError('');
    try {
      const p = joinCwd(newName.trim());
      await api.writeFile(routeId, p, '');
      setNewFileOpen(false);
      setNewName('');
      await loadDir(cwd);
      openEditor(p);
    } catch (err: any) {
      setModalError(err.message || 'Failed to create file');
    }
  };

  const handleRename = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!renameTarget || !renameVal.trim() || server.id !== routeId) return;
    setModalError('');
    const parent = renameTarget.split('/').slice(0, -1).join('/');
    const dest = `${parent}/${renameVal.trim()}`.replace(/^\/+/, '/');
    try {
      await api.renameFile(routeId, renameTarget, dest);
      setRenameTarget(null);
      loadDir(cwd);
    } catch (err: any) {
      setModalError(err.message || 'Rename failed');
    }
  };

  const handleCompress = async () => {
    if (selected.length === 0 || server.id !== routeId) return;
    const dest = joinCwd(`archive-${Date.now()}.tar.gz`);
    try {
      await api.compressFiles(routeId, selected, dest);
      notify('Archive created');
      loadDir(cwd);
    } catch (err: any) {
      setError(err.message);
    }
  };

  const handlePull = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pullUrl.trim() || server.id !== routeId) return;
    setPulling(true);
    setModalError('');
    try {
      const res = await api.pullFile(routeId, cwd, pullUrl.trim(), pullName.trim() || undefined);
      setPullOpen(false);
      setPullUrl('');
      setPullName('');
      notify(`Downloaded ${res.path}`);
      await loadDir(cwd);
    } catch (err: any) {
      setModalError(err.message || 'Download failed');
    } finally {
      setPulling(false);
    }
  };

  const handleExtract = async (path: string) => {
    if (server.id !== routeId) return;
    try {
      await api.extractArchive(routeId, path, cwd || '/');
      notify('Archive extracted');
      loadDir(cwd);
    } catch (err: any) {
      setError(err.message);
    }
  };

  const filteredEntries = entries.filter((e) =>
    !filter.trim() ? true : e.name.toLowerCase().includes(filter.trim().toLowerCase()),
  );
  const allFilteredSelected =
    filteredEntries.length > 0 && filteredEntries.every((e) => selected.includes(e.path));

  const breadcrumbs = cwd.split('/').filter(Boolean);
  const sftpLogin = `${user.username}.${server.short_id}`;
  const sftpConn = `sftp://${sftpLogin}@${systemInfo?.sftp_host || window.location.hostname}:${systemInfo?.sftp_port || 2022}`;
  const dirty = editPath !== null && editContent !== initialContent;

  return (
    <div className="space-y-4">
      {canSftp && systemInfo?.sftp_enabled && (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl px-4 py-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3 text-xs min-w-0 flex-1">
            <KeyRound className="w-4 h-4 text-neutral-400 shrink-0" />
            <span className="font-mono text-neutral-300 break-all sm:break-normal">
              SFTP · {systemInfo.sftp_host}:{systemInfo.sftp_port} · <span className="text-white">{sftpLogin}</span>
            </span>
          </div>
          <button
            type="button"
            onClick={() => {
              void (async () => {
                try {
                  await copyText(sftpConn);
                  setCopiedSftp(true);
                  setTimeout(() => setCopiedSftp(false), 1500);
                } catch (e: unknown) {
                  setCopiedSftp(false);
                  notify(e instanceof Error ? e.message : 'Could not copy SFTP address', true);
                }
              })();
            }}
            className="shrink-0 inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
          >
            {copiedSftp ? <Check className="w-3.5 h-3.5 text-white" /> : <Copy className="w-3.5 h-3.5" />}
            Copy URI
          </button>
        </div>
      )}

      {error && (
        <div className="px-4 py-2.5 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">
          {error}
        </div>
      )}

      <div
        onDragOver={(e) => {
          if (canWrite) {
            e.preventDefault();
            setDragging(true);
          }
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          if (canWrite && e.dataTransfer.files?.length) {
            handleUpload(e.dataTransfer.files);
          }
        }}
        className={`relative bg-[#18181b] border rounded-2xl overflow-hidden transition ${
          dragging ? 'border-blue-500 ring-1 ring-blue-500/40' : 'border-white/[0.08]'
        }`}
      >
        <div className="px-4 py-3 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-1 text-xs font-mono">
            <button type="button" onClick={() => loadDir('')} className="text-white hover:underline px-1.5 py-0.5 rounded">
              /data
            </button>
            {breadcrumbs.map((seg, i) => {
              const target = '/' + breadcrumbs.slice(0, i + 1).join('/');
              return (
                <React.Fragment key={target}>
                  <span className="text-neutral-600">/</span>
                  <button
                    type="button"
                    onClick={() => loadDir(target)}
                    className="text-neutral-300 hover:text-white px-1.5 py-0.5 rounded"
                  >
                    {seg}
                  </button>
                </React.Fragment>
              );
            })}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <div className="relative w-full sm:w-auto">
              <Search className="w-3.5 h-3.5 text-neutral-500 absolute left-2.5 top-2" />
              <input
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="Filter..."
                className="w-full sm:w-44 bg-[#222226] border border-white/[0.08] rounded-lg pl-8 pr-2.5 py-1 text-xs text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>

            {canWrite && selected.length > 0 && (
              <>
                <button
                  type="button"
                  onClick={handleCompress}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
                >
                  <Archive className="w-3.5 h-3.5" /> Archive ({selected.length})
                </button>
                <button
                  type="button"
                  onClick={() => setDeleteConfirmPaths(selected)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-red-500/20 border border-white/[0.08] text-xs text-red-300"
                >
                  <Trash2 className="w-3.5 h-3.5" /> Delete ({selected.length})
                </button>
              </>
            )}

            {canWrite && (
              <>
                <label className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs cursor-pointer">
                  <Upload className="w-3.5 h-3.5" /> {uploading ? 'Uploading...' : 'Upload'}
                  <input
                    type="file"
                    multiple
                    disabled={uploading}
                    className="hidden"
                    onChange={(e) => {
                      const files = Array.from(e.target.files || []);
                      e.target.value = '';
                      void handleUpload(files);
                    }}
                  />
                </label>
                <button
                  type="button"
                  onClick={() => {
                    setModalError('');
                    setPullOpen(true);
                  }}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
                >
                  <Link2 className="w-3.5 h-3.5" /> Pull URL
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setModalError('');
                    setNewName('');
                    setNewFileOpen(true);
                  }}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
                >
                  <FilePlus className="w-3.5 h-3.5" /> New File
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setModalError('');
                    setNewName('');
                    setNewFolderOpen(true);
                  }}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
                >
                  <FolderPlus className="w-3.5 h-3.5" /> New Folder
                </button>
              </>
            )}

            <button
              type="button"
              onClick={() => loadDir(cwd)}
              className="p-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-400 hover:text-white"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>

        <div className="divide-y divide-white/[0.05]">
          {canWrite && filteredEntries.length > 0 && (
            <div className="px-4 py-2 bg-[#161618] flex items-center gap-3 text-[11px] text-neutral-400">
              <input
                type="checkbox"
                checked={allFilteredSelected}
                onChange={(e) =>
                  setSelected(e.target.checked ? filteredEntries.map((x) => x.path) : [])
                }
                className="accent-blue-500"
              />
              <span>Select all ({filteredEntries.length})</span>
            </div>
          )}
          {filteredEntries.length === 0 ? (
            <div className="p-10 text-center text-xs text-neutral-500">
              {entries.length > 0
                ? 'No matching files.'
                : canWrite
                  ? 'Empty directory. Drop files here to upload.'
                  : 'Empty directory.'}
            </div>
          ) : (
            filteredEntries.map((entry) => {
              const isArchive = /\.(zip|tar\.gz|tgz)$/i.test(entry.name);
              const isChecked = selected.includes(entry.path);
              return (
                <div
                  key={entry.path}
                  className="px-4 py-2.5 flex items-center justify-between gap-3 hover:bg-white/[0.02] transition text-xs"
                >
                  <div className="flex items-center gap-3 min-w-0 flex-1">
                    {canWrite && (
                      <input
                        type="checkbox"
                        checked={isChecked}
                        onChange={(e) =>
                          setSelected((prev) =>
                            e.target.checked ? [...prev, entry.path] : prev.filter((p) => p !== entry.path),
                          )
                        }
                        className="accent-blue-500"
                      />
                    )}
                    {entry.is_dir ? (
                      <Folder className="w-4 h-4 text-neutral-300 shrink-0" />
                    ) : (
                      <File className="w-4 h-4 text-neutral-500 shrink-0" />
                    )}
                    <button
                      type="button"
                      onClick={() => (entry.is_dir ? loadDir(entry.path) : openEditor(entry.path))}
                      className="text-left font-medium text-neutral-200 hover:text-white truncate min-w-0"
                    >
                      <span className="truncate block">{entry.name}</span>
                      {!entry.is_dir && (
                        <span className="block sm:hidden text-[11px] text-neutral-500 font-normal tabular-nums">
                          {formatBytes(entry.size)}
                        </span>
                      )}
                    </button>
                  </div>

                  <div className="flex items-center gap-2 sm:gap-4 shrink-0 text-neutral-400">
                    <span className="hidden sm:inline w-20 text-right tabular-nums">
                      {entry.is_dir ? '—' : formatBytes(entry.size)}
                    </span>
                    <div className="flex items-center gap-0.5 sm:gap-1">
                      {!entry.is_dir && (
                        <>
                          <button
                            type="button"
                            onClick={() => openEditor(entry.path)}
                            title="Edit"
                            className="p-1.5 rounded hover:bg-white/[0.08] text-neutral-400 hover:text-white"
                          >
                            <Edit3 className="w-3.5 h-3.5" />
                          </button>
                          <a
                            href={`/api/servers/${routeId}/files/download?path=${encodeURIComponent(entry.path)}`}
                            title="Download"
                            className="p-1.5 rounded hover:bg-white/[0.08] text-neutral-400 hover:text-white"
                          >
                            <Download className="w-3.5 h-3.5" />
                          </a>
                        </>
                      )}
                      {canWrite && isArchive && (
                        <button
                          type="button"
                          onClick={() => handleExtract(entry.path)}
                          title="Extract"
                          className="p-1.5 rounded hover:bg-white/[0.08] text-neutral-300 hover:text-white"
                        >
                          <PackageOpen className="w-3.5 h-3.5" />
                        </button>
                      )}
                      {canWrite && (
                        <>
                          <button
                            type="button"
                            onClick={() => {
                              setModalError('');
                              setRenameTarget(entry.path);
                              setRenameVal(entry.name);
                            }}
                            title="Rename"
                            className="inline-flex items-center gap-1 p-1.5 sm:px-2 sm:py-1 rounded hover:bg-white/[0.08] text-[11px] text-neutral-400 hover:text-white"
                          >
                            <PenLine className="w-3.5 h-3.5 sm:hidden" />
                            <span className="hidden sm:inline">Rename</span>
                          </button>
                          <button
                            type="button"
                            onClick={() => setDeleteConfirmPaths([entry.path])}
                            title="Delete"
                            className="p-1.5 rounded hover:bg-red-500/15 text-neutral-400 hover:text-red-300"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </div>

      {/* Inline File Editor */}
      <Modal
        open={editPath !== null}
        onClose={() => setEditPath(null)}
        title={(editPath || '') + (dirty ? ' •' : '')}
        maxWidth="max-w-4xl"
      >
        <textarea
          value={editContent}
          onChange={(e) => setEditContent(e.target.value)}
          readOnly={!canWrite}
          spellCheck={false}
          className="w-full h-[50vh] sm:h-[60vh] bg-[#111113] border border-white/[0.1] rounded-xl p-3.5 sm:p-4 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
        />
        <div className="flex justify-between items-center mt-4">
          <span className="text-[11px] text-neutral-500">{canWrite ? 'Cmd/Ctrl + S to save' : 'Read-only'}</span>
          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => setEditPath(null)}
              className="px-4 py-2 rounded-xl bg-[#222226] text-neutral-300 text-xs border border-white/[0.08]"
            >
              Close
            </button>
            {canWrite && (
              <button
                type="button"
                disabled={saving}
                onClick={saveEditor}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
              >
                <Save className="w-3.5 h-3.5" /> {saving ? 'Saving...' : 'Save'}
              </button>
            )}
          </div>
        </div>
      </Modal>

      <Modal open={pullOpen} onClose={() => setPullOpen(false)} title="Pull File from URL" maxWidth="max-w-md">
        <form onSubmit={handlePull} className="space-y-4">
          {modalError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{modalError}</div>
          )}
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Download URL (HTTP/HTTPS)</label>
            <input
              autoFocus
              required
              type="url"
              value={pullUrl}
              onChange={(e) => setPullUrl(e.target.value)}
              placeholder="https://example.com/plugin.jar"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Filename (Optional)</label>
            <input
              value={pullName}
              onChange={(e) => setPullName(e.target.value)}
              placeholder="Auto-detect from URL"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div className="flex justify-end">
            <button
              type="submit"
              disabled={pulling}
              className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-xs"
            >
              {pulling ? 'Downloading...' : 'Download'}
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={newFolderOpen} onClose={() => setNewFolderOpen(false)} title="New Folder" maxWidth="max-w-sm">
        <form onSubmit={handleCreateFolder} className="space-y-4">
          {modalError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{modalError}</div>
          )}
          <input
            autoFocus
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            placeholder="plugins"
            className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
          />
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              Create
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={newFileOpen} onClose={() => setNewFileOpen(false)} title="New File" maxWidth="max-w-sm">
        <form onSubmit={handleCreateFile} className="space-y-4">
          {modalError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{modalError}</div>
          )}
          <input
            autoFocus
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            placeholder="whitelist.json"
            className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
          />
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              Create
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={renameTarget !== null} onClose={() => setRenameTarget(null)} title="Rename" maxWidth="max-w-sm">
        <form onSubmit={handleRename} className="space-y-4">
          {modalError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{modalError}</div>
          )}
          <input
            autoFocus
            value={renameVal}
            onChange={(e) => setRenameVal(e.target.value)}
            className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
          />
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              Rename
            </button>
          </div>
        </form>
      </Modal>

      <ConfirmModal
        open={deleteConfirmPaths !== null}
        onClose={() => setDeleteConfirmPaths(null)}
        title="Delete Files"
        message={`Delete ${deleteConfirmPaths?.length || 0} selected item(s)? This cannot be undone.`}
        confirmLabel="Delete"
        danger
        onConfirm={async () => {
          if (!deleteConfirmPaths || server.id !== routeId) return;
          const id = routeId;
          await api.deleteFiles(id, deleteConfirmPaths);
          if (serverIdRef.current !== id) return;
          notify('Deleted');
          await loadDir(cwd);
        }}
      />
    </div>
  );
}
