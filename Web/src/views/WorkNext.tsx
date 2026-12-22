// Work ▸ Autopilot (#5691, #8276, #10154): the ready issues of the chosen project's folder, in the order of forge/next
// (#5689), which is the order Autopilot starts a lane for each in. Each row is one issue: Starts next, Running (with a
// link to its lane's session) or Waits: <reason>, from autopilot/status (#5898). The card on top has the Off switch, the
// minimum priority and the label filter. No epics and no leads (#10151). A Mac + web page; the Mac's window draws the
// same (Shared/UI/Work/WorkNextView.swift). The state lives for the tab, so Back from an issue's page finds the page as
// it was left.
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import type { URLString, AutopilotMode, AutopilotRoom, AutopilotRow, AutopilotStatus, ForgeNext, ForgeNextRequest, ForgeNextRow } from "../protocol/generated";
import { fromWireDate, toWireDate } from "../protocol/dates";
import type { Store } from "../model/store";
import { watchWorkRefresh } from "../model/workRefresh";
import { Capability } from "../protocol/capabilities.generated";
import { issueValues } from "../model/forgeNextOrder";
import { workingSession } from "../model/workSessions";
import { describe } from "../model/errors";
import { sessionHost } from "../model/lineage";
import { forgeHosts } from "../model/workLists";
import { keepWork, keptWorkRead } from "../model/workCache";
import { choiceFrom, rememberEach, remembered } from "../model/workRemembered";
import {
  emptyLabelledLine, emptyLine, emptyTitle, itemNode, itemNumber, labelled, nextFolders, nextProblem, nextQuery, nextSummary,
  noMachine, noProject, noProjectTitle, onHoldTitle, openSession, pageLine, parseNextQuery, placeHelp, rowFixes, rowState,
  runningLanes, sessionHelp, startsNext, stateDetail, stateWords, fixFailed, type Fix, type NextChoice, type NextState,
} from "../model/workNext";
import { FixButtons, chatOf, openFix, type Held } from "./WorkNextFixes";
import { autopilotLevels, autopilotWords, levelAt, levelIndex, needsConfirm, parseLabels, startsLabelledLine } from "../model/autopilotSettings";
import { ask as askUser, MessageBanner } from "./MessageKinds";
import { go, replace, route, routeHash } from "../route";
import { lowerIssue, startWorkIssue, useIssueSwipe, WorkCardText, workProjects } from "./Work";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { EmptyState, ErrorStrip, FilterMenu, PlaceholderRows, RefreshButton, StateIcon, WorkFooter } from "./WorkParts";
import { pageCount, pageFooterState } from "../model/workFooter";

/** The middle of the page when nothing was read (#5971). */
const couldNotReadNext = "Could not read the order";

// The project is what the page had when it was last left (#5451).
const kept = remembered("next");
const choice = signal<NextChoice>({ project: choiceFrom(kept, "project", "") });
rememberEach("next", () => nextQuery(choice.value));
const next = signal<ForgeNext | null>(null);
const problem = signal<string | null>(null);
const reading = signal(false);
const asked = signal(0);
/** When what is on screen was read (#5139): the machine's readAt, or this device's copy's time. */
const readAt = signal<number | undefined>(undefined);
/** What is on screen came from this device's copy (#4930), until the machine answers. */
const fromDevice = signal(false);
/** Autopilot's status for the project (#5905) and the folder Resume writes to. */
const autopilot = signal<Held | null>(null);
const settingMode = signal<AutopilotMode | null>(null);
/** The minimum priority slider's step while it moves (#8978); null when it shows the mode. */
const draftLevel = signal<number | null>(null);
/** The label filter on its way to the machine (#10154), drawn as set until it answers. */
const settingLabels = signal<string[] | null>(null);
/** The label field's words while they change; null when it shows the folder's list. */
const labelWords = signal<string | null>(null);
/** The issues whose fix is on its way (#8278): drawn as if it worked, until the next read. */
const pending = signal<ReadonlySet<string>>(new Set());
/** Why the last fix failed, with its row back as it was. */
const fixProblem = signal<string | null>(null);
/** The folders the rows were read from, where a fix writes. */
let readFolders: { host: string; folder: string }[] = [];
let read: string | undefined;
let rowsHost: string | undefined;

