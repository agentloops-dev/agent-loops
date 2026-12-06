// The words and figures of what was the Console (#1804, admins only: people, machines, requests,
// audit, team workflows) and of Reports (everyone, scoped by role), each a page in its section of the
// bar since #2141 (model/nav.ts). The Mac window and the Remote draw the Me scope of Reports already
// (Cost, Time, Pool), and leave the admins' pages to the web.
import type { Budget, BudgetMode, BudgetPeriod, BudgetRequest, BudgetScope, ChannelLinkRequest, FleetMachine, LiveAgent, LiveBoard, ReportPolicy, TeamBot, TeamBotRun } from "../protocol/generated";
import { dollars } from "./teamGroups";
import { money } from "./limits";
import { CallFailed } from "../wire/link";
import type { Store } from "./store";

/** Whether this person is an admin of the control plane, from the store's one people list (#2055): null until it answers. */
export function adminOf(store: Store): boolean | null {
  const list = store.people.value;
  if (list) return list.admin;
  return store.peopleFailure.value ? false : null;
}

export interface Section {
  id: string;
  title: string;
  /** One line on what the page is for. */
  about: string;
  /** Under which heading of its section's list it goes. */
  group: string;
  built: boolean;
  /** A tab of another page (#6884): it has an address, and no row in the list. */
  tabOf?: string;
}

/** Reports ▸ Store sizes' page (#6907): about the stores, not about work, so it has no lens. */
export const storesID = "stores";

/** Reports' pages, grouped by the question each answers (#5280, spec #5276 option A): Cost (one page with the tabs
 * Spend, Tokens, Time and Statement, #6884, #5526), Output, Plan and Use. Each takes the lens bar's lenses: Me, a project and the organisation (#5279). Planning went into Delivery,
 * Forecast and Estimates; Usage and Multiplier into the Me lens of Spend, Time and Outcomes; Features to Status. */
export const reportSections: readonly Section[] = [
  { id: "spend", title: "Cost", about: "Cost, tokens and time by person, folder, machine and runtime.", group: "Cost", built: true },
  { id: "tokens", title: "Tokens", about: "The tokens used, by person, folder, machine and runtime.", group: "Cost", built: true, tabOf: "spend" },
  { id: "time", title: "Time", about: "Where the agents’ time goes: working, or waiting for a person.", group: "Cost", built: true, tabOf: "spend" },
  { id: "statement", title: "Statement", about: "A month’s spend for finance, yours, a project’s, the organisation’s or a cost centre’s, as a FOCUS CSV.", group: "Cost", built: true, tabOf: "spend" },
  { id: "outcomes", title: "Outcomes", about: "What the agents shipped: pull requests opened, merged and reverted, and the cost of each.", group: "Output", built: true },
  { id: "delivery", title: "Delivery", about: "What the work cost and delivered: the cost of a merged pull request, waste, lead time, the DORA figures, and each issue and release.", group: "Output", built: true },
  { id: "forecast", title: "Forecast", about: "What comes next: the burn against each allowance, the spend at this pace, service levels, when each open epic lands, and What if.", group: "Plan", built: true },
  { id: "estimates", title: "Estimates", about: "How the estimates and the forecasts scored against what happened.", group: "Plan", built: true },
  { id: "adoption", title: "Adoption", about: "Who uses the agents each week, and which runtimes and workflows.", group: "Use", built: true },
  { id: "runtimes", title: "Runtimes", about: "Which runtime earns its cost: cost per merged pull request, and the sessions that failed.", group: "Use", built: true },
  { id: "workflows", title: "Workflows", about: "Each workflow’s runs, its failed runs, and the cost of a run.", group: "Use", built: true },
  { id: storesID, title: "Store sizes", about: "How much space each store uses, how much of its limits that is, and when it was measured.", group: "Storage", built: true },
  { id: "saved", title: "Saved Views", about: "Your saved views, each to open or copy as a digest.", group: "Saved", built: true },
];

