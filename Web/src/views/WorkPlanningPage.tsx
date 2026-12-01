import { signal } from "@preact/signals";
import { useState } from "preact/hooks";
import { pageFooterState } from "../model/workFooter";
import { forgeHosts } from "../model/workLists";
import { choiceFrom, remembered } from "../model/workRemembered";
import type { Capability } from "../protocol/capabilities.generated";
import { workProjects } from "./Work";
import { EmptyState, FilterMenu, RefreshButton, WorkFooter } from "./WorkParts";
import type { Store } from "../model/store";
import type { ComponentChildren } from "preact";
import { type PlanningItem, type ReadHost, usePlanningRows } from "./usePlanningRows";

/** The project choice shared by Goals, Lanes and Timeline. */
export const planningProject = signal<string>(choiceFrom(remembered("timeline"), "project", ""));

export function WorkPlanningPage<Item extends PlanningItem>({ store, kind, capability, read, render }: {
  store: Store;
  kind: "goals" | "lanes";
  capability: Capability;
  read: ReadHost<Item>;
  render: (items: Item[]) => ComponentChildren;
}) {
  const [refresh, setRefresh] = useState(0);
  const projects = workProjects(store);
  const selected = projects.find((item) => item.id === planningProject.value) ?? projects[0];
  const selectedHosts = new Set([...selected?.folders ?? []].map((folder) => folder.split("|", 1)[0]));
  const hosts = forgeHosts(store).filter((host) => selectedHosts.has(host.id) && store.has(host.id, capability));
  const rows = usePlanningRows(store, selected?.id ?? "", hosts.map((host) => host.id).join(","), refresh, read);
  const reload = () => setRefresh((previous) => previous + 1);
  const failed = rows.answered !== undefined && rows.answered < hosts.length;
  const footer = pageFooterState(rows.readAt !== undefined, rows.reading, false,
    failed ? [`Some machines could not read ${kind}.`] : []);
  return (
    <div class="work-list work-footed">
      <div class="work-filters timeline-bar" role="group" aria-label={kind === "goals" ? "Goals" : "Lanes"}>
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={selected?.id ?? ""} choices={projects.map((item) => ({ value: item.id, words: item.name }))}
              onPick={(id) => { planningProject.value = id; }} />
          )}
        </div>
        <RefreshButton busy={rows.reading} onClick={reload} />
      </div>
      {rows.items.length > 0 ? render(rows.items)
        : !selected ? <EmptyState kind={kind} title="No project to show" />
        : hosts.length === 0 || rows.answered === 0 ? <EmptyState kind={kind} title={kind === "goals" ? "Goals unavailable" : "Lanes unavailable"} />
        : !rows.reading && <EmptyState kind={kind} title={`No ${kind}`} />}
      <WorkFooter state={footer} at={rows.readAt} retry={reload} />
    </div>
  );
}
