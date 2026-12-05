// Machine groups from a provider's autoscale pools (#7973, port of #7972, epic #6840): the words, the
// cache and the actions of Settings ▸ Machine Providers' groups and the group's page. The words are
// MachineGroupWords' (Packages/AgentsKit, MachineGroupWords.swift) and the cache is MachineGroupCache's:
// groups by id, members as lists of ids with the members kept once by key, kept by
// control/machineGroupChanged, with an edit drawn at once and put back when the control plane refuses it.
// A screen never calls the provider: it reads this and says "Last update" from `readAt`. The cache is kept
// in IndexedDB (workCache.ts, page "machine-groups"), so a page seen before draws at once.
import { signal } from "@preact/signals";
import type {
  ControlMachine, MachineEnvironment, MachineGroup, MachineGroupDiscovered, MachineGroupGet, MachineGroupDiscovery, MachineGroupHistory,
  MachineGroupHistoryEvent, MachineGroupInstallApproval, MachineGroupInstallCounts, MachineGroupInstallState, MachineGroupMember, MachineGroupRegister, MachineGroupSummary, MachineRef,
  ProviderID, ProviderSummary,
} from "../protocol/generated";
import type { Caller } from "../protocol/methods";
import { CallFailed } from "../wire/link";
import { describe } from "./errors";
import { keepWork, keptWorkRead } from "./workCache";

export type GroupFields = Omit<MachineGroupSummary, "memberCount" | "machineCount">;
export interface GroupCounts { memberCount: number; machineCount: number }

export const environments: readonly MachineEnvironment[] = ["development", "test", "staging", "production"];

/** Where sessions may start when no policy layer sets `sessionEnvironments` (data model §4). */
export const defaultSessionEnvironments: readonly MachineEnvironment[] = ["development", "test"];

const titles: Record<MachineEnvironment, string> = { development: "Development", test: "Test", staging: "Staging", production: "Production" };
export const environmentTitle = (environment: MachineEnvironment): string => titles[environment];

const plural = (n: number, one: string, many: string) => n === 1 ? `1 ${one}` : `${n} ${many}`;

export const groupWords = {
  sectionTitle: "Machine groups",
  discover: "Discover Groups…",
  changed: "This group changed. Look at it again.",
  choose: "Choose an environment",
  registerNote: "Registration lists the members. The group owner can approve installation later.",
  emptyTitle: "No registered machine groups",
  noMembers: "No members",
  historyNote: "Read when opened",
  stopNote: "Agent Loops stops starting installs for this group. The installed machines stay.",
  approvalTitle: "Approve agentsd installation?",
  linkTitle: "Link an existing machine?",
  allEnvironments: "All environments",
  allGroups: "All machine groups",
} as const;

export const emptyLine = (provider: string) => `Discover autoscale pools from ${provider}.`;
export const registeredLine = (count: number) => plural(count, "registered group", "registered groups");

/** A group's row on the provider card: "Staging · 8 members · 4 installed", or "Install approval required". */
export function groupLine(group: GroupFields, counts?: GroupCounts): string {
  const parts = [environmentTitle(group.environment)];
  if (counts) {
    parts.push(plural(counts.memberCount, "member", "members"));
    parts.push(group.install ? `${counts.machineCount} installed` : "Install approval required");
  } else if (!group.install) parts.push("Install approval required");
  if (group.listProblem) parts.push(`Couldn’t list: ${group.listProblem}`);
  return parts.join(" · ");
}

export const allowsSessions = (environment: MachineEnvironment, allowed: readonly MachineEnvironment[] = defaultSessionEnvironments) =>
  allowed.includes(environment);

export const sessionsLine = (environment: MachineEnvironment, allowed: readonly MachineEnvironment[] = defaultSessionEnvironments) =>
  allowsSessions(environment, allowed) ? "Sessions allowed" : "Sessions blocked by policy · agentsd reports its version";