/** Status ▸ Features (#2165; was Reports ▸ Features until #5280): product telemetry of the person's own machines, with no lens. */
export const featuresSection: Section = { id: "features", title: "Features", about: "Which features the apps and agents used on your machines, the least used first.", group: "Status", built: true };

/** The words of a call that failed, for the page. */
export function failedWords(error: unknown): string {
  if (error instanceof CallFailed) {
    return error.code === -32601 ? "This control plane does not have this page. Update it to use it." : error.message;
  }
  return "The control plane can’t be reached.";
}

export const adminsOnly = "This page is for admins. An admin of this control plane can make you one in People ▸ People and Groups.";
export const noRoles = "This control plane keeps no roles. Update it to use this page.";

// Console ▸ Machines (M1): every machine, its owner, state, version and running agents.

export type FleetFilter = "all" | "offline" | "outOfDate";
export const fleetFilters: readonly FleetFilter[] = ["all", "offline", "outOfDate"];
export const fleetFilterTitle: Record<FleetFilter, string> = { all: "All", offline: "Offline", outOfDate: "Out of Date" };
export const fleetFoot = "Each machine says how many of its agents run each time it lists them. The control plane counts them; it never reads what they say.";
export const noMachines = "No machines yet. A person adds one under Machines in the sidebar.";

/** -1, 0 or 1 as dotted version a is older than, the same as or newer than b; 0 for one that is not a number, such as "dev". */
export function compareVersions(a: string, b: string): number {
  const parse = (v: string) => /^v?\d+(\.\d+)*$/.test(v) ? v.replace(/^v/, "").split(".").map(Number) : null;
  const x = parse(a), y = parse(b);
  if (!x || !y) return 0;
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) return Math.sign(d);
  }
  return 0;
}

/** A machine that needs an update: missing what the control plane requires, or older than it. */
export function outOfDate(m: FleetMachine, controlVersion: string | undefined): boolean {
  return m.host.state === "needsUpdate" || (m.host.missing?.length ?? 0) > 0
    || (controlVersion !== undefined && compareVersions(m.host.version, controlVersion) < 0);
}

export function fleetShown(list: readonly FleetMachine[], filter: FleetFilter, controlVersion: string | undefined): FleetMachine[] {
  switch (filter) {
    case "all": return [...list];
    case "offline": return list.filter((m) => m.host.state === "offline");
    case "outOfDate": return list.filter((m) => outOfDate(m, controlVersion));
  }
}

/** "12 machines · 10 online · 2 out of date". */
export function fleetSummary(list: readonly FleetMachine[], controlVersion: string | undefined): string {
  const online = list.filter((m) => m.host.state === "online" || m.host.state === "needsUpdate").length;
  const old = list.filter((m) => outOfDate(m, controlVersion)).length;
  const parts = [list.length === 1 ? "1 machine" : `${list.length} machines`, `${online} online`];
  if (old > 0) parts.push(`${old} out of date`);
  return parts.join(" · ");
}

/** Whose it is: "Bea", "Nightly (bot)", or "Nobody". */
export function ownerWords(m: FleetMachine): string {
  if (!m.ownerName) return "Nobody";
  return m.bot ? `${m.ownerName} (bot)` : m.ownerName;
}

/** What it runs on: its machine provider's name, or its platform ("macOS arm64"). */
export function kindWords(m: FleetMachine): string {
  return m.host.workspace?.providerName || m.host.platform || "Machine";
}

/** Its running agents, or a dash when it never listed them. */
export function runningWords(m: FleetMachine): string {
  return m.running === undefined ? "—" : String(m.running);
}

// Console ▸ Report Policy: the organisation's budget.

export const orgKey = "org";
export const policyFoot = "Amounts are in US dollars. A day or a month is UTC.";
/** Console ▸ Report Policy ▸ Budgets (#5522). */
export const reportBudgetsFoot = "Warn only draws a budget on Reports ▸ Spend, with a warning at 80% and at 100%. " +
  "Stop also makes machines refuse new turns of what it covers until the day or month ends. A turn already running finishes.";
