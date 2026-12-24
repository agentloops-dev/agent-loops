// Artifacts on the list page pattern (#10252, epic #10005), as the Mac's Artifacts page (#10017): the shown project's
// published artifacts, Find, and a table of Name, Kind and State. A row opens its details beneath the table. Publishing
// is from the Mac or an agent: the + button says so.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { Artifact } from "../protocol/generated";
import { Capability } from "../protocol/capabilities.generated";
import { wireProject } from "../model/projectPick";
import { artifactLine, artifactRows, artifactState, readArtifacts } from "../model/artifactsList";
import { bytesInWords } from "../model/artifacts";
import { findRows, listEmptyWords } from "../model/listPage";
import { describe } from "../model/errors";
import { Icon } from "./Icon";
import { MailListPage, type MailRow } from "./MailListPage";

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
  const [find, setFind] = useState("");
  // Orange: writers diverged and someone has to pick a version.
  const rows: MailRow[] = findRows(artifactRows(artifacts ?? []), find).map((r) => {
    const a = artifacts?.find((x) => x.ref === r.id);
    return { id: r.id, name: r.name, trailing: a?.updated ?? "", line2: `${r.kind}${a?.size === undefined ? "" : ` · ${bytesInWords(a.size)}`}`,
      preview: a ? artifactLine(a) : r.state, dot: r.state === "Competing versions" ? "needs" : undefined };
  });
  return (
    <MailListPage title="Artifacts" rows={rows} selected={chosen} select={setChosen} reading={artifacts === null}
      problem={problem ?? undefined} emptyTitle={find.trim() === "" ? "No artifacts" : "No matches"}
      emptyLine={listEmptyWords("artifacts", name, find.trim() !== "")} nothingPicked="No artifact selected"
      toolbar={<div class="mail-toolbar" role="group" aria-label="Artifacts toolbar">
        <input type="search" placeholder="Find artifacts" aria-label="Find artifacts" value={find}
          onInput={(e) => setFind((e.currentTarget as HTMLInputElement).value)} />
        <button type="button" class="icon" aria-label="Publish Artifact…" disabled
          title="Artifacts are published from the Mac or by an agent"><Icon name="plus" /></button>
      </div>}
      detail={opened && (
        <section class="list-page-detail" aria-label={opened.name}>
          <h2 class="section-head">{opened.name}</h2>
          <p class="quiet small">{artifactLine(opened)}</p>
          {artifactState(opened) === "Competing versions" && <p class="small">Competing versions: pick the one to keep on the Mac.</p>}
          <p class="quiet small">{opened.ref}</p>
        </section>
      )} />
  );
}
