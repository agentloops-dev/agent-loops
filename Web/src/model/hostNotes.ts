// A control/hostChanged the page has heard, so a list or a start asked before it does not
// put an older row back (#8205). The same rule as HostRowNotes in AgentsKitCore.
//
// A row or note with a count (seq and seqFrom, #9035) is kept only when it is not older than
// the newest the page has for that host, as tla/MachineRows.tla (config MachineRowsVersion)
// checks: a list answer can come before a note sent earlier, and that note then must not put
// the older state back. Without a count (an older control plane), the generation rule of #8205.

/** The control plane's count of host notes when it said a row, and the run that counted it. */
export interface HostSeq {
  count: number;
  from: string;
}

export interface HostNote {
  generation: number;
  removed: boolean;
  /** The newest count shown for the host. */
  seq?: HostSeq | undefined;
}

/** The count a row or a note carries; undefined from a control plane older than #9035. */
export function hostSeq(said: { seq?: unknown; seqFrom?: unknown } | null | undefined): HostSeq | undefined {
  const count = said?.seq;
  const from = said?.seqFrom;
  return typeof count === "number" && typeof from === "string" ? { count, from } : undefined;
}

/** Whether `seq` was said before `kept`: only a count from the same run is compared. */
export function isOlder(seq: HostSeq | undefined, kept: HostSeq | undefined): boolean {
  return !!seq && !!kept && seq.from === kept.from && seq.count < kept.count;
}

/**
 * The next generation, with `host` marked removed when the note says so. A note older than
 * the row's count changes nothing: the generation comes back as it was.
 */
export function noteHost(notes: Map<string, HostNote>, generation: number, host: string, state: string, seq?: HostSeq): number {
  const kept = notes.get(host)?.seq;
  if (isOlder(seq, kept)) return generation;
  const next = generation + 1;
  notes.set(host, { generation: next, removed: state === "removed", seq: seq ?? kept });
  return next;
}

/** Keeps `seq` as the newest for `host` when it is not older; false when it is. */
function keepSeq(notes: Map<string, HostNote>, host: string, seq: HostSeq): boolean {
  const mark = notes.get(host);
  if (isOlder(seq, mark?.seq)) return false;
  notes.set(host, { generation: mark?.generation ?? 0, removed: mark?.removed ?? false, seq });
  return true;
}

/** Whether machines/start's row, asked at `asked`, is still the newest word about its host. */
export function startReplaces(notes: Map<string, HostNote>, row: { id: string; seq?: number; seqFrom?: string }, asked: number): boolean {
  const seq = hostSeq(row);
  if (seq) return keepSeq(notes, row.id, seq);
  const mark = notes.get(row.id);
  return !mark || mark.generation <= asked;
}

/**
 * `listed` was asked at `asked`. A host heard since then keeps the state, workspace and set-up
 * it has now; the list still supplies the rest. A removed host is left out. One the
 * list omits stays only when a newer note says it is still there. A row with a count
 * is newer unless the page shows a newer count for it (#9035).
 */
export function mergeHostRows<T extends { id: string; state: string; workspace?: unknown; setup?: unknown; warmPool?: unknown; seq?: number; seqFrom?: string }>(
  listed: readonly T[], current: readonly T[], notes: Map<string, HostNote>, asked: number,
): T[] {
  const kept = new Map(current.map((row) => [row.id, row]));
  const seen = new Set<string>();
  const out: T[] = [];
  for (const row of listed) {
    seen.add(row.id);
    const seq = hostSeq(row);
    const mark = notes.get(row.id);
    const older = seq ? !keepSeq(notes, row.id, seq) : !!mark && mark.generation > asked;
    if (!older) {
      out.push(row);
      continue;
    }
    if (mark?.removed) continue;
    const fresh = kept.get(row.id);
    if (!fresh) {
      out.push(row);
      continue;
    }
    const merged = { ...row, state: fresh.state, workspace: fresh.workspace };
    if (fresh.setup === undefined) delete merged.setup;
    else merged.setup = fresh.setup;
    if (fresh.warmPool === undefined) delete merged.warmPool;
    else merged.warmPool = fresh.warmPool;
    out.push(merged);
  }
  for (const row of current) {
    if (seen.has(row.id)) continue;
    const mark = notes.get(row.id);
    if (mark && mark.generation > asked && !mark.removed) out.push(row);
  }
  return out;
}
