// Work ▸ Next (#5691, epic #5687; #8276, epic #8210): the open epics of one project's folder, in the order of forge/next
// (#5689) with level epic, the order Autopilot starts their leads in. Each row says Starts next, Running (with its
// lead) or Waits: <reason>. An opened row reads that epic's children. A Mac + web page; the Mac's window draws it too.
import type { AutopilotLog, AutopilotLogEntry, AutopilotRow, AutopilotStatus, ForgeNextRow, LineageNode, WireDate } from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";
import { lastUpdateAge } from "./lastUpdate";
import { shortAge } from "./work";
import type { WorkProject } from "./work";

/** The page's own state, in its address: #/work/next?project=<id>, or ?folder=<path> from the Mac. Every issue is in an
 * epic (#7033), and the epic is what starts or waits (#8276), so there is no level or epic. */
export interface NextChoice {
  project: string;
}

/** The address's words: the project, or a folder's path, which the Mac's link names. An older address's epic and level
 * are not read. */
export function parseNextQuery(query: string | undefined, projects: readonly WorkProject[]): NextChoice {
  const q = new URLSearchParams(query ?? "");
  const folder = q.get("folder");
  return { project: q.get("project") ?? (folder ? projectOfFolder(projects, folder) ?? "" : "") };
}

/** The address's words for a choice, each left out while it is its default. */
export function nextQuery(c: NextChoice): string {
  const q = new URLSearchParams();
  if (c.project) q.set("project", c.project);
  return q.toString();
}

/** A folder's path, with no slash at its end: as workFolderKey writes it after the host. */
const pathOf = (key: string) => key.slice(key.indexOf("|") + 1);
const trimmed = (path: string) => path.replace(/(.)\/+$/, "$1");

/** The project that holds a folder at `path` on any machine: the Mac names its folder by path, as its host id may not
 * be the one this page knows. */
export function projectOfFolder(projects: readonly WorkProject[], path: string): string | undefined {
  const want = trimmed(path);
  return projects.find((p) => [...p.folders].some((f) => pathOf(f) === want))?.id;
}

/** The project's folders that a machine in `hosts` reads, as forge/next asks them: the host, then the folder's path.
 * The first machine of `hosts` first, so the window's own Mac goes before the others when it is there. */
export function nextFolders(project: WorkProject | undefined, hosts: readonly string[]): { host: string; folder: string }[] {
  if (!project) return [];
  const out: { host: string; folder: string }[] = [];
  for (const host of hosts) {
    for (const key of project.folders) if (key.slice(0, key.indexOf("|")) === host) out.push({ host, folder: pathOf(key) });
  }
  return out;
}

/** The epic as forge/next takes it, from its lineage ref (`github:issue:owner/repo#12`). */
export function epicNode(ref: string): LineageNode | undefined {
  const kind = ref.split(":")[1];
  return ref && kind ? { kind, ref } : undefined;
}

/** The reasons for a row's place, as one line: priority high · milestone Work, due 20 Nov · oldest. */
export const reasonsWords = (row: ForgeNextRow) => row.reasons.join(" · ");

/** The item's short number: #5691, or a Linear or Jira key as it is. */
export function itemNumber(ref: string): string {
  const hash = ref.lastIndexOf("#");
  return hash >= 0 ? `#${ref.slice(hash + 1)}` : ref.slice(ref.lastIndexOf(":") + 1);
}

export const onHoldTitle = "On hold";
export const openLead = "Open lead";
export const leadHelp = "Open the epic's lead session";
export const childrenTitle = "Ready children, in the order its lead takes them";
export const noChildren = "Nothing in this epic is ready or waiting.";
export const readingChildren = "Reading its children…";
export const noMachine = "No machine reads a forge";
export const noProjectTitle = "No project reads a forge";
export const noProject = "Add a folder whose repo is on a forge, and its ready work shows here.";
export const placeHelp = "Its place in the order: on hold last, then priority, the milestone’s due date and the oldest";

/** The line under Next's title (wireframes v2, #8276). */
export const pageLine = "The epics Autopilot works on, in the order it starts them, and why each one waits.";
export const childrenRead = "read when opened";

/** The middle of a page with no row. */
export const emptyTitle = "No open epics";
export const emptyLine = "An open issue with the epic label shows here, in the order Autopilot starts their leads.";

