// Work ▸ Next (#5691, epic #5687; #8276, epic #8210): the open epics of the chosen project's folder, in the order of
// forge/next with level epic (#5689), which is the order Autopilot starts their leads in. Each row says Starts next,
// Running (with a link to its lead) or Waits: <reason>, from autopilot/status (#5898). An opened row reads that epic's
// children, once, when it opens: never one read per epic. Autopilot's activity is under the list. A Mac + web page; the
// Mac's window draws the same (Shared/UI/Work/WorkNextView.swift). The state lives for the tab, so Back from an epic's
// page finds the page as it was left.
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import type { URLString, AutopilotMode, AutopilotRoom, AutopilotRow, AutopilotStatus, ForgeNext, ForgeNextRequest, ForgeNextRow } from "../protocol/generated";
import { fromWireDate, toWireDate } from "../protocol/dates";
import type { Store } from "../model/store";
import { watchWorkRefresh } from "../model/workRefresh";
import { CallFailed, describe, methodNotFound } from "../model/errors";
import { sessionHost } from "../model/lineage";
import { forgeHosts } from "../model/workLists";
import { keepWork, keptWorkRead } from "../model/workCache";
import { choiceFrom, rememberEach, remembered } from "../model/workRemembered";
import {
  childWords, childrenRead, childrenTitle, emptyLine, emptyTitle, epicNode, firstReady, itemNumber, leadHelp, nextFolders, nextProblem,
  nextQuery, nextSummary, noChildren, noMachine, noProject, noProjectTitle, onHoldTitle, openLead, pageLine, parseNextQuery, placeHelp,
  readingChildren, rowFixes, rowLine, rowState, runningLeads, startsNext, stateDetail, stateWords, autopilotRowOf, fixFailed,
  activityAfter, activityNotRead, activityNotUpdated, type ActivityAnswer, type Fix, type NextChoice, type NextState, visibleChildren,
} from "../model/workNext";
import { FixButtons, RaiseEstimateModal, chatOf, openFix, raiseEstimate, type Held, type RaiseAsk } from "./WorkNextFixes";
import { autopilotLevels, autopilotWords, levelAt, levelIndex, needsConfirm, startsLine } from "../model/autopilotSettings";
import { ask as askUser, MessageBanner } from "./MessageKinds";
import { go, replace, route, routeHash } from "../route";
import { ForgeTitle } from "../render/ForgeTitle";
import { workProjects } from "./Work";
import { EmptyState, ErrorStrip, FilterMenu, LabelChip, PlaceholderRows, PriorityChip, RefreshButton, StateIcon, WorkFooter } from "./WorkParts";
import { LastUpdate } from "./LastUpdate";
import { Icon } from "./Icon";
import { pageCount, pageFooterState } from "../model/workFooter";

/** Work ▸ Autopilot activity, which the summary's last run opens (#8276). */
const activityPage = { nav: "work" as const, section: "autopilot" };

/** The middle of Next when nothing was read (#5971). */
const couldNotReadNext = "Could not read the order";

// The project is what the page had when it was last left (#5451).
const kept = remembered("next");
const choice = signal<NextChoice>({ project: choiceFrom(kept, "project", "") });
rememberEach("next", () => nextQuery(choice.value));
const next = signal<ForgeNext | null>(null);
/** Show blocked issues in an opened epic's child list; the choice belongs to this tab. */
const showBlocked = signal(false);
const problem = signal<string | null>(null);
const reading = signal(false);
const asked = signal(0);
/** When what is on screen was read (#5139): the machine's readAt, or this device's copy's time. */
const readAt = signal<number | undefined>(undefined);
/** What is on screen came from this device's copy (#4930), until the machine answers. */
const fromDevice = signal(false);
/** Autopilot's status for the project (#5905), the activity log (#8185), and the folder Resume writes to. */
const autopilot = signal<Held | null>(null);
const settingMode = signal<AutopilotMode | null>(null);
/** The minimum priority slider's step while it moves (#8978); null when it shows the mode. */
const draftLevel = signal<number | null>(null);
/** The epics whose fix is on its way (#8278): drawn as if it worked, until the next read. */
const pending = signal<ReadonlySet<string>>(new Set());
/** Why the last fix failed, with its row back as it was. */
const fixProblem = signal<string | null>(null);
/** The epic Raise estimate… is open for. */
const raising = signal<RaiseAsk | null>(null);
/** The opened epics, by ref, and their children: read when the row opens, not on each refresh (#8276). */
type Children = { rows?: ForgeNextRow[]; read?: number; failed?: string };
const opened = signal<ReadonlyMap<string, Children>>(new Map());
/** The folders the rows were read from, for an opened epic's read. */
let readFolders: { host: string; folder: string }[] = [];
let read: string | undefined;