export function installLine(install?: MachineGroupInstallApproval, approver?: string): string {
  if (!install) return "Approval required · Agent Loops lists members";
  return `${approver ? `Approved by ${approver}` : "Approved"} · Install on new members is ${install.newMembers ? "on" : "off"}`;
}

const countedStates: readonly MachineGroupInstallState[] = ["installed", "installing", "queued", "failed"];

/** "500 listed · 312 installed · 4 installing · 180 queued · 4 failed · Desired 500 · Min 100 · Max 500", with the install states the control plane counted (#8128). */
export function membersLine(group: GroupFields, listed: number, installs?: MachineGroupInstallCounts): string {
  const parts = [`${listed} listed`];
  if (installs) for (const state of countedStates) if (installs[state] > 0) parts.push(`${installs[state]} ${state}`);
  if (group.desired !== undefined) parts.push(`Desired ${group.desired}`);
  if (group.min !== undefined) parts.push(`Min ${group.min}`);
  if (group.max !== undefined) parts.push(`Max ${group.max}`);
  return parts.join(" · ");
}

export type MemberState = "installed" | "installing" | "queued" | "failed" | "awaitingApproval" | "notRunning" | "noAddress" | "possibleMatch" | "linked";

export const memberStateWords: Record<MemberState, string> = {
  installed: "Installed", installing: "Installing", queued: "Queued", failed: "Install failed", awaitingApproval: "Awaiting approval",
  notRunning: "Waiting for member to run", noAddress: "Waiting for an address", possibleMatch: "Possible match", linked: "Linked",
};

/** What a member's row says: a member with a machine is installed (or linked, with no install of ours); one with none, by its install, or what it waits for. */
export function memberState(member: MachineGroupMember, approved: boolean, possibleMatch: boolean): MemberState {
  if (member.machine !== undefined) return member.install ? "installed" : "linked";
  switch (member.install?.state) {
    case "installed": return "installed";
    case "installing": return "installing";
    case "failed": return "failed";
    case "waiting": return member.state === "running" ? "queued" : "notRunning";
    default: break;
  }
  if (possibleMatch) return "possibleMatch";
  if (!approved) return "awaitingApproval";
  if (member.state !== "running") return "notRunning";
  if (member.address === undefined) return "noAddress";
  return "queued";
}

/** The dot's tone of a member's state, as the window's StateTint. */
export function memberTone(state: MemberState): "online" | "attention" | "failure" | "none" {
  switch (state) {
    case "installed": case "linked": return "online";
    case "installing": case "queued": case "possibleMatch": return "attention";
    case "failed": return "failure";
    default: return "none";
  }
}

export const providerState = (state: string): string => state === "" ? "Unknown" : state.charAt(0).toUpperCase() + state.slice(1);

/** The machines that may be this member (data model §5): with its name, in no group and linked to no provider. Link… asks. */
export function possibleMatches(member: MachineGroupMember, among: readonly ControlMachine[]): ControlMachine[] {
  if (member.machine !== undefined || member.install !== undefined) return [];
  return among.filter((m) => m.group === undefined && m.workspace === undefined && m.name === member.name);
}

export const failedLine = (member: MachineGroupMember) => `Install failed on ${member.name} after 3 attempts.`;

/** The banner with every failed member counted (#8128): one by its name when the page has it, else how many. */
export function failedCountLine(count: number, member?: MachineGroupMember): string {
  if (count <= 1 && member) return failedLine(member);
  return `Install failed on ${plural(count, "member", "members")} after 3 attempts.`;
}

/** The member filter's choices (#8128): every member, or one install state. */
export const installStates: readonly MachineGroupInstallState[] = ["installed", "installing", "queued", "failed", "waiting"];
const filterTitles: Record<MachineGroupInstallState, string> = {
  installed: "Installed", installing: "Installing", queued: "Queued", failed: "Install failed", waiting: "Waiting",
};
export const filterTitle = (state?: MachineGroupInstallState) => state ? filterTitles[state] : "All members";
export const filterWords = {
  searchPrompt: "Search members", noMatches: "No members match", clearFilter: "Show All Members", showFailed: "Show Failed Members",
} as const;
/** Under a filtered member list: "4 of 500 members match". */
export const matchedLine = (matched: number, listed: number) => `${matched} of ${listed} ${listed === 1 ? "member matches" : "members match"}`;

