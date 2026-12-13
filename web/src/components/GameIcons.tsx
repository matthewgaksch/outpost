import React from 'react';
import {
  Anvil,
  Blocks,
  Compass,
  Crosshair,
  Factory,
  Feather,
  FileCode2,
  Flame,
  Hammer,
  Mountain,
  Network,
  Pickaxe,
  Shield,
  Sparkles,
  Trees,
} from 'lucide-react';

const GAME_ICON_STYLE: Record<string, { bg: string; fg: string; Icon: React.ComponentType<{ className?: string }> }> = {
  'minecraft-java': { bg: 'bg-emerald-500/15 border-emerald-500/30', fg: 'text-emerald-300', Icon: Blocks },
  'minecraft-bedrock': { bg: 'bg-teal-500/15 border-teal-500/30', fg: 'text-teal-300', Icon: Pickaxe },
  velocity: { bg: 'bg-cyan-500/15 border-cyan-500/30', fg: 'text-cyan-300', Icon: Network },
  terraria: { bg: 'bg-lime-500/15 border-lime-500/30', fg: 'text-lime-300', Icon: Trees },
  palworld: { bg: 'bg-sky-500/15 border-sky-500/30', fg: 'text-sky-300', Icon: Compass },
  valheim: { bg: 'bg-amber-500/15 border-amber-500/30', fg: 'text-amber-300', Icon: Shield },
  satisfactory: { bg: 'bg-orange-500/15 border-orange-500/30', fg: 'text-orange-300', Icon: Factory },
  cs2: { bg: 'bg-indigo-500/15 border-indigo-500/30', fg: 'text-indigo-300', Icon: Crosshair },
};

const SOFTWARE_ICON_STYLE: Record<string, { bg: string; fg: string; Icon: React.ComponentType<{ className?: string }> }> = {
  paper: { bg: 'bg-blue-500/15 border-blue-500/30', fg: 'text-blue-300', Icon: FileCode2 },
  purpur: { bg: 'bg-purple-500/15 border-purple-500/30', fg: 'text-purple-300', Icon: Sparkles },
  vanilla: { bg: 'bg-emerald-500/15 border-emerald-500/30', fg: 'text-emerald-300', Icon: Mountain },
  fabric: { bg: 'bg-amber-500/15 border-amber-500/30', fg: 'text-amber-200', Icon: Feather },
  forge: { bg: 'bg-orange-500/15 border-orange-500/30', fg: 'text-orange-300', Icon: Anvil },
  bds: { bg: 'bg-teal-500/15 border-teal-500/30', fg: 'text-teal-300', Icon: Pickaxe },
  velocity: { bg: 'bg-cyan-500/15 border-cyan-500/30', fg: 'text-cyan-300', Icon: Network },
  tshock: { bg: 'bg-lime-500/15 border-lime-500/30', fg: 'text-lime-300', Icon: Flame },
  tmodloader: { bg: 'bg-green-500/15 border-green-500/30', fg: 'text-green-300', Icon: Hammer },
};

export function GameIcon({ game, size = 'md' }: { game: string; size?: 'sm' | 'md' | 'lg' }) {
  const cfg = GAME_ICON_STYLE[game] || { bg: 'bg-white/10 border-white/15', fg: 'text-neutral-200', Icon: Blocks };
  const Icon = cfg.Icon;
  const box = size === 'sm' ? 'w-7 h-7 rounded-lg' : size === 'lg' ? 'w-10 h-10 rounded-xl' : 'w-8 h-8 rounded-xl';
  const ic = size === 'sm' ? 'w-3.5 h-3.5' : size === 'lg' ? 'w-5 h-5' : 'w-4 h-4';
  return (
    <div className={`${box} ${cfg.bg} border flex items-center justify-center shrink-0`}>
      <Icon className={`${ic} ${cfg.fg}`} />
    </div>
  );
}

export function SoftwareIcon({ variant, size = 'md' }: { variant: string; size?: 'sm' | 'md' }) {
  const key = variant.toLowerCase();
  const cfg = SOFTWARE_ICON_STYLE[key] || { bg: 'bg-white/10 border-white/15', fg: 'text-neutral-200', Icon: FileCode2 };
  const Icon = cfg.Icon;
  const box = size === 'sm' ? 'w-7 h-7 rounded-lg' : 'w-8 h-8 rounded-xl';
  const ic = size === 'sm' ? 'w-3.5 h-3.5' : 'w-4 h-4';
  return (
    <div className={`${box} ${cfg.bg} border flex items-center justify-center shrink-0`}>
      <Icon className={`${ic} ${cfg.fg}`} />
    </div>
  );
}

export function softwareRecommendation(variant: string): { label: string; tone?: 'accent' | 'neutral' } | null {
  switch (variant.toLowerCase()) {
    case 'paper':
      return { label: 'Recommended · Plugins', tone: 'accent' };
    case 'purpur':
      return { label: 'Extra Config · Plugins', tone: 'neutral' };
    case 'fabric':
      return { label: 'Best for Lightweight Mods', tone: 'neutral' };
    case 'forge':
      return { label: 'Classic Modpacks', tone: 'neutral' };
    case 'vanilla':
      return { label: 'Official Unmodified', tone: 'neutral' };
    case 'velocity':
      return { label: 'Multi-Server Proxy', tone: 'accent' };
    default:
      return null;
  }
}