export const noBudgets = "No budgets. Add one for the organisation, a project or a cost centre.";
export const budgetModes = [["warn", "Warn only"], ["stop", "Stop"]] as const;
export const budgetPeriods = [["month", "A month"], ["day", "A day"]] as const;

/** A budget as the page edits it: what it is of ("org", "project:<id>", "centre:<id>"), the amount as typed. */
export interface BudgetDraft {
  of: string;
  amount: string;
  period: BudgetPeriod;
  mode: BudgetMode;
}

/** What a budget is of, as BudgetDraft.of says it. */
export function budgetTarget(b: Pick<Budget, "scope" | "of">): string {
  return b.scope === "org" ? "org" : `${b.scope}:${b.of ?? ""}`;
}

/** The page's rows for the kept budgets (#5522); with none, the organisation's from budgetsUSD (before #5522). */
export function budgetDrafts(p: ReportPolicy): BudgetDraft[] {
  const budgets = p.budgets ?? (p.budgetsUSD[orgKey] ? [{ id: "org:month", scope: "org" as const, amount: p.budgetsUSD[orgKey]!, currency: "USD", period: "month" as const, mode: "warn" as const }] : []);
  return budgets.map((b) => ({ of: budgetTarget(b), amount: budgetInput(b.amount), period: b.period, mode: b.mode }));
}

/** A new row: the first of the choices that has no budget a month yet, Warn only. */
export function newBudgetDraft(rows: readonly BudgetDraft[], choices: readonly string[]): BudgetDraft {
  const of = choices.find((c) => !rows.some((r) => r.of === c && r.period === "month")) ?? choices[0] ?? "org";
  return { of, amount: "", period: "month", mode: "warn" };
}

/** The budgets the rows say, for reports/setPolicy, or why they cannot be kept. A row with no amount is left out. */
export function budgetsOf(rows: readonly BudgetDraft[]): { budgets: Budget[] } | { problem: string } {
  const budgets: Budget[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const usd = budgetValue(row.amount);
    if (usd === null) return { problem: `“${row.amount}” is not an amount of dollars.` };
    if (usd === 0) continue;
    const [scope, ...rest] = row.of.split(":");
    const of = rest.join(":");
    const id = scope === "org" ? `org:${row.period}` : `${scope}:${of}:${row.period}`;
    if (seen.has(id)) return { problem: `There are two budgets ${row.period === "day" ? "a day" : "a month"} for the same thing. Keep one.` };
    seen.add(id);
    budgets.push({ id, scope: scope as BudgetScope, ...(scope === "org" ? {} : { of }), amount: usd, currency: "USD", period: row.period, mode: row.mode });
  }
  return { budgets };
}
/** Console ▸ Report Policy ▸ Seats (#5524). */
export const seatsFoot = "A seat price a month, per person, for a runtime that reports no price or a flat plan. Reports spread it over the days of each person who used the runtime that month, marked Seat spread.";
export const notSaved = "Not saved. Your changes stay here until you save or revert them.";

/** A budget as typed: "250", "1,200.50", "$90"; null for anything else; 0 for nothing. */
export function budgetValue(text: string): number | null {
  const plain = text.trim().replace(/^\$/, "").replace(/,/g, "");
  if (plain === "") return 0;
  if (!/^\d+(\.\d{1,2})?$/.test(plain)) return null;
  return Number(plain);
}

/** A budget as the field shows it. */
export function budgetInput(usd: number): string {
  return Number.isInteger(usd) ? String(usd) : usd.toFixed(2);
}

// Console ▸ Requests (M7).

export const noRequests = "Nothing waits for you.";
export const requestsFoot = "A machine asking to join and a bot stopped at its cap are also sent to every admin’s window, Remote and page as they happen.";

