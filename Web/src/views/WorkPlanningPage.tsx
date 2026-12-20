import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { pageFooterState } from "../model/workFooter";
import { forgeHosts } from "../model/workLists";
import { choiceFrom, choiceWords, rememberEach, remembered } from "../model/workRemembered";
import { planningFolder, planningStartPrompt } from "../model/work";
import { type Route, route } from "../route";
import { Capability } from "../protocol/capabilities.generated";
import { offerStart } from "./NewAgent";
import { workProjects } from "./Work";
import { EmptyState, FilterMenu, RefreshButton, WorkFooter } from "./WorkParts";
import type { Store } from "../model/store";
import type { ComponentChildren } from "preact";
import { type PlanningItem, type ReadHost, usePlanningRows } from "./usePlanningRows";

/** The project choice shared by Goals and Lanes, kept under Timeline's old name (#10003), as the window keeps it. */
export const planningProject = signal<string>(choiceFrom(remembered("timeline"), "project", ""));
rememberEach("timeline", () => choiceWords({ project: planningProject.value }, { project: "" }));

/** The project an address names for this page (#7949): the Mac's lane link opens #/work/lanes/<ref>?project=<id>, so the
 *  page shows the Mac window's project, not the one last picked here. */
export function askedProject(r: Route, kind: "goals" | "lanes"): string | undefined {
  if (r.nav !== "work" || r.section !== kind || !r.query) return undefined;
  return new URLSearchParams(r.query).get("project") || undefined;
}

/** What a row's right-click menu needs (#8239): the machine that writes, and a read after a write. */
export interface PlanningEdit {
  store: Store; host: string | undefined; reload: () => void;
  /** The project read, whether a read is out, and when the page's rows were read (#8106: Last update on a lead card). */
  project: string; reading: boolean; at: number | undefined;
}

export function WorkPlanningPage<Item extends PlanningItem>({ store, kind, capability, read, render }: {
  store: Store;
  kind: "goals" | "lanes";
  capability: Capability;
  read: ReadHost<Item>;
  /** `edit`: where an issue row's priority and On hold are written (a machine of the person's that writes), and how to read again after one. */
  render: (items: Item[], edit: PlanningEdit) => ComponentChildren;
}) {
  const [refresh, setRefresh] = useState(0);
  const [problem, setProblem] = useState<string>();
  const projects = workProjects(store);
  const asked = askedProject(route.value, kind);
  const askedHere = asked !== undefined && projects.some((item) => item.id === asked);
  // Once its project is here, the address's choice becomes the page's; the Project menu changes it after.
  useEffect(() => { if (askedHere) planningProject.value = asked; }, [asked, askedHere]);
  const selected = projects.find((item) => item.id === planningProject.value) ?? projects[0];
  const selectedHosts = new Set([...selected?.folders ?? []].map((folder) => folder.split("|", 1)[0]));
  const hosts = forgeHosts(store).filter((host) => selectedHosts.has(host.id) && store.has(host.id, capability));
  const rows = usePlanningRows(store, selected?.id ?? "", hosts.map((host) => host.id).join(","), refresh, read);
  const reload = () => setRefresh((previous) => previous + 1);
  const writer = hosts.find((host) => store.has(host.id, Capability.forgeWrite1))?.id;
  const failed = rows.answered !== undefined && rows.answered < hosts.length;
  const footer = pageFooterState(rows.readAt !== undefined, rows.reading, false,
    failed ? [`Some machines could not read ${kind}.`] : []);
  // A new goal or lane (#9101): the new-session form in the project's folder, filled in. Nothing starts.
  const folder = selected ? planningFolder(selected, hosts) : undefined;
  const startNew = () => {
    if (!folder) { setProblem("No folder of this project is here."); return; }
    setProblem(undefined);
    const why = offerStart(store, folder.host, folder.folder, { prompt: planningStartPrompt(kind) });
    if (why) setProblem(why);
  };
  return (
    <div class="work-list work-footed">
      <div class="work-filters planning-bar" role="group" aria-label={kind === "goals" ? "Goals" : "Lanes"}>
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={selected?.id ?? ""} choices={projects.map((item) => ({ value: item.id, words: item.name }))}
              onPick={(id) => { planningProject.value = id; }} />
          )}
        </div>
        <div class="planning-trailing">
          {selected && <button type="button" class="work-new-button" onClick={startNew}>{kind === "goals" ? "New goal" : "New lane"}</button>}
          <RefreshButton busy={rows.reading} onClick={reload} />
        </div>
      </div>
      {problem && <p class="work-planning-note" role="alert">{problem}</p>}
      {rows.items.length > 0 ? render(rows.items, { store, host: writer, reload, project: selected?.id ?? "", reading: rows.reading, at: rows.readAt })
        : !selected ? <EmptyState kind={kind} title="No project to show" />
        : hosts.length === 0 || rows.answered === 0 ? <EmptyState kind={kind} title={kind === "goals" ? "Goals unavailable" : "Lanes unavailable"} />
        : !rows.reading && <EmptyState kind={kind} title={`No ${kind}`} />}
      <WorkFooter state={footer} at={rows.readAt} retry={reload} />
    </div>
  );
}
