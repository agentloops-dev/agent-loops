// Work ▸ Autopilot activity (#8276, epic #8210; wireframes v2): what Autopilot started, paused, resumed or skipped on
// each run, and why, newest first, from autopilot/log (#8185), with filters by kind and by epic. Next's summary line
// opens it. A Mac + web page; the Mac's window draws the same (Shared/UI/Work/WorkAutopilotView.swift).
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import type { AutopilotLogEntry } from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";
import type { Store } from "../model/store";
import { sessionHost } from "../model/lineage";
import { lastUpdateAge } from "../model/lastUpdate";
import { forgeHosts } from "../model/workLists";
import {
  activityClock, activityEmpty, activityEpics, activityItem, activityKindTitle, activityKinds, activityMissing, activityNever, activityNotRead, activityPageLine, activitySession, activityWhat,
  activityWhy, filteredActivity, itemNumber, nextFolders, noMachine, noProject, noProjectTitle, activityFix, autopilotRowOf, fixFailed,
  type ActivityKind, type Fix,
} from "../model/workNext";
import { describe } from "../model/errors";
import type { ProjectPane } from "../model/projectSettings";
import { FixButtons, RaiseEstimateModal, SettingsAt, openFix, raiseEstimate, type Held, type RaiseAsk } from "./WorkNextFixes";
import { MessageBanner } from "./MessageKinds";
import { pageCount, pageFooterState } from "../model/workFooter";
import { routeHash } from "../route";
import { workProjects } from "./Work";
import { askAutopilot, goIn } from "./WorkNext";
import { DataTable, type Column } from "./DataTable";
import { EmptyState, FilterMenu, PlaceholderRows, RefreshButton, WorkFooter } from "./WorkParts";

const project = signal("");
const kind = signal<ActivityKind>("all");
const epic = signal("");
const held = signal<Held | null>(null);
/** The epic Raise estimate… is open for (#8278), the Project Settings pane a fix opened, and why the last raise failed. */
const raising = signal<RaiseAsk | null>(null);
const settingsPane = signal<ProjectPane | null>(null);
const fixProblem = signal<string | null>(null);

/** A line's fix: Raise estimate… opens its sheet; the rest open a place. */
function act(store: Store, f: Fix) {
  if (f.kind === "raiseEstimate") {
    const budget = autopilotRowOf(held.value?.status ?? null, f.ref)?.budget;
    if (budget) raising.value = { ref: f.ref, title: "", budget };
    return;
  }
  openFix(store, f, held.value, (pane) => { settingsPane.value = pane; });
}

async function raise(store: Store, ask: RaiseAsk, dollars: number, hours: number) {
  const h = held.value;
  if (!h) return;
  fixProblem.value = null;
  try {
    const status = await raiseEstimate(store, h, ask, dollars, hours);
    if (status) held.value = { ...h, status };
  } catch (e) {
    fixProblem.value = fixFailed({ kind: "raiseEstimate", ref: ask.ref }, ask.ref, describe(e));
  }
  asked.value++;
}
const reading = signal(false);
const tried = signal(false);
const asked = signal(0);
let read: string | undefined;

async function load(store: Store) {
  const projects = workProjects(store);
  const hosts = forgeHosts(store).map((h) => h.id);
  const picked = projects.find((p) => p.id === project.value) ?? projects[0];
  const key = `${asked.value} ${picked?.id} ${hosts.join(",")}`;
  if (read === key || !picked) return;
  read = key;
  if (project.value !== picked.id) project.value = picked.id;
  reading.value = true;
  try {
    const got = await askAutopilot(store, nextFolders(picked, hosts), held.peek());
    if (read === key && got) held.value = got;
  } finally {
    if (read === key) { reading.value = false; tried.value = true; }
  }
}

