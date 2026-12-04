// Settings ▸ Machine providers (#1808), the window's Settings ▸ Machine Providers: each
// provider as a card of its settings, Add Provider… (a grouped list of kinds, then a form in sections, #6069), Edit…,
// List Again and Remove…. Its machines are not listed here (#7785): the sidebar's Machines has them, with Join,
// Delete, Start, Stop, Link to Provider…, and Stop when idle and Unlink on a machine's page.
// Add and Edit… choose the machine that carries it, and its card says which (#3496).
import { Fragment } from "preact";
import { useEffect, useState } from "preact/hooks";
import type { JSONValue, MachineSetup as Setup, ProviderID, ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import {
  carrierChoices, carrierLine, carrierStart, choiceDescription, choiceDocs, choiceKind, choiceTitle,
  kindChip, kindFields, kindNote, kindOfPreset, kindTitle, movesTo, providerGroups, providerLine,
  providerRequest, providerWords as words, type ProviderChoice, type ProviderField, type ProviderKind,
} from "../model/machineProviders";
import { MachineGroupPage, MachineGroupRows } from "./MachineGroups";
import { hasGroupTools } from "../model/machineGroups";
import { Capability } from "../protocol/capabilities.generated";
import { Icon, type IconName } from "./Icon";
import { Modal } from "./Modal";
import { MachineDialog } from "./MachineDialog";
import { makers } from "../model/machineFromRepository";
import { adminsOnly, providerLine as groupLine } from "../model/teamGroups";
import { FieldNote, ask } from "./MessageKinds";
import { hasWarmPools, useWarmPools, WarmPoolsSection } from "./WarmPools";
import { marks, useTick } from "./MachineSetup";
import { offersOneClick, oneClickPlan, oneClickWords, type OneClickPlan } from "../model/oneClickMake";
import { failedStep, isReady, stepLine, stepName, stepStateWords, stepTime } from "../model/machineSetup";
import { describe } from "../model/errors";
import { go } from "../route";
import { DigitalOceanConnect } from "./DigitalOceanConnect";
import { accountLine, doWords, isOAuth } from "../model/digitalOceanConnect";

const time = (at: Date) => at.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });

export function ProvidersSection({ store }: { store: Store }) {
  const providers = store.providers.list.value;
  const problem = store.providers.problem.value;
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<ProviderSummary>();
  const [said, setSaid] = useState<string | null>(null);
  // A machine group's page, open in place of the providers (#7973).
  const [openGroup, setOpenGroup] = useState<string>();
  const groupsHere = store.planeHas(Capability.machineGroups1);
  useEffect(() => {
    store.machineGroups.capability(groupsHere);
    // From the control plane's records, never a live call to the provider.
    void store.machineGroups.load();
  }, [groupsHere]);
  // List providers when the page and link are open. Read again when the link reopens (#7086).
  const up = store.readsUp.value;
  useEffect(() => {
    if (up !== null) void store.providers.load();
  }, [up]);
  // The warm pools, read again every 30 s while the page is open (#5354).
  useWarmPools(store);
  const off = store.providers.off.value;
  if (groupsHere && openGroup) return <section aria-labelledby="settings-providers"><MachineGroupPage store={store} id={openGroup} close={() => setOpenGroup(undefined)} /></section>;
  return (
    <section aria-labelledby="settings-providers">
      <h3 class="section-head" id="settings-providers">{words.heading}</h3>
      {off && <p class="hint">{off}</p>}
      {problem && <FieldNote>{problem}</FieldNote>}
      {said && <FieldNote>{said}</FieldNote>}
      {!off && providers?.map((p) => (
        <Fragment key={p.id}>
          <ProviderCard store={store} provider={p} say={setSaid} edit={() => setEditing(p)}
            openGroup={groupsHere && hasGroupTools(p) ? setOpenGroup : undefined} />
          {/* A provider that makes machines can keep some ready (#5354). */}
          {hasWarmPools(store, p) && <WarmPoolsSection store={store} provider={p} />}
        </Fragment>
      ))}
      {!off && (
        <>
          {/* Only an admin adds one (#1761). */}
          {store.person.value?.role !== "member" && (
            <div class="provider-add"><button type="button" onClick={() => setAdding(true)}>{words.add}</button></div>
          )}
          <p class="hint">{words.footer(store.hasMac.value)}</p>
        </>
      )}
      {(adding || editing) && (
        <AddProviderDialog store={store} editing={editing} close={() => { setAdding(false); setEditing(undefined); }} />
      )}
    </section>
  );
}