/** "Sam (sam@acme.dev) on Slack wants to be linked to Sam". */
export function linkWords(r: ChannelLinkRequest): string {
  const who = r.name ? (r.email ? `${r.name} (${r.email})` : r.name) : r.identity;
  const to = r.forName ? ` to ${r.forName}` : "";
  return `${who} on ${r.channel} wants to be linked${to}`;
}

// Console ▸ Team Workflows (M6): each bot, the workflows it ran this week, and what runs now.

export const noBots = "No bots yet. Make one in People and Groups: a bot runs a workflow whose runs-on: names it.";
export const teamWorkflowsFoot = "Runs are the triggers each bot claimed in the last 7 days, once each across its machines. Stop… ends one agent on a bot’s machine, after it asks; the workflow runs again at its next trigger.";

/** "2 of 3 machines online". */
export function machineWords(bot: TeamBot): string {
  if (bot.machines === 0) return "No machines";
  return `${bot.online} of ${bot.machines} ${bot.machines === 1 ? "machine" : "machines"} online`;
}

/** "$4.20 today of $50 a day", "$4.20 today", or "At its cap until midnight UTC". */
export function spendWords(bot: TeamBot): string {
  if (bot.capped) return "At its cap until midnight UTC";
  const cap = bot.caps?.dailyUSD;
  return cap !== undefined ? `${dollars(bot.spentTodayUSD)} today of ${dollars(cap)} a day` : `${dollars(bot.spentTodayUSD)} today`;
}

/** Stop…'s question (#3000), as Live Now's Stop… asks first. */
export function teamStopQuestion(bot: TeamBot, run: TeamBotRun): string {
  return `Stop ${bot.name}'s ${run.workflow ?? "agent"} on ${run.hostName}? It stops now; the workflow runs again at its next trigger.`;
}

/** "3 runs", "1 run". */
export function runsWords(runs: number): string {
  return runs === 1 ? "1 run" : `${runs} runs`;
}

// Console ▸ Live Now (#2019, M9): every agent running now on every machine, the most costly
// first, each with Stop (console/stopAgent). Ids and numbers only; no agent's title or words.

/** How many requests wait on the Console's Requests page, each kind counted (#2436: SCIM removals too). */
export function waitingCount(n: { joins: number; links: number; capped: number; governance: number; budgets: number; removals: number }): number {
  return n.joins + n.links + n.capped + n.governance + n.budgets + n.removals;
}

// Ask for More (#3262, spec 998 FR-019): a person at the organisation's budget asks to raise it for today.

export const budgetsTitle = "Budgets";
export const raiseTitle = "Raise for Today";
export const budgetsFoot = "A raise is for one person and today only, kept in the Policy as an exception, and ends at 00:00 UTC.";

/** An admin's line for a waiting ask: "Sam asks for more than today's budget: the release". */
export function budgetRequestWords(r: BudgetRequest): string {
  return `${r.userName} asks for more than today’s budget${r.why ? `: ${r.why}` : ""}`;
}

/** What Raise for Today offers first: twice the budget a day, or nothing when the policy sets none. */
export function raiseDefault(daily: number | undefined): string {
  return daily === undefined ? "" : budgetInput(daily * 2);
}

/** Whether a request is one this person answers, waiting (#5528): the control plane sends each person the ones they
 * answer and their own; a member's own is theirs to wait on, not to answer. A member's people list is themselves. */
export function answersRequest(people: { admin: boolean; people: { id: string }[] } | null, r: BudgetRequest): boolean {
  if (r.state !== "waiting" || !people) return false;
  if (people.admin) return true;
  return r.budget !== undefined && !people.people.some((p) => p.id === r.user);
}

