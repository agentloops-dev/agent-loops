// Steps 2 and 3 of the guided Coder set-up on the web (#7805; W3, W4, W5 of #7791), as the window's
// CoderNewMachine.swift (#7801): Choose a machine shows two ways at the top (#10565), the person's
// workspaces or the templates Coder lets them use, from the cached page at once while it reads
// again. Use or Make Workspace sends providers/create with one operation ID that a Re-run sends
// again, so a retry never makes a second workspace (#9830). Set up then follows the machine set-up the control
// plane runs over coder ssh (#9831): Create machine, Install Agents with its SSH check first, Join.
import { useEffect, useRef, useState } from "preact/hooks";
import type {
  CoderChoice, CoderOperation, CoderParameter, CoderTemplateInputs, CoderWorkspace, MachineSetup, MachineSetupStep, Project,
  ProviderID, ProviderOptions, ProviderSummary,
} from "../protocol/generated";
import type { Store } from "../model/store";
import { describe } from "../model/errors";
import { toWireDate } from "../protocol/dates";
import {
  coderRefusal, coderWords as words, connectedLine, inCoderOnly, isLooking, madeHere, newOperation, noCreate, quota, runs, stoppedLine,
  templateName, workspaceLine, workspacePage, adminSteps,
} from "../model/coderSetup";
import { failedStep, isReady, isWarned, stepLine, stepName, stepTime } from "../model/machineSetup";
import { canPull, pullableProjectIds, recentProjects } from "../model/machineProjects";
import { go } from "../route";
import { Icon } from "./Icon";
import { marks, useTick } from "./MachineSetup";
import { ProjectChoices } from "./NewMachineSheet";
import { ask } from "./MessageKinds";

type Pick = { kind: "workspace"; id: string } | { kind: "template"; id: string };
/** The two ways at the top of Choose a machine (#10565). */
type Way = Pick["kind"];
/** Your Workspaces first, unless there is none and the person may make one. */
const firstWay = (list: CoderWorkspace[], canMake: boolean | undefined): Way => (list.length || !canMake ? "workspace" : "template");
const same = (a: Pick | undefined, b: Pick) => a?.kind === b.kind && a.id === b.id;

function Header({ provider, step }: { provider: ProviderSummary | undefined; step: number }) {
  return (
    <div class="provider-head">
      <Icon name="square-terminal" class="provider-icon" />
      <div class="grow">
        <p class="strong">{provider?.name ?? words.title}</p>
        <p class="small quiet">{words.intro}</p>
        <p class="small quiet">{step > 2 ? "Done" : `Step ${step + 1} of 3 · ${words.steps[step]}`}</p>
      </div>
    </div>
  );
}

