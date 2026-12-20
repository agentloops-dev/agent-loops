// The short words of a session's work refs, as its labels said them before #9848: #12 for an
// issue, P#12 for a pull request (P!12 on GitLab), a tracker's key (ENG-4) when it has one.
import type { Agent, SessionRefInput, SessionWorkRef } from "../protocol/generated";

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

/** The kind and label shown in a work ref pill. */
export function workRefItem({ key, itemKey }: SessionRefInput): string {
  const label = itemKey ?? key.itemID;
  if (key.itemKind === "release") return `Release ${label}`;
  if (key.itemKind === "pullRequest") {
    return key.provider === "gitlab" ? `MR !${label}` : `PR #${label}`;
  }
  return /^\d+$/.test(label) ? `Issue #${label}` : `Issue ${label}`;
}

/** The item's page on its saved forge instance. */
export function workRefURL({ key, scopePath, itemKey }: SessionRefInput): string | undefined {
  const { provider, instance, scopeKind, scopeID, itemKind, itemID } = key;
  const scope = (scopePath ?? scopeID).split("/");
  let path: string[];
  switch (`${provider}/${scopeKind}/${itemKind}`) {
    case "github/repository/pullRequest":
      path = [...scope, "pull", itemID];
      break;
    case "forgejo/repository/pullRequest":
    case "gitea/repository/pullRequest":
      path = [...scope, "pulls", itemID];
      break;
    case "github/repository/issue":
    case "forgejo/repository/issue":
    case "gitea/repository/issue":
    case "bitbucket/repository/issue":
      path = [...scope, "issues", itemID];
      break;
    case "github/repository/release":
    case "forgejo/repository/release":
    case "gitea/repository/release":
      path = [...scope, "releases", "tag", itemID];
      break;
    case "gitlab/repository/issue":
      path = [...scope, "-", "issues", itemID];
      break;
    case "gitlab/repository/pullRequest":
      path = [...scope, "-", "merge_requests", itemID];
      break;
    case "gitlab/repository/release":
      path = [...scope, "-", "releases", itemID];
      break;
    case "bitbucket/repository/pullRequest":
      path = [...scope, "pull-requests", itemID];
      break;
    case "jira/project/issue":
      path = ["browse", itemKey ?? itemID];
      break;
    case "linear/team/issue":
      if (scope.length !== 2) return undefined;
      path = [scope[0]!, "issue", itemKey ?? itemID];
      break;
    case "azuredevops/repository/pullRequest":
      if (scope.length !== 3 || instance !== "dev.azure.com") return undefined;
      path = [...scope.slice(0, 2), "_git", scope[2]!, "pullrequest", itemID];
      break;
    case "azureboards/project/issue":
      path = [...scope, "_workitems", "edit", itemID];
      break;
    default:
      return undefined;
  }
  if (!/^[a-zA-Z0-9.\[\]:-]+$/.test(instance) || path.some((part) => !part || part === "." || part === "..")) return undefined;
  try {
    // The saved forge supplies the authority. This address is only a link the person can open.
    const relative = `//${instance}/${path.map((part) => encodeURIComponent(part)).join("/")}`;
    return new URL(relative, "https://github.com/").href;
  } catch {
    return undefined;
  }
}
