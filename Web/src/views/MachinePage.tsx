// Machines ▸ <machine> (#3626): one machine's page, the place to go for its status, as the window's MachinePage.
// One layout on every client (#8547): the header and its one notice, then Now, Capacity, Software, Identity & links and
// Control plane, in the order of design/machine-page-layout.json (model/machinePageLayout.ts).
// A summary first (#3743): its CPU, load and capacity (#4582), memory and worst disk on one line. Then the detail, most of it closed until the
// person opens it: the disk that matters with the others folded, a row per folder's worktrees (#3627), the runtimes
// installed there (#3629), resources only when one is declared or held, and its processes (#3453). The Dragon Rider version
// it runs, since when and with what changes, after the summary (#5273). Read with
// machine/usage when it opens and every few seconds while it is open and the tab is seen. A read that fails says when
// the last one worked (#5146): the page reads every 3 s, so it shows no line while they work.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import { hostHas } from "../model/capabilities";
import { diskLine, freeWords, headline, levelWords, summaryWords } from "../model/disk";
import { cpuWords, machineCPUWords, machineMemoryWords } from "../model/processes";
import { detailWords, leasesInLine, leasesInLineWords, levelClass as capacityClass, levelWords as capacityWords, loadWords, queuedWords, warningWords } from "../model/capacity";
import { Capability } from "../protocol/capabilities.generated";
import type { DiskAlarm, MachineUsageState } from "../protocol/generated";
import { go } from "../route";
import { MachineProcesses } from "./settings/Processes";
import { chooseSettingsMachine } from "./settings/SettingsMachine";
import { WorktreesList } from "./Worktrees";
import { MachineSessionsSection } from "./MachineSessions";
import { MachineAgents } from "./MachineAgents";
import { MachineLabels } from "./MachineLabels";
import { LastUpdate } from "./LastUpdate";
import { Resources } from "./Resources";
import { signInRuntime } from "./RuntimeSignInDialog";
import { isInstalled, machineRuntimeLine, offersMachineSignIn, offersUpdate, signInOnTheMac } from "../model/runtimes";
import { forCleanup, pageLine, tally, worktreesIntro } from "../model/worktrees";
import { isReady, machineShownStatus } from "../model/machineSetup";
import { MachineScriptActions, RootSetupActions, showsSetupScripts } from "./MachineScripts";
import { MachineSetupSection } from "./MachineSetup";
import { ControlMoveSection, showsControlMove, useControlCopies } from "./ControlMove";
import { controlRole, runsControl } from "../model/controlMove";
import { ControlPlaneSection, runsControlPlane } from "./ControlPlane";
import { idleChoices, keptAwakeLine } from "../model/machineProviders";
import { ask } from "./MessageKinds";
import type { ControlMachine } from "../protocol/generated";
import type { ComponentChildren } from "preact";
import { identityLine, machineNotice, machinePageGroup, softwareLine, type MachinePageGroup } from "../model/machinePageLayout";

const disksHelp = "Each disk its agents write to. Low and almost full are the lines set in Folder Settings ▸ Disk Space.";

const levelClass = (disk: DiskAlarm) => disk.level === "critical" ? "failure" : disk.level === "low" ? "warning" : "";