/** What a machine said when its Dragon Rider has no forge/next: it is older than #5689. */
export function nextProblem(words: string): string {
  return /method not found|unknown method|no such method/i.test(words) ? "This machine’s Dragon Rider is older than Work ▸ Next. Update it." : words;
}

// Autopilot (#5905, epic #5897): what it starts next and why each item waits, from autopilot/status (#5898).

/** The strip at the top: Off, or On with when it last ran, or Paused with the oldest pause's reason and age. */
export function autopilotStrip(st: AutopilotStatus | null, now: number): { text: string; paused: boolean } | null {
  if (!st) return null;
  if (st.mode === "off") return { text: "Autopilot: Off · nothing starts on its own", paused: false };
  const paused = st.rows.filter((r) => r.state === "paused").sort((a, b) => fromWireDate(a.since).getTime() - fromWireDate(b.since).getTime())[0];
  if (paused) return { text: `Paused: ${pausedReason(paused.reason)} for ${ageWords(fromWireDate(paused.since).getTime(), now)}`, paused: true };
  const mode = st.mode === "high" ? "On, high priority only" : "On";
  return { text: st.lastRunAt ? `Autopilot: ${mode} · last run ${ageWords(fromWireDate(st.lastRunAt).getTime(), now)} ago` : `Autopilot: ${mode} · not run yet`, paused: false };
}

/** "2 min", "3 h": how long ago, without "ago". */
function ageWords(t: number, now: number): string {
  const age = shortAge(Math.max(0, (now - t) / 1000));
  return age === "now" ? "a moment" : age;
}

/** Autopilot's row for an item: its status rows name an item as the forge does (#123). */
export function autopilotRowOf(st: AutopilotStatus | null, ref: string): AutopilotRow | undefined {
  const number = itemNumber(ref);
  return st?.rows.find((r) => r.ref === number || r.ref === ref);
}

/** "main red" for "paused: main red". */
export const pausedReason = (reason: string) => reason.replace(/^paused: /, "");

/** Whether nothing blocks the row: ready is said in the blocked view, and absent from an older machine's rows. */
export const isReady = (row: ForgeNextRow) => row.ready !== false && !row.onHold;

/** "blocked by #12, #14": the row's open blockers, by number. */
export function blockedWords(row: ForgeNextRow): string {
  const refs = (row.waitsFor ?? []).map((w) => itemNumber(w.ref));
  return refs.length === 0 ? "blocked" : `blocked by ${refs.join(", ")}`;
}

/** A row's state (#8276): Starts next, Running with its lead, or Waits: <reason>, and the ref Resume sends. */
export type NextState = { kind: "startsNext" } | { kind: "running"; lead?: string | undefined } | { kind: "waits"; why: string; resume?: string };

export function stateWords(s: NextState): string {
  return s.kind === "startsNext" ? "Starts next" : s.kind === "running" ? "Running" : `Waits: ${s.why}`;
}

/** A row's state. A pause comes first, as Resume is on it; then a blocker and on hold, which the forge says; then
 * Autopilot's reason. The first epic that is ready and that Autopilot has no row for Starts next. Null when Autopilot is
 * off and nothing blocks the row: the strip says it is off. */
export function rowState(st: AutopilotStatus | null, row: ForgeNextRow, starts: boolean): NextState | null {
  const on = !!st && st.mode !== "off";
  const a = on ? autopilotRowOf(st, row.item.node.ref) : undefined;
  if (a?.state === "paused") return { kind: "waits", why: pausedReason(a.reason), resume: a.ref };
  if (row.ready === false) return { kind: "waits", why: blockedWords(row) };
  if (row.onHold) return { kind: "waits", why: "on hold" };
  if (!on) return null;
  // A started row for an epic that is in the list again is a lead that ended: it waits.
  if (a?.state === "waiting" && a.reason) return { kind: "waits", why: a.reason };
  return starts ? { kind: "startsNext" } : { kind: "waits", why: "its turn" };
}

/** The ref of the first ready row that Autopilot has no row for: the epic it starts next. */
export function startsNext(st: AutopilotStatus | null, rows: readonly ForgeNextRow[]): string | undefined {
  if (!st || st.mode === "off") return undefined;
  return rows.find((r) => isReady(r) && !autopilotRowOf(st, r.item.node.ref))?.item.node.ref;
}

/** The epics whose lead Autopilot started and that are not in the list (#8276): a lead takes its epic, so forge/next
 * leaves it out. The newest first, as the status has them, once each. */
