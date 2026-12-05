// Machine groups in Settings ▸ Machine Providers (#7973, port of the window's MachineGroupsSection and
// MachineGroupSheets, #7972, gate 2 wireframes of #7594): the Machine groups rows on a provider's card with
// Discover Groups…, and a group's page with its environment, install approval, members, Refresh, the scaling
// history and Remove Group…. It reads the cache (model/machineGroups.ts) when it opens; "Last update" says when.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import type {
  ControlMachine, MachineEnvironment, MachineGroupDiscovery, MachineGroupHistoryEvent, MachineGroupInstallState, MachineGroupMember, MachineRef, ProviderSummary,
} from "../protocol/generated";
import type { Store } from "../model/store";
import {
  allowedLine, approvalCount, approvalHeader, approvalNote, conflictLine, discoveryMore, emptyLine, environmentNow, environmentTitle, environments,
  failedCountLine, filterIsEmpty, filterTitle, filterWords, groupLine, installStates, matchedLine, groupWords, groupsOf, historyTitle, installLine, copyPublicKey, keyMissingNote, keyNote, linkAfter, linkNote, memberState, memberStateWords, memberTone,
  membersLine, membersOf, nameProblem, poolChoice, possibleMatches, providerState, registeredLine, removeMachines, removeNote, removeProvider,
  removeTitle, runningStop, sessionsLine, sshProblem, stopTitle, type GroupFields,
} from "../model/machineGroups";
import { fromWireDate } from "../protocol/dates";
import { lastUpdateLine } from "../model/lastUpdate";
import { FieldNote, MessageBanner, ask } from "./MessageKinds";
import { Modal } from "./Modal";

/** The environment picker, with no default: the person picks one (data model §1). */
function EnvironmentPicker({ value, onPick, disabled }: { value: MachineEnvironment | ""; onPick: (e: MachineEnvironment | "") => void; disabled?: boolean }) {
  return (
    <label>Environment
      <select value={value} disabled={disabled} onChange={(e) => onPick((e.currentTarget as HTMLSelectElement).value as MachineEnvironment | "")}>
        <option value="" disabled>{groupWords.choose}</option>
        {environments.map((e) => <option key={e} value={e}>{environmentTitle(e)}</option>)}
      </select>
    </label>
  );
}

/** A sheet: a title, its form, a note for a refusal, and Cancel with the action. */
function GroupSheet({ title, label, action, destructive, enabled, working, problem, cancel, run, children }: {
  title: string; label?: string; action: string; destructive?: boolean; enabled: boolean; working: boolean; problem?: string | null | undefined;
  cancel: () => void; run: () => void; children: ComponentChildren;
}) {
  return (
    <Modal label={label ?? title} close={cancel}>
      <div class="sheet-body connect-sheet provider-sheet">
        <p class="strong">{title}</p>
        {children}
        {problem && <FieldNote role="alert">{problem}</FieldNote>}
        <div class="sheet-actions">
          <button type="button" onClick={cancel}>Cancel</button>
          <button type="button" class={destructive ? "destructive" : "prominent"} disabled={!enabled || working} onClick={run}>{action}</button>
        </div>
      </div>
    </Modal>
  );
}

/** The Machine groups rows on a provider's card (gate 2 board "Provider and registration"). */
export function MachineGroupRows({ store, provider, open }: { store: Store; provider: ProviderSummary; open: (id: string) => void }) {
  const groups = store.machineGroups;
  const cache = groups.cache.value;
  const registered = groupsOf(cache, provider.id);
  const [discovering, setDiscovering] = useState(false);
  return (
    <>
      <li class="connection" aria-label={groupWords.sectionTitle}>
        <div class="grow">
          <p class="strong">{groupWords.sectionTitle}</p>
          <p class="small quiet">{registeredLine(registered.length)}</p>
        </div>
        <button type="button" disabled={provider.mayUse === false} onClick={() => setDiscovering(true)}
          title={`Lists ${provider.name}’s autoscale pools, to register one.`}>{groupWords.discover}</button>
      </li>
      {registered.length === 0 && (
        <li class="connection"><div class="grow">
          <p class="strong">{groupWords.emptyTitle}</p>
          <p class="small quiet">{emptyLine(provider.name)}</p>
        </div></li>
      )}
      {registered.map((g) => (
        <li class="connection" key={g.id}>
          <span class={`dot ${g.listProblem ? "attention" : ""}`} aria-hidden="true" />
          <div class="grow">
            <p><button type="button" class="link" onClick={() => open(g.id)} aria-label={`${g.name}, opens the machine group`}>{g.name}</button></p>
            <p class="small quiet">{groupLine(g, cache.counts[g.id])}</p>
          </div>
          <span aria-hidden="true">›</span>
        </li>
      ))}
      {discovering && <RegisterSheet store={store} provider={provider} close={(id) => { setDiscovering(false); if (id) open(id); }} />}
    </>
  );
}