/** autopilot/status on the project's folders: the one with Autopilot on, else the first that answers. A machine that is
 * older than Autopilot has no strip: Next does not depend on it. When none answers, `last` stays with why (#8274), if it
 * is one of these folders. */
export async function askAutopilot(store: Store, folders: readonly { host: string; folder: string }[], last: Held | null = null): Promise<Held | null> {
  let first: { status: AutopilotStatus; host: string; folder: string } | null = null;
  let why: string | undefined;
  for (const f of folders) {
    try {
      const status: AutopilotStatus = await store.link.call("autopilot/status", { folder: f.folder as URLString }, f.host);
      if (status.mode !== "off") return withLog(store, { status, ...f }, last);
      first ??= { status, ...f };
    } catch (e) { why ??= describe(e); }
  }
  if (first) return withLog(store, first, last);
  if (!last || !folders.some((f) => f.host === last.host && f.folder === last.folder)) return null;
  return { ...last, logProblem: why ?? activityNotRead };
}

/** The same, with the folder's activity log. A failed read keeps `last`'s log of the same folder and its time, with why;
 * an older daemon has none (#8274). */
async function withLog(store: Store, held: { status: AutopilotStatus; host: string; folder: string }, last: Held | null = null): Promise<Held> {
  let answer: ActivityAnswer;
  try {
    answer = { log: await store.autopilotLog(held.host, held.folder) };
  } catch (e) {
    answer = e instanceof CallFailed && e.code === methodNotFound ? { missing: true } : { failed: describe(e) };
  }
  const same = last && last.host === held.host && last.folder === held.folder ? last : null;
  return { ...held, ...activityAfter(answer, same) };
}

function setPending(ref: string, on: boolean) {
  const next = new Set(pending.value);
  if (on) next.add(ref); else next.delete(ref);
  pending.value = next;
}

/** Take off hold: forge/hold off, on the machine whose folder answered. Drawn off hold at once; put back with why when the
 * forge refuses. */
async function takeOffHold(store: Store, row: ForgeNextRow) {
  const ref = row.item.node.ref;
  const host = autopilot.value?.host ?? readFolders[0]?.host;
  if (!host) return;
  setPending(ref, true);
  fixProblem.value = null;
  try {
    await store.link.call("forge/hold", { node: row.item.node, on: false }, host);
  } catch (e) {
    fixProblem.value = fixFailed({ kind: "takeOffHold", ref }, ref, describe(e));
  }
  setPending(ref, false);
  asked.value++;
}

async function raise(store: Store, ask: RaiseAsk, dollars: number, hours: number) {
  const held = autopilot.value;
  if (!held) return;
  setPending(ask.ref, true);
  fixProblem.value = null;
  try {
    const status = await raiseEstimate(store, held, ask, dollars, hours);
    if (status) autopilot.value = await withLog(store, { status, host: held.host, folder: held.folder }, held);
  } catch (e) {
    fixProblem.value = fixFailed({ kind: "raiseEstimate", ref: ask.ref }, ask.ref, describe(e));
  }
  setPending(ask.ref, false);
  asked.value++;
}

/** Does a fix (#8278). The ones that write are drawn as done at once, and put back with why when they fail. */
function act(store: Store, f: Fix, rows: readonly ForgeNextRow[]) {
  switch (f.kind) {
    case "raiseEstimate": {
      const budget = autopilotRowOf(autopilot.value?.status ?? null, f.ref)?.budget;
      const row = rows.find((r) => r.item.node.ref === f.ref);
      if (budget) raising.value = { ref: f.ref, title: row?.item.title ?? "", progress: row?.item.progress, budget };
      return;
    }
    case "goTo": {
      const li = document.querySelector(`.next-rows li[data-ref="${CSS.escape(f.ref)}"]`);
      if (li) { li.scrollIntoView({ block: "center", behavior: "smooth" }); (li.querySelector("a") as HTMLElement | null)?.focus(); return; }
      break;
    }
    case "takeOffHold": {
      const row = rows.find((r) => r.item.node.ref === f.ref);
      if (row) void takeOffHold(store, row);
      return;
    }
    case "resume": void resume(store, f.ref); return;
    case "turnOn": void setMode(store, "lowest"); return;
  }
  openFix(store, f, autopilot.value);
}

