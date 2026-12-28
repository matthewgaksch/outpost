import type { ContainerStats } from '../types';

export function memoryRows(stats: ContainerStats) {
  return [
    ['Anonymous RAM', stats.memory_anon_bytes],
    ['File cache', stats.memory_file_bytes],
    ['Charged RAM', stats.memory_charged_bytes],
    ['Swap', stats.memory_swap_bytes],
    ['Memory limit', stats.memory_limit || undefined],
  ] as const;
}

export interface ResourceRecommendation {
  memoryMB: number;
  cpuCores: number;
  note?: string;
}

export interface ResourceWarning {
  level: 'danger' | 'warn';
  message: string;
}

export function clampMemoryMB(value: number): number {
  if (!Number.isFinite(value)) return 512;
  const min = 512;
  const step = 256;
  const base = Math.max(min, Math.round(value));
  return min + Math.round((base - min) / step) * step;
}

export function clampCpuLimit(value: number): number {
  if (!Number.isFinite(value)) return 0.5;
  return Math.round(Math.max(0.5, value) * 2) / 2;
}

export function formatMB(mb: number): string {
  if (!mb || mb <= 0) return '0 MB';
  if (mb >= 1024) {
    const gb = mb / 1024;
    return Number.isInteger(gb) ? `${gb} GB` : `${gb.toFixed(1)} GB`;
  }
  return `${Math.round(mb)} MB`;
}

export function getRecommendedResources(
  gameId: string,
  variant: string,
  defaultMemoryMB?: number,
): ResourceRecommendation {
  const g = gameId.toLowerCase();
  const v = (variant || '').toLowerCase();

  switch (g) {
    case 'minecraft-java':
      if (v === 'forge' || v === 'fabric') {
        return {
          memoryMB: 4096,
          cpuCores: 2,
          note: 'Modded Java servers benefit from 4 GB+ RAM.',
        };
      }
      return { memoryMB: 2048, cpuCores: 2 };
    case 'minecraft-bedrock':
      return { memoryMB: 2048, cpuCores: 2 };
    case 'velocity':
      return { memoryMB: 512, cpuCores: 1, note: 'Velocity proxy needs minimal RAM (512 MB - 1 GB).' };
    case 'terraria':
      if (v === 'tmodloader') {
        return { memoryMB: 2048, cpuCores: 2 };
      }
      return { memoryMB: 1024, cpuCores: 1 };
    case 'valheim':
      return { memoryMB: 4096, cpuCores: 2 };
    case 'cs2':
      return { memoryMB: 4096, cpuCores: 2 };
    case 'satisfactory':
      return { memoryMB: 6144, cpuCores: 4 };
    case 'palworld':
      return { memoryMB: 8192, cpuCores: 4 };
    default:
      return { memoryMB: defaultMemoryMB || 2048, cpuCores: 2 };
  }
}

export function getSafeHostMemoryMB(hostMemoryMB: number): number {
  if (!hostMemoryMB || hostMemoryMB <= 0) return 0;
  const osReserveMB = hostMemoryMB >= 8192 ? 1536 : hostMemoryMB >= 4096 ? 1024 : 512;
  return Math.max(512, Math.floor((hostMemoryMB - osReserveMB) / 256) * 256);
}

export function getClampedRecommended(
  rec: ResourceRecommendation,
  hostMemoryMB: number,
  hostCPUs: number,
): { memoryMB: number; cpuCores: number } {
  const safeMem = getSafeHostMemoryMB(hostMemoryMB);
  const memoryMB = safeMem > 0 ? Math.max(512, Math.min(rec.memoryMB, safeMem)) : rec.memoryMB;
  const cpuCores = hostCPUs > 0 ? Math.max(0.5, Math.min(rec.cpuCores, hostCPUs)) : rec.cpuCores;
  return { memoryMB, cpuCores };
}

export function getMemoryPresets(hostMemoryMB: number, recMemoryMB: number): number[] {
  if (!hostMemoryMB || hostMemoryMB <= 0) {
    const set = new Set<number>([1024, 2048, 4096, 6144, 8192]);
    if (recMemoryMB >= 512) set.add(recMemoryMB);
    return Array.from(set).sort((a, b) => a - b);
  }

  let candidates: number[];
  if (hostMemoryMB <= 4096) {
    candidates = hostMemoryMB < 2048 ? [512, 1024, 2048, 3072, 4096] : [1024, 2048, 3072, 4096];
  } else if (hostMemoryMB <= 16384) {
    candidates = [1024, 2048, 4096, 6144, 8192, 12288, 16384];
  } else if (hostMemoryMB <= 32768) {
    candidates = [2048, 4096, 6144, 8192, 12288, 16384, 24576, 32768];
  } else {
    candidates = [2048, 4096, 8192, 12288, 16384, 24576, 32768, 49152, 65536, 98304, 131072];
  }

  const filtered = candidates.filter((m) => m <= hostMemoryMB);
  const set = new Set<number>(filtered.length > 0 ? filtered : [512]);

  const maxAllocMB = Math.max(512, Math.floor(hostMemoryMB / 256) * 256);
  const maxExisting = Math.max(...set);
  if (maxAllocMB - maxExisting >= 256) {
    set.add(maxAllocMB);
  }

  if (recMemoryMB >= 512 && recMemoryMB <= hostMemoryMB) {
    set.add(recMemoryMB);
  }

  return Array.from(set).sort((a, b) => a - b);
}