export function MachinePage({ store, host }: { store: Store; host: string }) {
  const hosts = store.hosts.value;
  const machine = hosts.find((h) => h.id === host);
  const online = store.machineStatusOnline(host);
  const asks = online && hostHas(hosts, host, Capability.machineUsage1);
  const name = machine?.name ?? "This machine";
  const [usage, setUsage] = useState<MachineUsageState | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [readAt, setReadAt] = useState<number | null>(null);
  const movable = showsControlMove(store);
  const copies = useControlCopies(store, movable);
  useEffect(() => {
    if (!asks) return;
    let gone = false;
    const read = () => {
      if (document.visibilityState !== "visible") return;
      store.link.call("machine/usage", {}, host).then(
        (s) => { if (!gone) { setUsage(s); setFailure(null); setReadAt(Date.now()); } },
        () => { if (!gone) setFailure(`${name} can’t be asked how it is doing now.`); });
    };
    read();
    const timer = setInterval(read, 3_000);
    return () => { gone = true; clearInterval(timer); };
  }, [store, host, asks]);

  if (!machine) return <p class="hint">No machine by that name here now.</p>;
  const setup = machine.setup;
  const needsProject = (!machine.roles?.length || machine.roles.includes("agents"))
    && !store.folders.value[host]?.some((folder) => !!folder.project);
  // The disk the summary names and Disks shows open: the worst, or the folders' own; the others fold (#3743).
  const disks = usage?.disks ?? [];
  const top = headline(disks, (store.worktreeLists.value[host] ?? []).map((g) => decodeURIComponent(new URL(g.folder, "file:///").pathname)));
  const shownDisks = disks.filter((d) => d.level !== "ok" || d === top);
  const otherDisks = disks.filter((d) => !shownDisks.includes(d));
  // The level and why at near and full, and the starts that wait for a place (#4582, #4377).
  const warning = usage ? warningWords(usage.machine, name) : null;
  const level = usage ? capacityWords(usage.machine.capacity) : null;
  // And the leases that wait in line for the machine, not for a holder (#4748).
  const queued = [queuedWords((store.agents.value[host] ?? []).filter((a) => a.state === "queued").length),
    leasesInLineWords(leasesInLine(store.leases.value[host]?.resources ?? []))].filter((w) => w !== null).join(" · ") || null;
  const diskRow = (disk: DiskAlarm) => (
    <div class="setting" key={disk.reading.mount} title={disk.level === "ok" ? disk.reading.mount : `${disk.reading.mount}: ${diskLine(disk)}`}>
      <span>{disk.reading.volume}</span>
      <span>{freeWords(disk)} <span class={levelClass(disk) || "faint"}>{levelWords(disk.level)}</span></span>
    </div>
  );
  // Sections that apply here (#8547): one left out is never moved, and a group with none is left out too.
  const status = machineShownStatus(setup, online);
  const notice = machineNotice(name, online, !!asks);
  const isMac = host === store.macHostID.value;
  const showsProcesses = online && hostHas(hosts, host, Capability.processes1);
  const showsRoot = online && !isMac && !machine.workspace && machine.platform.toLowerCase().startsWith("linux");
  const showsScripts = !isMac && showsSetupScripts(store, host) &&
    (!setup || (isReady(setup) && !setup.steps.some((step) => step.id === "user")));
  const showsMove = movable && !runsControl(machine, copies, hosts.filter(controlRole).length);
  const showsPlane = runsControlPlane(store, host);
  // Software and Identity & links fold to a line when there is nothing to act on (Alex, gate 2, 2026-12-05).
  const runtimes = online ? store.runtimes.value[host]?.filter(isInstalled) : undefined;
  const signs = store.has(host, Capability.runtimesSignIn1);
  const softwareActs = (runtimes ?? []).some((s) => (offersMachineSignIn(s) && signs) || offersUpdate(s));
  const lists = online ? store.worktreeLists.value[host] : undefined;
  const worktreeCount = lists ? lists.reduce((n, g) => n + g.worktrees.length, 0) : null;
  const linked = machine.workspace;
  const identityActs = !!linked?.problem;
  return (
    <>
      <div class="setting">
        <span class={status.kind === "offline" || status.kind === "failed" ? "failure"
          : status.kind === "online" ? undefined : "quiet"}>{status.text}</span>
        <button type="button" title={`${name}’s sleep, backups and desktop control, in Settings`}
          onClick={() => { chooseSettingsMachine(host); go({ nav: "settings" }); }}>Settings…</button>
      </div>
      {/* One notice, once, under the header (#8547): offline, or a Dragon Rider too old to say how it is doing. */}
      {notice && <p class="hint machine-notice" role="status">{notice}</p>}
      {needsProject && <p class="hint machine-notice" role="status">
        Project setup pending. Add an existing folder to a project or pull a project on this machine.
      </p>}
      <MachineGroup id="now">
        {setup && <MachineSetupSection store={store} row={machine} setup={setup} />}
        <MachineSessionsSection store={store} host={host} name={name} online={online} />
        {online && asks && (
          <section aria-labelledby="machine-summary">
            <h3 class="section-head visually-hidden" id="machine-summary">Summary</h3>
            {!usage && <p class="hint">{failure ?? "Loading…"}</p>}
            {usage && (
              <>
                {warning && <p class={`machine-capacity ${capacityClass(usage.machine.capacity)}`} role="status">{warning}</p>}
                <div class="setting machine-summary" title={machineCPUWords(usage.machine)}>
                  <span>
                    CPU {cpuWords(usage.machine.cpuPercent)}
                    {usage.machine.loadPerCore != null && <span title={detailWords(usage.machine) ?? undefined}>
                      {" · "}{loadWords(usage.machine.loadPerCore)}</span>}
                    {level && <> · <span class={capacityClass(usage.machine.capacity)}>{level}</span></>}
                    {" · "}Memory {machineMemoryWords(usage.machine)}
                    {top && <> · <span class={levelClass(top)} title={top.level === "ok" ? top.reading.volume : diskLine(top)}>
                      {summaryWords(top)}</span></>}
                  </span>
                </div>
                {queued && <p class="hint">{queued}</p>}
                {failure && <p class="hint">{failure}{readAt !== null && <> <LastUpdate at={readAt} /></>}</p>}
              </>
            )}
          </section>
        )}
      </MachineGroup>
      {((online && asks && usage) || showsProcesses) && (
        <MachineGroup id="capacity">
          {online && asks && usage && (
            <section aria-labelledby="machine-disks">
              <h3 class="section-head" id="machine-disks" title={disksHelp}>Disks</h3>
              {usage.disks.length === 0 && <p class="hint">No disk looked at yet. {name} looks every minute.</p>}
              {shownDisks.map(diskRow)}
              {otherDisks.length > 0 && (
                <details class="machine-fold">
                  <summary>Other disks ({otherDisks.length})</summary>
                  {otherDisks.map(diskRow)}
                </details>
              )}
            </section>
          )}
          {showsProcesses && <MachineProcesses store={store} host={host} name={name} showsTotals={false} folds />}
        </MachineGroup>
      )}
      <MachineGroup id="software" open={softwareActs} line={softwareLine(runtimes ? runtimes.length : null, worktreeCount)}>
        {/* What it runs, from the control plane, offline or not (#5273). */}
        <MachineAgents store={store} host={host} name={name}
          asksUpdate={online && hostHas(hosts, host, Capability.hostUpdate1)} />
        {online && <MachineRuntimes store={store} host={host} name={name} />}
        {online && <MachineWorktrees store={store} host={host} />}
        {online && <Resources store={store} host={host} />}
      </MachineGroup>
      <MachineGroup id="identityLinks" open={identityActs}
        line={identityLine(machine.labels ?? [], linked ? `${linked.providerName}: ${linked.workspaceName}` : null)}>
        <MachineLabels store={store} host={host} machine={machine} />
        {linked && <MachineProviderSection store={store} machine={machine} />}
        {(showsRoot || showsScripts) && (
          <section aria-labelledby="machine-your-setup">
            <h3 class="section-head" id="machine-your-setup">Your set-up</h3>
            {showsRoot && <RootSetupActions store={store} row={machine} />}
            {showsScripts && <MachineScriptActions store={store} row={machine} />}
          </section>
        )}
      </MachineGroup>
      {(showsPlane || showsMove) && (
        <MachineGroup id="controlPlane">
          {/* The control plane's figures, on a machine that also runs agents (#6592). */}
          {showsPlane && <ControlPlaneSection store={store} host={host} />}
          {/* Make This the Control Plane…, on a machine that does not run it, for an admin (#6614): a control-only
              machine that runs no copy too, the one a team moves to (#7393). */}
          {showsMove && <ControlMoveSection store={store} machine={machine} />}
        </MachineGroup>
      )}
    </>
  );
}

