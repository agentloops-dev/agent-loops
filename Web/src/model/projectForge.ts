import type { Method, Params, Result } from "../protocol/methods";
import { Capability } from "../protocol/capabilities.generated";
import { CallFailed, methodNotFound } from "./errors";
import { wireProject } from "./projectPick";
import type { Store } from "./store";

type ProjectForgeMethod = Extract<Method, `forge/project${string}`>;

export function routesProjectForgeRef(ref: string): boolean {
  return ["github", "gitlab", "forgejo", "bitbucket", "azuredevops", "azureboards", "linear", "jira"]
    .some((provider) => ref.startsWith(`${provider}:`));
}

export function routesProjectForgeLabelRef(ref: string): boolean {
  return routesProjectForgeRef(ref) && !ref.startsWith("github:");
}

/** Only a missing method or a project without a route permits a legacy request. */
export async function projectForge<M extends ProjectForgeMethod>(store: Store, method: M, params: Params<M>,
  route = true): Promise<Result<M> | undefined> {
  const project = wireProject(store.shownProject.value);
  if (!route || !project || !store.planeHas(Capability.forgeProject1)) return undefined;
  try {
    return await store.link.call(method, { ...params, project });
  } catch (e) {
    if (e instanceof CallFailed && e.code === methodNotFound) return undefined;
    throw e;
  }
}