/** autopilot/status on the project's folders: the one with Autopilot on, else the first that answers. A machine that is
 * older than Autopilot has no strip: Next does not depend on it. When none answers, `last` stays, if it
 * is one of these folders. */
export async function askAutopilot(store: Store, folders: readonly { host: string; folder: string }[], last: Held | null = null): Promise<Held | null> {
  let first: { status: AutopilotStatus; host: string; folder: string } | null = null;
  for (const f of folders) {
    try {
      const status: AutopilotStatus = await store.link.call("autopilot/status", { folder: f.folder as URLString }, f.host);
      if (status.mode !== "off") return { status, ...f };
      first ??= { status, ...f };
    } catch { continue; }
  }
  return first ?? (last && folders.some((f) => f.host === last.host && f.folder === last.folder) ? last : null);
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

/** Does a fix (#8278). The ones that write are drawn as done at once, and put back with why when they fail. */
function act(store: Store, f: Fix, rows: readonly ForgeNextRow[]) {
  switch (f.kind) {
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
function MinimumPriority({ store, mode, labels, available }: { store: Store; mode: AutopilotMode; labels: readonly string[]; available: boolean }) {
  const step = draftLevel.value ?? levelIndex(mode === "off" ? "lowest" : mode);
  const level = levelAt(step);
  const shownLabels = labelWords.value !== null ? parseLabels(labelWords.value) : labels;
  const busy = !available || settingMode.value !== null || settingLabels.value !== null;
  const commit = () => {
    const words = labelWords.peek();
    if (words === null) return;
    const picked = parseLabels(words);
    if (picked.join("\n") === labels.join("\n")) { labelWords.value = null; return; }
    void setLabels(store, picked);
  };
  return (
    <div class="next-minimum">
      <label title={autopilotWords.minimumHelp}>
        {autopilotWords.minimum}: <strong>{level.title}</strong>{" "}
        <span class="quiet" aria-hidden="true">{levelAt(0).title}</span>{" "}
        <input type="range" min={0} max={autopilotLevels.length - 1} step={1} value={step}
          aria-valuetext={level.title} disabled={busy || mode === "off"}
          onInput={(event) => { draftLevel.value = Number(event.currentTarget.value); }}
          onChange={(event) => {
            const picked = autopilotLevels[Number(event.currentTarget.value)]?.mode;
            if (!picked || picked === mode) { draftLevel.value = null; return; }
            void setMode(store, picked).finally(() => { draftLevel.value = null; });
          }} />{" "}
        <span class="quiet" aria-hidden="true">{levelAt(autopilotLevels.length - 1).title}</span>
      </label>

      {/* The label filter (#10154): names separated by commas; set on Enter or when the field loses focus. */}
      <label class="next-labels" title={autopilotWords.labelsHelp}>
        {autopilotWords.labels}:{" "}
        <input type="text" class="next-labels-field" placeholder={autopilotWords.labelsPrompt} spellcheck={false} autocomplete="off"
          aria-label={autopilotWords.labels} aria-describedby={mode !== "off" ? "next-starts" : undefined} disabled={busy}
          value={labelWords.value ?? labels.join(", ")}
          onInput={(event) => { labelWords.value = event.currentTarget.value; }}
          onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); commit(); } else if (event.key === "Escape") labelWords.value = null; }}
          onBlur={commit} />
      </label>
      {labels.length > 0 && <button type="button" class="work-menu-button" disabled={busy}
        onClick={() => void setLabels(store, [])}>Clear labels</button>}
      {mode !== "off" && <span id="next-starts">{startsLabelledLine(level.mode, shownLabels)}</span>}
    </div>
  );
}

