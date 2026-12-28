import React, { useEffect, useRef, useState } from 'react';
import QRCode from 'qrcode';
import { api, formatBytes, requestErrorMessage } from '../api';
import { copyText } from '../utils/clipboard';
import { appendUniqueById } from '../utils/lists';
import type { APIKey, AuditLog, BackupStorageConfig, SelfUpdateInfo, SSHKey, SystemInfo, User } from '../types';
import { ConfirmModal, Modal } from '../components/ui';
import {
  ArrowUpCircle,
  Check,
  Cloud,
  Copy,
  Edit3,
  ExternalLink,
  Key,
  KeyRound,
  Loader2,
  Plus,
  RefreshCw,
  Shield,
  ShieldCheck,
  Terminal,
  Trash2,
  User as UserIcon,
} from 'lucide-react';

export function UsersPage({ currentUser, notify }: { currentUser: User; notify: (msg: string, isError?: boolean) => void }) {
  const [users, setUsers] = useState<User[]>([]);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<User | null>(null);
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<'user' | 'admin'>('user');
  const [deleteTarget, setDeleteTarget] = useState<User | null>(null);
  const [error, setError] = useState('');
  const [formError, setFormError] = useState('');

  const load = () => {
    api
      .listUsers()
      .then(setUsers)
      .catch((e) => setError(e.message));
  };

  useEffect(() => {
    load();
  }, []);

  const openCreate = () => {
    setEditing(null);
    setUsername('');
    setEmail('');
    setPassword('');
    setRole('user');
    setFormError('');
    setModalOpen(true);
  };

  const openEdit = (u: User) => {
    setEditing(u);
    setUsername(u.username);
    setEmail(u.email);
    setPassword('');
    setRole(u.role);
    setFormError('');
    setModalOpen(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError('');
    try {
      if (editing) {
        await api.updateUser(editing.id, {
          username,
          email,
          role,
          ...(password ? { password } : {}),
        });
        notify('User updated');
      } else {
        await api.createUser({ username, email, password, role });
        notify('User created');
      }
      setModalOpen(false);
      load();
    } catch (err: unknown) {
      setFormError(err instanceof Error && err.message ? err.message : 'Failed to save user');
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between">
        <h1 className="text-xl font-semibold text-white">Users</h1>
        <button
          type="button"
          onClick={openCreate}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
        >
          <Plus className="w-4 h-4" /> New User
        </button>
      </div>

      {error && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{error}</div>}

      <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl divide-y divide-white/[0.06]">
        {users.map((u) => (
          <div key={u.id} className="p-4 flex flex-wrap sm:flex-nowrap items-center justify-between gap-4">
            <div className="flex items-center gap-3 min-w-0 flex-1">
              <div className="p-2.5 rounded-xl bg-[#222226] border border-white/[0.08] text-neutral-300 shrink-0">
                {u.role === 'admin' ? <Shield className="w-4 h-4" /> : <UserIcon className="w-4 h-4" />}
              </div>
              <div className="min-w-0">
                <div className="text-sm font-semibold text-white flex flex-wrap items-center gap-2">
                  <span className="truncate">{u.username}</span>
                  <span className="text-[10px] px-2 py-0.5 rounded uppercase font-semibold bg-[#222226] text-neutral-300 border border-white/[0.08]">
                    {u.role}
                  </span>
                </div>
                <div className="text-xs text-neutral-400 truncate">{u.email}</div>
              </div>
            </div>

            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={() => openEdit(u)}
                title="Edit"
                className="p-2 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-300"
              >
                <Edit3 className="w-4 h-4" />
              </button>
              {u.id !== currentUser.id && (
                <button
                  type="button"
                  onClick={() => setDeleteTarget(u)}
                  title="Delete"
                  className="p-2 rounded-lg bg-[#222226] hover:bg-red-500/20 border border-white/[0.08] text-neutral-400 hover:text-red-300"
                >
                  <Trash2 className="w-4 h-4" />
                </button>
              )}
            </div>
          </div>
        ))}
      </div>

      <Modal open={modalOpen} onClose={() => setModalOpen(false)} title={editing ? 'Edit User' : 'New User'} maxWidth="max-w-md">
        <form onSubmit={handleSave} className="space-y-4">
          {formError && <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{formError}</div>}
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Username</label>
            <input
              required
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Email</label>
            <input
              required
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">
              {editing ? 'New Password (optional)' : 'Password (min 8 chars)'}
            </label>
            <input
              required={!editing}
              minLength={editing && !password ? undefined : 8}
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={editing ? 'Leave blank to keep current' : ''}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Role</label>
            <select
              value={role}
              onChange={(e) => setRole(e.target.value as 'user' | 'admin')}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
            >
              <option value="user">User</option>
              <option value="admin">Admin</option>
            </select>
          </div>
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              {editing ? 'Save' : 'Create'}
            </button>
          </div>
        </form>
      </Modal>

      <ConfirmModal
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title="Delete User"
        message={`Delete "${deleteTarget?.username}"?`}
        confirmLabel="Delete"
        danger
        onConfirm={async () => {
          if (!deleteTarget) return;
          await api.deleteUser(deleteTarget.id);
          notify('User deleted');
          load();
        }}
      />
    </div>
  );
}

function SecurityOverview() {
  const [data, setData] = useState<Awaited<ReturnType<typeof api.securityOverview>> | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        if (document.hidden) return;
        const result = await api.securityOverview();
        if (!cancelled) { setData(result); setFailed(false); }
      } catch {
        if (!cancelled) setFailed(true);
      } finally {
        if (!cancelled) timer = setTimeout(refresh, 30000);
      }
    };
    void refresh();
    return () => { cancelled = true; clearTimeout(timer); };
  }, []);
  const rows = data ? [
    ['Docker connection', data.local_socket ? 'Local socket' : 'Network'],
    ['Local socket required', data.local_required ? 'Yes' : 'No'],
    ['Separate public listener', data.public_listener ? 'Enabled' : 'Off'],
    ['Failed sign-ins · 15 min', data.failed],
    ['Sessions seen · 5 min', data.sessions],
    ['Connected consoles', data.consoles],
    ['API key requests', data.api_calls],
    ['SFTP connections', data.sftp_active == null ? 'Off' : `${data.sftp_active} active · ${data.sftp_total} total`],
    ['Account and access changes · 24 h', data.access_changes ?? 'Unavailable'],
    ['Last binary checksum', data.checksum],
  ] : [];
  return (
    <section className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6">
      <h3 className="text-sm font-semibold text-white">Security overview</h3>
      <p className="mt-1 mb-4 text-xs text-neutral-400">Activity counts start at panel startup unless a time window is shown. Up to 4,096 recent sessions are counted.</p>
      {failed ? <p role="alert">Security overview unavailable</p> : !data ? <p>Loading…</p> :
        <dl className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 text-xs">
          {rows.map(([label, value]) => (
            <div key={label} className="rounded-xl bg-[#222226] p-3">
              <dt className="text-neutral-400">{label}</dt>
              <dd className="mt-1 tabular-nums text-white">{value}</dd>
            </div>
          ))}
        </dl>}
    </section>
  );
}