export function runningLeads(st: AutopilotStatus | null, rows: readonly ForgeNextRow[]): AutopilotRow[] {
  if (!st) return [];
  const listed = new Set(rows.flatMap((r) => [r.item.node.ref, itemNumber(r.item.node.ref)]));
  const seen = new Set<string>();
  return st.rows.filter((r) => {
    if (r.kind !== "lead" || r.state !== "started" || !r.session || listed.has(r.ref) || seen.has(r.ref)) return false;
    seen.add(r.ref);
    return true;
  });
}

/** A child's words in an opened epic: "Ready: next for the lead" for the first that is ready, Ready, or what it
 * waits for. */
export function childWords(row: ForgeNextRow, first = false): string {
  if (row.ready === false) return `Waits: ${blockedWords(row)}`;
  if (row.onHold) return "Waits: on hold";
  return first ? "Ready: next for the lead" : "Ready";
}

/** The ref of an opened epic's first ready child: the one its lead takes next. */
export const firstReady = (rows: readonly ForgeNextRow[]) => rows.find(isReady)?.item.node.ref;

/** The opened epic's rows, with blocked issues hidden until the person asks to see them. */
export function visibleChildren(rows: readonly ForgeNextRow[], showBlocked: boolean): ForgeNextRow[] {
  return showBlocked ? [...rows] : rows.filter((row) => row.ready !== false);
}

/** The line under a state, where there is one more thing to say: when a place is free, or the first blocker's title
 * and its row in the list. */
export function stateDetail(state: NextState | null, row: ForgeNextRow, rows: readonly ForgeNextRow[], running = 0): string | undefined {
  if (state?.kind === "startsNext") return "when a place is free";
  if (state?.kind !== "waits" || !state.why.startsWith("blocked by")) return undefined;
  const first = row.waitsFor?.[0];
  if (!first) return undefined;
  const title = first.title || itemNumber(first.ref);
  const i = rows.findIndex((r) => r.item.node.ref === first.ref);
  return i >= 0 ? `${title}, row ${running + i + 1}` : title;
}

/** The line under a row's title: "#790 · priority high · no size · 3 of 7 children closed". */
export function rowLine(row: ForgeNextRow): string {
  const parts = [itemNumber(row.item.node.ref)];
  const why = reasonsWords(row);
  if (why) parts.push(why);
  const p = row.item.progress;
  if (p && p.total > 0) parts.push(`${p.done} of ${p.total} children closed`);
  return parts.join(" · ");
}

/** Next's summary: Autopilot's mode or its pause, the epic it starts next, and the latest decision, which opens
 * Work ▸ Autopilot activity. */
export interface NextSummary { head: string; paused: boolean; starts?: string; lastRun?: string }

export function nextSummary(st: AutopilotStatus | null, starts: ForgeNextRow | undefined, log: AutopilotLog | null, now = Date.now()): NextSummary | null {
  const strip = autopilotStrip(st, now);
  if (!st || !strip) return null;
  const head = !strip.paused && st.mode !== "off" ? st.mode === "high" ? "Autopilot: On, high priority only" : "Autopilot: On" : strip.text;
  const out: NextSummary = { head, paused: strip.paused };
  if (starts) out.starts = `Starts next: ${itemNumber(starts.item.node.ref)} ${starts.item.title}`;
  const entry = log?.entries[0];
  if (entry) out.lastRun = latestDecision(entry, st.lastRunAt, now);
  else if (st.mode !== "off") out.lastRun = st.lastRunAt ? `Last run ${lastUpdateAge(fromWireDate(st.lastRunAt).getTime(), now)}` : "Not run yet";
  return out;
}

export const resumeTitle = "Resume";
export const resumeHelp = "Autopilot may start this epic's work again";

/** Work ▸ Autopilot activity's words (#8185, #8276). */
export const activitySession = "Session";
export const activityNever = "Autopilot has not run in this folder yet.";
const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Last run 3 min ago: started nothing: capacity near". lastRun is a WireDate, when it last looked. */
export function latestDecision(entry: AutopilotLogEntry, lastRun: WireDate | undefined, now = Date.now()): string {
  const at = fromWireDate(lastRun ?? entry.at).getTime();
  return `Last run ${lastUpdateAge(at, now)}: ${activityPhrase(entry)}`;
}

