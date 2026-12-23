// The shown project's machines on the list page pattern (#10252, epic #10005), as the Mac's Machines (#10016): the
// machines that hold a folder of the project, and none that only runs the control plane (#10210). Find, a table of
// Name, Kind (the OS and its provider) and State, and + Add Machine…. A row opens the machine's page.
import { useState } from "preact/hooks";
import type { Store } from "../model/store";
import { stateWords } from "../model/capabilities";
import { listEmptyWords } from "../model/listPage";
import { projectMachineRows } from "../model/machineList";
import { inProject } from "../model/projectPick";
import { go } from "../route";
import { AddMachineDialog } from "./AddMachineDialog";
import { ListPage } from "./ListPage";

export function ProjectMachines({ store }: { store: Store }) {
  const [adding, setAdding] = useState(false);
  const shown = store.shownProject.value;
  const holding = new Set<string>();
  for (const [host, folders] of Object.entries(store.folders.value)) {
    if (folders.some((f) => f.folder.archivedAt === undefined && inProject(host, f, shown))) holding.add(host);
  }
  const name = store.shownProjectName.value;
  const rows = projectMachineRows(store.hosts.value, (h) => holding.has(h), store.macHostID.value, stateWords);
  return (
    <>
      <ListPage title="Machines" findPrompt="Find machines" addTitle="Add Machine…"
        emptyMessage={listEmptyWords("machines", name, false)} noMatchesMessage={listEmptyWords("machines", name, true)}
        rows={rows} open={(id) => go({ nav: "machines", section: `machine-${id}` })} add={() => setAdding(true)} />
      {adding && <AddMachineDialog store={store} close={() => setAdding(false)} />}
    </>
  );
}
