import React, { useState } from 'react';
import { api } from '../api';
import type { User } from '../types';
import { OutpostLogo } from '../components/ui';
import { ArrowRight, Lock, Mail, User as UserIcon } from 'lucide-react';

export function SetupPage({ onAuthenticated }: { onAuthenticated: (user: User) => void }) {
  const [username, setUsername] = useState('admin');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      const res = await api.setup({ username, email, password });
      onAuthenticated(res.user);
    } catch (err: any) {
      setError(err.message || 'Setup failed');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center p-4 sm:p-6 bg-[#111113]">
      <div className="w-full max-w-md bg-[#18181b] border border-white/[0.08] rounded-2xl p-6 sm:p-8 shadow-2xl motion-pop-in">
        <div className="flex items-center gap-3 mb-6">
          <OutpostLogo className="w-9 h-9" />
          <div>
            <h1 className="text-base font-semibold tracking-tight text-white">Gaksch Outpost</h1>
            <p className="text-xs text-neutral-400">Create Admin Account</p>
          </div>
        </div>

        {error && (
          <div className="mb-4 px-3.5 py-2.5 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">
            {error}
          </div>
        )}

        <form onSubmit={submit} className="space-y-4">
          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Username</label>
            <div className="relative">
              <UserIcon className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
              <input
                required
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 text-sm text-white focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Email</label>
            <div className="relative">
              <Mail className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
              <input
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="admin@example.test"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-neutral-300 mb-1.5">Password</label>
            <div className="relative">
              <Lock className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
              <input
                type="password"
                required
                minLength={8}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Min 8 characters"
                className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
              />
            </div>
          </div>

          <button
            type="submit"
            disabled={loading}
            className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-sm transition"
          >
            {loading ? 'Creating...' : 'Create Account'}
            <ArrowRight className="w-4 h-4" />
          </button>
        </form>
      </div>
    </div>
  );
}

export function LoginPage({ onAuthenticated }: { onAuthenticated: (user: User) => void }) {
  const [login, setLogin] = useState('');
  const [password, setPassword] = useState('');
  const [needs2FA, setNeeds2FA] = useState(false);
  const [totpCode, setTotpCode] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      const res = await api.login({
        login,
        password,
        ...(needs2FA ? { totp_code: totpCode } : {}),
      });
      if (res.requires_2fa) {
        setNeeds2FA(true);
        return;
      }
      if (res.user) {
        onAuthenticated(res.user);
      }
    } catch (err: any) {
      setError(err.message || 'Invalid credentials');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center p-4 sm:p-6 bg-[#111113]">
      <div className="w-full max-w-md bg-[#18181b] border border-white/[0.08] rounded-2xl p-6 sm:p-8 shadow-2xl motion-pop-in">
        <div className="flex items-center gap-3 mb-7">
          <OutpostLogo className="w-9 h-9" />
          <div>
            <h1 className="text-base font-semibold tracking-tight text-white">Gaksch Outpost</h1>
            <p className="text-xs text-neutral-400">{needs2FA ? 'Two-factor authentication' : 'Sign in'}</p>
          </div>
        </div>

        {error && (
          <div className="mb-4 px-3.5 py-2.5 rounded-xl bg-red-500/10 border border-red-500/25 text-red-300 text-xs">
            {error}
          </div>
        )}

        <form onSubmit={submit} className="space-y-4">
          {!needs2FA ? (
            <>
              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Username or Email</label>
                <div className="relative">
                  <UserIcon className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
                  <input
                    required
                    value={login}
                    onChange={(e) => setLogin(e.target.value)}
                    placeholder="admin"
                    className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                  />
                </div>
              </div>

              <div>
                <label className="block text-xs font-medium text-neutral-300 mb-1.5">Password</label>
                <div className="relative">
                  <Lock className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
                  <input
                    type="password"
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                  />
                </div>
              </div>
            </>
          ) : (
            <div>
              <label className="block text-xs font-medium text-neutral-300 mb-1.5">
                Authenticator or Recovery Code
              </label>
              <div className="relative">
                <Lock className="w-4 h-4 text-neutral-500 absolute left-3.5 top-3" />
                <input
                  autoFocus
                  required
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  placeholder="123456 or ABCD-EFGH"
                  className="w-full bg-[#222226] border border-white/[0.1] rounded-xl pl-10 pr-3.5 py-2.5 font-mono text-sm text-white placeholder:text-neutral-500 focus:outline-none focus:border-blue-500"
                />
              </div>
              <button
                type="button"
                onClick={() => {
                  setNeeds2FA(false);
                  setTotpCode('');
                  setError('');
                }}
                className="mt-2 text-xs text-neutral-400 hover:text-white"
              >
                ← Back
              </button>
            </div>
          )}

          <button
            type="submit"
            disabled={loading}
            className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-white hover:bg-neutral-200 disabled:opacity-50 text-neutral-950 font-semibold text-sm transition"
          >
            {loading ? 'Signing in...' : needs2FA ? 'Verify' : 'Sign In'}
            <ArrowRight className="w-4 h-4" />
          </button>
        </form>
      </div>
    </div>
  );
}