/** The label filter (#10154): autopilot/set with the folder's mode and the new list, drawn as set at once and put back
 * with why when it fails. */
async function setLabels(store: Store, labels: string[]) {
  const held = autopilot.value;
  if (!held || settingMode.value !== null || settingLabels.value !== null) return;
  settingLabels.value = labels;
  fixProblem.value = null;
  try {
    const status = await store.setAutopilot(held.host, held.folder, held.status.mode, labels);
    if (autopilot.value?.host === held.host && autopilot.value?.folder === held.folder) autopilot.value = { status, host: held.host, folder: held.folder };
    asked.value++;
  } catch (e) {
    fixProblem.value = describe(e);
  } finally {
    settingLabels.value = null;
    labelWords.value = null;
  }
}

async function setMode(store: Store, mode: AutopilotMode) {
  const held = autopilot.value;
  if (!held || held.status.mode === mode || settingMode.value !== null || settingLabels.value !== null) return;
  const project = choice.value.project;
  settingMode.value = mode;
  try {
    if (needsConfirm(held.status.mode, mode) && !await askUser(`${autopilotWords.askTitle}\n\n${autopilotWords.askDetail}`)) return;
    if (choice.value.project !== project || !readFolders.some((f) => f.host === held.host && f.folder === held.folder)) return;
    fixProblem.value = null;
    const status = await store.setAutopilot(held.host, held.folder, mode);
    const updated = { status, host: held.host, folder: held.folder };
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
    autopilot.value = { status, host: a.host, folder: a.folder };
  } catch (e) {
    problem.value = describe(e);
  }
  asked.value++;
}