/** The minimum priority (#8978): six steps from Urgent to Lowest, set when the slider is let go (or a key moves it),
 * with what Autopilot starts at that step under it. */
function MinimumPriority({ store, mode }: { store: Store; mode: AutopilotMode }) {
  const step = draftLevel.value ?? levelIndex(mode);
  const level = levelAt(step);
  return (
    <div class="next-autopilot next-minimum">
      <label title={autopilotWords.minimumHelp}>
        {autopilotWords.minimum}: <strong>{level.title}</strong>{" "}
        <span class="quiet" aria-hidden="true">{levelAt(0).title}</span>{" "}
        <input type="range" min={0} max={autopilotLevels.length - 1} step={1} value={step}
          aria-valuetext={level.title} disabled={settingMode.value !== null}
          onInput={(event) => { draftLevel.value = Number(event.currentTarget.value); }}
          onChange={(event) => {
            const picked = autopilotLevels[Number(event.currentTarget.value)]?.mode;
            if (!picked || picked === mode) { draftLevel.value = null; return; }
            void setMode(store, picked).finally(() => { draftLevel.value = null; });
          }} />{" "}
        <span class="quiet" aria-hidden="true">{levelAt(autopilotLevels.length - 1).title}</span>
      </label>
      {" · "}<span>{startsLine(level.mode)}</span>
    </div>
  );
}

async function setMode(store: Store, mode: AutopilotMode) {
  const held = autopilot.value;
  if (!held || held.status.mode === mode || settingMode.value !== null) return;
  const project = choice.value.project;
  settingMode.value = mode;
  try {
    if (needsConfirm(held.status.mode, mode) && !await askUser(`${autopilotWords.askTitle}\n\n${autopilotWords.askDetail}`)) return;
    if (choice.value.project !== project || !readFolders.some((f) => f.host === held.host && f.folder === held.folder)) return;
    fixProblem.value = null;
    const status = await store.setAutopilot(held.host, held.folder, mode);
    const updated = await withLog(store, { status, host: held.host, folder: held.folder }, held);
    if (autopilot.value?.host === held.host && autopilot.value?.folder === held.folder) autopilot.value = updated;
    asked.value++;
  } catch (e) {
    fixProblem.value = describe(e);
  } finally {
    settingMode.value = null;
  }
}

async function resume(store: Store, ref: string) {
  const a = autopilot.value;
  if (!a) return;
  try {
    const status: AutopilotStatus = await store.link.call("autopilot/resume", { folder: a.folder as URLString, ref }, a.host);
    autopilot.value = await withLog(store, { status, host: a.host, folder: a.folder }, a);
  } catch (e) {
    problem.value = describe(e);
  }
  asked.value++;
}

/** forge/next on the first of the project's folders that answers: they read the same repos, so one is enough. */
async function ask(store: Store, folders: readonly { host: string; folder: string }[], params: Omit<ForgeNextRequest, "folder">):
  Promise<{ got?: ForgeNext; failed: string[] }> {
  const failed: string[] = [];
  for (const f of folders) {
    const name = store.hosts.value.find((h) => h.id === f.host)?.name ?? f.host;
    const say = (words: string) => folders.length > 1 ? `${name}: ${words}` : words;
    try {
      const got: ForgeNext = await store.link.call("forge/next", { folder: f.folder, ...params }, f.host);
      // A forge that could not be read and no rows is a failed read, not an empty list: the rows on screen stay.
      if (got.rows.length === 0 && got.errors?.length) failed.push(...got.errors.map((e) => say(e.message)));
      else return { got, failed };
    } catch (e) {
      failed.push(say(nextProblem(describe(e))));
    }
  }
  return { failed };
}