export function CoderNewMachine({ store, provider: id, close, reconnect }: {
  store: Store; provider: string; close: () => void; reconnect: (p: ProviderSummary) => void;
}) {
  const summary = store.providers.list.value?.find((p) => p.id === id);
  const coder = summary?.coder;
  const deployment = coder?.deployment ?? "";
  const [options, setOptions] = useState<ProviderOptions>();
  const [workspaces, setWorkspaces] = useState<CoderWorkspace[]>([]);
  const [reading, setReading] = useState(false);
  const [readFailure, setReadFailure] = useState<{ words: string; reason?: string | undefined }>();
  const [pick, setPick] = useState<Pick>();
  /** Undefined until the first page shows: then firstWay, until the person picks one. */
  const [way, setWay] = useState<Way>();
  const wayNow = useRef<Way | undefined>(undefined);
  const pickWay = (next: Way | undefined) => { wayNow.current = next; setWay(next); };
  const [inputs, setInputs] = useState<CoderTemplateInputs>();
  const [readingInputs, setReadingInputs] = useState(false);
  const [values, setValues] = useState<Record<string, string>>({});
  const [name, setName] = useState("");
  const [op, setOp] = useState<CoderOperation>();
  const operation = useRef(newOperation());
  const [sending, setSending] = useState(false);
  const [sendFailure, setSendFailure] = useState<string>();
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [projectsProblem, setProjectsProblem] = useState("");
  const [picked, setPicked] = useState(new Set<string>());
  const [term, setTerm] = useState("");
  const [page, setPage] = useState(0);
  const found = options?.coder;
  const keyRefused = !!readFailure?.reason && coderRefusal(readFailure.reason, readFailure.words, deployment).fix !== "checkAgain";

  const show = (fresh: ProviderOptions, current?: Pick) => {
    setOptions(fresh);
    const list = fresh.coder?.workspaces ?? [];
    setWorkspaces(list);
    const now: Way = wayNow.current ?? firstWay(list, fresh.coder?.create.allowed);
    pickWay(now);
    let chosen = current;
    if (chosen?.kind === "workspace" && !list.some((w) => w.id === chosen!.id)) chosen = undefined;
    if (!chosen && now === "workspace" && list[0]) chosen = { kind: "workspace", id: list[0].id };
    setPick(chosen);
    // A set-up of this provider that has not ended: Set up shows it again.
    const open = fresh.coder?.operations?.find((o) => runs(o));
    if (open) {
      operation.current = open.id;
      setOp((now) => now ?? open);
    }
  };

  /** The first page: the cached one at once, then Coder's, read again on the carrier. */
  const read = async (current = pick) => {
    const cached = store.providers.coderOptionsCache.get(id);
    if (!options && cached) show(cached, current);
    setReading(true);
    const fresh = await store.providers.coderOptions({ id: id as ProviderID });
    setReading(false);
    if ("refused" in fresh) return setReadFailure({ words: fresh.refused, reason: fresh.reason });
    setReadFailure(undefined);
    show(fresh, current);
  };

  useEffect(() => { void read(); }, [id]);
  useEffect(() => {
    store.link.call("projects/list", {}).then((l) => setProjects(l.projects.filter((p) => p.owner === store.person.peek()?.id)),
      (e: unknown) => setProjectsProblem(describe(e)));
  }, []);
  const toPull = pullableProjectIds(projects ?? [], picked);
  // Use or Make Workspace waits only for a project: say so beside it, and go to the list (#10561).
  const projectsRef = useRef<HTMLFieldSetElement>(null);
  const needsProject = !!pick && !sending && projects !== null && toPull.length === 0;
  const showProjects = () => {
    const box = projectsRef.current;
    box?.scrollIntoView({ behavior: "smooth", block: "start" });
    box?.querySelector<HTMLElement>("input, a")?.focus({ preventScroll: true });
  };

  const more = async () => {
    if (!found?.nextCursor) return;
    setReading(true);
    const next = await store.providers.coderOptions({ id: id as ProviderID, cursor: found.nextCursor });
    setReading(false);
    if ("refused" in next || !next.coder) return;
    const page = next.coder;
    setWorkspaces((now) => [...now, ...page.workspaces.filter((w) => !now.some((n) => n.id === w.id))]);
    setOptions((now) => (now?.coder ? { ...now, coder: { ...now.coder, nextCursor: page.nextCursor } } as ProviderOptions : now));
  };

  const readInputs = async (template: string) => {
    if (inputs?.templateId === template) return;
    setReadingInputs(true);
    const request: Parameters<Store["providers"]["coderOptions"]>[0] = { id: id as ProviderID, template };
    if (found?.organization) request.organization = found.organization;
    const answer = await store.providers.coderOptions(request);
    setReadingInputs(false);
    if (!("refused" in answer)) {
      setInputs(answer.coder?.template);
      setValues({});
    }
  };

  /** A change of way keeps the pick of that way: the first workspace, or no template yet. */
  const switchWay = (next: Way) => {
    pickWay(next);
    if (pick?.kind === next) return;
    setPick(next === "workspace" && workspaces[0] ? { kind: "workspace", id: workspaces[0].id } : undefined);
  };

  const choose = (each: Pick) => {
    setPick(each);
    if (each.kind === "template") void readInputs(each.id);
  };

  const supported = (inputs?.parameters ?? []).filter((p) => p.supported);
  const value = (p: CoderParameter) => values[p.name] ?? p.defaultValue ?? "";
  const canMake = (template: string) => !!found?.create.allowed && !quota(found.create).over && inputs?.templateId === template
    && !inCoderOnly(inputs, "") && supported.filter((p) => p.required).every((p) => value(p) !== "");

  const send = async (choice: CoderChoice, workspace: string, again?: CoderOperation) => {
    setSending(true);
    setSendFailure(undefined);
    const made = await store.providers.coderCreate({
      id: id as ProviderID, name: workspace, projects: toPull, operation: again?.id ?? operation.current, coder: choice,
    });
    setSending(false);
    if ("refused" in made) return setSendFailure(made.refused);
    setOp(made.operation ?? { id: operation.current, provider: id as ProviderID, choice: choice.choice, name: made.workspace.name, state: "selected",
      startedAt: toWireDate(new Date()), updatedAt: toWireDate(new Date()) });
  };

  const make = (template: string) => {
    const chosen = found?.templates?.find((t) => t.id === template);
    const parameters = supported.map((p) => ({ name: p.name, value: value(p) })).filter((p) => p.value !== "");
    const choice: CoderChoice = { choice: "template", templateId: template };
    if (chosen?.organizationId) choice.organizationId = chosen.organizationId;
    if (inputs?.versionId) choice.templateVersionId = inputs.versionId;
    if (parameters.length) choice.parameters = parameters;
    void send(choice, name.trim() || options?.name || "agents");
  };

  /** Re-run (#9831): providers/create with the same operation: the same workspace, a new set-up. */
  const rerun = (now: CoderOperation) => {
    const choice: CoderChoice = { choice: now.choice };
    if (now.choice === "existing" && now.workspaceId) choice.workspaceId = now.workspaceId;
    if (now.organizationId) choice.organizationId = now.organizationId;
    if (now.templateId) choice.templateId = now.templateId;
    if (now.templateVersionId) choice.templateVersionId = now.templateVersionId;
    void send(choice, now.name, now);
  };

  const cancel = async (now: CoderOperation) => {
    const looking = isLooking(now) && !now.workspaceId;
    const question = `${words.cancelTitle(now.name)} ${words.cancelMessage(now.name, deployment, madeHere(now))}`;
    if (!await ask(question)) return;
    setSending(true);
    const answer = await store.providers.coderCancel(looking ? { operation: now.id, abandon: true } : { operation: now.id });
    setSending(false);
    if ("refused" in answer) setSendFailure(answer.refused);
    else setOp(answer);
  };

  /** Add Another Workspace: Choose a machine again, with a new operation. */
  const again = () => {
    operation.current = newOperation();
    setPick(undefined);
    pickWay(undefined);
    setInputs(undefined);
    setName("");
    setSendFailure(undefined);
    setOp(undefined);
    void read(undefined);
  };

  // While Set up shows: the operation every 3 s while its create's outcome or its set-up is not known.
  // The machines and providers come as the control plane says they changed.
  useEffect(() => {
    if (!op || (!isLooking(op) && op.workspaceId && op.setupId)) return;
    const timer = setInterval(() => {
      void store.providers.coderOptions({ id: id as ProviderID }).then((fresh) => {
        const now = "refused" in fresh ? undefined : fresh.coder?.operations?.find((o) => o.id === op.id);
        if (now) setOp(now);
      });
    }, 3_000);
    return () => clearInterval(timer);
  }, [op?.id, op?.state, op?.workspaceId, op?.setupId]);

  if (op) {
    return <SetUp store={store} summary={summary} op={op} deployment={deployment} owner={coder?.username} sending={sending} failure={sendFailure}
      close={close} rerun={() => rerun(op)} cancel={() => void cancel(op)} again={again} />;
  }

  const template = pick?.kind === "template" ? found?.templates?.find((t) => t.id === pick.id) : undefined;
  const title = template ? templateName(template) : pick?.id ?? "";
  const why = found ? noCreate(found.create) : undefined;
  const chosenWorkspace = pick?.kind === "workspace" ? workspaces.find((w) => w.id === pick.id) : undefined;
  const box = found ? quota(found.create) : undefined;
  const shownWay: Way = way ?? firstWay(workspaces, found?.create.allowed);

  return (
    <>
      <Header provider={summary} step={1} />
      {coder && !keyRefused && <p class="small quiet">{connectedLine(coder)}</p>}
      {readFailure && (
        <div class="sheet-note failure" role="alert">
          <p>{words.failedRead(deployment, readFailure.words)}</p>
          <p class="do-connect">
            {keyRefused && summary && <button type="button" onClick={() => reconnect(summary)}>{words.reconnect}</button>}
            <button type="button" onClick={() => void read()}>{words.tryAgain}</button>
          </p>
        </div>
      )}
      {!found && !readFailure && <p><span class="spinner" aria-hidden="true" /> {words.reading(deployment)}</p>}
      {found && (
        <>
          <div class="tabs" role="tablist" aria-label="Choose">
            {(["workspace", "template"] as const).map((w) => (
              <button key={w} type="button" role="tab" aria-selected={shownWay === w} class={shownWay === w ? "on" : ""}
                onClick={() => switchWay(w)}>{w === "workspace" ? words.wayWorkspace : words.wayTemplate}</button>
            ))}
          </div>
          {shownWay === "workspace" && <section aria-labelledby="coder-workspaces">
            <h4 class="section-head" id="coder-workspaces">{words.yourWorkspaces} {reading && <span class="spinner" aria-hidden="true" />}</h4>
            {workspaces.length === 0 && found.create.allowed && <p class="small quiet">{words.noWorkspaces}</p>}
            {workspaces.length === 0 && !found.create.allowed && (
              <>
                <p class="small">{words.empty(deployment)}</p>
                <p class="do-connect">
                  <a class="small" href={`${deployment}/workspaces`} target="_blank" rel="noopener noreferrer">{words.openCoder}</a>
                  <button type="button" onClick={() => void read()}>{words.checkAgain}</button>
                </p>
              </>
            )}
            <ul class="provider-choices" role="listbox" aria-label={words.yourWorkspaces}>
              {workspaces.map((w) => {
                const each: Pick = { kind: "workspace", id: w.id };
                return (
                  <li key={w.id}>
                    <button type="button" role="option" aria-selected={same(pick, each)} class={`provider-choice${same(pick, each) ? " on" : ""}`} onClick={() => choose(each)}>
                      <Icon name={w.status === "running" ? "circle-check" : "circle"} class="provider-icon" />
                      <span class="grow"><span class="strong">{w.name}</span><span class="small quiet">{workspaceLine(w)}</span></span>
                    </button>
                  </li>
                );
              })}
            </ul>
            {found.nextCursor && <button type="button" class="link small" disabled={reading} onClick={() => void more()}>{words.more}</button>}
          </section>}
          {shownWay === "template" && <section aria-labelledby="coder-templates">
            <h4 class="section-head" id="coder-templates">{words.fromTemplate}</h4>
            {why ? (
              <>
                <p class="small quiet">{why}</p>
                <p class="do-connect">
                  {summary && found.create.reason === "no_permission" && <button type="button" onClick={() => reconnect(summary)}>{words.reconnectMoreRights}</button>}
                  <button type="button" onClick={() => void navigator.clipboard?.writeText(adminSteps(undefined, deployment)).catch(() => undefined)}>{words.copySteps}</button>
                </p>
              </>
            ) : (
              <>
                <ul class="provider-choices" role="listbox" aria-label={words.fromTemplate}>
                  {(found.templates ?? []).map((t) => {
                    const each: Pick = { kind: "template", id: t.id };
                    return (
                      <li key={t.id}>
                        <button type="button" role="option" aria-selected={same(pick, each)} class={`provider-choice${same(pick, each) ? " on" : ""}`} onClick={() => choose(each)}>
                          <Icon name="plus" class="provider-icon" />
                          <span class="grow"><span class="strong">{templateName(t)}</span>{t.description && <span class="small quiet">{t.description}</span>}</span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
                {pick?.kind === "template" && (readingInputs || inputs?.templateId !== pick.id
                  ? <p><span class="spinner" aria-hidden="true" /> {words.reading(deployment)}</p>
                  : inputs && (inCoderOnly(inputs, title) ? (
                    <>
                      <p class="small">{inCoderOnly(inputs, title)}</p>
                      <p class="do-connect">
                        {inputs.openInCoder && <a class="small" href={inputs.openInCoder} target="_blank" rel="noopener noreferrer">{words.openInCoder(title)}</a>}
                        <button type="button" onClick={() => void read()}>{words.checkAgain}</button>
                      </p>
                      <p class="small quiet">{words.comesBack}</p>
                    </>
                  ) : (
                    <div class="token-form">
                      <label>{words.name}
                        <input type="text" value={name} placeholder={options?.name ?? "agents"} autocomplete="off" spellcheck={false}
                          onInput={(e) => setName((e.target as HTMLInputElement).value)} />
                      </label>
                      <small class="quiet field-help">{words.nameHelp}</small>
                      {supported.map((p) => <ParameterField key={p.name} parameter={p} value={value(p)} set={(v) => setValues({ ...values, [p.name]: v })} />)}
                      {box && <p class={box.over ? "sheet-note attention" : "small quiet"}>{box.text}</p>}
                      {box?.over && <p class="small quiet">{words.quotaOff}</p>}
                    </div>
                  )))}
              </>
            )}
          </section>}
          <fieldset class="pool-projects" ref={projectsRef}>
            <legend>Projects to pull</legend>
            {projectsProblem ? <p class="small failure" role="alert">{projectsProblem}</p>
              : projects === null ? <p class="small quiet">Reading projects…</p>
              : (projects.filter(canPull).length === 0) ? <p class="small quiet">Add a project with a Git address in Projects.</p>
              : <ProjectChoices projects={projects} recent={recentProjects(projects, store.allAgents())} picked={new Set(toPull)} setPicked={setPicked}
                  term={term} setTerm={setTerm} page={page} setPage={setPage} />}
            <small class="quiet field-help">{words.projects}</small>
          </fieldset>
        </>
      )}
      {sendFailure && <p class="small failure" role="alert">{sendFailure}</p>}
      <div class="sheet-actions">
        {needsProject && <button type="button" class="leading link small" onClick={showProjects}>
          {words.chooseProject((projects ?? []).some(canPull))}
        </button>}
        <button type="button" onClick={close}>Cancel</button>
        {pick?.kind === "workspace" ? (
          <button type="button" class="prominent" disabled={sending || toPull.length === 0}
            onClick={() => void send({ choice: "existing", workspaceId: pick.id }, chosenWorkspace?.name ?? "")}>
            {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.use(chosenWorkspace?.name)}
          </button>
        ) : pick?.kind === "template" ? (
          <button type="button" class="prominent" disabled={sending || !canMake(pick.id) || toPull.length === 0} onClick={() => make(pick.id)}>
            {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.makeWorkspace}
          </button>
        ) : <button type="button" class="prominent" disabled>{words.use()}</button>}
      </div>
    </>
  );
}

function ParameterField({ parameter: p, value, set }: { parameter: CoderParameter; value: string; set: (v: string) => void }) {
  const label = p.displayName || p.name;
  const help = p.description ? `coder-param-${p.name}` : undefined;
  return (
    <>
      {p.type === "bool" ? (
        <label class="toggle">
          <input type="checkbox" checked={value === "true"} aria-describedby={help} onChange={(e) => set((e.target as HTMLInputElement).checked ? "true" : "false")} />
          {label}
        </label>
      ) : (
        <label>{label}
          {p.options?.length ? (
            <select value={value} aria-describedby={help} onChange={(e) => set((e.target as HTMLSelectElement).value)}>
              {p.options.map((o) => <option key={o.value} value={o.value}>{o.name}</option>)}
            </select>
          ) : (
            <input type="text" value={value} placeholder={p.required ? words.required : ""} aria-describedby={help} autocomplete="off"
              onInput={(e) => set((e.target as HTMLInputElement).value)} />
          )}
        </label>
      )}
      {p.description && <small class="quiet field-help" id={help}>{p.description}</small>}
    </>
  );
}

/** W4 Set up and W5 Done: the machine set-up of the operation, on its workspace while it joins, then on the machine. */
function SetUp({ store, summary, op, deployment, owner, sending, failure, close, rerun, cancel, again }: {
  store: Store; summary: ProviderSummary | undefined; op: CoderOperation; deployment: string; owner: string | undefined;
  sending: boolean; failure: string | undefined; close: () => void; rerun: () => void; cancel: () => void; again: () => void;
}) {
  const host = op.setupId ? store.hosts.value.find((h) => h.id === op.setupId) : undefined;
  const steps: MachineSetup | undefined = host?.setup ?? (op.workspaceId ? summary?.workspaces.find((w) => w.id === op.workspaceId)?.setup : undefined);
  const ready = !!steps && isReady(steps);
  const failed = steps ? failedStep(steps) : undefined;
  const stopped = stoppedLine(op);
  const now = useTick(!!steps && !ready && !failed && !stopped);
  const page = workspacePage(deployment, owner, op.name);
  // A stopped set-up runs no step: a step the workspace still says runs shows as waiting (#9893).
  const shown = (s: MachineSetupStep): MachineSetupStep => (stopped && s.state === "running" ? { ...s, state: "waiting" } : s);
  return (
    <>
      <Header provider={summary} step={ready ? 3 : 2} />
      {ready ? (
        <>
          <p class="sheet-note success">{words.ready(op.name)}</p>
          <p class="small quiet">{words.readyLine}</p>
        </>
      ) : stopped ? (
        <p class={op.state === "cancelled" || op.state === "abandoned" ? "small" : "sheet-note failure"}>{stopped}</p>
      ) : isLooking(op) && !op.workspaceId && (
        <>
          <p><span class="spinner" aria-hidden="true" /> {op.state === "unknown" ? words.looking(op.name, deployment) : words.starting}</p>
          {op.state === "unknown" && <p class="small quiet">{words.rerunOff(op.name)}</p>}
        </>
      )}
      {steps && !ready && (
        <section aria-labelledby="coder-setup">
          <h4 class="section-head" id="coder-setup">{words.setUp}</h4>
          <ol class="setup-steps" aria-live="polite">
            {steps.steps.map(shown).map((step) => (
              <li key={step.id} class={`setup-step ${step.state}`}>
                <Icon name={isWarned(step) ? "triangle-alert" : marks[step.state]} class="setup-mark" />
                <span class="setup-words">
                  <span>{stepName(step)}</span>
                  <span class="small quiet setup-line">{stepLine(step, now)}</span>
                </span>
                <span class="small quiet setup-time">{stepTime(step, now)}</span>
              </li>
            ))}
          </ol>
          {failed ? <p class="small quiet">{words.rerunNote(op.name, madeHere(op))}</p> : !stopped && <p class="small quiet">{words.closeNote}</p>}
        </section>
      )}
      {failure && <p class="small failure" role="alert">{failure}</p>}
      <div class="sheet-actions">
        {ready ? (
          <>
            <button type="button" class="leading" onClick={again}>{words.addAnother}</button>
            <button type="button" onClick={close}>{words.done}</button>
            {host && <button type="button" class="prominent" onClick={() => { go({ nav: "machines", section: `machine-${host.id}` }); close(); }}>{words.showMachine}</button>}
          </>
        ) : failed || op.state === "failed" ? (
          <>
            <a class="leading small" href={page} target="_blank" rel="noopener noreferrer">{words.openInCoder(op.name)}</a>
            <button type="button" onClick={close}>{words.close}</button>
            <button type="button" class="prominent" disabled={sending} onClick={rerun}>
              {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.rerun}
            </button>
          </>
        ) : (
          <>
            {!stopped ? <button type="button" class="leading link" disabled={sending} onClick={cancel}>{words.cancelSetup}</button>
              : <a class="leading small" href={page} target="_blank" rel="noopener noreferrer">{words.openInCoder(op.name)}</a>}
            <button type="button" class="prominent" onClick={close}>{words.close}</button>
          </>
        )}
      </div>
    </>
  );
}