/** forge/next on the first of the project's folders that answers: they read the same repos, so one is enough. */
async function ask(store: Store, folders: readonly { host: string; folder: string }[], params: Omit<ForgeNextRequest, "folder">):
  Promise<{ got?: ForgeNext; failed: string[]; host?: string }> {
  const failed: string[] = [];
  for (const f of folders) {
    const name = store.hosts.value.find((h) => h.id === f.host)?.name ?? f.host;
    const say = (words: string) => folders.length > 1 ? `${name}: ${words}` : words;
    try {
      const got: ForgeNext = await store.link.call("forge/next", { folder: f.folder, ...params }, f.host);
      // A forge that could not be read and no rows is a failed read, not an empty list: the rows on screen stay.
      if (got.rows.length === 0 && got.errors?.length) failed.push(...got.errors.map((e) => say(e.message)));
      else return { got, failed, host: f.host };
    } catch (e) {
      failed.push(say(nextProblem(describe(e))));
    }
  }
  return { failed };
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
  if (!project) { rowsHost = undefined; autopilot.value = null; readFolders = []; next.value = { rows: [], readAt: toWireDate(new Date()) }; return; }
  if (c.project !== project.id) choice.value = { ...c, project: project.id };
  const folders = nextFolders(project, hosts);
  readFolders = folders;
  const copyKey = [project.id, "issues"].join("|");
  reading.value = true;
  try {
    if (next.value === null) {
      const copy = await keptWorkRead<ForgeNext>("next", copyKey);
      if (copy && read === key && next.value === null) { next.value = copy.value; readAt.value = copy.at; fromDevice.value = true; }
    }
    // Each pane is drawn when its own read ends (#8271): a slow Autopilot feed does not hold the rows. The blocked view
    // keeps the issues that wait for another, with what they wait for (#8263).
    if (folders.length > 0) lastForgeRead = Date.now();
    const rows = ask(store, folders, { blocked: true }).then((got) => {
      if (read !== key) return;
      problem.value = got.got ? null : got.failed.join("\n") || null;
      // Every folder failed: what is on screen stays, with its time in the footer.
      if (!got.got) return;
      rowsHost = got.host;
      next.value = got.got;
      readAt.value = fromWireDate(got.got.readAt).getTime();
      fromDevice.value = false;
      if (!got.got.errors?.length) keepWork("next", copyKey, got.got);
    });
    const held = askAutopilot(store, folders, autopilot.peek()).then((got) => {
      if (read === key && settingLabels.peek() === null) autopilot.value = got;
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
    if (nextQuery(said) !== nextQuery(choice.peek())) { choice.value = said; autopilot.value = null; rowsHost = undefined; next.value = null; labelWords.value = null; }
  }, [query, projectKey]);
  const words = nextQuery(choice.value);
  useEffect(() => {
    if ((route.peek().query ?? "") !== words) replace({ nav: "work", section: "next", ...words ? { query: words } : {} });
  }, [words]);
  useEffect(() => { void load(store); }, [asked.value, words, hostKey, projectKey]);
  useEffect(() => watchWorkRefresh(store.workChanges, () => { asked.value++; }, () => lastForgeRead), [store]);
  const refresh = () => { asked.value++; };
  const c = choice.value;
  const held = autopilot.value;
  // The label filter as drawn (#10154): the one on its way, else the machine's.
  const labels = settingLabels.value ?? held?.status.labels ?? [];
  const rows = labelled(next.value?.rows ?? [], labels);
  const errors = [...problem.value ? problem.value.split("\n") : [], ...(next.value?.errors ?? []).map((e) => e.message)];
  const n = next.value;
  // Autopilot's status as drawn: without the rows of the issues whose fix is on its way.
  const waiting = pending.value;
  const ap = held && waiting.size > 0
    ? { ...held.status, rows: held.status.rows.filter((r) => ![...waiting].some((ref) => ref === r.ref || itemNumber(ref) === r.ref)) }
    : held?.status ?? null;
  const starts = startsNext(ap, rows);
  const summary = nextSummary(ap, rows.find((r) => r.item.node.ref === starts));
  // A lane the page knows is archived has ended: its row goes.
  const agents = Object.values(store.agents.value).flat();
  const running = runningLanes(ap, rows).filter((r) => agents.find((a) => a.id === r.session)?.state !== "archived");
  const count = rows.length + running.length;
  const doAct = (f: Fix) => act(store, f, rows);
  // The read's state, the count and Last update are in the footer, as on every Work page (#5971); no strip.
  const footer = hosts.length === 0 || projects.length === 0 ? { kind: "none" as const }
    : pageFooterState(n !== null, reading.value, fromDevice.value, errors);
  return (
    <div class="work-list next-page work-footed">
      <div class="work-filters next-bar" role="group" aria-label="Autopilot">
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={c.project} choices={projects.map((p) => ({ value: p.id, words: p.name }))}
              onPick={(id) => { choice.value = { project: id }; autopilot.value = null; next.value = null; labelWords.value = null; }} />
          )}
        </div>
        <RefreshButton busy={reading.value} onClick={refresh} />
      </div>
      <p class="next-page-line quiet small">{pageLine}</p>
      <div class={`next-autopilot${summary?.paused ? " paused" : ""}`}>
        <strong>{summary?.head ?? "Autopilot"}</strong>
        {" "}<label class="switch-row next-autopilot-switch" title={autopilotWords.switchHelp}>
          <input type="checkbox" role="switch" aria-label={autopilotWords.title} checked={!!held && held.status.mode !== "off"}
            disabled={!held || settingMode.value !== null || settingLabels.value !== null}
            onChange={(event) => {
              const on = event.currentTarget.checked;
              event.currentTarget.checked = !!held && held.status.mode !== "off";
              void setMode(store, on ? "lowest" : "off");
            }} />
        </label>
        {!summary && <span>{reading.value ? "Reading settings…" : "Settings are unavailable."}</span>}
        {summary?.room && <> · <span>{summary.room}</span></>}
        {summary?.starts && <> · <span>{summary.starts}</span></>}
        {summary?.lastRun && <> · <span>{summary.lastRun}</span></>}
        <MinimumPriority store={store} mode={held?.status.mode ?? "off"} labels={labels} available={held !== null} />
      </div>
      {fixProblem.value && (
        <MessageBanner tone="failure" actions={<button type="button" onClick={() => { fixProblem.value = null; }}>Dismiss</button>}>
          {fixProblem.value}
        </MessageBanner>
      )}
      {hosts.length === 0 ? <EmptyState kind="issue" title={noMachine} />
        : projects.length === 0 ? <EmptyState kind="issue" title={noProjectTitle} line={noProject} />
        : (
          <>
            {next.value === null ? (errors.length > 0 && !reading.value ? <ErrorStrip lines={errors} retry={refresh} middle title={couldNotReadNext} /> : <PlaceholderRows />)
              : count === 0 ? reading.value ? <PlaceholderRows /> : <EmptyState kind="issue" title={emptyTitle} line={labels.length > 0 ? emptyLabelledLine : emptyLine} />
              : (
                <>
                  {<ul class="work-rows next-rows" aria-label="Issues in order">
                    {running.map((r, i) => (
                      <RunningRow key={r.ref} store={store} row={r} place={i + 1} />
                    ))}
                    {rows.map((listed, i) => {
                      // Off hold while its Take off hold is on its way.
                      const r = waiting.has(listed.item.node.ref) ? { ...listed, onHold: false } : listed;
                      const state = rowState(ap, r, r.item.node.ref === starts);
                      return (
                      <IssueRow key={r.item.node.ref} store={store} row={r} place={running.length + i + 1} state={state}
                        detail={stateDetail(state, r, rows, running.length, ap)} fixes={rowFixes(state, r, ap)} room={ap?.room} act={doAct} />
                      );
                    })}
                  </ul>}
                </>
              )}
          </>
        )}
      <WorkFooter state={footer} retry={refresh} at={n !== null ? readAt.value : undefined}
        count={n !== null ? pageCount(count, "issue") : undefined} />
    </div>
  );
}

