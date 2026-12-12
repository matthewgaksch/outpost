import { useEffect, useState, type FormEvent } from 'react';
import { CloudRain, Lock, Megaphone, Sun } from 'lucide-react';
import { api, ApiError } from '../../api';
import type { Server } from '../../types';
import { ConfirmModal } from '../ui';

type GameplayAction = 'time' | 'weather' | 'difficulty' | 'rule-on' | 'rule-off';
type QuickAction = {
  action: GameplayAction | 'broadcast' | 'save';
  value: string;
  title: string;
  message: string;
  label: string;
};
type CheatsPrompt = { enabled: true; next?: QuickAction } | { enabled: false };
const gamerules = [
  { value: 'keepInventory', label: 'Keep inventory', description: 'Players keep items and experience when they die.' },
  { value: 'mobGriefing', label: 'Mob griefing', description: 'Mobs can change blocks and interact with the world.' },
  { value: 'doDaylightCycle', label: 'Daylight cycle', description: 'In-game time advances automatically.' },
  { value: 'doWeatherCycle', label: 'Weather cycle', description: 'Weather changes naturally.' },
  { value: 'doFireTick', label: 'Fire spread', description: 'Fire can spread to nearby blocks.' },
];
const actionButton = 'px-3 py-1.5 rounded-lg bg-[#222226] hover:bg-[#2c2c31] disabled:opacity-40 border border-white/[0.08] text-xs text-neutral-200';