/** One of the page's groups (#8547): its heading over its sections. A group that folds when quiet is a closed
 * details with its heading and a summary line until there is something to act on; the person can open it. */
function MachineGroup({ id, open = true, line, children }: { id: MachinePageGroup["id"]; open?: boolean; line?: string; children: ComponentChildren }) {
  const group = machinePageGroup(id);
  const heading = <h2 class="machine-group-head" id={`machine-group-${id}`}>{group.title}</h2>;
  if (group.fold === "never") {
    return <div class="machine-group" role="group" aria-labelledby={`machine-group-${id}`}>{heading}{children}</div>;
  }
  return (
    <details class="machine-group machine-group-fold" open={open} role="group" aria-labelledby={`machine-group-${id}`}>
      <summary>{heading}{line && <span class="quiet small machine-group-line">{line}</span>}</summary>
      {children}
    </details>
  );
}

/** A machine a provider made (#7785), as the window's MachineLinkSections: its provider and machine there, Stop when
 * idle and Unlink, which were on Settings ▸ Machine Providers' rows. Start and Stop are in the row's menu. */
function MachineProviderSection({ store, machine }: { store: Store; machine: ControlMachine }) {
  const linked = machine.workspace;
  if (!linked) return null;
  const awake = keptAwakeLine(linked);
  const setIdle = async (minutes: number) => {
    const problem = await store.providers.setIdle(machine.id, minutes);
    if (problem) store.say(problem);
  };
  const unlink = async () => {
    if (!await ask(`Unlink ${machine.name} from ${linked.workspaceName}? ${linked.providerName} can no longer start or stop it.`)) return;
    const problem = await store.providers.unlink(machine.id);
    if (problem) store.say(problem);
  };
  return (
    <section aria-labelledby="machine-provider">
      <h3 class="section-head" id="machine-provider">Provider</h3>
      <div class="setting">
        <span>{linked.providerName}: {linked.workspaceName}</span>
        <button type="button" class="link small" onClick={() => void unlink()}>Unlink from {linked.workspaceName}…</button>
      </div>
      <label class="setting">
        <span>Stop when idle</span>
        <select aria-label={`${machine.name}: Stop when idle`} value={String(linked.stopWhenIdleMinutes ?? 0)}
          onChange={(e) => void setIdle(Number((e.currentTarget as HTMLSelectElement).value))}>
          {idleChoices.map((c) => <option key={c.minutes} value={String(c.minutes)}>{c.label}</option>)}
        </select>
      </label>
      {linked.problem && <p class="hint">{linked.problem}</p>}
      {awake && <p class="hint">{awake}</p>}
    </section>
  );
}