/** What a group's page shows (#8128): one install state, a name search, or both. The control plane filters before it pages. */
export interface MemberFilter { install?: MachineGroupInstallState | undefined; search: string }
export const filterIsEmpty = (f?: MemberFilter) => !f || (f.install === undefined && f.search.trim() === "");

export const approvalHeader = (group: GroupFields, provider: string) => `${group.name} · ${provider} · ${environmentTitle(group.environment)}`;
export const approvalCount = (members: number) => `${plural(members, "member", "members")}. Installation starts on running members with an address.`;

export function approvalNote(carrier: string, user: string, environment: MachineEnvironment,
  allowed: readonly MachineEnvironment[] = defaultSessionEnvironments): string {
  const sessions = allowsSessions(environment, allowed)
    ? `${environmentTitle(environment)} policy allows sessions.`
    : `${environmentTitle(environment)} policy blocks sessions. agentsd reports its version.`;
  return `${carrier} connects over SSH and installs agentsd as ${user === "" ? "the ssh user" : user}, without sudo. This approval covers each eligible member. ${sessions}`;
}

export const keyNote = (carrier: string) => `Add the SSH public key of ${carrier} to the pool template, so it can connect to each member.`;
/** The approval's key note when the carrying machine said no ssh public key (#8093). */
export const keyMissingNote = (carrier: string) =>
  `${carrier} has no SSH public key to show. Make one on it with ssh-keygen -t ed25519 and update or restart agentsd there. Then add the key to the pool template.`;
export const copyPublicKey = "Copy Public Key";

/** Why an ssh user or port can't be saved; undefined when they can. */
export function sshProblem(user: string, port: string): string | undefined {
  const u = user.trim();
  if (u === "") return "Type the SSH user.";
  if (/[\s@]/.test(u)) return "Type only the user name, with no spaces or @.";
  const p = port.trim();
  if (p !== "" && !(/^\d+$/.test(p) && Number(p) >= 1 && Number(p) <= 65535)) return "Type a port from 1 to 65535.";
  return undefined;
}

export const stopTitle = (group: string) => `Stop installs for ${group}?`;
export const environmentNow = (environment: MachineEnvironment) =>
  `Current environment is ${environmentTitle(environment)}. All group machines inherit the new environment.`;
export const runningStop = (running: number) => running === 1 ? "1 running session will stop." : `${running} running sessions will stop.`;

export function allowedLine(allowed: readonly MachineEnvironment[] = defaultSessionEnvironments): string {
  const names = allowed.map(environmentTitle);
  const list = names.length <= 1 ? (names[0] ?? "no environment") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  return `The effective policy allows ${list}.`;
}

export const conflictLine = (asked: MachineEnvironment, now: MachineEnvironment) =>
  `Current environment is ${environmentTitle(now)}. Your requested environment was ${environmentTitle(asked)}.`;
export const removeTitle = (group: string) => `Remove ${group}?`;

export function removeNote(machines: number, environment: MachineEnvironment): string {
  if (machines === 0) return "Agent Loops stops listing this group.";
  return `Agent Loops stops listing this group. The ${machines === 1 ? "linked machine keeps its" : `${machines} linked machines keep their`} ${environmentTitle(environment)} environment.`;
}

export const removeMachines = (machines: number) =>
  machines === 1 ? "Also remove the machine from Agent Loops" : `Also remove the ${machines} machines from Agent Loops`;
export const removeProvider = (provider: string) => `The pool and its members stay in ${provider}.`;
export const linkNote = (member: string, provider: string) => `${provider} lists ${member}. Its name matches a machine already in Agent Loops.`;