export function activityPhrase(entry: AutopilotLogEntry): string {
  switch (entry.kind) {
    case "skipped":
      return `started nothing: ${entry.reason}`;
    case "startedLead":
      return `started a lead for ${activitySubject(entry)} (${activityRank(entry)})`;
    case "startedLane": {
      const on = entry.machine ? ` on ${entry.machine}` : "";
      const rank = entry.place !== undefined ? ` (${activityRank(entry)})` : "";
      return `started a lane for ${activitySubject(entry)}${on}${rank}`;
    }
    case "paused":
      return `paused ${activitySubject(entry)}: ${entry.reason}`;
    case "resumed":
      return entry.reason ? `resumed ${activitySubject(entry)}: ${entry.reason}` : `resumed ${activitySubject(entry)}`;
  }
}

/** 24-hour. The same day is HH:mm; any other day leads with "2 Dec". */
export function activityClock(at: number, now: number): string {
  const day = new Date(at);
  const today = new Date(now);
  const hh = String(day.getHours()).padStart(2, "0");
  const mm = String(day.getMinutes()).padStart(2, "0");
  const same = day.getFullYear() === today.getFullYear() && day.getMonth() === today.getMonth() && day.getDate() === today.getDate();
  return same ? `${hh}:${mm}` : `${day.getDate()} ${months[day.getMonth()]} ${hh}:${mm}`;
}

function activitySubject(entry: AutopilotLogEntry): string {
  const ref = entry.ref ?? "";
  if (ref === "main") return "main";
  if (!ref) return "the item";
  const number = itemNumber(ref);
  return entry.role === "lead" ? `epic ${number}` : number;
}

function activityRank(entry: AutopilotLogEntry): string {
  if (entry.place === 1 || entry.reason === "top of forge/next") return "top of forge/next";
  if (entry.place !== undefined) return `place ${entry.place} in forge/next`;
  return entry.reason;
}

// Work ▸ Autopilot activity (#8276): its own page, with filters by kind and by epic.

export const activityPageLine = "What Autopilot started, paused, resumed or skipped on each run, and why. Newest first. The last 200 runs.";
export const activityEmpty = "Nothing matches these filters.";
export const activityNotRead = "Could not read what Autopilot did";

/** The kind filter: All, Started (a lead or a lane), Paused, Resumed, Skipped. */
export type ActivityKind = "all" | "started" | "paused" | "resumed" | "skipped";
export const activityKinds: readonly ActivityKind[] = ["all", "started", "paused", "resumed", "skipped"];
export const activityKindTitle: Record<ActivityKind, string> = { all: "All", started: "Started", paused: "Paused", resumed: "Resumed", skipped: "Skipped" };

function holds(kind: ActivityKind, k: AutopilotLogEntry["kind"]): boolean {
  if (kind === "all") return true;
  if (kind === "started") return k === "startedLead" || k === "startedLane";
  return k === kind;
}

/** The entries the filters keep, newest first. An empty epic is any. */
export function filteredActivity(entries: readonly AutopilotLogEntry[], kind: ActivityKind, epic: string): AutopilotLogEntry[] {
  return entries.filter((e) => holds(kind, e.kind) && (!epic || e.ref === epic));
}

/** The Epic filter's choices: the epics the log names, each once, in the log's order. */
export function activityEpics(entries: readonly AutopilotLogEntry[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const e of entries) {
    if (e.role !== "lead" || !e.ref || e.ref === "main" || seen.has(e.ref)) continue;
    seen.add(e.ref);
    out.push(e.ref);
  }
  return out;
}

/** The What cell: Started lead, Started lane, Paused, Resumed, Skipped, or Started nothing. */
export function activityWhat(e: AutopilotLogEntry): string {
  switch (e.kind) {
    case "startedLead": return "Started lead";
    case "startedLane": return "Started lane";
    case "paused": return "Paused";
    case "resumed": return "Resumed";
    case "skipped": return e.ref ? "Skipped" : "Started nothing";
  }
}

/** The Epic cell: the item's number, "main", or nothing. */
export const activityItem = (e: AutopilotLogEntry) => !e.ref ? "" : e.ref === "main" ? "main" : itemNumber(e.ref);

/** The Why cell: the reason, with where it started a lane. */
export function activityWhy(e: AutopilotLogEntry): string {
  if (e.kind === "startedLane" && e.machine) return e.reason ? `${e.reason} · on ${e.machine}` : `on ${e.machine}`;
  return e.reason;
}
