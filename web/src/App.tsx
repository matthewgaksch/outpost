import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError, setUnauthorizedHandler } from './api';
import type { GameMetadata, Server, SystemInfo, User } from './types';
import { OutpostLogo, ToastContainer, usePresence, type ToastItem } from './components/ui';
import { LoginPage, SetupPage } from './pages/SetupAndLogin';
import { DashboardPage } from './pages/DashboardPage';
import { CreateServerPage } from './pages/CreateServerPage';
import { ServerDetailPage } from './pages/ServerDetailPage';
import { SettingsPage, UsersPage } from './pages/UsersAndSettingsPages';
import { PublicServerPage } from './pages/PublicServerPage';
import { LayoutDashboard, LogOut, Menu, Settings, Users, X } from 'lucide-react';

type ViewState =
  | { name: 'dashboard' }
  | { name: 'create' }
  | { name: 'server'; id: string; tab?: string }
  | { name: 'users' }
  | { name: 'settings' }
  | { name: 'public'; slug: string };

function parseLocation(): ViewState {
  const parts = window.location.pathname.split('/').filter(Boolean);
  if (parts[0] === 'p' && parts[1]) {
    return { name: 'public', slug: parts[1] };
  }
  if (parts[0] === 'servers' && parts[1] === 'new') {
    return { name: 'create' };
  }
  if (parts[0] === 'servers' && parts[1]) {
    return { name: 'server', id: parts[1], tab: parts[2] };
  }
  if (parts[0] === 'users') {
    return { name: 'users' };
  }
  if (parts[0] === 'settings') {
    return { name: 'settings' };
  }
  return { name: 'dashboard' };
}

function viewToPath(v: ViewState): string {
  switch (v.name) {
    case 'public':
      return `/p/${v.slug}`;
    case 'create':
      return '/servers/new';
    case 'server':
      return v.tab ? `/servers/${v.id}/${v.tab}` : `/servers/${v.id}`;
    case 'users':
      return '/users';
    case 'settings':
      return '/settings';
    default:
      return '/';
  }
}