export function linkAfter(group: string, environment: MachineEnvironment,
  allowed: readonly MachineEnvironment[] = defaultSessionEnvironments): string {
  const base = `The machine will join ${group} and use ${environmentTitle(environment)} policy.`;
  return allowsSessions(environment, allowed) ? base : `${base} Running sessions that policy blocks will stop.`;
}

export const historyTitle = (event: MachineGroupHistoryEvent) => event.description || providerState(event.state);

export function poolChoice(pool: MachineGroupDiscovered): string {
  if (pool.registered) return `${pool.name} (registered)`;
  return pool.desired !== undefined ? `${pool.name} (desired ${pool.desired})` : pool.name;
}

export const discoveryMore = (more?: number) => more && more > 0 ? `And ${more} more pools. Agent Loops shows the first 50.` : undefined;
export const nameProblem = (name: string) => [...name].length > 64 ? "Use 64 characters or fewer." : undefined;

/** Whether a provider lists autoscale pools: it has the groups tools. */
export const hasGroupTools = (provider: ProviderSummary): boolean => provider.capabilities.includes("groups");

/** The cache's key for one member. */
export const memberKey = (group: string, member: string) => `${group}/${member}`;

/** The cache, plain data so it is kept as JSON: groups by id, members as id lists. */
export interface GroupCache {
  groups: Record<string, GroupFields>;
  counts: Record<string, GroupCounts>;
  memberIDs: Record<string, string[]>;
  members: Record<string, MachineGroupMember>;
  next: Record<string, string>;
  /** Each group's members by install state, all pages (#8128); absent from a cache kept before. */
  installCounts?: Record<string, MachineGroupInstallCounts>;
  /** How many members the page's filter matched (#8128). */
  matched?: Record<string, number>;
  /** When the list was read here (ms). */
  readAt?: number | undefined;
  groupReadAt: Record<string, number>;
}

export const emptyCache = (): GroupCache => ({ groups: {}, counts: {}, memberIDs: {}, members: {}, next: {}, groupReadAt: {} });

const fieldsOf = (g: MachineGroup | MachineGroupSummary): GroupFields => {
  const { members: _members, next: _next, memberCount: _m, machineCount: _c, installCounts: _i, matched: _x, ...fields } = g as MachineGroup & MachineGroupSummary;
  return fields;
};

/** The groups of a provider, by name. */
export function groupsOf(cache: GroupCache, provider: string): GroupFields[] {
  return Object.values(cache.groups).filter((g) => g.provider === provider).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
}

/** A group's members, in the order read. */
export function membersOf(cache: GroupCache, group: string): MachineGroupMember[] {
  return (cache.memberIDs[group] ?? []).flatMap((id) => cache.members[memberKey(group, id)] ?? []);
}

/** A group out of the cache: removed, or the list no longer has it. */
export function dropGroup(cache: GroupCache, id: string): GroupCache {
  const { [id]: _g, ...groups } = cache.groups;
  const { [id]: _c, ...counts } = cache.counts;
  const { [id]: _n, ...next } = cache.next;
  const { [id]: _r, ...groupReadAt } = cache.groupReadAt;
  const { [id]: gone, ...memberIDs } = cache.memberIDs;
  const members = { ...cache.members };
  for (const member of gone ?? []) delete members[memberKey(id, member)];
  const { [id]: _i, ...installCounts } = cache.installCounts ?? {};
  const { [id]: _x, ...matched } = cache.matched ?? {};
  return { ...cache, groups, counts, next, groupReadAt, memberIDs, members, installCounts, matched };
}

/** machineGroups/list: every group the person sees. A group not in it is gone. */
export function replaceList(cache: GroupCache, listed: readonly MachineGroupSummary[], at: number): GroupCache {
  const kept = new Set(listed.map((s) => s.id));
  let next = cache;
  for (const id of Object.keys(cache.groups)) if (!kept.has(id)) next = dropGroup(next, id);
  for (const summary of listed) next = applySummary(next, summary);
  return { ...next, readAt: at };
}

