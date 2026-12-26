// Steps 2 and 3 of the guided Google Compute Engine set-up on the web (#7803; W-G2, W-G3, W-G4 of
// specs/7796-gce-guided-setup), as the window's GoogleNewMachine.swift (#7800). Choose a machine:
// the project (the connection's projects, 50 to a page, or a typed ID; a change is
// providers/update), its check with each admin action, then the zone, the machine type with its
// cost from the build's table, and the name. Make VM is providers/create, whose requestId the
// carrier keeps, so a retry makes no second VM (#9933). Set up follows the machine set-up the
// control plane runs (#9934): the VM, the port 22 check, the install and the join; Re-run sends
// the same name and zone again, on the same VM.
import { useEffect, useState } from "preact/hooks";
import type { MachineSetup, ProviderGoogleCheck, ProviderGoogleProject, ProviderID, ProviderOptions, ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import {
  adminFixes, adminMessage, checkLine, connectedAs, consolePage, costLine, defaultZone, failedNote, firewallCommand, googleCommands,
  googleProviderName, googleRefusal, googleWords as words, machineTitle, needsReconnect, nextName, offered, optionChoices, optionField,
  optionTitle, pageButton, problem, projectID, projectTitle, readyTitle, usable, vmName, vmPage, wayOf, zoneName,
} from "../model/googleSetup";
import { failedStep, isReady, isWarned, stepLine, stepName, stepTime } from "../model/machineSetup";
import { go } from "../route";
import { Icon } from "./Icon";
import { marks, useTick } from "./MachineSetup";

/** What Make VM sent: Re-run sends it again. */
interface Made { name: string; zone: string; options: Record<string, string> }

type Phase = { kind: "choose" } | { kind: "setUp"; made: Made };

interface Form { zone: string; machineType: string; name: string; image: string; disk: string }

/** The machine types the options offer in a zone. */
function typesIn(options: ProviderOptions | undefined, zone: string): string[] {
  const field = optionField(options?.schema, "machineType");
  return optionChoices(field).filter((t) => offered(t, zone, field));
}

/** The options' starting values (their values, else each field's default, else its first choice), over what the person chose. */
function startingForm(now: Form, fresh: ProviderOptions, taken: readonly string[]): Form {
  const values = (fresh.values && typeof fresh.values === "object" && !Array.isArray(fresh.values) ? fresh.values : {}) as Record<string, unknown>;
  const start = (key: string) => {
    const f = optionField(fresh.schema, key);
    const value = values[key] ?? f?.default ?? optionChoices(f)[0];
    return typeof value === "string" || typeof value === "number" ? String(value) : "";
  };
  const zones = optionChoices(optionField(fresh.schema, "zone"));
  const zone = !now.zone || (zones.length > 0 && !zones.includes(now.zone)) ? start("zone") : now.zone;
  const types = typesIn(fresh, zone);
  const wanted = now.machineType || start("machineType");
  const machineType = !types.length || types.includes(wanted) ? wanted : types[0]!;
  return { zone, machineType, image: now.image || start("image"), disk: now.disk || start("diskSizeGb"), name: now.name || nextName(taken) };
}

function copy(text: string): void { void navigator.clipboard?.writeText(text).catch(() => undefined); }

function Header({ provider, step, reconnect }: { provider: ProviderSummary | undefined; step: number; reconnect?: (() => void) | undefined }) {
  return (
    <div class="provider-head">
      <Icon name="cpu" class="provider-icon" />
      <div class="grow">
        <p class="strong">{provider?.name ?? words.title}</p>
        <p class="small quiet">{connectedAs(provider?.credential)}</p>
        <p class="small quiet">{step > 2 ? "Done" : `Step ${step + 1} of 3 · ${words.steps[step]}`}</p>
      </div>
      {reconnect && <button type="button" class="link small" onClick={reconnect}>{words.reconnect}</button>}
    </div>
  );
}

export function GoogleNewMachine({ store, provider: id, close, reconnect }: {
  store: Store; provider: string; close: () => void; reconnect: (p: ProviderSummary) => void;
}) {
  const summary = store.providers.list.value?.find((p) => p.id === id);
  const credential = summary?.credential;
  const admin = store.person.value?.role !== "member";
  const [phase, setPhase] = useState<Phase>({ kind: "choose" });
  const [check, setCheck] = useState<ProviderGoogleCheck>();
  const [checking, setChecking] = useState(false);
  const [checkFailure, setCheckFailure] = useState<{ words: string; reason?: string | undefined }>();
  const [projects, setProjects] = useState<ProviderGoogleProject[]>([]);
  const [projectsCursor, setProjectsCursor] = useState<string>();
  const [projectsMore, setProjectsMore] = useState(false);
  const [projectsRead, setProjectsRead] = useState(false);
  const [typing, setTyping] = useState(false);
  const [typedProject, setTypedProject] = useState("");
  const [options, setOptions] = useState<ProviderOptions>();
  const [optionsFailure, setOptionsFailure] = useState<string>();
  /** The form's values: one record, so the options' starting values fill only what the person has not chosen. */
  const [form, setForm] = useState<Form>({ zone: "", machineType: "", name: "", image: "", disk: "" });
  const { zone, machineType, name, image, disk } = form;
  const set = (change: Partial<Form>) => setForm((now) => ({ ...now, ...change }));
  const [sending, setSending] = useState(false);
  const [sendFailure, setSendFailure] = useState<string>();

  const field = (key: string) => optionField(options?.schema, key);

  /** The options' starting values, over what the person has not chosen yet. */
  const take = (fresh: ProviderOptions) => {
    setOptions(fresh);
    const taken = store.providers.list.peek()?.find((p) => p.id === id)?.workspaces.map((w) => w.name) ?? [];
    setForm((now) => startingForm(now, fresh, taken));
  };

  const readOptions = async () => {
    const fresh = await store.providers.googleOptions(id);
    if ("refused" in fresh) return setOptionsFailure(fresh.refused);
    setOptionsFailure(undefined);
    take(fresh);
  };

  const readCheck = async () => {
    setChecking(true);
    const read = await store.providers.googleRead(id, "check");
    setChecking(false);
    if ("refused" in read) return setCheckFailure({ words: read.refused, reason: read.reason });
    setCheckFailure(undefined);
    setCheck(read.check);
    if (usable(read.check)) await readOptions();
  };

  const readProjects = async (more: boolean) => {
    const cursor = more ? projectsCursor : undefined;
    if (more && !cursor) return;
    const page = await store.providers.googleRead(id, "projects", cursor);
    setProjectsRead(true);
    // The picker still takes a typed ID (spec §4).
    if ("refused" in page) return;
    const fresh = page.projects ?? [];
    setProjects((now) => (more ? [...now, ...fresh.filter((n) => !now.some((p) => p.id === n.id))] : fresh));
    setProjectsCursor(page.nextCursor);
    setProjectsMore(page.more === true);
  };

  useEffect(() => {
    const cached = store.providers.googleOptionsCache.get(id);
    if (cached) take(cached);
    // A set-up of this provider that has not ended: Set up shows it again (after Close).
    const open = summary?.workspaces.find((w) => w.joining === true && w.setup);
    if (open) setPhase({ kind: "setUp", made: { name: open.name, zone: "", options: {} } });
    void readProjects(false);
    void readCheck();
  }, [id]);

  /** Another project: providers/update with the provider's way and the zone chosen; its label stays. */
  const change = async (to: string) => {
    if (!summary || !check || to === check.project) return;
    const way = wayOf(credential?.method) ?? "serviceAccountKey";
    const renamed = summary.name === googleProviderName(check.project) ? googleProviderName(to) : summary.name;
    setSending(true);
    setSendFailure(undefined);
    const saved = await store.providers.googleSave({
      id: id as ProviderID, name: renamed, kind: "commands", commands: googleCommands(to, zoneName(zone) ?? defaultZone, way),
    });
    setSending(false);
    if ("refused" in saved) return setSendFailure(googleRefusal(saved.reason, saved.refused));
    setTyping(false);
    setTypedProject("");
    setOptions(undefined);
    set({ zone: "", machineType: "" });
    await readCheck();
  };

  /** Make VM, or Re-run: the same name and zone is the same VM (#9933, #9934). */
  const send = async (made: Made) => {
    setSending(true);
    setSendFailure(undefined);
    const created = await store.providers.googleCreate({
      id: id as ProviderID, name: made.name, ...(Object.keys(made.options).length ? { options: made.options } : {}),
    });
    setSending(false);
    if ("refused" in created) return setSendFailure(created.refused);
    if (created.workspace.state === "failed" && phase.kind === "choose") {
      return setSendFailure(created.workspace.reason ?? `${made.name} could not be made.`);
    }
    setPhase({ kind: "setUp", made });
  };

  const make = () => {
    const vm = vmName(name);
    const z = zoneName(zone);
    if (!vm || !z) return;
    const values: Record<string, string> = { zone: z, machineType };
    if (image.trim()) values.image = image.trim();
    if (disk.trim()) values.diskSizeGb = disk.trim();
    void send({ name: vm, zone: z, options: values });
  };

  /** Make Another VM: Choose a machine again, with the next name. */
  const again = () => {
    setSendFailure(undefined);
    set({ name: nextName(summary?.workspaces.map((w) => w.name) ?? []) });
    setPhase({ kind: "choose" });
  };

  const reconnectIt = admin && summary ? () => reconnect(summary) : undefined;

  if (phase.kind === "setUp") {
    return <SetUp store={store} summary={summary} made={phase.made} project={check?.project} sending={sending} failure={sendFailure}
      reconnect={reconnectIt} close={close} again={again} rerun={() => void send(phase.made)} />;
  }

  const canMake = !sending && usable(check) && !!options && !!vmName(name) && !!zoneName(zone) && !!machineType.trim();
  const current = check?.project ?? "";

  const picker = typing || (projectsRead && projects.length === 0) ? (
    <form class="token-form" onSubmit={(e) => { e.preventDefault(); const typed = projectID(typedProject); if (typed) void change(typed); }}>
      <label>{words.projectPicker}
        <span class="do-connect">
          <input type="text" class="grow" value={typedProject} placeholder={current || words.typeProject} aria-label={words.typeProject}
            disabled={sending} autocomplete="off" spellcheck={false} onInput={(e) => setTypedProject((e.target as HTMLInputElement).value)} />
          <button type="submit" disabled={sending || !projectID(typedProject) || projectID(typedProject) === current}>{words.changeProject}</button>
        </span>
      </label>
      {projectsRead && projects.length === 0 && <small class="quiet field-help">{words.noProjects}</small>}
    </form>
  ) : (
    <div class="token-form">
      <label>{words.projectPicker}
        <select value={current} disabled={sending || checking} onChange={(e) => void change((e.target as HTMLSelectElement).value)}>
          {current && !projects.some((p) => p.id === current) && <option value={current}>{current}</option>}
          {projects.map((p) => <option key={p.id} value={p.id}>{projectTitle(p)}</option>)}
        </select>
      </label>
      <p class="do-connect">
        {projectsCursor && <button type="button" class="link small" onClick={() => void readProjects(true)}>{words.moreProjects}</button>}
        <button type="button" class="link small" onClick={() => setTyping(true)}>{words.typeProject}</button>
      </p>
      {projectsMore && <small class="quiet field-help">{words.morePast200}</small>}
    </div>
  );

  /** W-G3: what an admin or the person must do, with the console page and the message to copy. */
  const adminAction = (c: ProviderGoogleCheck) => {
    const page = consolePage(c.page);
    return (
      <div class="do-step" role="status">
        <p class="sheet-note attention">{problem(c)}</p>
        {c.action && <p class="small">{c.action}</p>}
        <p class="do-connect">
          {page && <a class="small grow" href={page} target="_blank" rel="noopener noreferrer">{pageButton(c)}</a>}
          {needsReconnect(c.state) && summary ? (
            reconnectIt && <button type="button" onClick={reconnectIt}>{words.reconnect}</button>
          ) : (
            <>
              {adminFixes(c.state) && <button type="button" onClick={() => copy(adminMessage(c, credential?.account))}>{words.copyForAdmin}</button>}
              <button type="button" onClick={() => void readCheck()}>{words.checkAgain}</button>
            </>
          )}
        </p>
      </div>
    );
  };

  const zones = optionChoices(field("zone"));
  const types = typesIn(options, zone);
  const machineSection = optionsFailure ? (
    <div class="sheet-note failure" role="alert">
      <p>{optionsFailure}</p>
      <p class="do-connect"><button type="button" onClick={() => void readOptions()}>{words.tryAgain}</button></p>
    </div>
  ) : !options ? <p><span class="spinner" aria-hidden="true" /> {words.readingOptions}</p> : (
    <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (canMake) make(); }}>
      <fieldset disabled={sending}>
        <label>{words.zone}
          {zones.length ? (
            <select value={zone} onChange={(e) => {
              const now = (e.target as HTMLSelectElement).value;
              // A type that is not in the new zone gives way to the first that is.
              const inZone = typesIn(options, now);
              set({ zone: now, ...(inZone.length && !inZone.includes(machineType) ? { machineType: inZone[0]! } : {}) });
            }}>
              {zones.map((z) => <option key={z} value={z}>{optionTitle(z, field("zone"))}</option>)}
            </select>
          ) : <input type="text" value={zone} autocomplete="off" spellcheck={false} onInput={(e) => set({ zone: (e.target as HTMLInputElement).value })} />}
        </label>
        <label>{words.machine}
          {types.length ? (
            <select value={machineType} onChange={(e) => set({ machineType: (e.target as HTMLSelectElement).value })}>
              {types.map((t) => <option key={t} value={t}>{machineTitle(t, field("machineType"))}</option>)}
            </select>
          ) : <input type="text" value={machineType} autocomplete="off" spellcheck={false} onInput={(e) => set({ machineType: (e.target as HTMLInputElement).value })} />}
        </label>
        <label>{words.name}
          <input type="text" value={name} autocomplete="off" spellcheck={false} onInput={(e) => set({ name: (e.target as HTMLInputElement).value })} />
        </label>
        <details class="do-token">
          <summary>{words.moreOptions}</summary>
          <label>{words.image}
            <input type="text" value={image} autocomplete="off" spellcheck={false} onInput={(e) => set({ image: (e.target as HTMLInputElement).value })} />
          </label>
          <label>{words.disk}
            <input type="text" inputMode="numeric" value={disk} autocomplete="off" onInput={(e) => set({ disk: (e.target as HTMLInputElement).value })} />
          </label>
        </details>
      </fieldset>
      <small class="quiet field-help">{costLine(machineType, field("machineType"))}</small>
      <button type="submit" hidden />
    </form>
  );

  return (
    <>
      <Header provider={summary} step={1} reconnect={reconnectIt} />
      <section aria-labelledby="google-project">
        <h4 class="section-head" id="google-project">{words.projectPicker}</h4>
        {picker}
        {checking ? <p><span class="spinner" aria-hidden="true" /> {words.checking}</p>
          : checkFailure ? (
            <div class="sheet-note failure" role="alert">
              <p>{checkFailure.words}</p>
              <p class="do-connect">
                {needsReconnect(checkFailure.reason) && reconnectIt && <button type="button" onClick={reconnectIt}>{words.reconnect}</button>}
                <button type="button" onClick={() => void readCheck()}>{words.tryAgain}</button>
              </p>
            </div>
          ) : check && (usable(check) ? <p class="small quiet">{checkLine(check)}</p> : adminAction(check))}
      </section>
      {usable(check) && (
        <section aria-labelledby="google-machine">
          <h4 class="section-head" id="google-machine">{words.machine}</h4>
          {machineSection}
        </section>
      )}
      {sendFailure && <p class="small failure" role="alert">{sendFailure}</p>}
      <div class="sheet-actions">
        {usable(check) && check?.createProven === false && <span class="leading small quiet">{words.createUnproven}</span>}
        <button type="button" onClick={close}>Cancel</button>
        <button type="button" class="prominent" disabled={!canMake} onClick={make}>
          {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.make}
        </button>
      </div>
    </>
  );
}

