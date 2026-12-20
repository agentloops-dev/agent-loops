// New Machine (#4634, #5354), as the window's NewMachineSheet with its choices (#5358): the provider (a picker with two
// or more), Start from (a warm pool of that provider and size with a ready machine, or a new machine, #5366), the
// provider's size, and Stop when idle. The name and every other field come from what New Machine would make (the options
// used last on the provider, else its first choices) and the next machine-N. Make is the confirmation, and closes the
// sheet: the Machines group's Making row takes over, and the machine's page opens once it is listed. A make the provider
// refuses opens it again on the same choices, with the reason.
import { useEffect, useState } from "preact/hooks";
import type { JSONValue, Project, SetupScript } from "../protocol/generated";
import type { NewMachineAsk, Store } from "../model/store";
import type { NewMachineDraft } from "../model/store/shared";
import { describe } from "../model/errors";
import { choiceLabel, createRequest, formFields, makers, withValues, type FormField } from "../model/machineFromRepository";
import { validMachineName } from "../model/addMachine";
import { defaultIdleMinutes, idleChoices } from "../model/machineProviders";
import { matchingPools, newMachineLine, startFromLine } from "../model/warmPools";
import { canPull, matchProjects, pageOf, pullableProjectIds, recentProjects, repositoryLine, returnChoice } from "../model/machineProjects";
import { approveSetupScript, needsMadeApproval, ScriptDiff, showsSetupScripts } from "./MachineScripts";
import { Modal } from "./Modal";

/** With the choices, the form shows only the provider's size: a field named size, else its first choice. */
function sizeField(fields: readonly FormField[]): FormField | undefined {
  return fields.find((f) => f.key.toLowerCase() === "size" || f.title.toLowerCase() === "size") ?? fields.find((f) => f.choices);
}