/** One group's summary, from the list or a notice. An older revision than the cached one is let go; a forgotten group goes. */
export function applySummary(cache: GroupCache, summary: MachineGroupSummary): GroupCache {
  if (summary.forgotten) return dropGroup(cache, summary.id);
  const cached = cache.groups[summary.id];
  if (cached && cached.rev > summary.rev) return cache;
  return {
    ...cache, groups: { ...cache.groups, [summary.id]: fieldsOf(summary) },
    counts: { ...cache.counts, [summary.id]: { memberCount: summary.memberCount, machineCount: summary.machineCount } },
  };
}

/** A group with a page of its members (machineGroups/get or an action's answer). With `appending`, the page goes after the pages read before. */
export function applyGroup(cache: GroupCache, group: MachineGroup, at: number, appending = false): GroupCache {
  if (group.forgotten) return dropGroup(cache, group.id);
  const members = { ...cache.members };
  if (!appending) for (const key of Object.keys(members)) if (key.startsWith(`${group.id}/`)) delete members[key];
  const ids = appending ? [...(cache.memberIDs[group.id] ?? [])] : [];
  for (const member of group.members) {
    if (!ids.includes(member.providerId)) ids.push(member.providerId);
    members[memberKey(group.id, member.providerId)] = member;
  }
  const next = { ...cache.next };
  if (group.next) next[group.id] = group.next; else delete next[group.id];
  return {
    ...cache, groups: { ...cache.groups, [group.id]: fieldsOf(group) }, members, memberIDs: { ...cache.memberIDs, [group.id]: ids },
    next, groupReadAt: { ...cache.groupReadAt, [group.id]: at },
    installCounts: group.installCounts ? { ...cache.installCounts, [group.id]: group.installCounts } : cache.installCounts ?? {},
    matched: group.matched !== undefined ? { ...cache.matched, [group.id]: group.matched } : cache.matched ?? {},
  };
}

/** A refused edit's trace: what the group was, and what was asked of it. */
export interface Conflict { group: string; words: string; asked?: MachineEnvironment | undefined; at: number }

export type EnvironmentOutcome = { kind: "changed" } | { kind: "running"; count: number } | { kind: "conflict" } | { kind: "refused"; why: string };

const page = "machine-groups";
const asked = "cache";

export class MachineGroups {
  readonly cache = signal<GroupCache>(emptyCache());
  /** False on a control plane without machineGroups/1: nothing of groups is drawn. */
  readonly here = signal(false);
  readonly refreshing = signal<readonly string[]>([]);
  /** Why the last read of the list or a group failed; the cache keeps what it last read. */
  readonly problem = signal<string | null>(null);
  readonly conflict = signal<Conflict | null>(null);
  /** The members each group's page shows (#8128); a filter finds members past the first page. */
  readonly filters = signal<Record<string, MemberFilter>>({});
  private restored = false;
  private writing: ReturnType<typeof setTimeout> | undefined;

  constructor(private readonly caller: Caller) {}

  capability(has: boolean): void {
    this.here.value = has;
    if (has) void this.restore();
  }

  /** The cache this device kept, drawn at once and read again after. It never replaces what a read has put there. */
  private async restore(): Promise<void> {
    if (this.restored) return;
    this.restored = true;
    const kept = await keptWorkRead<GroupCache>(page, asked);
    if (kept && this.cache.value.readAt === undefined && Object.keys(this.cache.value.groups).length === 0) this.cache.value = kept.value;
  }

  private set(cache: GroupCache): void {
    this.cache.value = cache;
    // Written a second after the last change: a busy control plane writes once a second at most.
    if (this.writing) clearTimeout(this.writing);
    this.writing = setTimeout(() => keepWork(page, asked, this.cache.value), 1_000);
  }

  private failed(error: unknown): string { return describe(error); }

  /** machineGroups/list: every group, from the control plane's records. */
  async load(): Promise<void> {
    if (!this.here.value) return;
    try {
      this.set(replaceList(this.cache.value, await this.caller.call("machineGroups/list", {}), Date.now()));
      this.problem.value = null;
    } catch (error) {
      this.problem.value = this.failed(error);
    }
  }