export function WorkAutopilot({ store }: { store: Store }) {
  const projects = workProjects(store);
  const hosts = forgeHosts(store);
  const hostKey = hosts.map((h) => h.id).join(",");
  const projectKey = projects.map((p) => p.id).join(",");
  useEffect(() => { void load(store); }, [asked.value, project.value, hostKey, projectKey]);
  useEffect(() => {
    const t = setInterval(() => { asked.value++; }, 60_000);
    return () => clearInterval(t);
  }, []);
  const refresh = () => { asked.value++; };
  const log = held.value?.log ?? null;
  const entries = log?.entries ?? [];
  const shown = filteredActivity(entries, kind.value, epic.value);
  const epics = activityEpics(entries);
  const problem = held.value?.logProblem;
  const failed = tried.value && !reading.value && !log;
  // A failed read says so with Try again; the log on screen stays, with its own time (#8274).
  const footer = hosts.length === 0 || projects.length === 0 ? { kind: "none" as const }
    : pageFooterState(log !== null, reading.value, false, problem ? [problem] : failed && !held.value ? [activityNotRead] : []);
  const columns: Column<AutopilotLogEntry>[] = [
    { id: "when", title: "When", cell: (e) => <span title={activityClock(fromWireDate(e.at).getTime(), Date.now())}>{lastUpdateAge(fromWireDate(e.at).getTime())}</span> },
    { id: "what", title: "What", cell: (e) => e.kind === "skipped" ? activityWhat(e) : <strong>{activityWhat(e)}</strong> },
    {
      id: "epic", title: "Epic", cell: (e) => {
        const words = activityItem(e);
        if (!e.ref || words === "main" || !words) return words;
        const to = { nav: "work" as const, section: "issue", item: e.ref };
        return <a class="link" href={routeHash(to)} onClick={(ev) => goIn(ev, to)}>{words}</a>;
      },
    },
    {
      id: "why", title: "Why", cell: (e) => {
        const host = e.session ? sessionHost(store.agents.value, e.session) : undefined;
        const session = host && e.session ? store.agent(host, e.session) : undefined;
        const chat = host && session ? { host, folder: session.worktree?.folder || session.cwd, session: session.id } : undefined;
        // The same fix as on Next (wireframes v2, #8278), else the session it started.
        const fix = activityFix(e, held.value?.status ?? null);
        if (fix) return <>{activityWhy(e)} <FixButtons store={store} fixes={[fix]} room={held.value?.status.room} prominent={false} act={(f) => act(store, f)} /></>;
        return <>{activityWhy(e)}{chat && <> · <a class="link" href={routeHash(chat)}>{activitySession}</a></>}</>;
      },
    },
  ];
  return (
    <div class="work-list next-page work-footed">
      <div class="work-filters next-bar" role="group" aria-label="Autopilot activity">
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={project.value} choices={projects.map((p) => ({ value: p.id, words: p.name }))}
              onPick={(id) => { project.value = id; held.value = null; epic.value = ""; }} />
          )}
          <div class="diff-choice" role="group" aria-label="Kind">
            {activityKinds.map((k) => (
              <button key={k} type="button" aria-pressed={kind.value === k} onClick={() => { kind.value = k; }}>{activityKindTitle[k]}</button>
            ))}
          </div>
          {(epics.length > 0 || epic.value) && (
            <FilterMenu label="Epic" value={epic.value} any="Any" choices={epics.map((ref) => ({ value: ref, words: itemNumber(ref) }))}
              onPick={(ref) => { epic.value = ref; }} />
          )}
        </div>
        <RefreshButton busy={reading.value} onClick={refresh} />
      </div>
      <p class="next-page-line quiet small">{activityPageLine}</p>
      {fixProblem.value && (
        <MessageBanner tone="failure" actions={<button type="button" onClick={() => { fixProblem.value = null; }}>Dismiss</button>}>
          {fixProblem.value}
        </MessageBanner>
      )}
      {raising.value && <RaiseEstimateModal ask={raising.value} close={() => { raising.value = null; }}
        raise={(d, h) => { const ask = raising.value; if (ask) void raise(store, ask, d, h); }} />}
      {settingsPane.value && held.value && <SettingsAt store={store} held={held.value} pane={settingsPane.value} close={() => { settingsPane.value = null; }} />}
      {hosts.length === 0 ? <EmptyState kind="issue" title={noMachine} />
        : projects.length === 0 ? <EmptyState kind="issue" title={noProjectTitle} line={noProject} />
        : !log ? !failed ? <PlaceholderRows />
          : held.value?.logMissing ? <EmptyState kind="issue" title={activityMissing} />
          : <EmptyState kind="issue" title={activityNotRead} line={problem} action={{ words: "Try again", run: refresh }} />
        : entries.length === 0 ? <EmptyState kind="issue" title={activityNever} />
        : (
          <DataTable id="autopilot-activity" label="Autopilot activity" columns={columns} rows={shown}
            rowKey={(e) => `${e.run}-${e.at}-${e.kind}-${e.ref ?? ""}`} order={{ column: "", dir: "desc" }} empty={activityEmpty} />
        )}
      <WorkFooter state={footer} retry={refresh} at={log ? held.value?.logRead : undefined}
        count={log ? pageCount(shown.length, "run") : undefined} />
    </div>
  );
}