/** Opens or closes an epic's row. Opening reads its children: every candidate in its lead's order, each ready or with
 * what it waits for (the blocked view). One read, when it opens. */
async function toggle(store: Store, ref: string) {
  const now = new Map(opened.value);
  if (now.has(ref)) {
    now.delete(ref);
    opened.value = now;
    return;
  }
  now.set(ref, {});
  opened.value = now;
  const node = epicNode(ref);
  const got = node ? await ask(store, readFolders, { epic: node, blocked: true }) : { failed: [] };
  if (!opened.value.has(ref)) return;
  const after = new Map(opened.value);
  after.set(ref, got.got ? { rows: got.got.rows, read: Date.now() } : { failed: got.failed.join("\n") || couldNotReadNext });
  opened.value = after;
}

let lastForgeRead: number | undefined;

async function load(store: Store) {
  const projects = workProjects(store);
  const hosts = forgeHosts(store).map((h) => h.id);
  const c = choice.value;
  const project = projects.find((p) => p.id === c.project) ?? projects[0];
  const key = `${asked.value} ${project?.id} ${hosts.join(",")}`;
  if (read === key) return;
  read = key;
  if (!project) { autopilot.value = null; readFolders = []; next.value = { rows: [], readAt: toWireDate(new Date()) }; return; }
  if (c.project !== project.id) choice.value = { ...c, project: project.id };
  const folders = nextFolders(project, hosts);
  readFolders = folders;
  const copyKey = [project.id, "epics"].join("|");
  reading.value = true;
  try {
    if (next.value === null) {
      const copy = await keptWorkRead<ForgeNext>("next", copyKey);
      if (copy && read === key && next.value === null) { next.value = copy.value; readAt.value = copy.at; fromDevice.value = true; }
    }
    // Each pane is drawn when its own read ends (#8271): a slow Autopilot feed does not hold the rows. The blocked view
    // keeps the epics that wait for another, with what they wait for (#8263).
    if (folders.length > 0) lastForgeRead = Date.now();
    const rows = ask(store, folders, { level: "epic", blocked: true }).then((got) => {
      if (read !== key) return;
      problem.value = got.got ? null : got.failed.join("\n") || null;
      // Every folder failed: what is on screen stays, with its time in the footer.
      if (!got.got) return;
      next.value = got.got;
      readAt.value = fromWireDate(got.got.readAt).getTime();
      fromDevice.value = false;
      if (!got.got.errors?.length) keepWork("next", copyKey, got.got);
    });
    const held = askAutopilot(store, folders, autopilot.peek()).then((got) => {
      if (read === key) autopilot.value = got;
    });
    await Promise.all([rows, held]);
  } finally {
    if (read === key) reading.value = false;
  }
}

