import type { Method, Params, Result } from "../protocol/methods";
import { Capability } from "../protocol/capabilities.generated";
import { CallFailed, methodNotFound } from "./errors";
import { wireProject } from "./projectPick";
import type { Store } from "./store";

type ProjectForgeMethod = Extract<Method, `forge/project${string}`>;

/** Only a missing method or a project without a route permits a legacy request. */
export async function projectForge<M extends ProjectForgeMethod>(store: Store, method: M, params: Params<M>,
  github = true): Promise<Result<M> | undefined> {
  const project = wireProject(store.shownProject.value);
  if (!github || !project || !store.planeHas(Capability.forgeProject1)) return undefined;
  try {
    return await store.link.call(method, { ...params, project });
  } catch (e) {
    if (e instanceof CallFailed && e.code === methodNotFound) return undefined;
    throw e;
  }
}
