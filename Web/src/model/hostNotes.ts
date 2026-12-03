// A control/hostChanged the page has heard, so a list or a start asked before it does not
// put an older row back (#8205). The same rule as HostRowNotes in AgentsKitCore.

export interface HostNote {
  generation: number;
  removed: boolean;
}

/** The next generation, with `host` marked removed when the note says so. */
export function noteHost(notes: Map<string, HostNote>, generation: number, host: string, state: string): number {
  const next = generation + 1;
  notes.set(host, { generation: next, removed: state === "removed" });
  return next;
}

/** Whether machines/start's row, asked at `asked`, is still the newest word about `host`. */
export function startReplaces(notes: ReadonlyMap<string, HostNote>, host: string, asked: number): boolean {
  const mark = notes.get(host);
  return !mark || mark.generation <= asked;
}

/**
 * `listed` was asked at `asked`. A host heard since then keeps the state and workspace
 * it has now; the list still supplies the rest. A removed host is left out. One the
 * list omits stays only when a newer note says it is still there.
 */
export function mergeHostRows<T extends { id: string; state: string; workspace?: unknown }>(
  listed: readonly T[], current: readonly T[], notes: ReadonlyMap<string, HostNote>, asked: number,
): T[] {
  const kept = new Map(current.map((row) => [row.id, row]));
  const seen = new Set<string>();
  const out: T[] = [];
  for (const row of listed) {
    seen.add(row.id);
    const mark = notes.get(row.id);
    if (!mark || mark.generation <= asked) {
      out.push(row);
      continue;
    }
    if (mark.removed) continue;
    const fresh = kept.get(row.id);
    if (!fresh) {
      out.push(row);
      continue;
    }
    out.push({ ...row, state: fresh.state, workspace: fresh.workspace });
  }
  for (const row of current) {
    if (seen.has(row.id)) continue;
    const mark = notes.get(row.id);
    if (mark && mark.generation > asked && !mark.removed) out.push(row);
  }
  return out;
}