export function MinecraftQuickControls({
  server,
  notify,
}: {
  server: Server;
  notify: (message: string, isError?: boolean) => void;
}) {
  const canWrite = server.permissions.includes('console.write');
  const canRead = server.permissions.includes('console.read');
  const canManageCheats = server.permissions.includes('settings');
  const online = server.status === 'running';
  const ready = online && canWrite;
  const [cheatsEnabled, setCheatsEnabled] = useState<boolean | null>(null);
  const [cheatsLoadError, setCheatsLoadError] = useState(false);
  const [broadcast, setBroadcast] = useState('');
  const [pending, setPending] = useState<QuickAction | null>(null);
  const [cheatsPrompt, setCheatsPrompt] = useState<CheatsPrompt | null>(null);
  const [ruleValues, setRuleValues] = useState<Record<string, boolean>>({});
  const [rulesLoading, setRulesLoading] = useState(false);
  const [ruleRefresh, setRuleRefresh] = useState(0);

  useEffect(() => {
    if (!canWrite) return;
    let active = true;
    api.getMinecraftQuickControls(server.id).then(
      (result) => { if (active) setCheatsEnabled(result.cheats_enabled); },
      () => { if (active) setCheatsLoadError(true); },
    );
    return () => { active = false; };
  }, [server.id, canWrite]);

  useEffect(() => {
    setRuleValues({});
    setRulesLoading(online && canRead);
    if (!online || !canRead) return;
    const controller = new AbortController();
    api.getMinecraftGameRules(server.id, controller.signal).then(
      ({ rules }) => {
        if (!controller.signal.aborted) {
          setRuleValues(rules);
          setRulesLoading(false);
        }
      },
      () => { if (!controller.signal.aborted) setRulesLoading(false); },
    );
    return () => controller.abort();
  }, [server.id, online, canRead, ruleRefresh]);

  const reviewGameplay = (action: QuickAction) => {
    if (cheatsEnabled) setPending(action);
    else if (cheatsEnabled === false && canManageCheats) setCheatsPrompt({ enabled: true, next: action });
  };
  const gameplayDisabled = !ready || cheatsEnabled === null || (!cheatsEnabled && !canManageCheats);

  const reviewBroadcast = (event: FormEvent) => {
    event.preventDefault();
    const value = broadcast.trim();
    if (ready && value) setPending({
      action: 'broadcast', value, title: 'Send this broadcast?', message: value, label: 'Send broadcast',
    });
  };

  const applyAction = async () => {
    if (!pending || !ready) throw new Error('The server must be online and you need console access.');
    try {
      await api.sendMinecraftQuickAction(server.id, pending.action, pending.value);
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) setCheatsEnabled(false);
      throw error;
    }
    if (pending.action === 'broadcast') setBroadcast('');
    if (pending.action === 'rule-on' || pending.action === 'rule-off') {
      setRuleRefresh((revision) => revision + 1);
    }
    notify('Command sent to the server.');
  };

  const changeCheats = async () => {
    if (!cheatsPrompt) return;
    const result = await api.setMinecraftQuickCheats(server.id, cheatsPrompt.enabled);
    setCheatsEnabled(result.cheats_enabled);
    if (cheatsPrompt.enabled && cheatsPrompt.next && ready) setPending(cheatsPrompt.next);
  };

  return (
    <section className={`${server.game === 'minecraft-java' ? '' : 'xl:col-span-2'} bg-[#18181b] border border-white/[0.08] rounded-2xl p-4 sm:p-6 space-y-5`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h3 className="text-sm font-semibold text-white">Quick Server Controls</h3>
          <p className="mt-1 text-xs text-neutral-400">Review and confirm each action before it runs on {server.name}.</p>
        </div>
        <span className="text-xs text-neutral-300">{online ? 'Online' : 'Server unavailable'}</span>
      </div>
      {!canWrite && <p className="text-xs text-neutral-400">Console write access is required to run these actions.</p>}

      <div className="space-y-2">
        <form onSubmit={reviewBroadcast} className="space-y-1.5">
          <label htmlFor="minecraft-broadcast" className="block text-xs font-medium text-neutral-300">Server broadcast</label>
          <div className="flex flex-col sm:flex-row gap-2">
            <input
              id="minecraft-broadcast"
              disabled={!ready}
              value={broadcast}
              onChange={(event) => setBroadcast(event.target.value)}
              placeholder="Message for everyone online"
              className="flex-1 min-w-0 bg-[#222226] border border-white/[0.1] rounded-xl px-3.5 py-2 text-xs text-white disabled:opacity-45 focus:outline-none focus:border-blue-500"
            />
            <button type="submit" disabled={!ready || !broadcast.trim()} className={`${actionButton} inline-flex items-center justify-center gap-1.5`}>
              <Megaphone className="w-3.5 h-3.5" aria-hidden /> Review broadcast
            </button>
          </div>
        </form>
        {server.game === 'minecraft-java' && (
          <button
            type="button"
            disabled={!ready}
            className={actionButton}
            onClick={() => setPending({
              action: 'save', value: '', title: 'Save the world now?',
              message: 'Minecraft will write current world and player data to disk.', label: 'Save World',
            })}
          >
            Save World
          </button>
        )}
      </div>

      <div className="space-y-4 border-t border-white/[0.08] pt-4">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <h4 className="flex items-center gap-1.5 text-xs font-semibold text-white">
              {cheatsEnabled !== true && <Lock className="w-3.5 h-3.5 text-amber-300" aria-hidden />}
              Gameplay cheats
            </h4>
            <p className="mt-1 text-xs text-neutral-400" role="status">
              {cheatsLoadError ? 'Could not load permissions. Reopen this tab to retry.'
                : cheatsEnabled ? 'Allowed for this server.'
                : !canWrite ? 'Requires console write access.'
                : cheatsEnabled === null ? 'Checking whether cheats are allowed…'
                : canManageCheats ? 'Locked. Allow cheats to change time, weather, difficulty, or game rules.'
                : 'Locked. Ask someone with server settings access to allow cheats.'}
            </p>
          </div>
          {canWrite && canManageCheats && cheatsEnabled !== null && (
            <button
              type="button"
              className={actionButton}
              onClick={() => setCheatsPrompt(cheatsEnabled ? { enabled: false } : { enabled: true })}
            >
              {cheatsEnabled ? 'Disallow cheats' : 'Allow cheats'}
            </button>
          )}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {([
            { title: 'Time of day', icon: Sun, action: 'time', values: ['Day', 'Noon', 'Sunset', 'Night'] },
            { title: 'Weather', icon: CloudRain, action: 'weather', values: ['Clear', 'Rain', 'Thunder'] },
            { title: 'Difficulty', icon: null, action: 'difficulty', values: ['Peaceful', 'Easy', 'Normal', 'Hard'] },
          ] as const).map(({ title, icon: Icon, action, values }) => (
            <fieldset key={action} className="min-w-0 space-y-2">
              <legend className="flex items-center gap-1.5 text-xs font-medium text-neutral-300">
                {Icon && <Icon className="h-3.5 w-3.5 text-neutral-400" aria-hidden />}{title}
              </legend>
              <div className="flex flex-wrap gap-1.5">
                {values.map((label) => (
                  <button
                    key={label}
                    type="button"
                    disabled={gameplayDisabled}
                    className={actionButton}
                    onClick={() => reviewGameplay({
                      action, value: label.toLowerCase(), title: `Set ${title.toLowerCase()} to ${label.toLowerCase()}?`,
                      message: `This changes the live world's ${title.toLowerCase()} to ${label.toLowerCase()}.`,
                      label: `Set ${title.toLowerCase()}`,
                    })}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </fieldset>
          ))}
        </div>

        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h5 className="text-xs font-medium text-neutral-300">Game rules</h5>
            {canRead && (
              <button
                type="button"
                disabled={!online || rulesLoading}
                className={actionButton}
                onClick={() => setRuleRefresh((revision) => revision + 1)}
              >
                {rulesLoading ? 'Checking…' : 'Refresh values'}
              </button>
            )}
          </div>
          {gamerules.map((rule) => {
            const current = ruleValues[rule.value];
            return (
              <div key={rule.value} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-white/[0.08] bg-[#222226] px-3 py-2">
                <div className="text-xs">
                  <div className="flex flex-wrap items-center gap-2 font-medium text-neutral-200">
                    {rule.label}
                    <span className={`rounded px-1.5 py-0.5 text-[11px] ${current === true ? 'bg-emerald-500/15 text-emerald-300' : 'bg-black/20 text-neutral-300'}`}>
                      {!online ? 'Offline' : rulesLoading ? 'Checking…' : current === undefined ? 'Unknown' : current ? 'On' : 'Off'}
                    </span>
                  </div>
                  <div className="mt-0.5 text-neutral-400">{rule.description}</div>
                </div>
                <div className="flex gap-1.5">
                  {(['on', 'off'] as const).map((state) => (
                    <button
                      key={state}
                      type="button"
                      disabled={gameplayDisabled}
                      aria-label={`Turn ${rule.label.toLowerCase()} ${state}`}
                      className={actionButton}
                      onClick={() => reviewGameplay({
                        action: `rule-${state}`, value: rule.value, title: `Turn ${rule.label.toLowerCase()} ${state}?`,
                        message: `This turns ${rule.label.toLowerCase()} ${state} in the live world.`, label: `Turn ${state}`,
                      })}
                    >
                      Turn {state}
                    </button>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      <ConfirmModal
        open={cheatsPrompt !== null}
        title={cheatsPrompt?.enabled ? 'Allow cheats?' : 'Disallow cheats?'}
        message={cheatsPrompt?.enabled
          ? `Allow people with console write access to change time, weather, difficulty, and game rules from Quick Server Controls on ${server.name}? This only unlocks Outpost’s buttons. Minecraft’s own settings are managed separately.`
          : `Lock gameplay cheats in Quick Server Controls on ${server.name}? Changes already made to the world will stay in effect.`}
        confirmLabel={cheatsPrompt?.enabled ? 'Allow cheats' : 'Disallow cheats'}
        onClose={() => setCheatsPrompt(null)}
        onConfirm={changeCheats}
      />
      <ConfirmModal
        open={pending !== null}
        title={pending?.title || ''}
        message={pending?.action === 'broadcast'
          ? `Everyone online on ${server.name} will see this message:\n\n${pending.message}`
          : pending?.message || ''}
        confirmLabel={pending?.label}
        onClose={() => setPending(null)}
        onConfirm={applyAction}
      />
    </section>
  );
}