/** The machine's worktrees (#3627): how much they hold, Refresh, and a closed row per folder (#3743). */
function MachineWorktrees({ store, host }: { store: Store; host: string }) {
  const groups = forCleanup(store.worktreeLists.value[host] ?? [], store.worktreeSizes.value[host]);
  return (
    <section aria-labelledby="machine-worktrees">
      <h3 class="section-head" id="machine-worktrees" title={worktreesIntro}>Worktrees</h3>
      <div class="setting">
        <span>{pageLine(tally(groups.flatMap((g) => g.worktrees)))}</span>
        <button type="button" title="List the worktrees again" onClick={() => void store.loadWorktrees(host)}>Refresh</button>
      </div>
      <WorktreesList store={store} host={host} />
    </section>
  );
}

/** The runtimes installed on the machine (#3629), one line each: its version and whether it is signed in, Sign In…
 * on a server's Claude or Codex (#3349), and Update when the app carries a newer copy (#4174), as the Remote's (#4035).
 * Only the installed ones (#3743): Status ▸ Runtimes lists every runtime. A server installs its runtimes when it is set up,
 * and the daemon takes a new install only from the Mac, so there is no Install here.
 * Accounts and allowances are the person’s: Status ▸ Runtimes. */
function MachineRuntimes({ store, host, name }: { store: Store; host: string; name: string }) {
  const runtimes = store.runtimes.value[host]?.filter(isInstalled);
  const signs = store.has(host, Capability.runtimesSignIn1);
  return (
    <section class="machine-runtimes" aria-labelledby="machine-runtimes">
      <h3 class="section-head" id="machine-runtimes" title="What agents can start on here">Runtimes</h3>
      {!runtimes ? <p class="hint">Loading…</p> : runtimes.length === 0 ? <p class="hint">None installed here yet.</p> : (
        <ul>
          {runtimes.map((status) => (
            <li key={status.runtime.id}>
              <p><span class="strong">{status.runtime.name}</span>{" "}<span class="quiet small">{machineRuntimeLine(status)}</span></p>
              {((offersMachineSignIn(status) && signs) || offersUpdate(status)) && (
                <span class="row-actions">
                  {offersMachineSignIn(status) && signs && (
                    <button type="button" onClick={() => signInRuntime(store, { host, runtimeID: status.runtime.id, runtimeName: status.runtime.name, machine: name })}>Sign In…</button>
                  )}
                  {offersUpdate(status) && (
                    <button type="button" onClick={() => void store.updateRuntime(host, status.runtime.id)}>Update</button>
                  )}
                </span>
              )}
              {"needsSignIn" in status.availability && store.isMac(host) && <p class="quiet small">{signInOnTheMac}</p>}
            </li>
          ))}
        </ul>
      )}
      <p><button type="button" class="link small" onClick={() => go({ nav: "status", section: "runtimes" })}>
        Every runtime, your accounts and allowances, in Status</button></p>
    </section>
  );
}