export function NewMachineSheet({ store, ask }: { store: Store; ask: NewMachineAsk }) {
  const providers = store.providers.list.value;
  const choices = makers(providers ?? []);
  const [provider, setProvider] = useState(ask.again?.provider ?? ask.provider ?? "");
  const [name, setName] = useState(ask.again?.name ?? "");
  const [fields, setFields] = useState<FormField[]>([]);
  const [review, setReview] = useState<{ sender: string; scripts: SetupScript[]; draft: NewMachineDraft }>();
  const [working, setWorking] = useState(false);
  const [loading, setLoading] = useState(true);
  const [problem, setProblem] = useState(ask.problem);
  const [idle, setIdle] = useState(ask.again?.stopWhenIdleMinutes ?? defaultIdleMinutes);
  const [fromPool, setFromPool] = useState(ask.again?.fromPool ?? true);
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [projectsProblem, setProjectsProblem] = useState("");
  const [picked, setPicked] = useState(() => new Set(ask.again?.projects ?? (ask.project ? [ask.project] : [])));
  const [term, setTerm] = useState("");
  const [page, setPage] = useState(0);
  useEffect(() => {
    store.link.call("projects/list", {}).then((l) => setProjects(l.projects.filter((p) => p.owner === store.person.peek()?.id)), (e: unknown) => setProjectsProblem(describe(e)));
  }, []);
  useEffect(() => { if (providers === null) void store.providers.load(); }, []);
  // The person's warm pools, for Start from; a refused make that was not a claim asks no pool again.
  useEffect(() => { if (!ask.again || ask.again.fromPool) void store.providers.loadPools(); }, []);
  const close = () => { store.newMachineAsk.value = null; };
  // The provider's form and what New Machine would make, each time another provider is chosen. The first time, a
  // refused make's own choices are kept.
  const [kept, setKept] = useState(ask.again);
  useEffect(() => {
    let live = true;
    setLoading(true);
    void store.providers.options(provider || undefined)
      .then((o) => {
        if (!live) return;
        if (o.id) setProvider(o.id);
        const form = formFields(o.schema);
        setFields(withValues(form, kept ? kept.options : o.values));
        if (!kept && (!name || name.startsWith("machine-")) && o.name) setName(o.name);
        setKept(undefined);
      })
      .catch((error: unknown) => { if (live) { setFields([]); setProblem(describe(error)); } })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [provider]);
  const size = sizeField(fields);
  const pools = store.providers.poolsHere.value ? store.providers.pools.value : [];
  const matches = loading ? [] : matchingPools(pools, provider, size?.value || undefined);
  const pool = matches.find((p) => p.id === ask.again?.pool) ?? matches[0];
  const hasReady = (pool?.ready ?? 0) > 0;
  const claims = fromPool && !!pool && hasReady;
  const named = name.trim();
  const eligible = projects?.filter(canPull) ?? [];
  const selected = pullableProjectIds(projects ?? [], picked);
  const saved = projects?.filter((p) => pool?.projects?.includes(p.id)) ?? [];
  const savedIDs = pullableProjectIds(saved, new Set(pool?.projects));
  const ready = !!provider && !loading && validMachineName(named)
    && (claims ? savedIDs.length > 0 : selected.length > 0);
  const cost = fields.map((f) => f.costs?.[f.value]).filter((c): c is string => !!c).join(" · ");
  const make = async () => {
    if ((!ready && !review) || working) return;
    const request = createRequest(provider, named, null, fields);
    const draft = review?.draft ?? { provider, name: named, options: (request.options ?? {}) as Record<string, JSONValue>,
      stopWhenIdleMinutes: idle, ...(claims ? { fromPool: true, pool: pool!.id } : { projects: selected }) };
    setProblem(undefined);
    setWorking(true);
    try {
      const sender = choices.find((choice) => choice.id === provider)?.machine;
      if (review) {
        for (const script of review.scripts) await approveSetupScript(store, review.sender, script);
      } else if (sender && store.machineLock.canSign() && showsSetupScripts(store, sender)) {
        const { scripts } = await store.link.call("setup/scripts", {}, sender);
        const needs = scripts.filter(needsMadeApproval);
        if (needs.length) {
          setReview({ sender, scripts: needs, draft });
          return;
        }
      }
    } catch (error) {
      setProblem(describe(error));
      setReview(undefined);
      return;
    } finally {
      setWorking(false);
    }
    close();
    void store.makeMachine(draft);
  };
  const set = (key: string, value: string) => setFields(fields.map((g) => (g.key === key ? { ...g, value } : g)));
  const title = choices.length > 1 || !choices[0] ? "New Machine" : `New Machine on ${choices[0].name}`;
  if (review) return (
    <Modal label="Review set-up scripts" close={() => setReview(undefined)} keep={() => working}>
      <div class="sheet-body">
        <h2>Review set-up scripts</h2>
        {review.scripts.map((script) => <div key={script.name}>
          <p>{script.name === "root" ? "root.sh runs as root." : "setup.sh runs as your user before Pull projects."}</p>
          {script.problem ? <p class="failure">{script.problem}</p> : <ScriptDiff script={script} />}
        </div>)}
        {!store.machineLock.canSign() && <p class="small quiet">Join your machine lock to approve these scripts.</p>}
        <div class="sheet-actions">
          <button type="button" disabled={working} onClick={() => setReview(undefined)}>Back</button>
          <button type="button" class="prominent"
            disabled={working || !store.machineLock.canSign() || review.scripts.some((script) => !script.text)}
            onClick={() => void make()}>Approve and Make</button>
        </div>
      </div>
    </Modal>
  );
  return (
    <Modal label={title} close={close}>
      <form class="sheet-body connect-sheet provider-sheet" onSubmit={(e) => { e.preventDefault(); void make(); }}>
        <h2>{title}</h2>
        <div class="token-form">
          {choices.length > 1 && (
            <label>Provider
              <select value={provider} onChange={(e) => setProvider((e.target as HTMLSelectElement).value)}>
                {choices.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              </select>
            </label>
          )}
          {pool && (
            <fieldset class="start-from">
              <legend>Start from</legend>
              <label><input type="radio" name="start-from" checked={claims} disabled={!hasReady}
                onChange={() => setFromPool(true)} />{" "}Warm pool “{pool.name}” · {startFromLine(pool)}</label>
              <label><input type="radio" name="start-from" checked={!claims} onChange={() => setFromPool(false)} />
                {" "}A new machine · {newMachineLine}</label>
            </fieldset>
          )}
          {loading ? <p class="small quiet">Reading the provider’s choices…</p> : size && (
            <label key={size.key} title={size.description}>{size.title}
              {size.choices
                ? <select value={size.value} onChange={(e) => set(size.key, (e.target as HTMLSelectElement).value)}>
                    {size.choices.map((c) => <option key={c} value={c}>{choiceLabel(size, c)}</option>)}
                  </select>
                : <input type="text" value={size.value} autocomplete="off" spellcheck={false}
                    onInput={(e) => set(size.key, (e.target as HTMLInputElement).value)} />}
            </label>
          )}
          {!loading && pools.some((p) => p.provider === provider) && (
            <p class="small quiet">A pool has one size: choosing another size starts a new machine.</p>
          )}
          <label>Stop when idle
            <select value={String(idle)} onChange={(e) => setIdle(Number((e.target as HTMLSelectElement).value))}>
              {idleChoices.map((c) => <option key={c.minutes} value={String(c.minutes)}>{c.label}</option>)}
            </select>
          </label>
            <fieldset class="pool-projects">
              <legend>Projects to pull</legend>
              {projectsProblem ? <p class="small failure" role="alert">{projectsProblem}</p>
                : projects === null ? <p class="small quiet">Reading projects…</p>
                : claims ? <>
                    <ul>{pool?.projects?.map((id) => <li key={id}>{saved.find((p) => p.id === id)?.name ?? id}</li>)}</ul>
                    {savedIDs.length === 0 && <p class="small quiet">Save a project with a Git address on this warm pool.</p>}
                  </>
                : eligible.length === 0 ? <p class="small quiet">Add a project with a Git address in Projects.</p>
                : <ProjectChoices projects={projects} recent={recentProjects(projects, store.allAgents())} picked={new Set(selected)} setPicked={setPicked} term={term} setTerm={setTerm}
                    page={page} setPage={setPage} />}
              <p class="small quiet">The machine pulls each one from its Git address, then runs its .agents/setup.sh.</p>
            </fieldset>
        </div>
        {problem && <p class="small failure" role="alert">{problem}</p>}
        <p class="small quiet">It joins as a machine by itself once it has started. The provider charges for it from when it is made.</p>
        <div class="sheet-actions">
          {cost && <span class="small quiet">{cost}</span>}
          <button type="button" onClick={close}>Cancel</button>
          <button type="submit" class="prominent" disabled={!ready || working}>Make</button>
        </div>
      </form>
    </Modal>
  );
}

export function ProjectChoices({ projects, recent = [], picked, setPicked, term, setTerm, page, setPage }: {
  projects: Project[]; recent?: Project[]; picked: Set<string>; setPicked: (p: Set<string>) => void;
  term: string; setTerm: (t: string) => void; page: number; setPage: (n: number) => void;
}) {
  const recentIDs = new Set(recent.map((p) => p.id));
  const found = matchProjects(projects, term);
  // The recent ones are the choice; the rest wait for a term, and a recent one shows once (#8554).
  const matches = found.filter((p) => !recentIDs.has(p.id)).filter(() => term.trim() !== "" || recent.length === 0);
  const shown = pageOf(matches, page);
  const flip = (id: string, on: boolean) => {
    const next = new Set(picked);
    if (on) next.add(id); else next.delete(id);
    setPicked(next);
  };
  const only = returnChoice(found, term);
  const projectRow = (p: Project) => (
    <label key={p.id}>
      <input type="checkbox" checked={picked.has(p.id)} disabled={!canPull(p) && !picked.has(p.id)}
        onChange={(e) => flip(p.id, (e.target as HTMLInputElement).checked)} />{p.name}
      <span class="small quiet"> {repositoryLine(p)}</span>
    </label>
  );
  return (
    <>
      {recent.length > 0 && <p class="small quiet">Recently used</p>}
      {recent.map((p) => projectRow(p))}
      <label>Find projects
        <input type="search" value={term} placeholder="Project name" autocomplete="off"
          onInput={(e) => { setTerm((e.target as HTMLInputElement).value); setPage(0); }}
          onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); e.stopPropagation(); if (only) flip(only.id, !picked.has(only.id)); } }} />
      </label>
      <p class="small quiet">{picked.size} selected</p>
      {only ? <p class="small quiet">Press Return to select or clear this project.</p>
        : term.trim() !== "" && found.length === 0 && <p class="small quiet">No matching projects.</p>}
      {shown.last > 0 && (
        <div class="row-actions">
          <button type="button" disabled={shown.page === 0} onClick={() => setPage(shown.page - 1)}>Previous projects</button>
          <span class="small quiet">{shown.from}–{shown.to} of {matches.length}</span>
          <button type="button" disabled={shown.page === shown.last} onClick={() => setPage(shown.page + 1)}>Next projects</button>
        </div>
      )}
      {shown.items.map((p) => projectRow(p))}
    </>
  );
}