/** A left click goes in the page; a click with a key or another button is the browser's (a new tab). */
export function goIn(e: MouseEvent, to: Parameters<typeof go>[0]) {
  if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  go(to);
}

/** The cell after a row: its state in words, a link to its lane's session when it runs, and the Fix column (#8278): the
 * actions for the reason it waits for. */
function StateCell({ store, state, detail, fixes, room, act }: {
  store: Store; state: NextState | null; detail?: string | undefined; fixes?: readonly Fix[]; room?: AutopilotRoom | undefined; act?: (f: Fix) => void;
}) {
  if (!state) return null;
  const chat = state.kind === "running" ? chatOf(store, state.session) : undefined;
  return (
    <span class="next-autopilot-cell" data-state={state.kind}>
      <span class="next-state">
        <strong title="Autopilot">{stateWords(state)}</strong>
        {detail && <span class="quiet small">{detail}</span>}
      </span>
      {chat && <a class="link small" href={routeHash(chat)} title={sessionHelp}>{openSession}</a>}
      {fixes && act && <FixButtons store={store} fixes={fixes} room={room} act={act} />}
    </span>
  );
}

const issueWrites = new Set<string>();

function issueActions(store: Store, row: ForgeNextRow) {
  const item = row.item;
  const host = rowsHost;
  if (!host || fromDevice.value || item.node.kind !== "issue" || item.state !== "open" ||
      !store.has(host, Capability.forgeWrite1)) return {};
  const next = lowerIssue({ ...item, onHold: row.onHold }, { priority: true, hold: true });
  const run = async (action: () => Promise<void>) => {
    if (issueWrites.has(item.node.ref)) return;
    issueWrites.add(item.node.ref);
    fixProblem.value = null;
    try { await action(); }
    catch (e) { fixProblem.value = describe(e); }
    finally { issueWrites.delete(item.node.ref); }
  };
  const start = !row.onHold && !workingSession(item.node, Object.values(store.agents.value).flat())
    ? () => void run(async () => { fixProblem.value = await startWorkIssue(store, item.node, host); }) : undefined;
  const lower = next ? () => void run(async () => {
    const detail = await store.link.call("forge/issue", { node: item.node }, host);
    const action = "priority" in next.change ? "priority" : "hold";
    if (detail.item.state !== "open" || detail.item.onHold || detail.item.priority !== item.priority) return;
    if (!detail.actions?.includes(action)) {
      fixProblem.value = "This forge does not offer that issue action.";
      return;
    }
    if ("priority" in next.change) {
      const priority = next.change.priority;
      await store.link.call("forge/priority", priority ? { node: item.node, priority } : { node: item.node }, host);
    } else {
      await store.link.call("forge/hold", { node: item.node, on: true }, host);
    }
    asked.value++;
  }) : undefined;
  const menu = (): MenuItem[] => [
    ...(start ? [{ label: "Start Agent", run: start }] : []),
    ...(next && lower ? [{ label: next.title, run: lower }] : []),
  ];
  return { start, lower, menu };
}

