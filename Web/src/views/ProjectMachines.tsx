// Every machine on the list page pattern (#10252, epic #10005), as the Mac's Machines: whatever the shown project, and
// one that only runs the control plane too (#10619). Find, a table of
// Name, Kind (the OS and its provider) and State, and + Add Machine…. A row opens the machine's page.
import { useState } from "preact/hooks";
import type { Store } from "../model/store";
import { stateWords } from "../model/capabilities";
import { listEmptyWords } from "../model/listPage";
import { machinePageRows } from "../model/machineList";
import { go } from "../route";
import { AddMachineDialog } from "./AddMachineDialog";
import { ListPage } from "./ListPage";

export function ProjectMachines({ store }: { store: Store }) {
  const [adding, setAdding] = useState(false);
  const rows = machinePageRows(store.hosts.value, store.macHostID.value, stateWords);
  return (
    <>
      <ListPage title="Machines" findPrompt="Find machines" addTitle="Add Machine…"
        emptyMessage={listEmptyWords("machines", undefined, false)} noMatchesMessage={listEmptyWords("machines", undefined, true)}
        rows={rows} open={(id) => go({ nav: "machines", section: `machine-${id}` })} add={() => setAdding(true)} />
      {adding && <AddMachineDialog store={store} close={() => setAdding(false)} />}
    </>
  );
}