export function WorkNext({ store }: { store: Store }) {
  const projects = workProjects(store);
  const hosts = forgeHosts(store);
  const hostKey = hosts.map((h) => h.id).join(",");
  const projectKey = projects.map((p) => p.id).join(",");
  // The address says the choice (#4395): a link from the Mac (?folder=<path>) or a reload keeps it.
  const query = route.value.query;
  useEffect(() => {
    if (query === undefined) return;
    const said = parseNextQuery(query, projects);
    if (nextQuery(said) !== nextQuery(choice.peek())) { choice.value = said; autopilot.value = null; next.value = null; opened.value = new Map(); }
  }, [query, projectKey]);
  const words = nextQuery(choice.value);
  useEffect(() => {
    if ((route.peek().query ?? "") !== words) replace({ nav: "work", section: "next", ...words ? { query: words } : {} });
  }, [words]);
  useEffect(() => { void load(store); }, [asked.value, words, hostKey, projectKey]);
  useEffect(() => watchWorkRefresh(store.workChanges, () => { asked.value++; }, () => lastForgeRead), [store]);
  const refresh = () => { asked.value++; };
  const c = choice.value;
  const rows = next.value?.rows ?? [];
  const errors = [...problem.value ? problem.value.split("\n") : [], ...(next.value?.errors ?? []).map((e) => e.message)];
  const n = next.value;
  const held = autopilot.value;
  // Autopilot's status as drawn: without the rows of the epics whose fix is on its way.
  const waiting = pending.value;
  const ap = held && waiting.size > 0
    ? { ...held.status, rows: held.status.rows.filter((r) => ![...waiting].some((ref) => ref === r.ref || itemNumber(ref) === r.ref)) }
    : held?.status ?? null;
  const starts = startsNext(ap, rows);
  const summary = nextSummary(ap, rows.find((r) => r.item.node.ref === starts), autopilot.value?.log ?? null);
  // A lead the page knows is archived has ended: its row goes.
  const agents = Object.values(store.agents.value).flat();
  const running = runningLeads(ap, rows).filter((r) => agents.find((a) => a.id === r.session)?.state !== "archived");
  const count = rows.length + running.length;
  const doAct = (f: Fix) => act(store, f, rows);
  const doToggle = (ref: string) => void toggle(store, ref);
  // The read's state, the count and Last update are in the footer, as on every Work page (#5971); no strip.
  const footer = hosts.length === 0 || projects.length === 0 ? { kind: "none" as const }
    : pageFooterState(n !== null, reading.value, fromDevice.value, errors);
  return (
    <div class="work-list next-page work-footed">
      <div class="work-filters next-bar" role="group" aria-label="Autopilot">
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={c.project} choices={projects.map((p) => ({ value: p.id, words: p.name }))}
              onPick={(id) => { choice.value = { project: id }; autopilot.value = null; next.value = null; opened.value = new Map(); }} />
          )}
        </div>
        <label class="switch-row" title="Show issues that wait for open blockers">
          <input type="checkbox" role="switch" checked={showBlocked.value}
            onChange={(e) => { showBlocked.value = e.currentTarget.checked; }} />
          Show blocked
        </label>
        <RefreshButton busy={reading.value} onClick={refresh} />
      </div>
      <p class="next-page-line quiet small">{pageLine}</p>
      {summary && (
        <div class={`next-autopilot${summary.paused ? " paused" : ""}`}>
          <strong>{summary.head}</strong>
          {held && <>{" "}<label class="switch-row next-autopilot-switch" title={autopilotWords.switchHelp}>
            <input type="checkbox" role="switch" aria-label={autopilotWords.title} checked={held.status.mode !== "off"}
              disabled={settingMode.value !== null}
              onChange={(event) => {
                const on = event.currentTarget.checked;
                event.currentTarget.checked = held.status.mode !== "off";
                void setMode(store, on ? "lowest" : "off");
              }} />
          </label></>}
          {summary.room && <> · <span>{summary.room}</span></>}
          {summary.starts && <> · <span>{summary.starts}</span></>}
          {summary.lastRun && <> · <a class="link" href={routeHash(activityPage)} onClick={(e) => goIn(e, activityPage)}>{summary.lastRun} ›</a></>}
          {held?.logProblem && <> · <span class="next-activity-problem" title={held.logProblem}>{activityNotUpdated}</span>
            {" "}<button type="button" class="link" onClick={refresh}>Try again</button></>}
        </div>
      )}
      {held && held.status.mode !== "off" && <MinimumPriority store={store} mode={held.status.mode} />}
      {fixProblem.value && (
        <MessageBanner tone="failure" actions={<button type="button" onClick={() => { fixProblem.value = null; }}>Dismiss</button>}>
          {fixProblem.value}
        </MessageBanner>
      )}
      {raising.value && <RaiseEstimateModal ask={raising.value} close={() => { raising.value = null; }}
        raise={(d, h) => { const ask = raising.value; if (ask) void raise(store, ask, d, h); }} />}
      {hosts.length === 0 ? <EmptyState kind="issue" title={noMachine} />
        : projects.length === 0 ? <EmptyState kind="issue" title={noProjectTitle} line={noProject} />
        : (
          <>
            {next.value === null ? (errors.length > 0 && !reading.value ? <ErrorStrip lines={errors} retry={refresh} middle title={couldNotReadNext} /> : <PlaceholderRows />)
              : count === 0 ? reading.value ? <PlaceholderRows /> : <EmptyState kind="issue" title={emptyTitle} line={emptyLine} />
              : (
                <>
                  {<ul class="work-rows next-rows" aria-label="Epics in order">
                    {running.map((r, i) => (
                      <RunningRow key={r.ref} store={store} row={r} place={i + 1} shown={opened.value.get(r.ref)} toggle={doToggle} />
                    ))}
                    {rows.map((listed) => {
                      // Off hold while its Take off hold is on its way.
                      const r = waiting.has(listed.item.node.ref) ? { ...listed, onHold: false } : listed;
                      const state = rowState(ap, r, r.item.node.ref === starts);
                      return (
                      <EpicRow key={r.item.node.ref} store={store} row={r} place={running.length + r.place} state={state}
                        detail={stateDetail(state, r, rows, running.length, ap)} fixes={rowFixes(state, r, ap)} room={ap?.room}
                        shown={opened.value.get(r.item.node.ref)} toggle={doToggle} act={doAct} />
                      );
                    })}
                  </ul>}
                </>
              )}
          </>
        )}
      <WorkFooter state={footer} retry={refresh} at={n !== null ? readAt.value : undefined}
        count={n !== null ? pageCount(count, "epic") : undefined} />
    </div>
  );
}

