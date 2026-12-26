// Steps 2 and 3 of the guided AWS EC2 set-up on the web (#7804; W3, W4, W5 of #7792), as the
// window's AWSNewMachine.swift (#7802): Choose a machine lists the existing instances with the
// provider's tag, 50 to a page, from the cached page at once while the carrier reads again
// (#9951). Rows it cannot use say why. A stopped instance shows its cost before Start and Set Up.
// Set Up sends machines/install with the instance, then follows the set-up the control plane runs
// from the carrier (#9952): Start, the SSH check and install, Join. An instance that is already a
// machine is linked, with its trust.
import { useEffect, useState } from "preact/hooks";
import type {
  MachineAWSSetupRequest, MachineAWSSetupStart, MachineSetup, ProviderAWSInstance, ProviderAWSInstances, ProviderID, ProviderSummary,
} from "../protocol/generated";
import type { Store } from "../model/store";
import {
  awsAccountLine, awsWords as words, cancelMessage, cancelTitle, cancelledLine, cost, emptyLine, failedNote, instanceLine, instancePage,
  instanceTitle, instancesPage, linkLine, needsReconnect, pageProblem, pricesPage, primary, readyTitle, reading, startLine, startNote, trustLine,
  trustTitle, unusable,
} from "../model/awsSetup";
import { failedStep, isReady, isWarned, stepLine, stepName, stepTime } from "../model/machineSetup";
import { go } from "../route";
import { Icon } from "./Icon";
import { marks, useTick } from "./MachineSetup";
import { ask } from "./MessageKinds";

type Phase = { kind: "choose" } | { kind: "setUp"; operation: string; instance: ProviderAWSInstance } | { kind: "linked"; instance: ProviderAWSInstance };

function Header({ provider, step }: { provider: ProviderSummary | undefined; step: number }) {
  return (
    <div class="provider-head">
      <Icon name="server" class="provider-icon" />
      <div class="grow">
        <p class="strong">{provider?.name ?? words.title}</p>
        {provider?.aws && <p class="small quiet">{awsAccountLine(provider.aws)}</p>}
        <p class="small quiet">{step > 2 ? "Done" : `Step ${step + 1} of 3 · ${words.steps[step]}`}</p>
      </div>
    </div>
  );
}

