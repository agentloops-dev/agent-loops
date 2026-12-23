// Artifacts on the list page pattern (#10252), as the Mac's MainWindowArtifactsPage (#10017): a project's published
// artifacts, read from the control plane's artifacts/list, with the name, its kind and whether writers diverged.
import type { Artifact, ArtifactListAsk, ArtifactListPage } from "../protocol/generated";
import { bytesInWords } from "./artifacts";
import { byName, type ListRow } from "./listPage";

/** Pages read for one project: a store bound, so a project with very many artifacts shows the first of them. */
export const mostPages = 5;
export const pageLimit = 100;

/** The Kind column: the artifact's kind, capitalised. */
export function artifactKind(a: Pick<Artifact, "kind">): string {
  return a.kind.charAt(0).toUpperCase() + a.kind.slice(1);
}

/** The State column: published, or competing versions when two writers diverged. */
export function artifactState(a: Pick<Artifact, "heads">): string {
  return (a.heads?.length ?? 0) > 1 ? "Competing versions" : "Published";
}

/** The rows, by name; a deleted artifact is not listed. */
export function artifactRows(artifacts: readonly Artifact[]): ListRow[] {
  return byName(artifacts.filter((a) => a.deleted !== true).map((a) => ({
    id: a.ref, name: a.name, kind: artifactKind(a), state: artifactState(a),
  })));
}

/** The line under an opened artifact: its versions and size. */
export function artifactLine(a: Pick<Artifact, "versions" | "size" | "updated">): string {
  const versions = a.versions === 1 ? "1 version" : `${a.versions} versions`;
  const size = a.size === undefined ? "" : `, ${bytesInWords(a.size)}`;
  return `${versions}${size}, updated ${a.updated}`;
}

/** The ask for one page of a project's artifacts. */
export function listAsk(project: string, cursor?: string): ArtifactListAsk {
  return { topic: project, project, limit: pageLimit, ...cursor ? { cursor } : {} };
}

/** Every page the bound allows, through `read`. */
export async function readArtifacts(project: string, read: (ask: ArtifactListAsk) => Promise<ArtifactListPage>): Promise<Artifact[]> {
  const found: Artifact[] = [];
  let cursor: string | undefined;
  for (let page = 0; page < mostPages; page++) {
    const got = await read(listAsk(project, cursor));
    found.push(...got.artifacts);
    cursor = got.next;
    if (cursor === undefined) break;
  }
  return found;
}