export function App() {
  const [booting, setBooting] = useState(true);
  const [needsSetup, setNeedsSetup] = useState(false);
  const [user, setUser] = useState<User | null>(null);

  const [view, setView] = useState<ViewState>(() => parseLocation());
  const [servers, setServers] = useState<Server[]>([]);
  const [serversError, setServersError] = useState('');
  const [games, setGames] = useState<GameMetadata[]>([]);
  const [systemInfo, setSystemInfo] = useState<SystemInfo | null>(null);
  const [updateAvailable, setUpdateAvailable] = useState(false);
  const [bootError, setBootError] = useState('');
  const [bootAttempt, setBootAttempt] = useState(0);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const mobileNav = usePresence(mobileNavOpen, 180);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastSeq = useRef(0);
  const sessionEpoch = useRef(0);
  const bootToken = useRef(0);

  const notify = useCallback((message: string, isError = false) => {
    const id = ++toastSeq.current;
    setToasts((prev) => [...prev.slice(-3), { id, message, isError }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 3500);
  }, []);

  const navigate = useCallback((next: ViewState, replace = false) => {
    setView(next);
    setMobileNavOpen(false);
    const targetPath = viewToPath(next);
    if (window.location.pathname !== targetPath) {
      if (replace) {
        window.history.replaceState(null, '', targetPath);
      } else {
        window.history.pushState(null, '', targetPath);
      }
    }
  }, []);

  useEffect(() => {
    const onPop = () => {
      setView(parseLocation());
      setMobileNavOpen(false);
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);

  useEffect(() => {
    if (!mobileNavOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMobileNavOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [mobileNavOpen]);

  const workspace = useRef({ busy: false, queued: false, catalog: false, systemAt: 0 });
  const clearSession = useCallback(() => {
    sessionEpoch.current += 1;
    workspace.current = { busy: false, queued: false, catalog: false, systemAt: 0 };
    setGames([]);
    setUser(null);
    setServers([]);
    setServersError('');
    setSystemInfo(null);
    setUpdateAvailable(false);
  }, []);

  const loadWorkspace = useCallback(async () => {
    if (document.hidden) return;
    const state = workspace.current;
    if (state.busy) { state.queued = true; return; }
    state.busy = true;
    do {
      state.queued = false;
      try {
        const results = await Promise.allSettled([
          api.listServers(),
          state.catalog ? null : api.listGames(),
          Date.now() - state.systemAt >= 30000 ? api.systemInfo() : null,
        ]);
        if (state !== workspace.current) return;
        const [servers, games, info] = results;
        if (servers.status === 'rejected') throw servers.reason;
        const gms = games.status === 'fulfilled' && games.value;
        const sys = info.status === 'fulfilled' && info.value;
        setServers(servers.value);
        if (gms) { setGames(gms.games); state.catalog = true; }
        if (sys) { setSystemInfo(sys); state.systemAt = Date.now(); }
        setServersError('');
      } catch (e: unknown) {
        if (state !== workspace.current || (e instanceof ApiError && e.status === 401)) return;
        setServersError(e instanceof Error ? e.message : 'Failed to load servers');
      }
    } while (state.queued && !document.hidden);
    state.busy = false;
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      clearSession();
      setNeedsSetup(false);
      setBooting(false);
    });
    return () => setUnauthorizedHandler(null);
  }, [clearSession]);

  const bootScope = view.name === 'public' ? 'public' : 'app';

  useEffect(() => {
    if (bootScope === 'public') {
      setBooting(false);
      return;
    }
    const token = ++bootToken.current;
    setBooting(true);
    setBootError('');
    void (async () => {
      try {
        const status = await api.setupStatus();
        if (bootToken.current !== token) return;
        if (status.needs_setup) {
          setNeedsSetup(true);
          setUser(null);
          return;
        }
        setNeedsSetup(false);
        try {
          const me = await api.me();
          if (bootToken.current !== token) return;
          setUser(me);
        } catch (e: unknown) {
          if (bootToken.current !== token) return;
          if (e instanceof ApiError && e.status === 401) {
            setUser(null);
            return;
          }
          setBootError(e instanceof Error && e.message ? e.message : 'Could not reach Outpost');
        }
      } catch (e: unknown) {
        if (bootToken.current !== token) return;
        setBootError(e instanceof Error && e.message ? e.message : 'Could not reach Outpost');
      } finally {
        if (bootToken.current === token) setBooting(false);
      }
    })();
    return () => {
      bootToken.current += 1;
    };
  }, [bootScope, bootAttempt]);

  useEffect(() => {
    if (user && view.name === 'users' && user.role !== 'admin') {
      navigate({ name: 'dashboard' }, true);
    }
  }, [user, view.name, navigate]);

  useEffect(() => {
    if (!user || view.name === 'public') return;
    const epoch = sessionEpoch.current;
    workspace.current.systemAt = 0;
    if (user.role === 'admin') {
      api
        .checkSystemUpdate()
        .then((u) => {
          if (epoch !== sessionEpoch.current) return;
          setUpdateAvailable(Boolean(u.update_available));
        })
        .catch(() => {});
    } else {
      setUpdateAvailable(false);
    }
    let events: EventSource | undefined;
    const resume = () => {
      events?.close();
      if (document.hidden) return;
      if (view.name === 'dashboard' && typeof EventSource !== 'undefined') {
        events = new EventSource('/api/workspace/events');
        events.onmessage = () => void loadWorkspace();
      }
      void loadWorkspace();
    };
    resume();
    document.addEventListener('visibilitychange', resume);
    const id = setInterval(loadWorkspace, 30000);
    return () => {
      events?.close();
      document.removeEventListener('visibilitychange', resume);
      clearInterval(id);
    };
  }, [user?.id, user?.role, view.name, loadWorkspace]);

  const handleLogout = async () => {
    try {
      await api.logout();
    } catch {
      // drop the local session even if the request fails
    }
    clearSession();
    navigate({ name: 'dashboard' }, true);
  };

  if (view.name === 'public') {
    return <PublicServerPage slug={view.slug} />;
  }

  if (booting) {
    return (
      <div className="min-h-screen flex items-center justify-center text-xs text-neutral-400">
        Loading...
      </div>
    );
  }

  if (bootError && !user) {
    return (
      <div className="min-h-screen flex flex-col items-center justify-center gap-3 px-6 text-center">
        <p className="text-sm text-red-300">{bootError}</p>
        <button
          type="button"
          onClick={() => setBootAttempt((n) => n + 1)}
          className="px-4 py-2 rounded-xl bg-white hover:bg-neutral-200 text-neutral-950 font-semibold text-xs"
        >
          Retry
        </button>
      </div>
    );
  }

  if (needsSetup) {
    return (
      <SetupPage
        onAuthenticated={(u) => {
          setNeedsSetup(false);
          setUser(u);
        }}
      />
    );
  }

  if (!user) {
    return <LoginPage onAuthenticated={(u) => setUser(u)} />;
  }

  const renderSidebarContent = (showClose = false) => (
    <>
      <div className="flex flex-col min-h-0 flex-1">
        <div className="px-4 lg:px-5 py-3.5 lg:py-4 border-b border-white/[0.06] flex items-center justify-between gap-2 shrink-0">
          <div
            onClick={() => navigate({ name: 'dashboard' })}
            className="flex items-center gap-3 cursor-pointer min-w-0"
          >
            <OutpostLogo className="w-8 h-8 shrink-0" />
            <div className="text-sm font-semibold tracking-tight text-white truncate">Gaksch Outpost</div>
          </div>
          {showClose && (
            <button
              type="button"
              onClick={() => setMobileNavOpen(false)}
              aria-label="Close navigation"
              className="p-1.5 rounded-lg text-neutral-400 hover:text-white hover:bg-white/[0.06]"
            >
              <X className="w-4 h-4" />
            </button>
          )}
        </div>

        <nav className="p-3 space-y-1 text-xs shrink-0">
          <button
            type="button"
            onClick={() => navigate({ name: 'dashboard' })}
            className={`w-full flex items-center gap-2.5 px-3 py-2.5 rounded-xl font-medium transition ${
              view.name === 'dashboard' || view.name === 'server' || view.name === 'create'
                ? 'bg-blue-500/15 text-blue-400 border border-blue-500/30'
                : 'text-neutral-400 hover:text-white hover:bg-white/[0.04] border border-transparent'
            }`}
          >
            <LayoutDashboard className="w-4 h-4" /> Servers
          </button>

          {user.role === 'admin' && (
            <button
              type="button"
              onClick={() => navigate({ name: 'users' })}
              className={`w-full flex items-center gap-2.5 px-3 py-2.5 rounded-xl font-medium transition ${
                view.name === 'users'
                  ? 'bg-blue-500/15 text-blue-400 border border-blue-500/30'
                  : 'text-neutral-400 hover:text-white hover:bg-white/[0.04] border border-transparent'
              }`}
            >
              <Users className="w-4 h-4" /> Users
            </button>
          )}

          <button
            type="button"
            onClick={() => navigate({ name: 'settings' })}
            className={`w-full flex items-center justify-between px-3 py-2.5 rounded-xl font-medium transition ${
              view.name === 'settings'
                ? 'bg-blue-500/15 text-blue-400 border border-blue-500/30'
                : 'text-neutral-400 hover:text-white hover:bg-white/[0.04] border border-transparent'
            }`}
          >
            <span className="flex items-center gap-2.5">
              <Settings className="w-4 h-4" /> Settings
            </span>
            {updateAvailable && user.role === 'admin' && (
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-blue-500/20 text-blue-300 border border-blue-500/35">
                Update
              </span>
            )}
          </button>
        </nav>

        {servers.length > 0 && (
          <div className="px-4 pt-2 pb-3 flex-1 min-h-0 overflow-y-auto">
            <div className="text-[10px] font-semibold uppercase tracking-wider text-neutral-500 mb-2 px-1">
              Servers
            </div>
            <div className="space-y-1">
              {servers.map((s) => (
                <button
                  key={s.id}
                  type="button"
                  onClick={() => navigate({ name: 'server', id: s.id })}
                  className={`w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg text-xs transition ${
                    view.name === 'server' && view.id === s.id
                      ? 'bg-blue-500/15 text-blue-400'
                      : 'text-neutral-400 hover:text-white hover:bg-white/[0.04]'
                  }`}
                >
                  <span className="truncate">{s.name}</span>
                  <span
                    className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                      s.status === 'running'
                        ? 'bg-white'
                        : s.status === 'starting' || s.status === 'installing' || s.status === 'stopping'
                          ? 'bg-blue-500'
                          : 'bg-neutral-600'
                    }`}
                  />
                </button>
              ))}
            </div>
          </div>
        )}
      </div>

      <div className="p-3 border-t border-white/[0.06] shrink-0">
        <div className="px-3 py-2 rounded-xl bg-[#1c1c20] border border-white/[0.06] flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="text-xs font-semibold text-white truncate">{user.username}</div>
            <div className="text-[10px] text-neutral-400 capitalize">{user.role}</div>
          </div>
          <button
            type="button"
            onClick={handleLogout}
            title="Sign Out"
            className="p-1.5 rounded-lg text-neutral-400 hover:text-white hover:bg-white/[0.06] transition shrink-0"
          >
            <LogOut className="w-4 h-4" />
          </button>
        </div>
      </div>
    </>
  );

  return (
    <div className="min-h-screen flex flex-col lg:flex-row bg-[#111113] text-white">
      {/* Mobile / Tablet Top Header */}
      <header className="lg:hidden sticky top-0 z-30 h-14 px-4 bg-[#161618]/95 backdrop-blur-md border-b border-white/[0.08] flex items-center justify-between gap-3">
        <div className="flex items-center gap-2.5 min-w-0">
          <button
            type="button"
            onClick={() => setMobileNavOpen(true)}
            aria-label="Open navigation"
            className="p-2 -ml-1 rounded-xl bg-[#222226] hover:bg-[#2c2c31] border border-white/[0.08] text-neutral-200 shrink-0"
          >
            <Menu className="w-4 h-4" />
          </button>
          <button
            type="button"
            onClick={() => navigate({ name: 'dashboard' })}
            className="flex items-center gap-2.5 min-w-0"
          >
            <OutpostLogo className="w-7 h-7 shrink-0" />
            <span className="text-sm font-semibold tracking-tight text-white truncate">Gaksch Outpost</span>
          </button>
        </div>

        <div className="flex items-center gap-2 shrink-0">
          {updateAvailable && user.role === 'admin' && (
            <button
              type="button"
              onClick={() => navigate({ name: 'settings' })}
              className="text-[10px] px-2 py-1 rounded-lg bg-blue-500/20 text-blue-300 border border-blue-500/35 font-medium"
            >
              Update
            </button>
          )}
          <span className="text-xs text-neutral-300 bg-[#222226] border border-white/[0.08] px-2.5 py-1 rounded-lg max-w-[110px] truncate">
            {user.username}
          </span>
        </div>
      </header>

      {/* Mobile / Tablet Slide-over Drawer */}
      {mobileNav.mounted && (
        <div className={`fixed inset-0 z-40 lg:hidden flex ${mobileNav.closing ? 'pointer-events-none' : ''}`}>
          <div
            onClick={() => setMobileNavOpen(false)}
            className={`fixed inset-0 bg-black/65 backdrop-blur-xs ${mobileNav.closing ? 'motion-overlay-out' : 'motion-overlay-in'}`}
            aria-hidden="true"
          />
          <aside className={`relative z-10 w-72 max-w-[85vw] h-full bg-[#161618] border-r border-white/[0.08] flex flex-col justify-between shadow-2xl ${
            mobileNav.closing ? 'motion-drawer-out' : 'motion-drawer-in'
          }`}>
            {renderSidebarContent(true)}
          </aside>
        </div>
      )}

      {/* Desktop Sticky Sidebar */}
      <aside className="hidden lg:flex lg:w-60 xl:w-64 shrink-0 lg:sticky lg:top-0 lg:h-screen bg-[#161618] border-r border-white/[0.08] flex-col justify-between">
        {renderSidebarContent(false)}
      </aside>

      {/* Main Content */}
      <main className="flex-1 min-w-0 p-4 sm:p-6 lg:p-8 max-w-7xl w-full mx-auto">
        <div key={view.name === 'server' ? `server:${view.id}` : view.name} className="motion-page-in">
        {(view.name === 'dashboard' ||
          (view.name === 'create' && user.role !== 'admin') ||
          (view.name === 'users' && user.role !== 'admin')) && (
          <DashboardPage
            servers={servers}
            serversError={serversError}
            games={games}
            systemInfo={systemInfo}
            user={user}
            onCreateServer={() => navigate({ name: 'create' })}
            onSelectServer={(id) => navigate({ name: 'server', id })}
            onRefresh={loadWorkspace}
            notify={notify}
          />
        )}
        {view.name === 'create' && user.role === 'admin' && (
          <CreateServerPage
            games={games}
            systemInfo={systemInfo}
            onCancel={() => navigate({ name: 'dashboard' })}
            onCreated={(srv) => {
              loadWorkspace();
              navigate({ name: 'server', id: srv.id });
            }}
            notify={notify}
          />
        )}
        {view.name === 'server' && (
          <ServerDetailPage
            key={view.id}
            serverId={view.id}
            initialTab={view.tab}
            games={games}
            systemInfo={systemInfo}
            user={user}
            onTabChange={(tab) => navigate({ name: 'server', id: view.id, tab }, true)}
            onBack={() => {
              loadWorkspace();
              navigate({ name: 'dashboard' });
            }}
            onDeleted={() => {
              loadWorkspace();
              navigate({ name: 'dashboard' }, true);
            }}
            notify={notify}
          />
        )}
        {view.name === 'users' && user.role === 'admin' && <UsersPage currentUser={user} notify={notify} />}
        {view.name === 'settings' && (
          <SettingsPage systemInfo={systemInfo} user={user} onUserUpdated={setUser} notify={notify} />
        )}
        </div>
      </main>

      <ToastContainer toasts={toasts} onDismiss={(id) => setToasts((p) => p.filter((t) => t.id !== id))} />
    </div>
  );
}
export default App;
