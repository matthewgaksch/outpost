export function appendUniqueById<T extends { id: string }>(prev: T[], incoming: T[]): T[] {
  const seen = new Set(prev.map((row) => row.id).filter(Boolean));
  const merged = prev.slice();
  for (const row of incoming) {
    if (row.id && seen.has(row.id)) continue;
    if (row.id) seen.add(row.id);
    merged.push(row);
  }
  return merged;
}
