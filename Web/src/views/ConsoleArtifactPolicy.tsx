import { useSignal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { describe } from "../model/errors";
import type { Store } from "../model/store";
import { Failure, type ArtifactGot, type ArtifactPolicyAsk, type ArtifactPolicyResult,
  type ArtifactPolicyRules, type ArtifactPolicySet, type Project } from "../protocol/generated";
import { CallFailed } from "../wire/link";
import { LastUpdate } from "./LastUpdate";
import { ask, MessageBanner } from "./MessageKinds";

export function useArtifactPolicyFlag(store: Store, check: boolean, down: boolean): boolean {
  const enabled = useSignal(false);
  const changes = store.userScopeChanges.value;
  useEffect(() => {
    if (!check || down) return;
    let active = true;
    void store.link.call("user/settings", {}).then(({ artifactFeatures: flags }) => {
      if (active) enabled.value = flags !== null && typeof flags === "object" &&
        "artifacts" in flags && flags.artifacts === true;
    }, () => { if (active) enabled.value = false; });
    return () => { active = false; };
  }, [store, check, down, changes]);
  return check && enabled.value;
}

export function ArtifactPolicyPage({ store, down }: { store: Store; down: boolean }) {
  const scope = useSignal("project");
  const projects = useSignal<Project[]>();
  const project = useSignal("");
  const problem = useSignal("");
  const retry = useSignal(0);
  const changes = store.projectsChanges.value;
  const attempt = retry.value;
  useEffect(() => {
    if (down) return;
    let active = true;
    void store.link.call("projects/list", {}).then((result) => {
      if (!active) return;
      projects.value = result.projects;
      if (!result.projects.some((item) => item.id === project.peek())) project.value = result.projects[0]?.id ?? "";
      problem.value = "";
    }, (error) => { if (active) problem.value = describe(error); });
    return () => { active = false; };
  }, [store, down, changes, attempt]);

  return <div class="artifact-policy">
    <label class="select-label">Policy scope
      <select value={scope.value} onChange={(event) => { scope.value = event.currentTarget.value; }}>
        <option value="project">Project</option>
        <option value="artifact">Artifact</option>
      </select>
    </label>
    {scope.value === "artifact" ? <ArtifactScope store={store} down={down} /> : <>
      {problem.value && <MessageBanner tone="failure">{problem.value}{" "}
        <button type="button" disabled={down} onClick={() => { retry.value += 1; }}>Retry</button>
      </MessageBanner>}
      {projects.value === undefined && !problem.value && <p role="status">Loading projects…</p>}
      {projects.value?.length === 0 && <p class="hint">No projects are available.</p>}
      {!!projects.value?.length && <label class="select-label">Project
        <select value={project.value} onChange={(event) => { project.value = event.currentTarget.value; }}>
          {projects.value.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
      </label>}
      {project.value && <PolicyEditor key={project.value} store={store} down={down} topic={project.value}
        name={projects.value?.find((item) => item.id === project.value)?.name ?? project.value} />}
    </>}
  </div>;
}

function ArtifactScope({ store, down }: { store: Store; down: boolean }) {
  const ref = useSignal("");
  const found = useSignal<ArtifactGot>();
  const busy = useSignal(false);
  const problem = useSignal("");
  const lookup = async () => {
    if (busy.value || down) return;
    const requested = ref.value.trim();
    if (!requested) return;
    busy.value = true;
    problem.value = "";
    found.value = undefined;
    try {
      const result = await store.link.call("artifacts/get", { ref: requested });
      if (result.artifact.ref === requested) found.value = result;
      else problem.value = "Enter the artifact’s name reference.";
    } catch (error) {
      problem.value = artifactPolicyError(error);
    } finally {
      busy.value = false;
    }
  };
  const artifact = found.value;
  return <>
    <form onSubmit={(event) => { event.preventDefault(); void lookup(); }}>
      <label class="setting">Artifact reference
        <input required class="artifact-reference" value={ref.value} disabled={busy.value} placeholder="agents:artifact:relay#build-notes"
          onInput={(event) => { ref.value = event.currentTarget.value; found.value = undefined; problem.value = ""; }} />
      </label>
      <button type="submit" disabled={down || busy.value}>{busy.value ? "Opening…" : "Open artifact"}</button>
    </form>
    {problem.value && <MessageBanner tone="failure">{problem.value}</MessageBanner>}
    {artifact && <PolicyEditor key={artifact.artifact.ref} store={store} down={down}
      topic={artifact.artifact.topic} id={artifact.artifact.id} name={artifact.artifact.name}
      head={artifact.version.number} versions={artifact.artifact.versions} />}
  </>;
}

function artifactPolicyError(error: unknown): string {
  // Policy refusals explain the lock that stopped the change.
  return error instanceof CallFailed && error.code === Failure.notPermitted && error.message
    ? error.message : describe(error);
}

function usePolicy(store: Store, down: boolean, topic: string, id?: string, number?: number) {
  const loaded = useSignal<{ policy: ArtifactPolicyResult; at: number }>();
  const problem = useSignal("");
  const conflict = useSignal(false);
  const saved = useSignal("");
  const busy = useSignal(false);
  const retry = useSignal(0);
  const attempt = retry.value;
  const target: ArtifactPolicyAsk = { topic, ...id !== undefined && { id }, ...number !== undefined && { number } };
  const install = (policy: ArtifactPolicyResult) => {
    loaded.value = { policy, at: Date.now() };
    problem.value = "";
    conflict.value = false;
  };
  useEffect(() => {
    if (down) return;
    let active = true;
    busy.value = true;
    void store.link.call("artifacts/getPolicy", target).then((policy) => {
      if (active) install(policy);
    }, (error) => {
      if (active) problem.value = artifactPolicyError(error);
    }).finally(() => { if (active) busy.value = false; });
    return () => { active = false; };
  }, [store, down, topic, id, number, attempt]);

  const save = async (update: Omit<ArtifactPolicySet, "topic" | "id" | "number" | "revision">) => {
    const current = loaded.value;
    if (!current || busy.value || down || conflict.value) return;
    busy.value = true;
    saved.value = "";
    problem.value = "";
    try {
      const next = await store.link.call("artifacts/setPolicy", { ...target, revision: current.policy.revision, ...update });
      install(next);
      saved.value = next.notice ?? "Saved.";
    } catch (error) {
      conflict.value = error instanceof CallFailed && error.code === Failure.changedElsewhere;
      problem.value = conflict.value ? "Someone changed the policy. Review the current policy before you save again." : artifactPolicyError(error);
    } finally {
      busy.value = false;
    }
  };
  return { loaded, problem, conflict, saved, busy, save, refresh: () => { retry.value += 1; } };
}

type PolicyState = ReturnType<typeof usePolicy>;

function PolicyStatus({ state, down }: { state: PolicyState; down: boolean }) {
  return <>
    {state.loaded.value && <LastUpdate at={state.loaded.value.at} />}
    {state.busy.value && <p role="status">{state.loaded.value ? "Updating…" : "Loading policy…"}</p>}
    {state.problem.value && <MessageBanner tone="failure">
      {state.problem.value}{" "}
      {(!state.loaded.value || state.conflict.value) && <button type="button" disabled={down || state.busy.value}
        onClick={state.refresh}>{state.conflict.value ? "Review changes" : "Retry"}</button>}
    </MessageBanner>}
    {state.saved.value && <MessageBanner tone="success">{state.saved.value}</MessageBanner>}
  </>;
}

function PolicyEditor({ store, down, topic, id, name, head, versions }: {
  store: Store; down: boolean; topic: string; id?: string; name: string; head?: number; versions?: number;
}) {
  const state = usePolicy(store, down, topic, id);
  const editing = useSignal(false);
  const version = useSignal(head);
  const review = useSignal<number>();
  const result = state.loaded.value?.policy;
  const bucket = result?.enforcement === "bucket-lock";
  const disabled = down || state.busy.value || state.conflict.value;
  return <>
    <PolicyStatus state={state} down={down} />
    {result && <>
      {id && <h3 class="section-head">{name}</h3>}
      <p class="hint">{bucket ? "Bucket with Object Lock." :
        "Folder store. Dragon Rider enforces policy. The folder account can delete the files."}</p>
      {!id && !result.revision && !editing.value ? <>
        <p class="strong">No project policy for {name}</p>
        <p class="hint">The default allows new versions. Existing version locks still apply.</p>
        <div class="sheet-actions"><button type="button" class="prominent" disabled={disabled}
          onClick={() => { editing.value = true; }}>Set project policy</button></div>
      </> : <PolicyRules key={state.loaded.value?.at} result={result} disabled={disabled} save={state.save} />}
      {id && versions !== undefined && <form onSubmit={(event) => {
        event.preventDefault();
        review.value = version.value;
      }}>
        <label class="setting">Version
          <input required type="number" min={1} max={versions} step={1} value={version.value ?? ""}
            onInput={(event) => { version.value = event.currentTarget.valueAsNumber; }} />
        </label>
        <button type="submit" disabled={down}>Review hold</button>
      </form>}
    </>}
    {id && review.value !== undefined && <VersionHold key={review.value} store={store} down={down}
      topic={topic} id={id} number={review.value} name={name} close={() => { review.value = undefined; }} />}
  </>;
}

function PolicyRules({ result, disabled, save }: {
  result: ArtifactPolicyResult; disabled: boolean; save: (update: { policy: ArtifactPolicyRules }) => Promise<void>;
}) {
  const { configured, effective } = result;
  const bucket = result.enforcement === "bucket-lock";
  const mutability = useSignal(configured.mutability);
  const days = useSignal(String(configured.retainDays));
  const mode = useSignal<NonNullable<ArtifactPolicyRules["mode"]>>(bucket ? configured.mode ?? "retention" : "retention");
  const submit = async () => {
    const retainDays = Number(days.value);
    if (!Number.isSafeInteger(retainDays) || retainDays < 0 || retainDays > 36500) return;
    await save({ policy: { mutability: mutability.value, retainDays, mode: mode.value } });
  };
  return <form onSubmit={(event) => { event.preventDefault(); void submit(); }}>
    <label class="setting">New versions
      <select value={mutability.value} disabled={disabled} onChange={(event) => {
        mutability.value = event.currentTarget.value === "immutable" ? "immutable" : "new-version-only";
      }}>
        <option value="new-version-only">Allowed</option><option value="immutable">Immutable</option>
      </select>
    </label>
    <label class="setting">Minimum retention (days)
      <input required type="number" min={mode.value === "compliance" ? 1 : 0} max={36500} step={1}
        value={days.value} disabled={disabled} onInput={(event) => { days.value = event.currentTarget.value; }} />
    </label>
    <label class="setting">Lock mode
      <select value={mode.value} disabled={disabled || !bucket} onChange={(event) => {
        mode.value = event.currentTarget.value === "compliance" ? "compliance" : "retention";
      }}>
        <option value="retention">{bucket ? "Governance" : "Retention"}</option>
        {bucket && <option value="compliance">Compliance</option>}
      </select>
    </label>
    <p class="hint">Effective minimum {effective.retainDays} days. {effective.mutability === "immutable" ?
      "The artifact can have one version." : "New versions are allowed."}
      {bucket && effective.mode === "compliance" && " The effective mode is compliance."}</p>
    {bucket && mode.value === "compliance" && <p class="hint">No one can shorten a version’s compliance lock.</p>}
    <div class="sheet-actions"><button type="submit" class="prominent" disabled={disabled}>Save policy</button></div>
  </form>;
}

function VersionHold({ store, down, topic, id, number, name, close }: {
  store: Store; down: boolean; topic: string; id: string; number: number; name: string; close: () => void;
}) {
  const state = usePolicy(store, down, topic, id, number);
  const result = state.loaded.value?.policy;
  const mounted = useSignal(false);
  useEffect(() => {
    mounted.value = true;
    return () => { mounted.value = false; };
  }, []);
  const change = async (current: ArtifactPolicyResult) => {
    if (current.hold && !await ask(`Lift the legal hold on version ${number}?\nRetention still applies after you lift the hold.`)) return;
    if (!mounted.peek() || state.loaded.peek()?.policy !== current) return;
    await state.save({ hold: !current.hold, ...current.retainUntil && { retainUntil: current.retainUntil },
      ...current.lockMode && { mode: current.lockMode } });
  };
  return <section class="artifact-hold" aria-label="Review legal hold">
    <h3 class="section-head">Review legal hold</h3>
    <p>{name} · v{number}</p>
    <PolicyStatus state={state} down={down} />
    {result && <>
      <p class="strong">Legal hold is {result.hold ? "on" : "off"}</p>
      {result.retainUntil && <p>Kept until {new Date(result.retainUntil).toLocaleDateString(undefined, { dateStyle: "medium" })}.{" "}
        {result.enforcement !== "bucket-lock" ? "Dragon Rider enforces retention. The folder account can delete the files."
          : result.lockMode === "compliance" ? "No one can shorten the bucket’s compliance lock."
          : "The bucket’s governance lock enforces retention."}</p>}
      {result.hold && <p class="hint">The hold protects this version until an admin lifts it.</p>}
      <button type="button" disabled={down || state.busy.value || state.conflict.value}
        onClick={() => { void change(result); }}>{result.hold ? "Review and confirm lift" : "Place legal hold"}</button>
    </>}
    <button type="button" disabled={state.busy.value} onClick={close}>Close hold review</button>
  </section>;
}