export function getCpuPresets(hostCPUs: number, recCPUs: number): number[] {
  if (!hostCPUs || hostCPUs <= 0) {
    const set = new Set<number>([1, 2, 4, 8]);
    if (recCPUs > 0) set.add(recCPUs);
    return Array.from(set).sort((a, b) => a - b);
  }

  let candidates: number[];
  if (hostCPUs <= 8) {
    candidates = Array.from({ length: hostCPUs }, (_, i) => i + 1);
  } else if (hostCPUs <= 16) {
    candidates = [1, 2, 4, 6, 8, 10, 12, 14, 16];
  } else {
    candidates = [1, 2, 4, 6, 8, 12, 16, 24, 32, 48, 64, 96, 128];
  }

  const set = new Set<number>(candidates.filter((c) => c <= hostCPUs));
  if (recCPUs >= 0.5 && recCPUs <= hostCPUs) {
    set.add(recCPUs);
  }
  set.add(hostCPUs);

  const sorted = Array.from(set).sort((a, b) => a - b);
  return sorted.length > 0 ? sorted : [Math.max(0.5, hostCPUs)];
}

export function evaluateResourceWarnings({
  memoryMB,
  cpuLimit,
  gameName,
  recommended,
  hostMemoryMB,
  hostCPUs,
  otherAllocatedMemoryMB = 0,
}: {
  memoryMB: number;
  cpuLimit: number;
  gameName: string;
  recommended: ResourceRecommendation;
  hostMemoryMB: number;
  hostCPUs: number;
  otherAllocatedMemoryMB?: number;
}): ResourceWarning[] {
  const warnings: ResourceWarning[] = [];
  const safeMaxMemoryMB = getSafeHostMemoryMB(hostMemoryMB);

  if (hostMemoryMB > 0) {
    if (memoryMB > hostMemoryMB) {
      warnings.push({
        level: 'danger',
        message: `Selected RAM (${formatMB(memoryMB)}) exceeds detected host/Docker RAM (${formatMB(hostMemoryMB)}).`,
      });
    } else if (safeMaxMemoryMB > 0 && memoryMB > safeMaxMemoryMB) {
      warnings.push({
        level: 'warn',
        message: `Allocating ${formatMB(memoryMB)} of ${formatMB(hostMemoryMB)} leaves very little memory for the OS and Docker daemon (risk of OOM kills).`,
      });
    }

    if (otherAllocatedMemoryMB > 0 && memoryMB <= hostMemoryMB && otherAllocatedMemoryMB + memoryMB > hostMemoryMB) {
      warnings.push({
        level: 'warn',
        message: `Total allocated RAM across all servers (${formatMB(otherAllocatedMemoryMB + memoryMB)}) exceeds host capacity (${formatMB(hostMemoryMB)}). Avoid running all servers simultaneously.`,
      });
    }
  }

  if (memoryMB < recommended.memoryMB) {
    warnings.push({
      level: 'warn',
      message: `${formatMB(memoryMB)} is below the recommended ${formatMB(recommended.memoryMB)} RAM for ${gameName}.`,
    });
  }

  if (hostCPUs > 0) {
    if (cpuLimit > hostCPUs) {
      warnings.push({
        level: 'danger',
        message: `Selected CPU limit (${cpuLimit} cores) exceeds detected host/Docker CPUs (${hostCPUs} cores).`,
      });
    } else if (hostCPUs >= 2 && cpuLimit >= hostCPUs) {
      warnings.push({
        level: 'warn',
        message: `Assigning all ${hostCPUs} CPU cores leaves no dedicated CPU headroom for the host OS.`,
      });
    }
  }

  if (cpuLimit < recommended.cpuCores && (hostCPUs <= 0 || hostCPUs >= recommended.cpuCores)) {
    warnings.push({
      level: 'warn',
      message: `${cpuLimit} CPU ${cpuLimit === 1 ? 'core' : 'cores'} is below the recommended ${recommended.cpuCores} cores for ${gameName}.`,
    });
  }

  return warnings;
}
