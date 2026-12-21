// A session's open pull requests (#9839, flag `dot-rows`), as the Mac's SessionPulls (#9943): its quiet row shows one
// pull request icon between the title and the dot while one of its pull request work refs is open. A row reads its
// refs again only when they or the session's state change (a turn that ends can merge one), and reads from the forge
// only a ref it never read or last saw open: a closed or merged one does not open again on its own.
import { signal } from "@preact/signals";
import type { Agent, ForgeItem, LineageNode, SessionRefInput } from "../protocol/generated";
import { workRefWord } from "./workRefWords";
import type { WireDate } from "../protocol/generated";

/** The session's pull request work refs. */
export function pullRefs(agent: Pick<Agent, "worksOn">): SessionRefInput[] {
  return (agent.worksOn ?? []).map((w) => w.ref).filter((ref) => ref.key.itemKind === "pullRequest");
}

/** When the row reads its pull requests again: a change of refs or of state. Null for a session with none. */
export function pullsTurn(agent: Pick<Agent, "worksOn" | "state">): string | null {
  const refs = pullRefs(agent);
  if (refs.length === 0) return null;
  return [agent.state, ...refs.map(refKey)].join(" ");
}

/** One ref's key, as the forge names its item. */
export function refKey(ref: SessionRefInput): string {
  const k = ref.key;
  return `${k.provider}/${k.instance}/${k.scopeID}/${k.itemID}`;
}

/** The lineage node of a pull request ref (SessionWorkRefs.node): github:pr:owner/repo#12, gitlab:mr:group/repo#3. */
export function pullNode(ref: SessionRefInput): LineageNode | null {
  const k = ref.key;
  if (k.scopeKind !== "repository" && k.scopeKind !== "project") return null;
  const provider = k.provider.toLowerCase();
  if (!/^[a-z0-9-]+$/.test(provider) || !k.itemID || /[:#]/.test(k.scopeID)) return null;
  const type = provider === "gitlab" ? "mr" : "pr";
  return { kind: "pr", ref: `${provider}:${type}:${k.scopeID.toLowerCase()}#${k.itemID}` };
}

/** Whether a forge item is an open pull request (a draft too). */
export function isOpenPull(item: Pick<ForgeItem, "state" | "node">): boolean {
  return item.node.kind === "pr" && item.state === "open";
}

/** What the icon says: "Open pull request P#12", "Open pull requests P#12, P#14". Null for none. */
export function openPullsWords(open: readonly SessionRefInput[]): string | null {
  if (open.length === 0) return null;
  const items = open.map((ref) => workRefWord({ ref, owner: "agent", addedAt: 0 as unknown as WireDate })).join(", ");
  return `${open.length === 1 ? "Open pull request" : "Open pull requests"} ${items}`;
}

/** What each session's open pull requests say, by session id. No entry for none. */
export const openPulls = signal<Readonly<Record<string, string>>>({});

/** The turn each session was last read at. */
const asked = new Map<string, string>();
/** Each ref's last read: open or not. */
const kept = new Map<string, boolean>();
/** The most refs kept; the oldest goes first. */
export const keptPulls = 500;

function keep(key: string, open: boolean): void {
  kept.delete(key);
  // In memory only, at most keptPulls: the oldest goes first.
  kept.set(key, open);
  while (kept.size > keptPulls) kept.delete(kept.keys().next().value!);
}

function say(id: string, words: string | null): void {
  const now = openPulls.peek();
  if ((now[id] ?? null) === words) return;
  const next = { ...now };
  if (words === null) delete next[id];
  else next[id] = words;
  openPulls.value = next;
}

/**
 * Reads a session's pull requests when its refs or its state changed, with `read` (forge/pull on its machine). A read
 * that fails keeps what the row said and forgets the turn, so the next call reads again with the same turn (#10085): a
 * browser's first read can go before its machine takes it into its lock. False when a read failed.
 */
export async function loadOpenPulls(agent: Agent, read: (node: LineageNode) => Promise<ForgeItem>): Promise<boolean> {
  const turn = agent.state === "archived" ? null : pullsTurn(agent);
  if (turn === null) {
    asked.delete(agent.id);
    say(agent.id, null);
    return true;
  }
  if (asked.get(agent.id) === turn) return true;
  asked.set(agent.id, turn);
  const refs = pullRefs(agent);
  let failed = false;
  for (const ref of refs) {
    const key = refKey(ref);
    if (kept.get(key) === false) continue;
    const node = pullNode(ref);
    if (!node) continue;
    try {
      keep(key, isOpenPull(await read(node)));
    } catch {
      // Not kept: the next call reads it again.
      failed = true;
    }
    if (asked.get(agent.id) !== turn) return true;
  }
  if (failed) asked.delete(agent.id);
  say(agent.id, openPullsWords(refs.filter((ref) => kept.get(refKey(ref)) === true)));
  return !failed;
}

/** How long a row waits to read again after a failed read: 5 s, doubled each time, at most a minute. */
export function pullsRetryDelay(tries: number): number {
  return Math.min(60_000, 5_000 * 2 ** Math.min(tries, 4));
}

/** Forgets every read, for a test. */
export function forgetPulls(): void {
  asked.clear();
  kept.clear();
  openPulls.value = {};
}