/** W-G4 Set up: the set-up on the provider's row for the VM while it joins, then on the machine. */
function SetUp({ store, summary, made, project, sending, failure, reconnect, close, again, rerun }: {
  store: Store; summary: ProviderSummary | undefined; made: Made; project: string | undefined; sending: boolean; failure: string | undefined;
  reconnect: (() => void) | undefined; close: () => void; again: () => void; rerun: () => void;
}) {
  const row = summary?.workspaces.find((w) => w.id === made.name || w.name === made.name);
  const host = row?.host ? store.hosts.value.find((h) => h.id === row.host) : row?.setupId ? store.hosts.value.find((h) => h.id === row.setupId) : undefined;
  const steps: MachineSetup | undefined = host?.setup ?? row?.setup;
  const ready = !!steps && isReady(steps);
  const failed = (!!steps && !!failedStep(steps)) || row?.state === "failed";
  const now = useTick(!!steps && !ready && !failed);
  const firewall = steps?.steps.map((s) => firewallCommand(stepLine(s, now))).find(Boolean);
  const zone = made.zone;

  // While Set up shows: the providers every 3 s, until it is ready, as the window's follow.
  useEffect(() => {
    if (ready) return;
    const timer = setInterval(() => void store.providers.load(), 3_000);
    return () => clearInterval(timer);
  }, [made.name, ready]);

  return (
    <>
      <Header provider={summary} step={ready ? 3 : 2} reconnect={reconnect} />
      {ready ? (
        <>
          <p class="sheet-note success">{readyTitle(made.name)}</p>
          <p class="small quiet">{words.readyLine}</p>
        </>
      ) : failed && row?.reason && <p class="sheet-note failure">{row.reason}</p>}
      {!steps && !failed && <p><span class="spinner" aria-hidden="true" /> {words.starting}</p>}
      {steps && !ready && (
        <section aria-labelledby="google-setup">
          <h4 class="section-head" id="google-setup">{words.setUp}</h4>
          <ol class="setup-steps" aria-live="polite">
            {steps.steps.map((step) => (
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
          {firewall && (
            <p class="coder-code">
              <code class="grow">{firewall}</code>
              <button type="button" onClick={() => copy(firewall)}>{words.copy}</button>
            </p>
          )}
          <p class="small quiet">{failed ? failedNote(made.name) : words.closeNote}</p>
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
        ) : (
          <>
            {project && zone && <a class="leading small" href={vmPage(project, zone, made.name)} target="_blank" rel="noopener noreferrer">{words.openVM}</a>}
            {failed ? (
              <>
                <button type="button" onClick={close}>{words.close}</button>
                <button type="button" class="prominent" disabled={sending} onClick={rerun}>
                  {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.rerun}
                </button>
              </>
            ) : <button type="button" class="prominent" onClick={close}>{words.close}</button>}
          </>
        )}
      </div>
    </>
  );
}