export function AWSNewMachine({ store, provider: id, close, reconnect }: {
  store: Store; provider: string; close: () => void; reconnect: (p: ProviderSummary) => void;
}) {
  const summary = store.providers.list.value?.find((p) => p.id === id);
  const aws = summary?.aws;
  const [page, setPage] = useState<ProviderAWSInstances>();
  const [instances, setInstances] = useState<ProviderAWSInstance[]>([]);
  const [busyReading, setReading] = useState(false);
  const [readFailure, setReadFailure] = useState<{ words: string; reason?: string | undefined }>();
  const [pick, setPick] = useState<string>();
  const [phase, setPhase] = useState<Phase>({ kind: "choose" });
  const [sending, setSending] = useState(false);
  const [sendFailure, setSendFailure] = useState<string>();
  /** The SSH host key to verify before a link goes on (#3379). */
  const [linkTrust, setLinkTrust] = useState<string>();
  const picked = instances.find((i) => i.instanceId === pick);

  const show = (fresh: ProviderAWSInstances, current: ProviderAWSInstances | undefined) => {
    // A page of an older connection is dropped (#9951).
    if (current && !current.reason && fresh.generation < current.generation) return;
    setPage(fresh);
    setInstances(fresh.instances);
    setPick((now) => {
      const still = now && fresh.instances.some((i) => i.instanceId === now && !unusable(i)) ? now : undefined;
      return still ?? fresh.instances.find((i) => !unusable(i))?.instanceId;
    });
  };

  /** A set-up of this provider that has not ended: Set up shows it again (W6 "after Close"). */
  const resume = (list: readonly ProviderAWSInstance[]) => {
    const open = store.providers.list.peek()?.find((p) => p.id === id)?.workspaces.find((w) => w.setupId && w.joining === true);
    if (!open?.setupId) return;
    const instance = list.find((i) => i.instanceId === open.id) ?? { instanceId: open.id, state: "running", eligibility: "eligible" };
    setPhase((now) => (now.kind === "choose" ? { kind: "setUp", operation: open.setupId!, instance } : now));
  };

  /** The first page: the cached one at once, then the carrier's. */
  const read = async () => {
    let current = page;
    const cached = store.providers.awsInstancesCache.get(id);
    if (!current && cached) {
      show(cached, undefined);
      current = cached;
    }
    setReading(true);
    const fresh = await store.providers.awsInstances({ id: id as ProviderID });
    setReading(false);
    if ("refused" in fresh) {
      setReadFailure({ words: fresh.refused, reason: fresh.reason });
      return resume(current?.instances ?? []);
    }
    const problem = pageProblem(fresh, summary?.machineName);
    if (problem) {
      setReadFailure({ words: problem, reason: fresh.reason });
      if (!current) setPage(fresh);
    } else {
      setReadFailure(undefined);
      show(fresh, current);
    }
    resume(problem ? current?.instances ?? [] : fresh.instances);
  };

  useEffect(() => { void read(); }, [id]);

  const more = async () => {
    if (!page?.nextCursor) return;
    setReading(true);
    const next = await store.providers.awsInstances({ id: id as ProviderID, cursor: page.nextCursor });
    setReading(false);
    if ("refused" in next || next.reason) return;
    setInstances((now) => [...now, ...next.instances.filter((n) => !now.some((i) => i.instanceId === n.instanceId))]);
    setPage((now) => {
      if (!now) return now;
      const { nextCursor: _old, limited: _was, ...rest } = now;
      return { ...rest, ...(next.nextCursor ? { nextCursor: next.nextCursor } : {}), ...(next.limited ? { limited: true } : {}) };
    });
  };

  const request = (instance: ProviderAWSInstance, start: boolean): MachineAWSSetupRequest => ({
    provider: id as ProviderID, instanceId: instance.instanceId, generation: aws?.generation ?? page?.generation ?? 1, ...(start ? { start: true } : {}),
  });

  const install = async (instance: ProviderAWSInstance) => {
    setSending(true);
    setSendFailure(undefined);
    const made = await store.providers.awsInstall({ destination: instance.instanceId, aws: request(instance, instance.state === "stopped") });
    setSending(false);
    if ("refused" in made) return setSendFailure(made.refused);
    if (made.host) setPhase({ kind: "setUp", operation: made.host, instance });
  };

  /** Link (W3, W4): an instance that is already one of the person's machines keeps its trust. */
  const link = async (instance: ProviderAWSInstance) => {
    if (!instance.machine) return;
    setSending(true);
    setSendFailure(undefined);
    const outcome = await store.providers.link(instance.machine, id, instance.instanceId, true, undefined, linkTrust);
    setSending(false);
    if ("needsTrust" in outcome) return setLinkTrust(outcome.needsTrust);
    if ("failed" in outcome) return setSendFailure(outcome.failed);
    setLinkTrust(undefined);
    setPhase({ kind: "linked", instance });
  };

  const choose = () => {
    if (!picked) return;
    void (picked.eligibility === "enrolled" ? link(picked) : install(picked));
  };

  /** Re-run, or Trust and Go On: the same operation, from where it stopped. */
  const retry = async (operation: string, instance: ProviderAWSInstance, trust?: string) => {
    setSending(true);
    setSendFailure(undefined);
    const answer = await store.providers.awsRetry({ setupId: operation, aws: request(instance, instance.state === "stopped"), ...(trust ? { trust } : {}) });
    setSending(false);
    if ("refused" in answer) setSendFailure(answer.refused);
  };

  const cancel = async (operation: string, instance: ProviderAWSInstance, running: boolean) => {
    const name = instanceTitle(instance);
    if (!await ask(`${cancelTitle(name)} ${cancelMessage(name, running)}`)) return;
    setSending(true);
    const answer = await store.providers.awsCancelSetup({ setupId: operation, aws: request(instance, false) });
    setSending(false);
    if ("refused" in answer) setSendFailure(answer.refused);
  };

  /** Set Up Another Instance: Choose a machine again. */
  const again = () => {
    setPick(undefined);
    setSendFailure(undefined);
    setLinkTrust(undefined);
    setPhase({ kind: "choose" });
    void read();
  };

  if (phase.kind === "setUp") {
    return <SetUp store={store} summary={summary} operation={phase.operation} instance={phase.instance} sending={sending} failure={sendFailure}
      close={close} again={again} retry={(trust) => void retry(phase.operation, phase.instance, trust)}
      cancel={(running) => void cancel(phase.operation, phase.instance, running)} />;
  }

  if (phase.kind === "linked") {
    return (
      <>
        <Header provider={summary} step={3} />
        <p class="sheet-note success">{readyTitle(phase.instance.machineName ?? instanceTitle(phase.instance))}</p>
        <p class="small quiet">{words.linked}</p>
        <div class="sheet-actions">
          <button type="button" class="leading" onClick={again}>{words.addAnother}</button>
          <button type="button" onClick={close}>{words.done}</button>
          {phase.instance.machine && (
            <button type="button" class="prominent" onClick={() => { go({ nav: "machines", section: `machine-${phase.instance.machine}` }); close(); }}>{words.showMachine}</button>
          )}
        </div>
      </>
    );
  }

  return (
    <>
      <Header provider={summary} step={1} />
      {readFailure && (
        <div class="sheet-note failure" role="alert">
          <p>{readFailure.words}</p>
          <p class="do-connect">
            {needsReconnect(readFailure.reason) && summary && <button type="button" onClick={() => reconnect(summary)}>{words.reconnect}</button>}
            <button type="button" onClick={() => void read()}>{words.tryAgain}</button>
          </p>
        </div>
      )}
      {!page && !readFailure && <p><span class="spinner" aria-hidden="true" /> {reading(aws)}</p>}
      {page && (
        <section aria-labelledby="aws-instances">
          <h4 class="section-head" id="aws-instances">{words.yourInstances} {busyReading && <span class="spinner" aria-hidden="true" />}</h4>
          {instances.length === 0 && aws && (
            <>
              <p class="small">{emptyLine(aws)}</p>
              <p class="do-connect">
                <a class="small" href={instancesPage(aws.region)} target="_blank" rel="noopener noreferrer">{words.openEC2}</a>
                <button type="button" onClick={() => void read()}>{words.checkAgain}</button>
              </p>
            </>
          )}
          <ul class="provider-choices" role="listbox" aria-label={words.yourInstances}>
            {instances.map((i) => {
              const usable = !unusable(i);
              const on = pick === i.instanceId;
              return (
                <li key={i.instanceId}>
                  <button type="button" role="option" aria-selected={on} disabled={!usable || sending} class={`provider-choice${on ? " on" : ""}`}
                    onClick={() => { setPick(i.instanceId); setLinkTrust(undefined); }}>
                    <Icon name={i.eligibility === "linked" ? "circle-check" : i.state === "running" ? "circle-dot" : "circle"} class="provider-icon" />
                    <span class="grow"><span class="strong">{instanceTitle(i)}</span><span class="small quiet">{instanceLine(i)}</span></span>
                  </button>
                </li>
              );
            })}
          </ul>
          {page.limited ? <p class="sheet-note attention">{words.limited}</p>
            : page.nextCursor && <button type="button" class="link small" disabled={busyReading} onClick={() => void more()}>{words.more}</button>}
        </section>
      )}
      {picked?.eligibility === "enrolled" && <p class="small">{linkLine(picked)}</p>}
      {picked && picked.eligibility !== "enrolled" && picked.state === "stopped" && aws && (
        <div>
          <p class="sheet-note attention">{startNote(picked)}</p>
          <p class="small">{cost(picked, aws.account)}</p>
          <a class="small" href={pricesPage} target="_blank" rel="noopener noreferrer">{words.prices}</a>
        </div>
      )}
      {picked && linkTrust && (
        <div>
          <p class="sheet-note attention">{trustTitle(instanceTitle(picked))}</p>
          <p class="small">{trustLine(linkTrust)}</p>
        </div>
      )}
      {sendFailure && <p class="small failure" role="alert">{sendFailure}</p>}
      <div class="sheet-actions">
        <span class="leading small quiet">{words.makesNone}</span>
        <button type="button" onClick={close}>Cancel</button>
        <button type="button" class="prominent" disabled={sending || !picked} onClick={choose}>
          {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : primary(picked)}
        </button>
      </div>
    </>
  );
}