/** Discover Groups… (board "Discover · Required environment"): the provider's pools read live, a pool, its environment and a name. */
function RegisterSheet({ store, provider, close }: { store: Store; provider: ProviderSummary; close: (id?: string) => void }) {
  const groups = store.machineGroups;
  const [found, setFound] = useState<MachineGroupDiscovery>();
  const [readAt, setReadAt] = useState<number>();
  const [pool, setPool] = useState("");
  const [environment, setEnvironment] = useState<MachineEnvironment | "">("");
  const [name, setName] = useState("");
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  useEffect(() => {
    void groups.discover(provider.id).then((got) => {
      if (typeof got === "string") return setProblem(got);
      setFound(got);
      setReadAt(Date.now());
    });
  }, []);
  const chosen = found?.groups.find((p) => p.id === pool);
  const register = async () => {
    if (!pool || !environment) return;
    setWorking(true);
    const trimmed = name.trim();
    const result = await groups.register({ provider: provider.id, providerGroup: pool, environment, ...(trimmed ? { name: trimmed } : {}) });
    setWorking(false);
    if ("id" in result) close(result.id); else setProblem(result.why);
  };
  return (
    <GroupSheet title="Register a machine group" action="Register Group" working={working} problem={problem} cancel={() => close()} run={() => void register()}
      enabled={!!pool && !!environment && nameProblem(name) === undefined}>
      <p class="small">Autoscale pools from {provider.name}. {readAt !== undefined && <span class="quiet">{lastUpdateLine(readAt)}</span>}</p>
      {found ? (
        <form class="token-form" onSubmit={(e) => { e.preventDefault(); void register(); }}>
          <label>Pool
            <select value={pool} disabled={working} onChange={(e) => setPool((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">Choose a pool</option>
              {found.groups.map((p) => <option key={p.id} value={p.id} disabled={p.registered}>{poolChoice(p)}</option>)}
            </select>
          </label>
          <EnvironmentPicker value={environment} onPick={setEnvironment} disabled={working} />
          <label>Name (optional)
            <input value={name} disabled={working} placeholder={chosen?.name ?? "The pool’s name"} onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
          </label>
          {nameProblem(name) && <FieldNote>{nameProblem(name)}</FieldNote>}
        </form>
      ) : problem === null && <p class="small quiet">Reading…</p>}
      {found?.groups.length === 0 && <p class="small quiet">{provider.name} lists no autoscale pools.</p>}
      {discoveryMore(found?.more) && <p class="small quiet">{discoveryMore(found?.more)}</p>}
      <p class="small quiet">{groupWords.registerNote}</p>
    </GroupSheet>
  );
}

type Sheet = { kind: "approve" | "environment" | "remove" | "history" } | { kind: "link"; member: MachineGroupMember; matches: ControlMachine[] };

/** A machine group's page (boards "Group members", "Install approval" and "Environment and group actions"). */
export function MachineGroupPage({ store, id, close }: { store: Store; id: string; close: () => void }) {
  const groups = store.machineGroups;
  const cache = groups.cache.value;
  const group = cache.groups[id];
  const [sheet, setSheet] = useState<Sheet>();
  const [problem, setProblem] = useState<string>();
  const [working, setWorking] = useState(false);
  // The member search as typed; the page filters a moment after the typing stops (#8128).
  const [search, setSearch] = useState(groups.filters.value[id]?.search ?? "");
  useEffect(() => { void groups.open(id); }, [id]);
  useEffect(() => {
    const timer = setTimeout(() => void groups.filter(id, { ...groups.filters.value[id], search }), 300);
    return () => clearTimeout(timer);
  }, [id, search]);
  const provider = group ? store.providers.list.value?.find((p) => p.id === group.provider) : undefined;
  const providerName = provider?.name ?? "the provider";
  const carrier = provider?.machineName ?? `The machine that carries ${providerName}`;
  const act = async (run: () => Promise<string | undefined>) => {
    setWorking(true);
    setProblem(await run());
    setWorking(false);
  };
  const back = <button type="button" class="link" onClick={close}>‹ Machine Providers / {providerName}</button>;
  if (!group) return <div class="provider-group-page">{back}<p class="small quiet">{groups.problem.value ?? "Loading…"}</p></div>;

  const members = membersOf(cache, id);
  const failed = members.find((m) => m.install?.state === "failed");
  const installs = cache.installCounts?.[id];
  const failedCount = installs?.failed ?? members.filter((m) => m.install?.state === "failed").length;
  const filter = groups.filters.value[id];
  const filtered = !filterIsEmpty(filter);
  const show = (install?: MachineGroupInstallState) => void groups.filter(id, { install, search });
  const clear = () => { setSearch(""); void groups.filter(id, { search: "" }); };
  const refreshing = groups.refreshing.value.includes(id);
  const read = cache.groupReadAt[id];
  const conflict = groups.conflict.value?.group === id ? groups.conflict.value : null;
  const me = store.person.value?.id;
  const owner = me === undefined || group.owner === me;
  const approver = group.install && me !== undefined && group.install.approvedBy === me ? "you" : undefined;
  const memberCount = cache.counts[id]?.memberCount ?? members.length;
  const machineCount = cache.counts[id]?.machineCount ?? 0;
  const stop = async () => {
    if (await ask(`${stopTitle(group.name)} ${groupWords.stopNote}`)) await act(() => groups.stopInstall(id));
  };
  return (
    <div class="provider-group-page">
      {back}
      <h3 class="section-head">{group.name} {!refreshing && failedCount === 0 && read !== undefined && <span class="small quiet">{lastUpdateLine(read)}</span>}</h3>
      {refreshing && <MessageBanner tone="neutral" busy>Refreshing members…</MessageBanner>}
      {conflict && (
        <MessageBanner tone="failure" actions={<button type="button" onClick={() => void groups.review(id)}>Review Group</button>}>
          {conflict.words} The change was put back. {conflict.asked ? conflictLine(conflict.asked, group.environment) : ""}
        </MessageBanner>
      )}
      {failedCount > 0 && !refreshing && (
        <MessageBanner tone="failure" actions={filter?.install !== "failed" ? <button type="button" onClick={() => show("failed")}>{filterWords.showFailed}</button> : undefined}>
          {failedCountLine(failedCount, failed)}
        </MessageBanner>
      )}
      {group.listProblem && <MessageBanner tone="attention">Couldn’t list {providerName}’s members. {group.listProblem}</MessageBanner>}
      <ul class="setup-card list provider-card" aria-label="Environment and install">
        <li class="connection">
          <div class="grow">
            <p class="strong">{environmentTitle(group.environment)}</p>
            <p class="small quiet">{sessionsLine(group.environment)}</p>
          </div>
          <button type="button" disabled={working} onClick={() => setSheet({ kind: "environment" })}>Environment…</button>
        </li>
        <li class="connection">
          <div class="grow">
            <p class="strong">Install agentsd</p>
            <p class="small quiet">{installLine(group.install, approver)}</p>
          </div>
          {group.install ? (
            <button type="button" disabled={working} onClick={() => void stop()}>Stop Installs…</button>
          ) : (
            <button type="button" class="prominent" disabled={working || !owner} onClick={() => setSheet({ kind: "approve" })}
              title={owner ? "" : "Only the person who registered the group approves its install."}>Approve Install…</button>
          )}
        </li>
      </ul>
      <ul class="setup-card list provider-card" aria-label="Members">
        <li class="connection">
          <div class="grow">
            <p class="strong">Members</p>
            <p class="small quiet">{membersLine(group, memberCount, installs)}</p>
          </div>
          <button type="button" disabled={refreshing} onClick={() => void groups.refresh(id)}>{refreshing ? "Refreshing…" : "Refresh"}</button>
        </li>
        {memberCount > 0 && (
          <li class="connection machines-tools" role="search">
            <label class="select-label">Install state
              <select value={filter?.install ?? ""} onChange={(e) => show(((e.target as HTMLSelectElement).value || undefined) as MachineGroupInstallState | undefined)}>
                <option value="">{filterTitle()}</option>
                {installStates.map((state) => <option key={state} value={state}>{filterTitle(state)}</option>)}
              </select>
            </label>
            <input type="search" aria-label={filterWords.searchPrompt} placeholder={filterWords.searchPrompt} value={search} maxLength={64}
              onInput={(e) => setSearch((e.target as HTMLInputElement).value)} />
            {filtered && cache.matched?.[id] !== undefined && <span class="small quiet">{matchedLine(cache.matched[id], memberCount)}</span>}
          </li>
        )}
        {members.length === 0 && filtered && (
          <li class="connection"><div class="grow">
            <p class="strong">{filterWords.noMatches}</p>
          </div><button type="button" onClick={clear}>{filterWords.clearFilter}</button></li>
        )}
        {members.length === 0 && !filtered && (
          <li class="connection"><div class="grow">
            <p class="strong">{groupWords.noMembers}</p>
            <p class="small quiet">{providerName} lists no members in this pool.</p>
          </div></li>
        )}
      </ul>
      {members.length > 0 && (
        <div class="data-table-wrap" role="region" aria-label="Members" tabIndex={0}>
          <table class="data-table console-table" aria-label="Machine group members">
            <thead><tr><th scope="col">Member</th><th scope="col">Provider state</th><th scope="col">Install state</th><th scope="col">Action</th></tr></thead>
            <tbody>
              {members.map((member) => <MemberRow key={member.providerId} member={member} approved={!!group.install} hosts={store.hosts.value} working={working}
                tryAgain={() => void act(() => groups.installAgain(id, member.providerId))}
                link={(matches) => setSheet({ kind: "link", member, matches })} />)}
            </tbody>
          </table>
        </div>
      )}
      {failed?.install?.failure && (
        <div class="small"><p class="quiet">Last install output · {failed.name}</p><pre>{failed.install.failure}</pre></div>
      )}
      {cache.next[id] && <button type="button" class="link" onClick={() => void groups.more(id)}>Show More</button>}
      <div class="sheet-actions">
        {problem && <FieldNote role="alert">{problem}</FieldNote>}
        <button type="button" onClick={() => setSheet({ kind: "history" })}>View Scaling History…</button>
        <button type="button" class="destructive" disabled={working} onClick={() => setSheet({ kind: "remove" })}>Remove Group…</button>
      </div>
      {sheet?.kind === "approve" && <ApproveSheet store={store} group={group} provider={providerName} carrier={carrier} publicKey={provider?.machineSSHPublicKey} members={memberCount} close={() => setSheet(undefined)} />}
      {sheet?.kind === "environment" && <EnvironmentSheet store={store} group={group} close={() => setSheet(undefined)} />}
      {sheet?.kind === "remove" && (
        <RemoveSheet store={store} group={group} provider={providerName} machines={machineCount} done={(removed) => { setSheet(undefined); if (removed) close(); }} />
      )}
      {sheet?.kind === "history" && <HistorySheet store={store} group={group} provider={providerName} close={() => setSheet(undefined)} />}
      {sheet?.kind === "link" && <LinkSheet store={store} group={group} member={sheet.member} matches={sheet.matches} provider={providerName} close={() => setSheet(undefined)} />}
    </div>
  );
}

function MemberRow({ member, approved, hosts, working, tryAgain, link }: {
  member: MachineGroupMember; approved: boolean; hosts: readonly ControlMachine[]; working: boolean;
  tryAgain: () => void; link: (matches: ControlMachine[]) => void;
}) {
  const matches = possibleMatches(member, hosts);
  const state = memberState(member, approved, matches.length > 0);
  const tone = memberTone(state);
  return (
    <tr>
      <th scope="row">{member.name}</th>
      <td>{providerState(member.state)}</td>
      <td><span class={`dot ${tone === "none" ? "offline" : tone}`} aria-hidden="true" /> {memberStateWords[state]}</td>
      <td>
        {state === "failed" && <button type="button" disabled={working} onClick={tryAgain}>Try Again</button>}
        {state === "possibleMatch" && <button type="button" disabled={working} onClick={() => link(matches)}>Link…</button>}
      </td>
    </tr>
  );
}

/** Approve Install… (board "Install · Owner approval"): the ssh user and port, whether new members get it too, and what the approval covers. */
function ApproveSheet({ store, group, provider, carrier, publicKey, members, close }: {
  store: Store; group: GroupFields; provider: string; carrier: string; publicKey: string | undefined; members: number; close: () => void;
}) {
  const [user, setUser] = useState("");
  const [port, setPort] = useState("");
  const [newMembers, setNewMembers] = useState(true);
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const bad = sshProblem(user, port);
  const approve = async () => {
    if (bad) return;
    setWorking(true);
    const trimmed = port.trim();
    const why = await store.machineGroups.approveInstall(group.id, user.trim(), trimmed ? Number(trimmed) : undefined, newMembers);
    setWorking(false);
    if (why) setProblem(why); else close();
  };
  return (
    <GroupSheet title="Approve agentsd installation?" action="Approve Install" enabled={!bad} working={working} problem={problem} cancel={close} run={() => void approve()}>
      <p class="strong">{approvalHeader(group, provider)}</p>
      <p class="small">{approvalCount(members)}</p>
      <form class="token-form" onSubmit={(e) => { e.preventDefault(); void approve(); }}>
        <label>SSH user
          <input value={user} placeholder="loops" disabled={working} required onInput={(e) => setUser((e.currentTarget as HTMLInputElement).value)} />
        </label>
        <label>SSH port (optional)
          <input value={port} placeholder="22" inputMode="numeric" disabled={working} onInput={(e) => setPort((e.currentTarget as HTMLInputElement).value)} />
        </label>
        <label class="setting">
          <span>Install on new members</span>
          <input type="checkbox" role="switch" checked={newMembers} disabled={working} onChange={(e) => setNewMembers(e.currentTarget.checked)} />
        </label>
      </form>
      {(user !== "" || port !== "") && bad && <FieldNote>{bad}</FieldNote>}
      <p class="small quiet">{approvalNote(carrier, user.trim(), group.environment)}</p>
      {publicKey ? (
        <>
          <p class="small quiet">{keyNote(carrier)}</p>
          <div class="ssh-public-key">
            <code aria-label="SSH public key">{publicKey}</code>
            <button type="button" onClick={() => void navigator.clipboard.writeText(publicKey).catch(() => {})}>{copyPublicKey}</button>
          </div>
        </>
      ) : <p class="small quiet">{keyMissingNote(carrier)}</p>}
    </GroupSheet>
  );
}

/** Environment… (boards "Environment · Session impact" and "Failed optimistic update"). */
function EnvironmentSheet({ store, group, close }: { store: Store; group: GroupFields; close: () => void }) {
  const [environment, setEnvironment] = useState<MachineEnvironment | "">(group.environment);
  const [running, setRunning] = useState<number>();
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const change = async () => {
    if (!environment) return;
    setWorking(true);
    const outcome = await store.machineGroups.setEnvironment(group.id, environment, running !== undefined);
    setWorking(false);
    if (outcome.kind === "changed" || outcome.kind === "conflict") close();
    else if (outcome.kind === "running") setRunning(outcome.count);
    else setProblem(outcome.why);
  };
  return (
    <GroupSheet title={running === undefined ? "Change environment" : "Change environment?"} action="Change Environment"
      enabled={!!environment && environment !== group.environment} working={working} problem={problem} cancel={close} run={() => void change()}>
      <EnvironmentPicker value={environment} disabled={working} onPick={(e) => { setEnvironment(e); setRunning(undefined); }} />
      <p class="small">{environmentNow(group.environment)}</p>
      {running !== undefined && <MessageBanner tone="attention"><strong>{runningStop(running)}</strong> {allowedLine()}</MessageBanner>}
      <p class="small quiet">Allowed environments come from the effective session policy.</p>
    </GroupSheet>
  );
}

/** Remove Group… (board "Group · Remove"): the group stops being listed; its machines stay unless the person removes them too. */
function RemoveSheet({ store, group, provider, machines, done }: {
  store: Store; group: GroupFields; provider: string; machines: number; done: (removed: boolean) => void;
}) {
  const [alsoMachines, setAlsoMachines] = useState(false);
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const remove = async () => {
    setWorking(true);
    const why = await store.machineGroups.remove(group.id, alsoMachines);
    setWorking(false);
    if (why) setProblem(why); else done(true);
  };
  return (
    <GroupSheet title={removeTitle(group.name)} action="Remove Group" destructive enabled working={working} problem={problem} cancel={() => done(false)} run={() => void remove()}>
      <p>{removeNote(machines, group.environment)}</p>
      {machines > 0 && (
        <label class="setting">
          <input type="checkbox" checked={alsoMachines} disabled={working} onChange={(e) => setAlsoMachines(e.currentTarget.checked)} />
          <span>{removeMachines(machines)}</span>
        </label>
      )}
      <p class="small quiet">{removeProvider(provider)}</p>
    </GroupSheet>
  );
}

/** View Scaling History… (board "Group · Scaling history"): the pool's events, read live when the sheet opens, a page at a time. */
function HistorySheet({ store, group, provider, close }: { store: Store; group: GroupFields; provider: string; close: () => void }) {
  const [events, setEvents] = useState<MachineGroupHistoryEvent[]>([]);
  const [next, setNext] = useState<string>();
  const [read, setRead] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const load = async (cursor?: string) => {
    const got = await store.machineGroups.history(group.id, cursor);
    if (typeof got === "string") setProblem(got);
    else { setEvents((before) => [...before, ...got.events]); setNext(got.next); setProblem(null); }
    setRead(true);
  };
  useEffect(() => { void load(); }, []);
  return (
    <Modal label="Scaling history" close={close}>
      <div class="sheet-body connect-sheet provider-sheet">
        <p class="strong">Scaling history</p>
        <p class="small quiet">{provider} · {groupWords.historyNote}</p>
        <ul class="setup-card list">
          {events.length === 0 && <li class="connection"><p class="small quiet">{read ? `${provider} has no scaling events for this pool.` : "Loading…"}</p></li>}
          {events.map((event, i) => (
            <li class="connection" key={event.id ?? i}>
              <div class="grow">
                <p>{historyTitle(event)}</p>
                <p class="small quiet">{fromWireDate(event.at).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })} · {providerState(event.state)}</p>
              </div>
            </li>
          ))}
        </ul>
        {problem && <FieldNote role="alert">{problem}</FieldNote>}
        <div class="sheet-actions">
          {next && <button type="button" onClick={() => void load(next)}>Show More</button>}
          <button type="button" class="prominent" onClick={close}>Done</button>
        </div>
      </div>
    </Modal>
  );
}

/** Link… on a possible match (board "Member · Confirm a possible match"): a machine with the member's name joins the group, with no install. */
function LinkSheet({ store, group, member, matches, provider, close }: {
  store: Store; group: GroupFields; member: MachineGroupMember; matches: ControlMachine[]; provider: string; close: () => void;
}) {
  const [machine, setMachine] = useState<string>(matches[0]?.id ?? "");
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const link = async () => {
    if (!machine) return;
    setWorking(true);
    const why = await store.machineGroups.link(group.id, member.providerId, machine as MachineRef);
    setWorking(false);
    if (why) setProblem(why); else close();
  };
  return (
    <GroupSheet title="Link an existing machine?" action="Link Machine" enabled={!!machine} working={working} problem={problem} cancel={close} run={() => void link()}>
      <p>{linkNote(member.name, provider)}</p>
      <label>Machine
        <select value={machine} disabled={working} onChange={(e) => setMachine((e.currentTarget as HTMLSelectElement).value)}>
          {matches.map((h) => <option key={h.id} value={h.id}>{[h.name, member.address].filter(Boolean).join(" · ")}</option>)}
        </select>
      </label>
      <p class="small quiet">{linkAfter(group.name, group.environment)}</p>
    </GroupSheet>
  );
}
