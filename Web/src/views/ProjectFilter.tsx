import type { Store } from "../model/store";
import { pickChoices, pickProject, projectPickWords, wireProject } from "../model/projectPick";
import { orderedFolders } from "../model/sidebar";
import { projectNameOf } from "./Sidebar";

/** The project filter in the page header (#10251), shared by every page: it always names one project, no All projects
 * (#10223). It does not filter Pinned and Recent. */
export function ProjectFilter({ store }: { store: Store }) {
  const choices = pickChoices(orderedFolders(store.hosts.value, store.folders.value, store.macHostID.value));
  if (choices.length === 0) return null;
  return (
    <div class="project-pick">
      <select aria-label={projectPickWords.label} title={projectPickWords.help} value={store.shownProject.value ?? ""}
        onChange={(e) => pickProject((e.currentTarget as HTMLSelectElement).value)}>
        {choices.map((c) => <option key={c.id} value={c.id}>{projectNameOf(wireProject(c.id)) ?? c.name}</option>)}
      </select>
    </div>
  );
}
