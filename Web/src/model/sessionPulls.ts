// A quiet session row reads its pull requests again when its refs or state change. It reuses
// the last forge result for a closed or merged request.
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

// Ready is an open pull request that can merge now (#10249): green. Open cannot yet: grey, in another grey than a draft.
const markStates = ["ready", "open", "draft", "merged"] as const;
type MarkState = typeof markStates[number];
type PullState = MarkState | "hidden";
export type SessionPullMark = { state: MarkState; words: string };

function pullState(item: ForgeItem): PullState {
  if (item.node.kind !== "pr") return "hidden";
  if (item.state === "open") return item.draft ? "draft" : canMerge(item) ? "ready" : "open";
  return item.state === "merged" ? "merged" : "hidden";
}

/** No conflicts, no check failing or running, and no review still needed (#10249), as SessionPulls.State.canMerge. */
export function canMerge(item: Pick<ForgeItem, "mergeable" | "checks" | "review">): boolean {
  if (item.mergeable !== "mergeable") return false;
  if (item.checks !== undefined && item.checks !== "passing" && item.checks !== "none") return false;
  return item.review !== "changes_requested" && item.review !== "review_required";
}

/** The first state present sets the icon. Help lists the requests by state. */
function pullMark(refs: readonly SessionRefInput[]): SessionPullMark | null {
  const groups = markStates.flatMap((state) => {
    const matching = refs.filter((ref) => kept.get(refKey(ref)) === state);
    if (matching.length === 0) return [];
    const numbers = matching.map((ref) => workRefWord({ ref, owner: "agent", addedAt: 0 as unknown as WireDate })).join(", ");
    const label = state === "ready" ? "Ready to merge" : state[0]!.toUpperCase() + state.slice(1);
    const noun = matching.length === 1 ? "pull request" : "pull requests";
    return [{ state, words: `${label} ${noun} ${numbers}` }];
  });
  const first = groups[0];
  return first ? { state: first.state, words: groups.map((group) => group.words).join(". ") } : null;
}

export const sessionPullMarks = signal<Readonly<Record<string, SessionPullMark>>>({});

/** The turn each session was last read at. */
const asked = new Map<string, string>();
/** Each ref's last known state. */
const kept = new Map<string, PullState>();
/** The most refs kept; the oldest goes first. */
export const keptPulls = 500;

function keep(key: string, state: PullState): void {
  kept.delete(key);
  // In memory only, at most keptPulls: the oldest goes first.
  kept.set(key, state);
  while (kept.size > keptPulls) kept.delete(kept.keys().next().value!);
}

function say(id: string, mark: SessionPullMark | null): void {
  const now = sessionPullMarks.peek();
  if (now[id]?.state === mark?.state && now[id]?.words === mark?.words) return;
  const next = { ...now };
  if (mark === null) delete next[id];
  else next[id] = mark;
  sessionPullMarks.value = next;
}

/**
 * Reads a session's pull requests when its refs or its state changed, with `read` (forge/pull on its machine). A read
 * that fails keeps what the row said and forgets the turn, so the next call reads again with the same turn (#10085): a
 * browser's first read can go before its machine takes it into its lock. False when a read failed.
 */
export async function loadSessionPulls(agent: Agent, read: (node: LineageNode) => Promise<ForgeItem>): Promise<boolean> {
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
    const state = kept.get(key);
    if (state === "merged" || state === "hidden") continue;
    const node = pullNode(ref);
    if (!node) continue;
    try {
      keep(key, pullState(await read(node)));
    } catch {
      // Not kept: the next call reads it again.
      failed = true;
    }
    if (asked.get(agent.id) !== turn) return true;
  }
  if (failed) asked.delete(agent.id);
  say(agent.id, pullMark(refs));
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
  sessionPullMarks.value = {};
}