export function SettingsPage({
  systemInfo,
  user,
  onUserUpdated,
  notify,
}: {
  systemInfo: SystemInfo | null;
  user: User;
  onUserUpdated?: (u: User) => void;
  notify: (msg: string, isError?: boolean) => void;
}) {
  const AUDIT_PAGE_SIZE = 50;
  const [curPw, setCurPw] = useState('');
  const [newPw, setNewPw] = useState('');
  const [err, setErr] = useState('');
  const [auditLogs, setAuditLogs] = useState<AuditLog[]>([]);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [loadingMoreLogs, setLoadingMoreLogs] = useState(false);
  const [hasMoreLogs, setHasMoreLogs] = useState(false);
  const [auditError, setAuditError] = useState('');
  const loadingMoreLogsRef = useRef(false);
  const healthPoll = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pollAlive = useRef(true);

  // 2FA state
  const [tfaSetupOpen, setTfaSetupOpen] = useState(false);
  const [tfaSecret, setTfaSecret] = useState('');
  const [tfaQrUrl, setTfaQrUrl] = useState('');
  const [tfaVerifyCode, setTfaVerifyCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [tfaDisableOpen, setTfaDisableOpen] = useState(false);
  const [tfaDisablePw, setTfaDisablePw] = useState('');
  const [tfaDisableCode, setTfaDisableCode] = useState('');

  // SSH keys state
  const [sshKeys, setSshKeys] = useState<SSHKey[]>([]);
  const [sshModalOpen, setSshModalOpen] = useState(false);
  const [sshName, setSshName] = useState('');
  const [sshPub, setSshPub] = useState('');

  // API keys state
  const [apiKeys, setApiKeys] = useState<APIKey[]>([]);
  const [apiModalOpen, setApiModalOpen] = useState(false);
  const [apiName, setApiName] = useState('');
  const [apiScopes, setApiScopes] = useState<string[]>(['read', 'write']);
  const [createdToken, setCreatedToken] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState(false);
  const [deleteSshTarget, setDeleteSshTarget] = useState<SSHKey | null>(null);
  const [deleteApiTarget, setDeleteApiTarget] = useState<APIKey | null>(null);

  // S3 Backup storage state (admin)
  const [s3Cfg, setS3Cfg] = useState<BackupStorageConfig>({
    enabled: false,
    endpoint: '',
    region: 'auto',
    bucket: '',
    prefix: 'outpost',
    access_key: '',
    secret_key: '',
    has_secret_key: false,
    keep_local: true,
  });
  const [s3Busy, setS3Busy] = useState(false);

  // Self-update state (admin)
  const [selfUpdate, setSelfUpdate] = useState<SelfUpdateInfo | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updateError, setUpdateError] = useState('');
  const [applyingUpdate, setApplyingUpdate] = useState(false);
  const [confirmApplyOpen, setConfirmApplyOpen] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState(false);

  const checkSelfUpdate = (force = false) => {
    if (user.role !== 'admin') return;
    setCheckingUpdate(true);
    setUpdateError('');
    api
      .checkSystemUpdate(force)
      .then((res) => setSelfUpdate(res))
      .catch((e: any) => setUpdateError(e.message || 'Failed to check for updates'))
      .finally(() => setCheckingUpdate(false));
  };

  const loadAuditLogs = () => {
    if (user.role !== 'admin') return;
    setLoadingLogs(true);
    setAuditError('');
    api
      .listAuditLogs(AUDIT_PAGE_SIZE, 0)
      .then((rows) => {
        setAuditLogs(rows || []);
        setHasMoreLogs((rows || []).length === AUDIT_PAGE_SIZE);
      })
      .catch((e: unknown) => {
        const message = requestErrorMessage(e, 'Failed to load audit logs');
        if (message) setAuditError(message);
      })
      .finally(() => setLoadingLogs(false));
  };

  const loadMoreAuditLogs = () => {
    if (user.role !== 'admin' || loadingMoreLogsRef.current || !hasMoreLogs) return;
    loadingMoreLogsRef.current = true;
    setLoadingMoreLogs(true);
    setAuditError('');
    const offset = auditLogs.length;
    api
      .listAuditLogs(AUDIT_PAGE_SIZE, offset)
      .then((rows) => {
        const next = rows || [];
        setAuditLogs((prev) => appendUniqueById(prev, next));
        setHasMoreLogs(next.length === AUDIT_PAGE_SIZE);
      })
      .catch((e: unknown) => {
        const message = requestErrorMessage(e, 'Failed to load more audit logs');
        if (message) setAuditError(message);
      })
      .finally(() => {
        loadingMoreLogsRef.current = false;
        setLoadingMoreLogs(false);
      });
  };

  const loadAccountSecurity = () => {
    api.listSSHKeys().then(setSshKeys).catch(() => {});
    api.listAPIKeys().then(setApiKeys).catch(() => {});
    if (user.role === 'admin') {
      api.getBackupStorage().then((cfg) => setS3Cfg({ ...cfg, secret_key: '' })).catch(() => {});
    }
  };

  useEffect(() => {
    loadAuditLogs();
    loadAccountSecurity();
    checkSelfUpdate(false);
  }, [user.role]);

  useEffect(() => {
    pollAlive.current = true;
    return () => {
      pollAlive.current = false;
      if (healthPoll.current) {
        clearTimeout(healthPoll.current);
        healthPoll.current = null;
      }
    };
  }, []);

  const handleApplySelfUpdate = async () => {
    setApplyingUpdate(true);
    setUpdateError('');
    try {
      const res = await api.applySystemUpdate();
      notify(`Updating Outpost to v${res.version}, restarting...`);
      const expected = res.version || '';
      const deadline = Date.now() + 45000;
      const sameVersion = (reported: string) => {
        const norm = (value: string) => value.trim().replace(/^v/i, '');
        return norm(expected) !== '' && norm(reported) === norm(expected);
      };
      const poll = async () => {
        if (!pollAlive.current) return;
        if (Date.now() > deadline) {
          setApplyingUpdate(false);
          setUpdateError('Timed out waiting for Outpost to restart. Refresh the page manually.');
          return;
        }
        try {
          const r = await fetch('/api/system/health', { cache: 'no-store', credentials: 'include' });
          if (!pollAlive.current) return;
          if (r.ok) {
            const body = (await r.json().catch(() => null)) as { version?: string } | null;
            const reported = typeof body?.version === 'string' ? body.version : '';
            if (sameVersion(reported)) {
              window.location.reload();
              return;
            }
          }
        } catch {
          // still restarting
        }
        if (!pollAlive.current) return;
        healthPoll.current = setTimeout(poll, 1500);
      };
      if (healthPoll.current) clearTimeout(healthPoll.current);
      healthPoll.current = setTimeout(poll, 1500);
    } catch (e: unknown) {
      setApplyingUpdate(false);
      const message = e instanceof Error && e.message ? e.message : 'Self-update failed';
      setUpdateError(message);
      throw e instanceof Error ? e : new Error(message);
    }
  };

  const start2FASetup = async () => {
    try {
      const res = await api.setup2FA();
      setTfaSecret(res.secret);
      const dataUrl = await QRCode.toDataURL(res.otpauth_url, {
        width: 180,
        margin: 1,
        color: { dark: '#111113', light: '#ffffff' },
      });
      setTfaQrUrl(dataUrl);
      setTfaVerifyCode('');
      setRecoveryCodes(null);
      setTfaSetupOpen(true);
    } catch (e: any) {
      notify(e.message, true);
    }
  };

  const confirm2FAEnable = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const res = await api.enable2FA(tfaVerifyCode);
      setRecoveryCodes(res.recovery_codes);
      onUserUpdated?.(res.user);
      notify('Two-factor authentication enabled');
    } catch (e: any) {
      notify(e.message, true);
    }
  };

  const confirm2FADisable = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const res = await api.disable2FA(tfaDisablePw, tfaDisableCode);
      onUserUpdated?.(res.user);
      setTfaDisableOpen(false);
      setTfaDisablePw('');
      setTfaDisableCode('');
      notify('Two-factor authentication disabled');
    } catch (e: any) {
      notify(e.message, true);
    }
  };

  const handleAddSSHKey = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.addSSHKey(sshName.trim(), sshPub.trim());
      setSshModalOpen(false);
      setSshName('');
      setSshPub('');
      notify('SSH key added');
      loadAccountSecurity();
    } catch (e: any) {
      notify(e.message, true);
    }
  };

  const handleCreateAPIKey = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const res = await api.createAPIKey(apiName.trim(), apiScopes);
      setCreatedToken(res.token);
      setApiName('');
      loadAccountSecurity();
    } catch (e: any) {
      notify(e.message, true);
    }
  };

  const handleSaveS3 = async (e: React.FormEvent) => {
    e.preventDefault();
    setS3Busy(true);
    try {
      const updated = await api.updateBackupStorage(s3Cfg);
      setS3Cfg({ ...updated, secret_key: '' });
      notify('Backup storage saved');
    } catch (e: any) {
      notify(e.message, true);
    } finally {
      setS3Busy(false);
    }
  };

  const handleTestS3 = async () => {
    setS3Busy(true);
    try {
      await api.testBackupStorage(s3Cfg);
      notify('S3 connection succeeded');
    } catch (e: any) {
      notify(e.message, true);
    } finally {
      setS3Busy(false);
    }
  };

  const submitPw = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');
    try {
      await api.changePassword(curPw, newPw);
      setCurPw('');
      setNewPw('');
      notify('Password updated');
    } catch (error: any) {
      setErr(error.message);
    }
  };

  const sysRows = systemInfo
    ? [
        { k: 'Version', v: `v${systemInfo.version}` },
        {
          k: 'SFTP',
          v: systemInfo.sftp_enabled ? `${systemInfo.sftp_host}:${systemInfo.sftp_port}` : 'Disabled',
        },
        ...(user.role === 'admin'
          ? [
              { k: 'Host', v: `${systemInfo.hostname || ''} (${systemInfo.os || ''}/${systemInfo.arch || ''})` },
              { k: 'CPUs', v: `${systemInfo.host_cpus || systemInfo.cpus || ''}` },
              {
                k: 'Memory',
                v: systemInfo.host_memory_bytes ? formatBytes(systemInfo.host_memory_bytes) : 'Unavailable',
              },
              { k: 'Audit writes since startup', v: systemInfo.audit_write_failures == null ? 'Unknown' :
                systemInfo.audit_write_failures ? `${systemInfo.audit_write_failures} failed · Check panel logs` : 'No failures' },
              { k: 'Docker Socket', v: systemInfo.docker_host || '' },
              {
                k: 'Docker Status',
                v: systemInfo.docker_connected ? `Connected (v${systemInfo.docker_version})` : 'Offline',
              },
              { k: 'Data Directory', v: systemInfo.data_dir || '' },
            ]
          : []),
      ]
    : [];

  return (
    <div className="space-y-6">
      <h1 className="text-xl font-semibold text-white">Settings</h1>

      {systemInfo && (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6">
          <h3 className="text-sm font-semibold text-white mb-4">System</h3>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 text-xs">
            {sysRows.map((row) => (
              <div key={row.k} className="bg-[#222226] border border-white/[0.06] rounded-xl p-3">
                <div className="text-neutral-400 text-[11px]">{row.k}</div>
                <div className="font-mono text-white mt-0.5 truncate" title={row.v}>
                  {row.v}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {user.role === 'admin' && (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <ArrowUpCircle className="w-4 h-4 text-neutral-300" />
              <h3 className="text-sm font-semibold text-white">Outpost Updates</h3>
              {selfUpdate && (
                <span className="text-[11px] font-mono px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-neutral-300 capitalize">
                  {selfUpdate.install_mode}
                </span>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={checkingUpdate || applyingUpdate}
                onClick={() => checkSelfUpdate(true)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-40 border border-white/[0.08] text-xs text-neutral-200"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${checkingUpdate ? 'animate-spin' : ''}`} />
                Check for Updates
              </button>
              {selfUpdate?.update_available && selfUpdate.can_auto_apply && (
                <button
                  type="button"
                  disabled={applyingUpdate}
                  onClick={() => setConfirmApplyOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-40 text-neutral-950 font-semibold text-xs"
                >
                  {applyingUpdate ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <ArrowUpCircle className="w-3.5 h-3.5" />}
                  {applyingUpdate ? 'Updating & Restarting...' : `Update & Restart (v${selfUpdate.latest_version})`}
                </button>
              )}
            </div>
          </div>

          {updateError && (
            <div className="p-3 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{updateError}</div>
          )}

          {selfUpdate && (
            <div className="space-y-3 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-3 bg-[#222226] border border-white/[0.06] rounded-xl p-3.5">
                <div className="space-y-0.5">
                  <div className="text-neutral-200 font-medium">
                    {selfUpdate.no_releases_yet ? (
                      <>Running v{selfUpdate.current_version} (no GitHub releases published yet)</>
                    ) : selfUpdate.update_available ? (
                      <>
                        Update available: <code className="font-mono text-blue-400">v{selfUpdate.latest_version}</code>{' '}
                        <span className="text-neutral-400">(currently v{selfUpdate.current_version})</span>
                      </>
                    ) : (
                      <>
                        Up to date <span className="text-neutral-400 font-mono">(v{selfUpdate.current_version})</span>
                      </>
                    )}
                  </div>
                  <div className="text-[11px] text-neutral-500">
                    Checked {new Date(selfUpdate.checked_at).toLocaleTimeString()}
                  </div>
                </div>
                {selfUpdate.release_url && (
                  <a
                    href={selfUpdate.release_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-[#18181b] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200 text-[11px]"
                  >
                    Release Notes <ExternalLink className="w-3 h-3" />
                  </a>
                )}
              </div>

              {selfUpdate.update_available && selfUpdate.release_notes && (
                <pre className="p-3.5 rounded-xl bg-[#111113] border border-white/[0.06] text-[11px] text-neutral-300 font-mono whitespace-pre-wrap max-h-44 overflow-y-auto">
                  {selfUpdate.release_notes}
                </pre>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 bg-[#111113] border border-white/[0.06] rounded-xl px-3.5 py-2.5">
                <div className="min-w-0">
                  <div className="text-[10px] uppercase text-neutral-500">
                    {selfUpdate.install_mode === 'docker'
                      ? 'Host Update Command (includes DB backup & auto-rollback)'
                      : selfUpdate.install_mode === 'binary'
                        ? 'CLI Update & Rollback Command'
                        : 'Update Command'}
                  </div>
                  <code className="font-mono text-xs text-neutral-200 break-all">{selfUpdate.update_command}</code>
                  {selfUpdate.install_mode !== 'manual' && (
                    <span className="block sm:inline text-[11px] text-neutral-500 sm:ml-3 mt-1 sm:mt-0">
                      Rollback: <code className="font-mono text-neutral-400">outpost-ctl rollback</code>
                    </span>
                  )}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    void (async () => {
                      try {
                        await copyText(selfUpdate.update_command);
                        setCopiedCmd(true);
                        setTimeout(() => setCopiedCmd(false), 1500);
                      } catch (e: unknown) {
                        setCopiedCmd(false);
                        notify(e instanceof Error ? e.message : 'Could not copy update command', true);
                      }
                    })();
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-[11px] text-neutral-300 shrink-0"
                >
                  {copiedCmd ? <Check className="w-3 h-3 text-white" /> : <Copy className="w-3 h-3" />}
                  Copy
                </button>
              </div>
            </div>
          )}

          <ConfirmModal
            open={confirmApplyOpen}
            onClose={() => setConfirmApplyOpen(false)}
            onConfirm={handleApplySelfUpdate}
            title="Update Gaksch Outpost"
            message={`Download v${selfUpdate?.latest_version || ''}, verify SHA-256, snapshot the SQLite database, and restart Outpost? Running game servers stay untouched in Docker.`}
            confirmLabel="Update & Restart"
          />
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <form onSubmit={submitPw} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex items-center gap-2 text-sm font-semibold text-white">
            <Key className="w-4 h-4 text-neutral-400" /> Password
          </div>
          {err && <div className="p-2.5 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">{err}</div>}
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Current Password</label>
            <input
              type="password"
              required
              value={curPw}
              onChange={(e) => setCurPw(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">New Password (min 8 chars)</label>
            <input
              type="password"
              required
              minLength={8}
              value={newPw}
              onChange={(e) => setNewPw(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
            Update Password
          </button>
        </form>

        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 flex flex-col justify-between gap-4">
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2 text-sm font-semibold text-white">
                <ShieldCheck className="w-4 h-4 text-neutral-400" /> Two-Factor Authentication
              </div>
              <span
                className={`text-[11px] px-2 py-0.5 rounded border ${
                  user.totp_enabled
                    ? 'bg-blue-500/15 text-blue-400 border-blue-500/30'
                    : 'bg-[#222226] text-neutral-400 border-white/[0.08]'
                }`}
              >
                {user.totp_enabled ? 'Enabled' : 'Disabled'}
              </span>
            </div>
            <p className="text-xs text-neutral-400">
              Protect your account with an authenticator app and one-time recovery codes.
            </p>
          </div>
          <div>
            {user.totp_enabled ? (
              <button
                type="button"
                onClick={() => setTfaDisableOpen(true)}
                className="px-4 py-2 rounded-xl bg-[#222226] hover:bg-red-500/20 border border-white/[0.08] text-xs font-semibold text-neutral-200 hover:text-red-300"
              >
                Disable 2FA
              </button>
            ) : (
              <button
                type="button"
                onClick={start2FASetup}
                className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
              >
                Enable 2FA
              </button>
            )}
          </div>
        </div>
      </div>

      {/* SSH Keys (SFTP) & Scoped API Keys */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl overflow-hidden">
          <div className="px-4 sm:px-6 py-4 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-sm font-semibold text-white">
              <Terminal className="w-4 h-4 text-neutral-400" /> SSH Keys (SFTP)
            </div>
            <button
              type="button"
              onClick={() => setSshModalOpen(true)}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              <Plus className="w-3.5 h-3.5" /> Add Key
            </button>
          </div>
          <div className="divide-y divide-white/[0.05]">
            {sshKeys.length === 0 ? (
              <div className="p-6 text-center text-xs text-neutral-500">No SSH keys added.</div>
            ) : (
              sshKeys.map((k) => (
                <div key={k.id} className="px-4 sm:px-6 py-3 flex items-center justify-between gap-3 text-xs">
                  <div className="min-w-0">
                    <div className="font-medium text-white truncate">{k.name}</div>
                    <div className="font-mono text-[11px] text-neutral-500 truncate">{k.fingerprint}</div>
                  </div>
                  <button
                    type="button"
                    onClick={() => setDeleteSshTarget(k)}
                    className="p-1.5 rounded-lg bg-[#222226] hover:bg-red-500/20 text-neutral-400 hover:text-red-300"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))
            )}
          </div>
        </div>

        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl overflow-hidden">
          <div className="px-4 sm:px-6 py-4 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-sm font-semibold text-white">
              <KeyRound className="w-4 h-4 text-neutral-400" /> API Keys
            </div>
            <button
              type="button"
              onClick={() => {
                setCreatedToken(null);
                setApiScopes(user.role === 'admin' ? ['read', 'write', 'admin'] : ['read', 'write']);
                setApiModalOpen(true);
              }}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
            >
              <Plus className="w-3.5 h-3.5" /> Create Key
            </button>
          </div>
          <div className="divide-y divide-white/[0.05]">
            {apiKeys.length === 0 ? (
              <div className="p-6 text-center text-xs text-neutral-500">No API keys created.</div>
            ) : (
              apiKeys.map((k) => (
                <div key={k.id} className="px-4 sm:px-6 py-3 flex items-center justify-between gap-3 text-xs">
                  <div className="min-w-0">
                    <div className="font-medium text-white flex items-center gap-2">
                      {k.name}
                      <span className="font-mono text-[10px] px-1.5 py-0.5 rounded bg-[#222226] text-neutral-400">
                        {k.key_prefix}...
                      </span>
                    </div>
                    <div className="text-[11px] text-neutral-500 mt-0.5">
                      Scopes: {k.scopes.join(', ')}
                      {k.last_used_at ? ` · Last used ${new Date(k.last_used_at).toLocaleDateString()}` : ''}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => setDeleteApiTarget(k)}
                    className="p-1.5 rounded-lg bg-[#222226] hover:bg-red-500/20 text-neutral-400 hover:text-red-300"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))
            )}
          </div>
        </div>
      </div>

      {user.role === 'admin' && <SecurityOverview />}

      {/* Admin Backup Storage (S3 / Cloudflare R2) */}
      {user.role === 'admin' && (
        <form onSubmit={handleSaveS3} className="bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2 text-sm font-semibold text-white">
              <Cloud className="w-4 h-4 text-neutral-400" /> Off-site Backups (S3 / Cloudflare R2)
            </div>
            <label className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
              <input
                type="checkbox"
                checked={s3Cfg.enabled}
                onChange={(e) => setS3Cfg((p) => ({ ...p, enabled: e.target.checked }))}
                className="accent-blue-500"
              />
              Enable S3 Uploads
            </label>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 text-xs">
            <div>
              <label className="block text-neutral-400 mb-1">Endpoint URL</label>
              <input
                value={s3Cfg.endpoint}
                onChange={(e) => setS3Cfg((p) => ({ ...p, endpoint: e.target.value }))}
                placeholder="https://<account>.r2.cloudflarestorage.com"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-neutral-400 mb-1">Region</label>
              <input
                value={s3Cfg.region}
                onChange={(e) => setS3Cfg((p) => ({ ...p, region: e.target.value }))}
                placeholder="auto"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-neutral-400 mb-1">Bucket</label>
              <input
                value={s3Cfg.bucket}
                onChange={(e) => setS3Cfg((p) => ({ ...p, bucket: e.target.value }))}
                placeholder="outpost-backups"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-neutral-400 mb-1">Key Prefix</label>
              <input
                value={s3Cfg.prefix}
                onChange={(e) => setS3Cfg((p) => ({ ...p, prefix: e.target.value }))}
                placeholder="outpost"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-neutral-400 mb-1">Access Key ID</label>
              <input
                value={s3Cfg.access_key}
                onChange={(e) => setS3Cfg((p) => ({ ...p, access_key: e.target.value }))}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div>
              <label className="block text-neutral-400 mb-1">Secret Access Key</label>
              <input
                type="password"
                value={s3Cfg.secret_key || ''}
                onChange={(e) => setS3Cfg((p) => ({ ...p, secret_key: e.target.value }))}
                placeholder={s3Cfg.has_secret_key ? '•••••••• (unchanged)' : 'Enter secret key'}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3 py-2 text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <label className="flex items-center gap-2 text-xs text-neutral-200 cursor-pointer">
              <input
                type="checkbox"
                checked={s3Cfg.keep_local}
                onChange={(e) => setS3Cfg((p) => ({ ...p, keep_local: e.target.checked }))}
                className="accent-blue-500"
              />
              Keep local backup archive copy
            </label>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={s3Busy}
                onClick={handleTestS3}
                className="px-3.5 py-2 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
              >
                Test Connection
              </button>
              <button
                type="submit"
                disabled={s3Busy}
                className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
              >
                Save Storage
              </button>
            </div>
          </div>
        </form>
      )}

      {user.role === 'admin' && (
        <div className="bg-[#18181b] border border-white/[0.08] rounded-2xl overflow-hidden">
          <div className="px-4 sm:px-6 py-4 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <h3 className="text-sm font-semibold text-white">Audit Log</h3>
              <span className="text-[11px] px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-neutral-400 tabular-nums">
                {auditLogs.length} shown
              </span>
            </div>
            <button
              type="button"
              onClick={loadAuditLogs}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-xs text-neutral-200"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingLogs ? 'animate-spin' : ''}`} /> Refresh
            </button>
          </div>
          {auditError && (
            <div className="px-4 sm:px-6 py-3 text-xs text-red-300 bg-red-500/10 border-b border-red-500/20">{auditError}</div>
          )}
          <div className="divide-y divide-white/[0.05] max-h-96 overflow-y-auto">
            {auditLogs.length === 0 ? (
              <div className="p-8 text-center text-xs text-neutral-500">
                {auditError ? 'Audit log could not be loaded.' : 'No events recorded.'}
              </div>
            ) : (
              auditLogs.map((log) => (
                <div key={log.id} className="px-4 sm:px-6 py-3 flex flex-wrap items-center justify-between gap-2 text-xs">
                  <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">
                    <span className="font-mono px-2 py-0.5 rounded bg-[#222226] border border-white/[0.08] text-blue-400">
                      {log.action}
                    </span>
                    <span className="font-medium text-white">{log.username || 'system'}</span>
                    {log.server_name && <span className="text-neutral-400">→ {log.server_name}</span>}
                    {log.details && <span className="text-neutral-400 font-mono break-all sm:truncate">{log.details}</span>}
                  </div>
                  <span className="text-neutral-500 tabular-nums shrink-0">
                    {new Date(log.created_at).toLocaleString()}
                  </span>
                </div>
              ))
            )}
          </div>
          {hasMoreLogs && (
            <div className="px-4 sm:px-6 py-3 border-t border-white/[0.06] bg-[#161618] flex justify-center">
              <button
                type="button"
                disabled={loadingMoreLogs}
                onClick={loadMoreAuditLogs}
                className="px-4 py-1.5 rounded-xl bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-45 border border-white/[0.08] text-xs text-neutral-200 transition"
              >
                {loadingMoreLogs ? 'Loading more...' : 'Load More Logs'}
              </button>
            </div>
          )}
        </div>
      )}

      {/* 2FA Setup Modal */}
      <Modal open={tfaSetupOpen} onClose={() => setTfaSetupOpen(false)} title="Enable Two-Factor Authentication" maxWidth="max-w-md">
        {recoveryCodes ? (
          <div className="space-y-4">
            <p className="text-xs text-neutral-300">
              Save these recovery codes securely. Each code can only be used once if you lose access to your authenticator.
            </p>
            <div className="grid grid-cols-2 gap-2 bg-[#111113] p-3.5 rounded-xl border border-white/[0.08] font-mono text-xs text-white">
              {recoveryCodes.map((c) => (
                <div key={c}>{c}</div>
              ))}
            </div>
            <div className="flex justify-between">
              <button
                type="button"
                onClick={() => {
                  void (async () => {
                    try {
                      await copyText(recoveryCodes.join('\n'));
                      notify('Recovery codes copied');
                    } catch (e: unknown) {
                      notify(e instanceof Error ? e.message : 'Could not copy recovery codes', true);
                    }
                  })();
                }}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl bg-[#222226] border border-white/[0.08] text-xs text-neutral-200"
              >
                <Copy className="w-3.5 h-3.5" /> Copy
              </button>
              <button
                type="button"
                onClick={() => setTfaSetupOpen(false)}
                className="px-4 py-2 rounded-xl bg-white text-neutral-950 font-semibold text-xs"
              >
                Done
              </button>
            </div>
          </div>
        ) : (
          <form onSubmit={confirm2FAEnable} className="space-y-4">
            <div className="flex justify-center bg-white p-3 rounded-xl w-fit mx-auto">
              {tfaQrUrl && <img src={tfaQrUrl} alt="TOTP QR" className="w-40 h-40" />}
            </div>
            <div className="bg-[#222226] rounded-xl p-2.5 border border-white/[0.08] text-center">
              <div className="text-[10px] text-neutral-400">Manual Secret</div>
              <div className="font-mono text-xs text-white select-all mt-0.5">{tfaSecret}</div>
            </div>
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1">6-Digit Code</label>
              <input
                autoFocus
                required
                value={tfaVerifyCode}
                onChange={(e) => setTfaVerifyCode(e.target.value)}
                placeholder="123456"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2.5 font-mono text-sm text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div className="flex justify-end">
              <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
                Verify & Enable
              </button>
            </div>
          </form>
        )}
      </Modal>

      {/* Disable 2FA Modal */}
      <Modal open={tfaDisableOpen} onClose={() => setTfaDisableOpen(false)} title="Disable 2FA" maxWidth="max-w-sm">
        <form onSubmit={confirm2FADisable} className="space-y-4">
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Current Password</label>
            <input
              type="password"
              required
              value={tfaDisablePw}
              onChange={(e) => setTfaDisablePw(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">2FA or Recovery Code</label>
            <input
              required
              value={tfaDisableCode}
              onChange={(e) => setTfaDisableCode(e.target.value)}
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 font-mono text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-red-600 hover:bg-red-500 text-white font-semibold text-xs">
              Disable 2FA
            </button>
          </div>
        </form>
      </Modal>

      {/* Add SSH Key Modal */}
      <Modal open={sshModalOpen} onClose={() => setSshModalOpen(false)} title="Add SSH Public Key" maxWidth="max-w-md">
        <form onSubmit={handleAddSSHKey} className="space-y-4">
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Label</label>
            <input
              autoFocus
              required
              value={sshName}
              onChange={(e) => setSshName(e.target.value)}
              placeholder="Laptop"
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1">Public Key</label>
            <textarea
              required
              rows={4}
              value={sshPub}
              onChange={(e) => setSshPub(e.target.value)}
              placeholder="ssh-ed25519 AAAA..."
              className="w-full bg-[#222226] border border-white/[0.1] rounded-xl p-3 font-mono text-xs text-white focus:outline-none focus:border-blue-500"
            />
          </div>
          <div className="flex justify-end">
            <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
              Add Key
            </button>
          </div>
        </form>
      </Modal>

      {/* Create API Key Modal */}
      <Modal open={apiModalOpen} onClose={() => setApiModalOpen(false)} title="Create API Key" maxWidth="max-w-md">
        {createdToken ? (
          <div className="space-y-4">
            <p className="text-xs text-neutral-300">Copy this key now. It will not be shown again.</p>
            <p className="text-xs text-neutral-500">
              To connect an AI agent over MCP, point it at{' '}
              <span className="font-mono text-neutral-300">{`${window.location.origin}/api/mcp`}</span> and send this key as a
              bearer token.
            </p>
            <div className="flex items-center gap-2 bg-[#111113] border border-white/[0.08] rounded-xl px-3 py-2.5 font-mono text-xs text-white">
              <span className="truncate flex-1 select-all">{createdToken}</span>
              <button
                type="button"
                onClick={() => {
                  void (async () => {
                    try {
                      await copyText(createdToken);
                      setCopiedKey(true);
                      setTimeout(() => setCopiedKey(false), 1500);
                    } catch (e: unknown) {
                      setCopiedKey(false);
                      notify(e instanceof Error ? e.message : 'Could not copy API key', true);
                    }
                  })();
                }}
                className="p-1.5 rounded-lg bg-[#222226] text-neutral-300"
              >
                {copiedKey ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
              </button>
            </div>
            <div className="flex justify-end">
              <button
                type="button"
                onClick={() => setApiModalOpen(false)}
                className="px-4 py-2 rounded-xl bg-white text-neutral-950 font-semibold text-xs"
              >
                Done
              </button>
            </div>
          </div>
        ) : (
          <form onSubmit={handleCreateAPIKey} className="space-y-4">
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1">Key Name</label>
              <input
                autoFocus
                required
                value={apiName}
                onChange={(e) => setApiName(e.target.value)}
                placeholder="Discord Bot"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-sm text-white focus:outline-none focus:border-blue-500"
              />
            </div>
            <div className="space-y-2">
              <label className="block text-xs font-medium text-neutral-300">Scopes</label>
              <div className="flex flex-wrap gap-2 text-xs">
                {['read', 'write', ...(user.role === 'admin' ? ['admin'] : [])].map((sc) => (
                  <label key={sc} className="flex items-center gap-2 px-3 py-2 rounded-xl bg-[#222226] cursor-pointer text-neutral-200">
                    <input
                      type="checkbox"
                      checked={apiScopes.includes(sc)}
                      onChange={(e) =>
                        setApiScopes((prev) =>
                          e.target.checked ? [...prev, sc] : prev.filter((x) => x !== sc),
                        )
                      }
                      className="accent-blue-500"
                    />
                    <span className="capitalize">{sc}</span>
                  </label>
                ))}
              </div>
            </div>
            <div className="flex justify-end">
              <button type="submit" className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs">
                Create Key
              </button>
            </div>
          </form>
        )}
      </Modal>

      <ConfirmModal
        open={deleteSshTarget !== null}
        onClose={() => setDeleteSshTarget(null)}
        title="Remove SSH Key"
        message={`Remove SSH key "${deleteSshTarget?.name}"?`}
        confirmLabel="Remove"
        danger
        onConfirm={async () => {
          if (!deleteSshTarget) return;
          try {
            await api.deleteSSHKey(deleteSshTarget.id);
            notify('SSH key removed');
            loadAccountSecurity();
          } catch (e: any) {
            notify(e.message || 'Failed to remove SSH key', true);
          }
        }}
      />

      <ConfirmModal
        open={deleteApiTarget !== null}
        onClose={() => setDeleteApiTarget(null)}
        title="Revoke API Key"
        message={`Revoke API key "${deleteApiTarget?.name}"? Applications using it will immediately lose access.`}
        confirmLabel="Revoke"
        danger
        onConfirm={async () => {
          if (!deleteApiTarget) return;
          try {
            await api.deleteAPIKey(deleteApiTarget.id);
            notify('API key revoked');
            loadAccountSecurity();
          } catch (e: any) {
            notify(e.message || 'Failed to revoke API key', true);
          }
        }}
      />
    </div>
  );
}
