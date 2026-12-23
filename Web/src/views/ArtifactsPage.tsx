// Artifacts on the list page pattern (#10252, epic #10005), as the Mac's Artifacts page (#10017): the shown project's
// published artifacts, Find, and a table of Name, Kind and State. A row opens its details beneath the table. Publishing
// is from the Mac or an agent: the + button says so.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { Artifact } from "../protocol/generated";
import { Capability } from "../protocol/capabilities.generated";
import { wireProject } from "../model/projectPick";
import { artifactLine, artifactRows, readArtifacts } from "../model/artifactsList";
import { listEmptyWords } from "../model/listPage";
import { describe } from "../model/errors";
import { ListPage } from "./ListPage";

export function ArtifactsPage({ store }: { store: Store }) {
  const project = wireProject(store.shownProject.value);
  const name = store.shownProjectName.value;
  const can = store.planeHas(Capability.artifactsBrowse1);
  const [artifacts, setArtifacts] = useState<Artifact[] | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [chosen, setChosen] = useState<string | undefined>();
  useEffect(() => {
    setArtifacts(null); setProblem(null); setChosen(undefined);
    if (!can || project === undefined) { setArtifacts([]); return; }
    let current = true;
    readArtifacts(project, (ask) => store.link.call("artifacts/list", ask)).then(
      (found) => { if (current) setArtifacts(found); },
      (error) => { if (current) { setProblem(`Could not read artifacts. ${describe(error)}`); setArtifacts([]); } });
    return () => { current = false; };
  }, [project, can]);
  const opened = artifacts?.find((a) => a.ref === chosen);
  return (
    <>
      {problem && <p class="small failure" role="status">{problem}</p>}
      <ListPage title="Artifacts" findPrompt="Find artifacts" addTitle="Publish Artifact…"
        addHelp="Artifacts are published from the Mac or by an agent"
        emptyMessage={listEmptyWords("artifacts", name, false)} noMatchesMessage={listEmptyWords("artifacts", name, true)}
        rows={artifactRows(artifacts ?? [])} loading={artifacts === null}
        open={(id) => setChosen(id === chosen ? undefined : id)}>
        {opened && (
          <section class="list-page-detail" aria-label={opened.name}>
            <h2 class="section-head">{opened.name}</h2>
            <p class="quiet small">{artifactLine(opened)}</p>
            <p class="quiet small">{opened.ref}</p>
          </section>
        )}
      </ListPage>
    </>
  );
}