/** A left click goes in the page; a click with a key or another button is the browser's (a new tab). */
export function goIn(e: MouseEvent, to: Parameters<typeof go>[0]) {
  if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  go(to);
}

/** The chat of a lead's session, when the page knows it. */
const leadChat = chatOf;

/** The button that opens a row to show its children. */
function Fold({ epic, open, toggle }: { epic: string; open: boolean; toggle: (ref: string) => void }) {
  const number = itemNumber(epic);
  return (
    <button type="button" class="next-fold" aria-expanded={open} aria-label={`${open ? "Hide" : "Show"} the children of ${number}`}
      title={childrenTitle} onClick={() => toggle(epic)}>
      <Icon name={open ? "chevron-down" : "chevron-right"} class="chevron" />
    </button>
  );
}

/** The cell after a row: its state in words, a link to its lead when it runs, and the Fix column (#8278): the actions for
 * the reason it waits for. */
function StateCell({ store, state, detail, fixes, room, act }: {
  store: Store; state: NextState | null; detail?: string | undefined; fixes?: readonly Fix[]; room?: AutopilotRoom | undefined; act?: (f: Fix) => void;
}) {
  if (!state) return null;
  const chat = state.kind === "running" ? leadChat(store, state.lead) : undefined;
  return (
    <span class="next-autopilot-cell" data-state={state.kind}>
      <span class="next-state">
        <strong title="Autopilot">{stateWords(state)}</strong>
        {detail && <span class="quiet small">{detail}</span>}
      </span>
      {chat && <a class="link small" href={routeHash(chat)} title={leadHelp}>{openLead}</a>}
      {fixes && act && <FixButtons store={store} fixes={fixes} room={room} act={act} />}
    </span>
  );
}

/** An epic of forge/next: the fold, its place, the state icon, the title, the priority chip and at most three labels;
 * under it the number and the reasons for its place; then its state. The title is a link to the epic's page. */
function EpicRow({ store, row, place, state, detail, fixes, room, shown, toggle, act }: {
  store: Store; row: ForgeNextRow; place: number; state: NextState | null; detail: string | undefined; fixes: readonly Fix[];
  room: AutopilotRoom | undefined; shown: Children | undefined; toggle: (ref: string) => void; act: (f: Fix) => void;
}) {
  const item = row.item;
  const to = { nav: "work" as const, section: item.node.kind, item: item.node.ref };
  const labels = item.labels.filter((l) => !/^priority:/i.test(l.name));
  return (
    <li data-ref={item.node.ref} class={row.onHold ? "on-hold" : undefined}>
      <Fold epic={item.node.ref} open={shown !== undefined} toggle={toggle} />
      <a class="work-row work-item-row next-row" href={routeHash(to)} onClick={(e) => goIn(e, to)}>
        <span class="next-place" title={placeHelp} aria-label={row.onHold ? onHoldTitle : `Place ${place}`}>{place}</span>
        <span class="work-row-icon"><StateIcon kind={item.node.kind} state={item.state} stateReason={item.stateReason} /></span>
        <span class="work-row-main">
          <span class="work-row-head">
            <span class="work-title"><ForgeTitle text={item.title} /></span>
            <PriorityChip priority={item.priority} priorityName={item.priorityName} />
            {labels.length > 0 && (
              <span class="work-chips">
                {labels.slice(0, 3).map((l) => <LabelChip key={l.name} label={l} />)}
                {labels.length > 3 && <span class="work-chips-more quiet small">+{labels.length - 3}</span>}
              </span>
            )}
          </span>
          <span class="work-row-line quiet small"><span class="next-reasons">{rowLine(row)}</span></span>
        </span>
      </a>
      <StateCell store={store} state={state} detail={detail} fixes={fixes} room={room} act={act} />
      {shown && <ChildRows epic={item.node.ref} shown={shown} showBlocked={showBlocked.value} />}
    </li>
  );
}