  /** The machineGroups/get of a page of the group's members, with the group's filter. */
  private query(id: string, cursor?: string): MachineGroupGet {
    const filter = this.filters.value[id];
    const search = filter?.search.trim().slice(0, 64) ?? "";
    return { id, ...(cursor ? { cursor } : {}), ...(filter?.install ? { install: filter.install } : {}), ...(search ? { search } : {}) };
  }

  private same(id: string, asked: object, cursor?: string): boolean {
    return JSON.stringify(this.query(id, cursor)) === JSON.stringify(asked);
  }

  /** Shows only the members that match (#8128): the first page is read again with the filter. */
  async filter(id: string, filter: MemberFilter): Promise<void> {
    const before = this.filters.value[id];
    if ((before?.install ?? undefined) === filter.install && (before?.search ?? "") === filter.search) return;
    const { [id]: _was, ...rest } = this.filters.value;
    this.filters.value = filterIsEmpty(filter) ? rest : { ...rest, [id]: filter };
    await this.open(id);
  }

  /** An action's answer: the group and its first page, with no filter. A page that shows a filter reads its own page again. */
  private async answered(group: MachineGroup): Promise<void> {
    if (!this.filters.value[group.id]) {
      this.set(applyGroup(this.cache.value, group, Date.now()));
      return;
    }
    this.set({ ...this.cache.value, groups: { ...this.cache.value.groups, [group.id]: fieldsOf(group) } });
    await this.open(group.id);
  }

  /** A group's page: the group and its first page of members. */
  async open(id: string): Promise<void> {
    const asked = this.query(id);
    try {
      const group = await this.caller.call("machineGroups/get", asked);
      // A filter changed while this read ran: the read for the new one keeps the page.
      if (!this.same(id, asked)) return;
      this.set(applyGroup(this.cache.value, group, Date.now()));
      this.problem.value = null;
    } catch (error) {
      this.problem.value = this.failed(error);
    }
  }

  /** The next page of a group's members. */
  async more(id: string): Promise<void> {
    const cursor = this.cache.value.next[id];
    if (!cursor) return;
    const asked = this.query(id, cursor);
    try {
      const group = await this.caller.call("machineGroups/get", asked);
      if (!this.same(id, asked, cursor) || this.cache.value.next[id] !== cursor) return;
      this.set(applyGroup(this.cache.value, group, Date.now(), true));
    } catch (error) {
      this.problem.value = this.failed(error);
    }
  }

  /** control/machineGroupChanged: one group's summary, so the cache updates by id; an open group's members are read again when it changed. */
  async changed(summary: MachineGroupSummary): Promise<void> {
    const before = this.cache.value;
    const rev = before.groups[summary.id]?.rev;
    const open = before.groupReadAt[summary.id] !== undefined;
    this.set(applySummary(before, summary));
    if (open && rev !== summary.rev) await this.open(summary.id);
  }

  /** Refresh: the provider is listed again now, and the page shows what it said. */
  async refresh(id: string): Promise<void> {
    this.refreshing.value = [...this.refreshing.value, id];
    try {
      await this.answered(await this.caller.call("machineGroups/refresh", { id }));
      this.problem.value = null;
    } catch (error) {
      this.problem.value = this.failed(error);
    } finally {
      this.refreshing.value = this.refreshing.value.filter((g) => g !== id);
    }
  }

  async discover(provider: ProviderID): Promise<MachineGroupDiscovery | string> {
    try {
      return await this.caller.call("machineGroups/discover", { provider });
    } catch (error) {
      return this.failed(error);
    }
  }

  /** Register Group: the new group's id, or why not. */
  async register(request: MachineGroupRegister): Promise<{ id: string } | { why: string }> {
    try {
      const group = await this.caller.call("machineGroups/register", request);
      this.set(applyGroup(this.cache.value, group, Date.now()));
      await this.load();
      return { id: group.id };
    } catch (error) {
      return { why: this.failed(error) };
    }
  }