function ProviderCard({ store, provider, say, edit, openGroup }: {
  store: Store; provider: ProviderSummary; say: (why: string | null) => void; edit: () => void;
  openGroup?: ((id: string) => void) | undefined;
}) {
  const groups = store.providers.groups.value;
  const admin = store.person.value?.role !== "member";
  // W6 (#6074): an OAuth connection says whose account, and when DigitalOcean stopped taking it.
  const oauth = isOAuth(provider) ? provider.oauth : undefined;
  const line = [oauth?.state === "disconnected" ? doWords.disconnected : undefined, oauth ? accountLine(oauth) : undefined,
    oauth?.state === "disconnected" ? undefined : providerLine(provider, time), groupLine(provider, groups),
    carrierLine(provider, admin && !!kindOfPreset(provider.preset))].filter(Boolean).join(" · ");
  const [making, setMaking] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const setGroup = async (group: string) => say(await store.providers.setGroup(provider.id, group || null));
  const remove = async () => {
    if (!await ask(`${words.removeTitle(provider.name)} ${oauth ? doWords.removeNote : words.removeNote}`)) return;
    say(await store.providers.remove(provider.id));
  };
  return (
    <ul class="setup-card list provider-card" aria-label={provider.name}>
      <li class="connection">
        <div class="grow">
          <p class="strong">{provider.name} <span class="chip">{oauth ? (oauth.state === "disconnected" ? doWords.disconnectedChip : doWords.connectedChip) : kindChip(provider)}</span>
            {provider.default && <span class="chip default-chip" title="New Machine makes your machines here">Default</span>}</p>
          {line && <p class="small quiet">{line}</p>}
        </div>
        {/* The same New Machine as Add a Machine…, at this provider (#2131). A DigitalOcean card has New Droplet and
            Change… below in its place (#6577). */}
        {makers([provider]).length > 0 && !offersOneClick(provider) && (
          <button type="button" onClick={() => setMaking(true)}>New Machine…</button>
        )}
        {/* The provider New Machine uses (#3979). */}
        {makers([provider]).length > 0 && !provider.default && (
          <button type="button" class="link small" onClick={() => void store.providers.makeDefault(provider.id).then(say)}>Make Default</button>
        )}
        <button type="button" class="link small" onClick={() => void store.providers.refresh(provider.id)}>List Again</button>
        {/* Who may start machines from it (#1761): an admin gives it to a group. */}
        {admin && (
          <select aria-label={`${provider.name}’s group`} value={provider.group ?? ""}
            onChange={(e) => void setGroup((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">{adminsOnly}</option>
            {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </select>
        )}
        {admin && oauth && <button type="button" onClick={() => setReconnecting(true)}>{doWords.reconnect}</button>}
        {admin && kindOfPreset(provider.preset) && <button type="button" onClick={edit}>Edit…</button>}
        {admin && <button type="button" class="destructive" onClick={() => void remove()}>Remove…</button>}
      </li>
      {openGroup && <MachineGroupRows store={store} provider={provider} open={openGroup} />}
      {offersOneClick(provider) && <NewDropletRow store={store} provider={provider} change={() => setMaking(true)} />}
      {making && <MachineDialog store={store} picked={provider.id} close={() => setMaking(false)} />}
      {reconnecting && (
        <Modal label={`${doWords.reconnect.replace("…", "")} ${provider.name}`} close={() => setReconnecting(false)}>
          <div class="sheet-body connect-sheet provider-sheet">
            <DigitalOceanConnect store={store} reconnecting={provider} cancel={() => setReconnecting(false)} done={() => setReconnecting(false)} />
          </div>
        </Modal>
      )}
    </ul>
  );
}

/** New Droplet on a connected DigitalOcean provider's card (#6577, epic #6070 W3), as the window's NewDropletRow: one
 * click makes a machine with what New Machine would make, and the line beside it says where and what it costs. Change…
 * opens the whole New Machine form. The make's steps show under it until it joins (W4; the sidebar's Machines has its
 * row, #7785), and Open Machine once it joins (W5). */
function NewDropletRow({ store, provider, change }: { store: Store; provider: ProviderSummary; change: () => void }) {
  const [plan, setPlan] = useState<OneClickPlan | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [working, setWorking] = useState(false);
  const [made, setMade] = useState<string[]>([]);
  // Read again when the provider's row changes: a make takes the next name.
  const count = provider.workspaces.length;
  useEffect(() => {
    let live = true;
    void store.providers.options(provider.id)
      .then((o) => {
        if (!live) return;
        const p = oneClickPlan(o);
        setPlan(p);
        if (!p) setProblem(`${provider.name} gives no name for a new machine: use ${oneClickWords.change}`);
      })
      .catch((error: unknown) => { if (live) { setPlan(null); setProblem(describe(error)); } });
    return () => { live = false; };
  }, [provider.id, count]);
  const drop = (name: string) => setMade((m) => m.filter((n) => n !== name));
  const press = async () => {
    if (!plan) return;
    setWorking(true);
    setProblem(null);
    setMade((m) => [...m, plan.name]);
    try {
      // The call answers once DigitalOcean made it; its row shows each step meanwhile.
      const answer = await store.link.call("providers/create",
        { id: provider.id as ProviderID, name: plan.name, options: plan.values as Record<string, JSONValue> });
      if (answer.workspace.state === "failed") drop(plan.name);
    } catch (error) {
      drop(plan.name);
      setProblem(describe(error));
    } finally {
      setWorking(false);
      void store.providers.refresh(provider.id);
    }
  };
  const ready = store.hosts.value.filter((h) => made.includes(h.name) && (!h.setup || isReady(h.setup)));
  const usable = provider.mayUse !== false;
  return (
    <li class="connection new-droplet">
      <div class="grow">
        <div class="row-actions">
          <button type="button" class="prominent" disabled={!plan || working || !usable} title={plan ? oneClickWords.note(plan.name) : undefined}
            onClick={() => void press()}>{working ? "Making…" : oneClickWords.button}</button>
          <button type="button" disabled={working || !usable} onClick={change}>{oneClickWords.change}</button>
          {plan && <span class="small quiet">{plan.summary}</span>}
        </div>
        {plan && <p class="small quiet">{oneClickWords.note(plan.name)}</p>}
        {problem && <p class="small failure" role="alert">{problem}</p>}
        {provider.workspaces.filter((w) => !w.host && w.setup && made.includes(w.name)).map((w) => (
          <div key={w.id} class="provider-setup">
            <p>{w.name}</p>
            <ProviderSetupSteps setup={w.setup!} />
          </div>
        ))}
        {ready.map((h) => (
          <div key={h.id} class="row-actions new-droplet-ready">
            <Icon name="circle-check" title="Ready" />
            <span>{oneClickWords.ready(h.name)}</span>
            <button type="button" onClick={() => drop(h.name)}>Done</button>
            <button type="button" class="prominent" onClick={() => { drop(h.name); go({ nav: "machines", section: `machine-${h.id}` }); }}>
              {oneClickWords.openMachine}</button>
          </div>
        ))}
      </div>
    </li>
  );
}

/** A make's steps on its provider's row (#6577, W4), as the window's ProviderSetupSteps: a mark, the step and its line,
 * and the time a running step has taken. The machine's page has the whole set-up, with Try Again, once it joins. */
function ProviderSetupSteps({ setup }: { setup: Setup }) {
  const failed = failedStep(setup);
  const now = useTick(!isReady(setup) && !failed);
  return (
    <>
      <ol class="setup-steps">
        {setup.steps.map((step) => (
          <li key={step.id} class={`setup-step ${step.state}`}>
            <span class="setup-mark"><Icon name={marks[step.state]} title={stepStateWords[step.state]} /></span>
            <span class="setup-words">
              <span>{stepName(step)}</span>
              <span class="small quiet setup-line">{stepLine(step, now)}</span>
            </span>
            <span class="small quiet setup-time">{stepTime(step, now)}</span>
          </li>
        ))}
      </ol>
      {failed && <p class="small failure" role="alert">{failed.error ?? `${stepName(failed)} failed.`}</p>}
    </>
  );
}

/** Each row's icon, as the window's Kind.symbol (design/icons.json). */
const choiceIcons: Record<ProviderChoice, IconName> = {
  digitalOcean: "droplet", compute: "cpu", aws: "server", codespaces: "code", coder: "square-terminal",
  workstations: "cloud", docker: "package", commands: "square-terminal",
};

/**
 * Add a Provider, or Edit… one (#6069): step 1, a grouped list of the kinds with a line each;
 * step 2, a short form in sections, with help under each field, and one foot. With `added` (Add a
 * Machine, #2131) it goes on with the provider it added, in place of closing.
 */
export function AddProviderDialog({ store, editing, close, added }: {
  store: Store; editing?: ProviderSummary | undefined; close: () => void; added?: (id: string | undefined) => void;
}) {
  const [kind, setKind] = useState<ProviderKind | undefined>(kindOfPreset(editing?.preset));
  const [name, setName] = useState(editing?.name ?? "");
  // The values, secrets among them, live in this sheet's state only, and go when it closes.
  const [values, setValues] = useState<Record<string, string>>({});
  const [problem, setProblem] = useState<string>();
  const [working, setWorking] = useState(false);
  // The machine that carries it (#3496): the person's online ones, their Mac first.
  const mac = store.hosts.value.find((h) => store.isMac(h.id))?.id;
  const carriers = carrierChoices(store.hosts.value, store.person.value?.id, mac);
  const [carrier, setCarrier] = useState(carrierStart(editing, carriers));
  const moving = !!editing && movesTo(editing, carrier);
  const offlineCarrier = editing?.machine && !carriers.some((h) => h.id === editing.machine) ? editing : undefined;
  const fields = kind ? kindFields(kind).filter((f) => !editing || f.secret) : [];
  const shown = (id: string) => values[id] ?? fields.find((f) => f.id === id)?.value ?? "";
  const choose = (k: ProviderKind) => {
    setKind(k);
    setValues(Object.fromEntries(kindFields(k).filter((f) => f.value).map((f) => [f.id, f.value!])));
    setProblem(undefined);
  };
  const back = () => { setKind(undefined); setProblem(undefined); };
  const save = async () => {
    if (!kind) return;
    const request = providerRequest(kind, name, values, editing, carrier);
    if (typeof request === "string") return setProblem(request);
    setWorking(true);
    setProblem(undefined);
    const before = new Set((store.providers.list.peek() ?? []).map((p) => p.id));
    const refused = await store.providers.save(request);
    setWorking(false);
    if (refused) setProblem(refused);
    else if (added) added((store.providers.list.peek() ?? []).find((p) => !before.has(p.id))?.id);
    else close();
  };
  const title = editing ? `Edit ${editing.name}` : kind ? `Add ${kindTitle(kind)}` : "Add a Provider";
  const input = (f: ProviderField) => {
    const help = f.help ? `provider-help-${f.id}` : undefined;
    const set = (value: string) => setValues({ ...values, [f.id]: value });
    const control = f.id === "serviceKey"
      ? <textarea rows={4} value={shown(f.id)} disabled={working} autocomplete="off" spellcheck={false} aria-describedby={help}
          placeholder={moving ? words.giveAgain : editing ? words.editSecret : undefined}
          onInput={(e) => set((e.target as HTMLTextAreaElement).value)} />
      : f.secret
      ? <input type="password" value={shown(f.id)} disabled={working} aria-describedby={help}
          placeholder={moving ? words.giveAgain : editing ? words.editSecret : f.prompt}
          autocomplete="new-password" onInput={(e) => set((e.target as HTMLInputElement).value)} />
      : <input type="text" value={shown(f.id)} disabled={working} placeholder={f.prompt} autocomplete="off" aria-describedby={help}
          autocapitalize="off" spellcheck={false} onInput={(e) => set((e.target as HTMLInputElement).value)} />;
    return (
      <Fragment key={f.id}>
        <label>{f.label}{f.optional ? " (optional)" : ""}
          {control}
        </label>
        {f.help && <small class="quiet field-help" id={help}>{f.help}</small>}
      </Fragment>
    );
  };
  const guided = kind === "digitalOcean" && !editing;
  const access = fields.filter((f) => f.secret);
  const machines = fields.filter((f) => !f.secret);
  return (
    <Modal label={title} close={close}>
      <div class="sheet-body connect-sheet provider-sheet">
        <p class="strong">{title}</p>
        {guided ? (
          // Guided (#6074): Connect with OAuth, or a token behind a disclosure.
          <DigitalOceanConnect store={store} back={back} cancel={close} done={(id) => (added ? added(id) : close())} />
        ) : !kind ? (
          <>
            <p class="small quiet">{words.chooseIntro}</p>
            {providerGroups.map((group) => (
              <section key={group.title} class="provider-group" aria-label={group.title}>
                <h4 class="section-head">{group.title}</h4>
                <ul class="provider-choices">
                  {group.kinds.map((choice) => {
                    const opens = choiceKind(choice);
                    return (
                      <li key={choice}>
                        <button type="button" class="provider-choice" disabled={!opens}
                          onClick={() => { if (opens) choose(opens); }}>
                          <Icon name={choiceIcons[choice]} class="provider-icon" />
                          <span class="grow">
                            <span class="strong">{choiceTitle(choice)}</span>
                            <span class="small quiet">{choiceDescription(choice)}</span>
                          </span>
                          {/* W1 (#6074): the guided kind says so. */}
                          {choice === "digitalOcean" && <span class="chip">{doWords.guidedChip}</span>}
                          {opens ? <Icon name="chevron-right" class="quiet" /> : <span class="chip">{words.inTheMacApp(store.hasMac.value)}</span>}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </section>
            ))}
          </>
        ) : (
          <form class="token-form provider-form" onSubmit={(e) => { e.preventDefault(); void save(); }}>
            <div class="provider-head">
              <Icon name={choiceIcons[kind]} class="provider-icon" />
              <div class="grow">
                <p class="strong">{kindTitle(kind)}</p>
                <p class="small quiet">{choiceDescription(kind)}{" "}{kindNote(kind)}</p>
              </div>
              <a class="small" href={choiceDocs(kind)} target="_blank" rel="noopener noreferrer">{words.howToSetUp}</a>
            </div>
            <fieldset>
              <legend>Provider</legend>
              <label>Name
                <input type="text" value={name} placeholder={kindTitle(kind)} disabled={working} autocomplete="off"
                  onInput={(e) => setName((e.target as HTMLInputElement).value)} />
              </label>
              {carriers.length === 0 && !offlineCarrier ? <p class="small">{words.noneOnline}</p> : (
                <label>{words.carriedBy}
                  <select value={carrier ?? ""} disabled={working} onChange={(e) => setCarrier((e.target as HTMLSelectElement).value)}>
                    {offlineCarrier && <option value={offlineCarrier.machine}>{offlineCarrier.machineName ?? "Its machine"} (offline)</option>}
                    {carriers.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
                  </select>
                </label>
              )}
              {moving && <small class="quiet">{words.movedNote}</small>}
            </fieldset>
            {access.length > 0 && (
              <fieldset>
                <legend>Access</legend>
                {access.map(input)}
              </fieldset>
            )}
            {machines.length > 0 && (
              <fieldset>
                <legend>Machines</legend>
                {machines.map(input)}
              </fieldset>
            )}
            {/* Return in a field adds it, as the default button. */}
            <button type="submit" hidden />
          </form>
        )}
        {problem && <p class="small failure">{problem}</p>}
        {kind && !guided && <p class="small quiet provider-foot">{words.secretsFoot(carriers.find((h) => h.id === carrier)?.name ?? editing?.machineName)}</p>}
        {!guided && <div class="sheet-actions">
          {kind && !editing && <button type="button" class="leading" disabled={working} onClick={back}>Back</button>}
          <button type="button" onClick={close}>Cancel</button>
          {kind && (
            <button type="button" class="prominent" disabled={working || !carrier} onClick={() => void save()}>
              {working ? <><span class="spinner" aria-hidden="true" /> {words.checking}</> : editing ? "Save" : "Add"}
            </button>
          )}
        </div>}
      </div>
    </Modal>
  );
}