/** An epic whose lead runs: forge/next leaves it out, as its lead takes it. Its title is the lead session's, when the
 * page knows it. */
function RunningRow({ store, row, place, shown, toggle }: { store: Store; row: AutopilotRow; place: number; shown: Children | undefined; toggle: (ref: string) => void }) {
  const node = epicNode(row.ref);
  const to = node ? { nav: "work" as const, section: node.kind, item: row.ref } : undefined;
  const host = row.session ? sessionHost(store.agents.value, row.session) : undefined;
  const title = host && row.session ? store.agent(host, row.session)?.title : undefined;
  const number = itemNumber(row.ref);
  const main = (
    <>
      <span class="next-place" aria-label={`Place ${place}`}>{place}</span>
      <span class="work-row-icon"><StateIcon kind="issue" state="open" /></span>
      <span class="work-row-main">
        <span class="work-row-head"><span class="work-title">{title ? <ForgeTitle text={title} /> : `Epic ${number}`}</span></span>
        <span class="work-row-line quiet small"><span class="next-number">{number}</span></span>
      </span>
    </>
  );
  return (
    <li data-ref={row.ref} class="running">
      <Fold epic={row.ref} open={shown !== undefined} toggle={toggle} />
      {to ? <a class="work-row work-item-row next-row" href={routeHash(to)} onClick={(e) => goIn(e, to)}>{main}</a>
        : <span class="work-row work-item-row next-row">{main}</span>}
      <StateCell store={store} state={{ kind: "running", lead: row.session }} detail={title ? `lead: “${title}”` : undefined} />
      {shown && <ChildRows epic={row.ref} shown={shown} showBlocked={showBlocked.value} />}
    </li>
  );
}

/** An opened epic's children, in the order its lead takes them, each Ready or with what it waits for. */
function ChildRows({ epic, shown, showBlocked }: { epic: string; shown: Children; showBlocked: boolean }) {
  const label = `Children of ${itemNumber(epic)}`;
  if (shown.failed) return <p class="next-children quiet small" role="alert">{shown.failed}</p>;
  if (!shown.rows) return <p class="next-children quiet small" role="status">{readingChildren}</p>;
  const rows = visibleChildren(shown.rows, showBlocked);
  if (rows.length === 0) return <p class="next-children quiet small">{noChildren}</p>;
  const first = firstReady(rows);
  return (
    <div class="next-children">
    <p class="quiet small next-children-head">{childrenTitle}</p>
    <ul class="work-rows" aria-label={label}>
      {rows.map((r) => {
        const to = { nav: "work" as const, section: r.item.node.kind, item: r.item.node.ref };
        return (
          <li key={r.item.node.ref} data-ref={r.item.node.ref} class={r.ready === false ? "blocked" : undefined}>
            <a class="work-row work-item-row next-row" href={routeHash(to)} onClick={(e) => goIn(e, to)}>
              <span class="next-place" aria-label={`Place ${r.place}`}>{r.place}</span>
              <span class="work-row-icon"><StateIcon kind={r.item.node.kind} state={r.item.state} stateReason={r.item.stateReason} /></span>
              <span class="work-row-main">
                <span class="work-row-head"><span class="work-title"><ForgeTitle text={r.item.title} /></span><PriorityChip priority={r.item.priority} priorityName={r.item.priorityName} /></span>
                <span class="work-row-line quiet small"><span class="next-number">{itemNumber(r.item.node.ref)}</span> <span class="next-reasons">{childWords(r, r.item.node.ref === first)}</span></span>
              </span>
            </a>
          </li>
        );
      })}
    </ul>
    {shown.read !== undefined && <p class="quiet small next-children-head"><LastUpdate at={shown.read} /> ({childrenRead})</p>}
    </div>
  );
}