/** A holder's line for a waiting ask of a budget (#5528): "Sam asks for $500 more of Platform's budget: the release". */
export function budgetAskWords(r: BudgetRequest): string {
  const amount = r.amount !== undefined ? `${money(r.amount, r.currency ?? "USD")} more` : "more";
  return `${r.userName} asks for ${amount} of ${r.budgetName ?? "a"}'s budget${r.why ? `: ${r.why}` : ""}`;
}

export const approveTitle = "Approve";
export const askAnswerFoot = "An approved amount is added to the budget until its period ends. The person who asked is told the answer.";

/** The waiting list after a request was made or answered, oldest first. */
export function withBudgetRequest(list: BudgetRequest[], r: BudgetRequest): BudgetRequest[] {
  const rest = list.filter((x) => x.id !== r.id);
  return (r.state === "waiting" ? [...rest, r] : rest).sort((a, b) => a.at - b.at);
}

export const noLive = "No agent is running now on any machine.";
export const liveFoot = "The page asks each online machine for its agents every 15 seconds. A machine that is offline shows what it ran last. Stop… ends one agent, and its owner reads that an admin stopped it. For an incident, Policy’s Stop All Agent Work stops every agent on every machine.";

/** An agent's short id, its first 8 characters, so two of one runtime on one machine can be
 * told apart without its title (#2435). */
export function liveShortID(a: LiveAgent): string {
  return a.agent.slice(0, 8);
}

/** Each Stop's own name, for a screen reader (#2435). */
export function liveStopLabel(a: LiveAgent, runtime: string): string {
  return `Stop ${runtime} ${liveShortID(a)} on ${a.hostName}`;
}

/** What Stop… asks first (#2435): one click must not end the wrong agent. */
export function liveStopQuestion(a: LiveAgent, runtime: string): string {
  return `Stop ${runtime} ${liveShortID(a)} on ${a.hostName} (${a.ownerName})? It stops now, and ${a.ownerName} reads that an admin stopped it.`;
}

/** "Waiting for its person", "Waiting on others", "Starting" or "Working". */
export function liveStateWords(a: LiveAgent): string {
  if (a.state === "waitingOnUser") return "Waiting for its person";
  if (a.waitsOnOthers) return "Waiting on others";
  return a.state === "starting" ? "Starting" : "Working";
}

/** "$4.20", "$4.20 · €1.00", or "Nothing yet". */
export function liveCostWords(cost: Record<string, number> | undefined): string {
  const parts = Object.entries(cost ?? {}).filter(([, v]) => v > 0).sort(([a], [b]) => a.localeCompare(b)).map(([c, v]) => money(v, c));
  return parts.length ? parts.join(" · ") : "Nothing yet";
}

/** "3 agents on 2 machines · $7.50 so far". */
export function liveSummary(board: LiveBoard): string {
  const machines = new Set(board.agents.map((a) => a.host)).size;
  const cost: Record<string, number> = {};
  for (const a of board.agents) for (const [c, v] of Object.entries(a.costToDate ?? {})) cost[c] = (cost[c] ?? 0) + v;
  const agents = board.agents.length === 1 ? "1 agent" : `${board.agents.length} agents`;
  const on = machines === 1 ? "1 machine" : `${machines} machines`;
  const spent = liveCostWords(cost);
  return spent === "Nothing yet" ? `${agents} on ${on}` : `${agents} on ${on} · ${spent} so far`;
}

/** Each machine with agents running, the most agents first: for Stop All on a machine. */
export function liveMachines(board: LiveBoard): { host: string; hostName: string; ownerName: string; agents: LiveAgent[] }[] {
  const machines = new Map<string, { host: string; hostName: string; ownerName: string; agents: LiveAgent[] }>();
  for (const a of board.agents) {
    const m = machines.get(a.host) ?? { host: a.host, hostName: a.hostName, ownerName: a.ownerName, agents: [] };
    machines.set(a.host, m);
    m.agents.push(a);
  }
  return [...machines.values()].sort((a, b) => b.agents.length - a.agents.length || a.hostName.localeCompare(b.hostName));
}
