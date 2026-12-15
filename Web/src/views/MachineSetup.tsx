// A machine's set-up as steps on its page (#5354, epic #5353, boards 2 to 4), as the window's MachineSetupSection: a
// mark, the name, one line and the time for each of the eight steps. A failed step stops the run, says why, and offers
// Re-run and Delete Machine…. Step 7 has a card for each runtime still to sign in, which opens the sign-in panel.
// After 24 hours ready the steps fold into one line. Read from the control plane's row, which it pushes as the machine
// changes (`ControlMachine.setup`); the page says when it last heard (#5139).
import { useEffect, useRef, useState } from "preact/hooks";
import type { ControlMachine, MachineSetup, MachineSetupState, MachineSetupStep } from "../protocol/generated";
import type { Store } from "../model/store";
import { failedStep, foldedLine, isReady, isWarned, rootFailedAdvice, showsRetry, stepLine, stepName, stepStateWords, stepTime } from "../model/machineSetup";
import { hostAnswers } from "../model/capabilities";
import { deleteQuestion } from "../model/machineRow";
import { offersMachineSignIn } from "../model/runtimes";
import { Capability } from "../protocol/capabilities.generated";
import { needsSignIn } from "./OfflineStrip";
import { signInRuntime } from "./RuntimeSignInDialog";
import { Icon, type IconName } from "./Icon";
import { MachineScriptActions, RootSetupActions, ScriptLink, showsSetupScripts } from "./MachineScripts";
import { ask } from "./MessageKinds";

export const marks: Record<MachineSetupState, IconName> = {
  done: "circle-check", running: "refresh-cw", "needs-you": "user-x", failed: "circle-x", waiting: "circle",
};

/** A second's tick while a step runs, so its time moves. */
export function useTick(on: boolean): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    if (!on) return;
    const timer = setInterval(() => setNow(new Date()), 1_000);
    return () => clearInterval(timer);
  }, [on]);
  return now;
}

export function MachineSetupSection({ store, row, setup }: { store: Store; row: ControlMachine; setup: MachineSetup }) {
  const now = useTick(!isReady(setup) && !failedStep(setup));
  const folded = foldedLine(setup, now);
  const note = store.machinePoolNotes.value[row.name];
  const scripts = row.id !== store.macHostID.value && showsSetupScripts(store, row.id);
  const user = setup.steps.find((step) => step.id === "user");
  const waitingForUser = user !== undefined && user.state !== "done" && user.state !== "failed";
  if (folded && !scripts) {
    return (
      <section aria-labelledby="machine-setup">
        <h3 class="section-head" id="machine-setup">Agents</h3>
        <p class="hint">{folded}</p>
      </section>
    );
  }
  const failed = failedStep(setup);
  const remove = async () => {
    if (await ask(deleteQuestion(row, 0))) void store.deleteHost(row.id);
  };
  const steps = (
    <>
      <ol class="setup-steps">
        {setup.steps.map((step) => (
          <li key={step.id} class={`setup-step ${step.state}`}>
            <StepMark step={step} />
            <span class="setup-words">
              <span>{stepName(step)}</span>
              <span class="small quiet setup-line">{stepLine(step, now, hostAnswers(row.state), waitingForUser)}</span>
            </span>
            <span class="small quiet setup-time">{stepTime(step, now)}</span>
            {showsRetry(step) && (
              <button type="button" class="small" aria-label={`Re-run ${stepName(step)}`}
                onClick={() => void store.retrySetup(row.id, step.id)}>Re-run</button>
            )}
            {row.id !== store.macHostID.value && <ScriptLink store={store} step={step} />}
            {step.id === "root" && step.state === "failed" && <RootSetupActions store={store} row={row} failed />}
            {step.id === "user" && scripts && <MachineScriptActions store={store} row={row} step={step} />}
            {step.id === "signIn" && (step.state === "running" || step.state === "needs-you") && (
              <SignInCards key={row.id} store={store} host={row.id} name={row.name} needsPerson={step.state === "needs-you"} />
            )}
          </li>
        ))}
      </ol>
      {failed && (
        <>
          {failed.id === "root" && showsSetupScripts(store, row.id, Capability.machineRootSetup1)
            ? <RootFailed machine={row.name} lines={failed.detail} />
            : <p class="failure" role="alert">{failed.error ?? `${stepName(failed)} failed.`}</p>}
          <div class="row-actions">
            <button type="button" onClick={() => void store.retrySetup(row.id)}>Re-run</button>
            <button type="button" class="destructive" onClick={() => void remove()}>Delete Machine…</button>
          </div>
        </>
      )}
      {note && <p class="hint">{note}</p>}
    </>
  );
  return (
    <section class="machine-setup" aria-labelledby="machine-setup">
      <h3 class="section-head" id="machine-setup">Set-up</h3>
      {folded ? <details><summary>{folded}</summary>{steps}</details> : steps}
    </section>
  );
}

/** A step's mark: a warning for one done with a warning (#7154, *Not run*), as the window's MachineSetupSection. */
function StepMark({ step }: { step: MachineSetupStep }) {
  const warned = isWarned(step);
  return (
    <span class={warned ? "setup-mark warned" : "setup-mark"}>
      <Icon name={warned ? "triangle-alert" : marks[step.state]} title={warned ? "Done, with a warning" : stepStateWords[step.state]} />
    </span>
  );
}

/** A failed Root set-up (#7154, gate 2's *page root failed*): root.log's last lines, and that a fixed root.sh needs a
 * new machine. */
function RootFailed({ machine, lines }: { machine: string; lines: string | undefined }) {
  return (
    <div role="alert">
      <p class="failure">root.sh failed.</p>
      {lines && <pre class="setup-output">{lines}</pre>}
      <p class="small quiet">{rootFailedAdvice(machine)}</p>
    </div>
  );
}

/** Under step 7 (board 2 note 4): a card for each runtime on the machine still to sign in, as the window's
 * MachineSignInCards. Its Sign In… opens the one sign-in panel, with the runtime's code and page. A key the person has
 * in Secrets is written on the machine by the Mac, as the window does it, so no card shows for that runtime. */
function SignInCards({ store, host, name, needsPerson }: { store: Store; host: string; name: string; needsPerson: boolean }) {
  const waiting = (store.runtimes.value[host] ?? []).filter(needsSignIn);
  const signs = store.has(host, Capability.runtimesSignIn1);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  async function refresh() {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    try {
      setProblem(await store.loadRuntimes(host));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }
  useEffect(() => {
    // The step changes the runtimes; read them again while it runs.
    void refresh();
    const timer = setInterval(() => void refresh(), 5_000);
    return () => clearInterval(timer);
  }, [store, host]);
  if (!problem && waiting.length === 0 && !needsPerson) return null;
  return (
    <ul class="setup-sign-in">
      {(problem || waiting.length === 0) && (
        <li>
          <span class="small quiet">{problem ? `Could not load runtimes. ${problem}` : "The machine has no runtime ready to sign in."}</span>
          <button type="button" disabled={busy} onClick={() => void refresh()}>Refresh Runtimes</button>
        </li>
      )}
      {waiting.map((status) => (
        <li key={status.runtime.id}>
          <span class="strong">Sign in to {status.runtime.name}</span>
          {signs && offersMachineSignIn(status)
            ? <button type="button" onClick={() => signInRuntime(store, { host, runtimeID: status.runtime.id, runtimeName: status.runtime.name, machine: name })}>
                Sign In…</button>
            : <span class="small quiet">{status.runtime.name} signs in on the machine from a terminal.</span>}
        </li>
      ))}
    </ul>
  );
}
