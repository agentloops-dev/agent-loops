// The short words of a session's work refs, as its labels said them before #9848: #12 for an
// issue, P#12 for a pull request (P!12 on GitLab), a tracker's key (ENG-4) when it has one.
import type { Agent, SessionWorkRef } from "../protocol/generated";

/** One ref's short word. */
export function workRefWord({ ref }: SessionWorkRef): string {
  if (ref.itemKey) return ref.itemKey;
  const pr = ref.key.itemKind === "pullRequest";
  // A GitLab merge request is !n, as its lineage ref says it.
  const mark = pr && ref.key.provider.toLowerCase() === "gitlab" ? "!" : "#";
  const id = /^\d+$/.test(ref.key.itemID) ? `${mark}${ref.key.itemID}` : ref.key.itemID;
  return pr ? `P${id}` : id;
}

/** The words of the session's refs of a kind ("issue", "pullRequest"), or of every kind. */
export function workRefWords(agent: Pick<Agent, "worksOn">, kind?: string): string[] {
  return (agent.worksOn ?? []).filter(({ ref }) => !kind || ref.key.itemKind === kind).map(workRefWord);
}