  /** Change Environment: at once in the cache; put back when the control plane refuses it. */
  async setEnvironment(id: string, environment: MachineEnvironment, confirm: boolean): Promise<EnvironmentOutcome> {
    const before = this.cache.value.groups[id];
    if (!before) return { kind: "refused", why: groupWords.changed };
    this.set({ ...this.cache.value, groups: { ...this.cache.value.groups, [id]: { ...before, environment } } });
    const restore = () => this.set({ ...this.cache.value, groups: { ...this.cache.value.groups, [id]: before } });
    try {
      await this.answered(await this.caller.call("machineGroups/set", { id, environment, rev: before.rev, ...(confirm ? { confirmRunning: true } : {}) }));
      this.conflict.value = null;
      return { kind: "changed" };
    } catch (error) {
      restore();
      if (error instanceof CallFailed) {
        const running = (error.data as { running?: unknown } | undefined)?.running;
        if (typeof running === "number") return { kind: "running", count: running };
        if (error.message === groupWords.changed) {
          this.conflict.value = { group: id, words: error.message, asked: environment, at: Date.now() };
          await this.open(id);
          return { kind: "conflict" };
        }
      }
      return { kind: "refused", why: this.failed(error) };
    }
  }

  /** Review Group: the page is read again, and the refusal goes. */
  async review(id: string): Promise<void> {
    this.conflict.value = null;
    await this.open(id);
  }

  /** Approve Install: undefined once approved, else why not. */
  async approveInstall(id: string, user: string, port: number | undefined, newMembers: boolean): Promise<string | undefined> {
    const rev = this.cache.value.groups[id]?.rev;
    if (rev === undefined) return groupWords.changed;
    try {
      await this.answered(await this.caller.call("machineGroups/approveInstall", { id, newMembers, ssh: { user, ...(port !== undefined ? { port } : {}) }, rev }));
      return undefined;
    } catch (error) {
      await this.open(id);
      return this.failed(error);
    }
  }

  /** Stop Installs: at once in the cache; put back when refused. */
  async stopInstall(id: string): Promise<string | undefined> {
    const before = this.cache.value.groups[id];
    if (!before) return groupWords.changed;
    const { install: _install, ...without } = before;
    this.set({ ...this.cache.value, groups: { ...this.cache.value.groups, [id]: without } });
    try {
      await this.answered(await this.caller.call("machineGroups/stopInstall", { id, rev: before.rev }));
      return undefined;
    } catch (error) {
      this.set({ ...this.cache.value, groups: { ...this.cache.value.groups, [id]: before } });
      return this.failed(error);
    }
  }

  /** Try Again on a member whose install failed. */
  async installAgain(id: string, member: string): Promise<string | undefined> {
    try {
      await this.caller.call("machineGroups/installAgain", { id, member });
      await this.open(id);
      return undefined;
    } catch (error) {
      return this.failed(error);
    }
  }

  /** Link Machine: a possible match joins the group as this member. */
  async link(id: string, member: string, machine: MachineRef): Promise<string | undefined> {
    try {
      await this.answered(await this.caller.call("machineGroups/linkMember", { id, member, machine }));
      return undefined;
    } catch (error) {
      return this.failed(error);
    }
  }

  /** The pool's scaling history, read live from the provider. */
  async history(id: string, cursor?: string): Promise<MachineGroupHistory | string> {
    try {
      return await this.caller.call("machineGroups/history", { id, ...(cursor ? { cursor } : {}) });
    } catch (error) {
      return this.failed(error);
    }
  }

  /** Remove Group: undefined once removed, else why not; the list is read again either way. */
  async remove(id: string, removeMachines: boolean): Promise<string | undefined> {
    const rev = this.cache.value.groups[id]?.rev;
    if (rev === undefined) return groupWords.changed;
    try {
      await this.caller.call("machineGroups/remove", { id, removeMachines, rev });
      this.set(dropGroup(this.cache.value, id));
      await this.load();
      return undefined;
    } catch (error) {
      await this.load();
      return this.failed(error);
    }
  }
}