function StartRow({ start }: { start: MachineAWSSetupStart }) {
  return (
    <li class={`setup-step ${start.state}`}>
      <Icon name={marks[start.state]} class="setup-mark" />
      <span class="setup-words">
        <span>{words.startStep}</span>
        <span class={`small setup-line ${start.state === "failed" ? "failure" : "quiet"}`}>{startLine(start)}</span>
      </span>
    </li>
  );
}

/** W4 Set up and W5 Done: the set-up of the operation, on the provider's pending row while it joins, then on the machine. */
function SetUp({ store, summary, operation, instance, sending, failure, close, again, retry, cancel }: {
  store: Store; summary: ProviderSummary | undefined; operation: string; instance: ProviderAWSInstance; sending: boolean; failure: string | undefined;
  close: () => void; again: () => void; retry: (trust?: string) => void; cancel: (running: boolean) => void;
}) {
  const host = store.hosts.value.find((h) => h.id === operation);
  const steps: MachineSetup | undefined = host?.setup ?? summary?.workspaces.find((w) => w.setupId === operation)?.setup;
  const ready = !!steps && isReady(steps);
  const failed = (!!steps && !!failedStep(steps)) || steps?.aws?.start?.state === "failed";
  const cancelled = steps?.aws?.cancelled === true;
  const fingerprint = steps?.aws?.needsTrust;
  const running = steps?.aws?.start?.state === "done" || instance.state === "running";
  const name = instanceTitle(instance);
  const now = useTick(!!steps && !ready && !failed && !cancelled);

  // While Set up shows: the providers every 3 s, until it is ready, as the window's follow.
  useEffect(() => {
    if (ready) return;
    const timer = setInterval(() => void store.providers.load(), 3_000);
    return () => clearInterval(timer);
  }, [operation, ready]);

  const region = summary?.aws?.region;
  return (
    <>
      <Header provider={summary} step={ready ? 3 : 2} />
      {ready ? (
        <>
          <p class="sheet-note success">{readyTitle(name)}</p>
          <p class="small quiet">{words.readyLine}</p>
        </>
      ) : cancelled ? <p class="small">{cancelledLine(name)}</p>
        : fingerprint && (
          <>
            <p class="sheet-note attention">{trustTitle(name)}</p>
            <p class="small">{trustLine(fingerprint)}</p>
          </>
        )}
      {!steps && !ready && <p><span class="spinner" aria-hidden="true" /> {words.starting}</p>}
      {steps && !ready && (
        <section aria-labelledby="aws-setup">
          <h4 class="section-head" id="aws-setup">{words.setUp}</h4>
          <ol class="setup-steps" aria-live="polite">
            {steps.aws?.start && <StartRow start={steps.aws.start} />}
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
          {failed ? <p class="small quiet">{failedNote(name)}</p> : !cancelled && <p class="small quiet">{words.closeNote}</p>}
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
        ) : fingerprint && !cancelled ? (
          <>
            <button type="button" onClick={close}>{words.close}</button>
            <button type="button" class="prominent" disabled={sending} onClick={() => retry(fingerprint)}>
              {sending ? <><span class="spinner" aria-hidden="true" /> Going on…</> : words.trust}
            </button>
          </>
        ) : failed || cancelled ? (
          <>
            {region && <a class="leading small" href={instancePage(region, instance.instanceId)} target="_blank" rel="noopener noreferrer">{words.openEC2}</a>}
            <button type="button" onClick={close}>{words.close}</button>
            <button type="button" class="prominent" disabled={sending} onClick={() => retry()}>
              {sending ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.rerun}
            </button>
          </>
        ) : (
          <>
            <button type="button" class="leading link" disabled={sending} onClick={() => cancel(running)}>{words.cancelSetup}</button>
            <button type="button" class="prominent" onClick={close}>{words.close}</button>
          </>
        )}
      </div>
    </>
  );
}
