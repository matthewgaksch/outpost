import React, { useEffect, useState } from 'react';
import { api, formatBytes } from '../../api';
import type { Backup, Schedule, ScheduleAction, ScheduleRun, Server } from '../../types';
import { ConfirmModal, Modal } from '../ui';
import { Archive, CalendarClock, Download, Edit3, History, Loader2, Lock, Play, Plus, RotateCcw, Trash2, Unlock } from 'lucide-react';

export function BackupsTab({ server, notify }: { server: Server; notify: (msg: string, isError?: boolean) => void }) {
  const [backups, setBackups] = useState<Backup[]>([]);
  const [loading, setLoading] = useState(true);
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [notes, setNotes] = useState('');
  const [busy, setBusy] = useState(false);
  const [restoreTarget, setRestoreTarget] = useState<Backup | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Backup | null>(null);
  const [error, setError] = useState('');
  const [createError, setCreateError] = useState('');

  const load = () => {
    setLoading(true);
    api
      .listBackups(server.id)
      .then(setBackups)
      .catch((e) => setError(e.message))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    load();
  }, [server.id]);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setCreateError('');
    try {
      const created = await api.createBackup(server.id, name || `Backup ${new Date().toLocaleDateString()}`, notes);
      setCreateOpen(false);
      setName('');
      setNotes('');
      if (created.warning) {
        setError(created.warning);
        notify(created.warning, true);
      } else {
        notify('Backup created');
      }
      load();
    } catch (err: unknown) {
      setCreateError(err instanceof Error && err.message ? err.message : 'Failed to create backup');
    } finally {
      setBusy(false);
    }
  };

  const handleToggleLock = async (b: Backup) => {
    try {
      await api.lockBackup(server.id, b.id, !b.locked);
      load();
    } catch (err: any) {
      setError(err.message);
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2.5">
          <h3 className="text-sm font-semibold text-white">Backups</h3>
          {server.max_backups ? (
            <span className="text-[11px] px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-neutral-400">
              Max {server.max_backups}
            </span>
          ) : null}
        </div>
        <button
          type="button"
          onClick={() => {
            setCreateError('');
            setCreateOpen(true);
          }}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
        >
          <Plus className="w-3.5 h-3.5" /> New Backup
        </button>
      </div>

      {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}

      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl divide-y divide-white/[0.06]">
        {loading ? (
          <div className="p-8 text-center text-xs text-neutral-400">Loading...</div>
        ) : backups.length === 0 ? (
          <div className="p-10 text-center text-xs text-neutral-500">No backups yet.</div>
        ) : (
          backups.map((b) => (
            <div key={b.id} className="p-4 flex flex-wrap items-center justify-between gap-4">
              <div className="flex items-start gap-3 min-w-0 flex-1">
                <div className="p-2 rounded-xl bg-[#222226] border border-white/[0.08] text-neutral-300 shrink-0">
                  <Archive className="w-4 h-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium text-white flex flex-wrap items-center gap-2">
                    <span className="break-words">{b.name}</span>
                    <span
                      className={`text-[10px] px-1.5 py-0.5 rounded border uppercase ${
                        b.status === 'ready'
                          ? 'bg-[#222226] text-neutral-300 border-white/[0.08]'
                          : b.status === 'failed'
                            ? 'bg-red-500/10 text-red-300 border-red-500/30'
                            : 'bg-blue-500/10 text-blue-300 border-blue-500/30'
                      }`}
                    >
                      {b.status}
                    </span>
                    {b.storage && (
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-[#222226] text-neutral-300 border border-white/[0.08] uppercase">
                        {b.storage === 'both' ? 'Local + S3' : b.storage}
                      </span>
                    )}
                    {b.locked && (
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-blue-500/15 text-blue-400 border border-blue-500/30">
                        Locked
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-neutral-400 mt-0.5">
                    {formatBytes(b.size_bytes)} · {new Date(b.created_at).toLocaleString()}
                    {b.sha256 ? <span className="font-mono text-neutral-500 ml-2">{b.sha256.slice(0, 12)}</span> : null}
                  </div>
                  {b.notes && <div className="text-xs text-neutral-500 mt-0.5">{b.notes}</div>}
                </div>
              </div>

              <div className="flex items-center gap-1.5 text-xs">
                {b.status === 'ready' && (
                  <button
                    type="button"
                    onClick={() => setRestoreTarget(b)}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200"
                  >
                    <RotateCcw className="w-3.5 h-3.5" /> Restore
                  </button>
                )}
                {b.status === 'ready' && (
                  <a
                    href={`/api/servers/${server.id}/backups/${b.id}/download`}
                    className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                    title="Download"
                  >
                    <Download className="w-3.5 h-3.5" />
                  </a>
                )}
                <button
                  type="button"
                  onClick={() => handleToggleLock(b)}
                  className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                  title={b.locked ? 'Unlock' : 'Lock'}
                >
                  {b.locked ? <Lock className="w-3.5 h-3.5 text-blue-400" /> : <Unlock className="w-3.5 h-3.5" />}
                </button>
                <button
                  type="button"
                  disabled={b.locked}
                  onClick={() => setDeleteTarget(b)}
                  className="p-2 rounded-lg bg-[#222226] hover:bg-red-500/20 disabled:opacity-30 border border-white/[0.08] text-neutral-400 hover:text-red-300"
                  title="Delete"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          ))
        )}
      </div>

      <Modal open={createOpen} onClose={() => setCreateOpen(false)} title="New Backup" maxWidth="max-w-md">
        <form onSubmit={handleCreate} className="space-y-4">
          {createError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{createError}</div>
          )}
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Name</label>
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Snapshot"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Notes</label>
            <input
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="Optional"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div className="flex justify-end">
            <button
              type="submit"
              disabled={busy}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              {busy && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
              Create
            </button>
          </div>
        </form>
      </Modal>

      <ConfirmModal
        open={restoreTarget !== null}
        onClose={() => setRestoreTarget(null)}
        title="Restore Backup"
        message={`Restore "${restoreTarget?.name}"? The server will stop and current files will be replaced.`}
        confirmLabel="Restore"
        onConfirm={async () => {
          if (!restoreTarget) return;
          await api.restoreBackup(server.id, restoreTarget.id);
          notify('Backup restored');
        }}
      />

      <ConfirmModal
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title="Delete Backup"
        message={`Delete "${deleteTarget?.name}"? This cannot be undone.`}
        confirmLabel="Delete"
        danger
        onConfirm={async () => {
          if (!deleteTarget) return;
          await api.deleteBackup(server.id, deleteTarget.id);
          notify('Backup deleted');
          load();
        }}
      />
    </div>
  );
}

const CRON_PRESETS = [
  { label: 'Every 6h', expr: '0 */6 * * *' },
  { label: 'Daily 04:00', expr: '0 4 * * *' },
  { label: 'Weekly', expr: '0 4 * * 0' },
  { label: 'Hourly', expr: '0 * * * *' },
];

export function SchedulesTab({ server, notify }: { server: Server; notify: (msg: string, isError?: boolean) => void }) {
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [loading, setLoading] = useState(true);
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [cronExpr, setCronExpr] = useState('0 4 * * *');
  const [actions, setActions] = useState<ScheduleAction[]>([
    { type: 'command', payload: 'say Server backup & restart in 10s', delay_seconds: 0 },
    { type: 'backup', payload: '', delay_seconds: 10 },
    { type: 'restart', payload: '', delay_seconds: 0 },
  ]);
  const [runsOpenFor, setRunsOpenFor] = useState<string | null>(null);
  const [runs, setRuns] = useState<ScheduleRun[]>([]);
  const [deleteId, setDeleteId] = useState<string | null>(null);
  const [error, setError] = useState('');
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  const load = () => {
    setLoading(true);
    api
      .listSchedules(server.id)
      .then(setSchedules)
      .catch((e) => setError(e.message))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    load();
  }, [server.id]);

  const openCreate = () => {
    setEditingId(null);
    setName('');
    setCronExpr('0 4 * * *');
    setActions([
      { type: 'command', payload: 'say Server backup & restart in 10s', delay_seconds: 0 },
      { type: 'backup', payload: '', delay_seconds: 10 },
      { type: 'restart', payload: '', delay_seconds: 0 },
    ]);
    setModalOpen(true);
  };

  const openEdit = (sc: Schedule) => {
    setEditingId(sc.id);
    setName(sc.name);
    setCronExpr(sc.cron_expr);
    setActions(sc.actions.length > 0 ? sc.actions : [{ type: 'command', payload: '', delay_seconds: 0 }]);
    setModalOpen(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (saving) return;
    setSaving(true);
    setFormError('');
    try {
      if (editingId) {
        await api.updateSchedule(server.id, editingId, {
          name: name.trim() || 'Schedule',
          cron_expr: cronExpr.trim(),
          actions,
        });
        notify('Schedule updated');
      } else {
        await api.createSchedule(server.id, {
          name: name.trim() || 'Schedule',
          cron_expr: cronExpr.trim(),
          actions,
          enabled: true,
        });
        notify('Schedule created');
      }
      setModalOpen(false);
      load();
    } catch (err: unknown) {
      setFormError(err instanceof Error && err.message ? err.message : 'Failed to save schedule');
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (sc: Schedule) => {
    try {
      await api.updateSchedule(server.id, sc.id, { enabled: !sc.enabled });
      load();
    } catch (err: any) {
      setError(err.message);
    }
  };

  const runNow = async (sc: Schedule) => {
    try {
      const run = await api.runSchedule(server.id, sc.id);
      notify(`"${sc.name}" — ${run.status}`, run.status === 'failed');
      load();
      viewRuns(sc.id);
    } catch (err: any) {
      setError(err.message);
    }
  };

  const viewRuns = async (sid: string) => {
    setRunsOpenFor(sid);
    try {
      const list = await api.listScheduleRuns(server.id, sid);
      setRuns(list);
    } catch {
      setRuns([]);
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold text-white">Schedules</h3>
        <button
          type="button"
          onClick={openCreate}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
        >
          <Plus className="w-3.5 h-3.5" /> New Schedule
        </button>
      </div>

      {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}

      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl divide-y divide-white/[0.06]">
        {loading ? (
          <div className="p-8 text-center text-xs text-neutral-400">Loading...</div>
        ) : schedules.length === 0 ? (
          <div className="p-10 text-center text-xs text-neutral-500">No schedules yet.</div>
        ) : (
          schedules.map((sc) => (
            <div key={sc.id} className="p-4 flex flex-wrap items-center justify-between gap-4">
              <div className="flex items-start gap-3 min-w-0 flex-1">
                <div className="p-2 rounded-xl bg-[#222226] border border-white/[0.08] text-neutral-300 shrink-0">
                  <CalendarClock className="w-4 h-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium text-white flex flex-wrap items-center gap-2">
                    <span className="break-words">{sc.name}</span>
                    <code className="text-[11px] font-mono px-2 py-0.5 rounded bg-[#222226] text-neutral-300 border border-white/[0.06]">
                      {sc.cron_expr}
                    </code>
                  </div>
                  <div className="text-xs text-neutral-400 mt-1 flex flex-wrap gap-1.5">
                    {sc.actions.map((a, idx) => (
                      <span key={idx} className="px-2 py-0.5 rounded bg-[#222226] text-[11px] text-neutral-300">
                        {a.delay_seconds > 0 ? `wait ${a.delay_seconds}s → ` : ''}
                        {a.type}
                        {a.payload ? `: ${a.payload}` : ''}
                      </span>
                    ))}
                  </div>
                </div>
              </div>

              <div className="flex items-center gap-2 text-xs">
                <label className="flex items-center gap-1.5 mr-2 cursor-pointer text-neutral-300">
                  <input type="checkbox" checked={sc.enabled} onChange={() => toggleEnabled(sc)} className="accent-blue-500" />
                  Active
                </label>
                <button
                  type="button"
                  onClick={() => runNow(sc)}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-white"
                >
                  <Play className="w-3.5 h-3.5" /> Run
                </button>
                <button
                  type="button"
                  onClick={() => openEdit(sc)}
                  className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                  title="Edit"
                >
                  <Edit3 className="w-3.5 h-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => viewRuns(sc.id)}
                  className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
                  title="History"
                >
                  <History className="w-3.5 h-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setDeleteId(sc.id)}
                  className="p-2 rounded-lg bg-[#222226] hover:bg-red-500/20 border border-white/[0.08] text-neutral-400 hover:text-red-300"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          ))
        )}
      </div>

      <Modal open={modalOpen} onClose={() => setModalOpen(false)} title={editingId ? 'Edit Schedule' : 'New Schedule'} maxWidth="max-w-xl">
        {formError && (
          <div className="mb-4 p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{formError}</div>
        )}
        <form onSubmit={handleSave} className="space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1">Name</label>
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Nightly Restart"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1">Cron (UTC)</label>
              <input
                required
                value={cronExpr}
                onChange={(e) => setCronExpr(e.target.value)}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 font-mono text-sm text-white focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div className="flex flex-wrap gap-1.5">
            {CRON_PRESETS.map((p) => (
              <button
                key={p.expr}
                type="button"
                onClick={() => setCronExpr(p.expr)}
                className={`px-2.5 py-1 rounded-lg border text-[11px] ${
                  cronExpr === p.expr
                    ? 'bg-blue-500/15 border-blue-500 text-blue-400'
                    : 'bg-[#222226] border-white/[0.08] text-neutral-300'
                }`}
              >
                {p.label}
              </button>
            ))}
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <label className="text-xs font-medium text-neutral-300">Actions</label>
              <button
                type="button"
                onClick={() => setActions((p) => [...p, { type: 'command', payload: '', delay_seconds: 0 }])}
                className="text-xs text-blue-400 hover:underline"
              >
                + Add Step
              </button>
            </div>
            {actions.map((act, idx) => (
              <div key={idx} className="grid grid-cols-12 gap-2 items-center bg-[#222226] p-2.5 rounded-xl border border-white/[0.06]">
                <select
                  value={act.type}
                  onChange={(e) =>
                    setActions((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, type: e.target.value as ScheduleAction['type'] } : x)),
                    )
                  }
                  className="col-span-6 sm:col-span-3 bg-[#111113] border border-white/[0.1] rounded-lg px-2 py-1.5 text-xs text-white focus:outline-none focus:border-blue-500"
                >
                  <option value="command">Command</option>
                  <option value="backup">Backup</option>
                  <option value="restart">Restart</option>
                  <option value="start">Start</option>
                  <option value="stop">Stop</option>
                  <option value="update">Update</option>
                </select>
                <input
                  type="number"
                  min={0}
                  value={act.delay_seconds}
                  onChange={(e) =>
                    setActions((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, delay_seconds: parseInt(e.target.value || '0', 10) } : x)),
                    )
                  }
                  title="Delay (s)"
                  className="col-span-4 sm:col-span-3 sm:order-3 bg-[#111113] border border-white/[0.1] rounded-lg px-2 py-1.5 text-xs text-white focus:outline-none focus:border-blue-500"
                />
                <button
                  type="button"
                  onClick={() => setActions((prev) => prev.filter((_, i) => i !== idx))}
                  className="col-span-2 sm:col-span-1 sm:order-4 text-neutral-500 hover:text-red-400 text-center"
                >
                  ✕
                </button>
                <input
                  value={act.payload}
                  disabled={act.type !== 'command'}
                  onChange={(e) =>
                    setActions((prev) => prev.map((x, i) => (i === idx ? { ...x, payload: e.target.value } : x)))
                  }
                  placeholder={act.type === 'command' ? 'say Restarting...' : '—'}
                  className="col-span-12 sm:col-span-5 sm:order-2 bg-[#111113] border border-white/[0.1] rounded-lg px-2.5 py-1.5 text-xs text-white disabled:opacity-40 focus:outline-none focus:border-blue-500"
                />
              </div>
            ))}
          </div>

          <div className="flex justify-end pt-2">
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-60 text-neutral-950 font-semibold text-xs"
            >
              {saving && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
              Save
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={runsOpenFor !== null} onClose={() => setRunsOpenFor(null)} title="Run History" maxWidth="max-w-lg">
        {runs.length === 0 ? (
          <div className="text-xs text-neutral-400 py-4 text-center">No runs recorded.</div>
        ) : (
          <div className="space-y-2.5">
            {runs.map((r) => (
              <div key={r.id} className="p-3 rounded-xl bg-[#222226] border border-white/[0.08] text-xs">
                <div className="flex items-center justify-between">
                  <span className={`font-semibold ${r.status === 'failed' ? 'text-red-400' : r.status === 'skipped' ? 'text-amber-300' : 'text-white'}`}>
                    {r.status.toUpperCase()}
                  </span>
                  <span className="text-neutral-400">{new Date(r.started_at).toLocaleString()}</span>
                </div>
                {r.output && <pre className="mt-2 font-mono text-[11px] text-neutral-300 whitespace-pre-wrap">{r.output}</pre>}
              </div>
            ))}
          </div>
        )}
      </Modal>

      <ConfirmModal
        open={deleteId !== null}
        onClose={() => setDeleteId(null)}
        title="Delete Schedule"
        message="Delete this schedule?"
        confirmLabel="Delete"
        danger
        onConfirm={async () => {
          if (!deleteId) return;
          await api.deleteSchedule(server.id, deleteId);
          notify('Schedule deleted');
          load();
        }}
      />
    </div>
  );
}