/** An issue of forge/next: its place, the state icon, the title, the priority chip and at most three labels; under it the
 * number and the reasons for its place; then its state. The title is a link to the issue's page. */
function IssueRow({ store, row, place, state, detail, fixes, room, act }: {
  store: Store; row: ForgeNextRow; place: number; state: NextState | null; detail: string | undefined; fixes: readonly Fix[];
  room: AutopilotRoom | undefined; act: (f: Fix) => void;
}) {
  const item = row.item;
  const to = { nav: "work" as const, section: item.node.kind, item: item.node.ref };
  const { start, lower, menu } = issueActions(store, row);
  const swipe = useIssueSwipe(start, lower);
  return (
    <li data-ref={item.node.ref} class={row.onHold ? "on-hold" : undefined}>
      <a class="work-row work-item-row next-row" href={routeHash(to)} onClick={(e) => goIn(e, to)}
        {...swipe} {...menu && {
          onContextMenu: (e: MouseEvent) => openContextMenu(e, menu()),
          onKeyDown: (e: KeyboardEvent) => { if (isMenuKey(e)) openContextMenu(e, menu()); },
          ...holdForMenu(menu),
        }}>
        <span class="next-place" title={placeHelp} aria-label={row.onHold ? onHoldTitle : `Place ${place}`}>{place}</span>
        <span class="work-row-icon"><StateIcon kind={item.node.kind} state={item.state} stateReason={item.stateReason} /></span>
        <WorkCardText title={item.title} detail={issueValues(item)}
          number={itemNumber(item.node.ref)} />
      </a>
      <StateCell store={store} state={state} detail={detail} fixes={fixes} room={room} act={act} />
    </li>
  );
}

/** An issue whose lane runs (#10154): forge/next leaves it out, as its session takes it. Its title is the session's, when
 * the page knows it. */
function RunningRow({ store, row, place }: { store: Store; row: AutopilotRow; place: number }) {
  const node = itemNode(row.ref);
  const to = node ? { nav: "work" as const, section: node.kind, item: row.ref } : undefined;
  const host = row.session ? sessionHost(store.agents.value, row.session) : undefined;
  const title = host && row.session ? store.agent(host, row.session)?.title : undefined;
  const number = itemNumber(row.ref);
  const main = (
    <>
      <span class="next-place" aria-label={`Place ${place}`}>{place}</span>
      <span class="work-row-icon"><StateIcon kind="issue" state="open" /></span>
      <WorkCardText title={title || "Issue"} number={number} detail={null} />
    </>
  );
  return (
    <li data-ref={row.ref} class="running">
      {to ? <a class="work-row work-item-row next-row" href={routeHash(to)} onClick={(e) => goIn(e, to)}>{main}</a>
        : <span class="work-row work-item-row next-row">{main}</span>}
      <StateCell store={store} state={{ kind: "running", session: row.session }} detail={title ? `session: “${title}”` : undefined} />
    </li>
  );
}
