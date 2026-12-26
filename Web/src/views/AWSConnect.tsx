// The guided AWS EC2 set-up's Connect on the web (#7804; W2, W2b, W2c of #7792), as the window's
// AWSConnect.swift (#7802): the machine that keeps the connection first, because its source
// (instance profile or IAM user) decides the trust policy; then the account, region and tag.
// Continue reserves the attempt (no AWS call) and shows the admin's IAM steps; Check Role has the
// carrier take the role and check it, and a pass commits the provider. This page never keeps a
// credential: an IAM user's key goes once to the carrier and its fields clear.
import { useEffect, useState } from "preact/hooks";
import type { MachineRef, ProviderAWSAttempt, ProviderAWSConnectCheck, ProviderAWSConnectStart, ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import { carrierChoices, carrierStart, choiceDocs } from "../model/machineProviders";
import {
  accountID, adminSteps, adminTitle, awsProviderName, awsRefusal, awsWords as words, checkLine, checkName, defaultTag, defaultUser, expiresLine,
  needsSourceKey, sourceLine,
} from "../model/awsSetup";
import { marks } from "./MachineSetup";
import { Icon } from "./Icon";

function copy(text: string): void { void navigator.clipboard?.writeText(text).catch(() => undefined); }

function CodeLine({ title, value }: { title: string; value: string }) {
  return (
    <div class="aws-code">
      <span class="small quiet">{title}</span>
      <p class="coder-code">
        <code class="grow">{value}</code>
        <button type="button" aria-label={`${words.copy} ${title}`} onClick={() => copy(value)}>{words.copy}</button>
      </p>
    </div>
  );
}

function CodeBlock({ title, value, help }: { title: string; value: string; help?: string }) {
  return (
    <div class="aws-code">
      <p class="coder-code">
        <span class="grow small">{title}</span>
        <button type="button" aria-label={`${words.copy} ${title}`} onClick={() => copy(value)}>{words.copy}</button>
      </p>
      <pre class="small coder-steps">{value}</pre>
      {help && <small class="quiet field-help">{help}</small>}
    </div>
  );
}

/** The expiry line, read again each 30 s. */
function Expires({ attempt }: { attempt: ProviderAWSAttempt }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(timer);
  }, []);
  return <small class="quiet field-help">{expiresLine(attempt, now)}</small>;
}

export function AWSConnect({ store, reconnecting, back, manual, cancel, done }: {
  store: Store; reconnecting?: ProviderSummary | undefined; back?: (() => void) | undefined; manual?: (() => void) | undefined;
  cancel: () => void; done: (id: string | undefined) => void;
}) {
  const mac = store.hosts.value.find((h) => store.isMac(h.id))?.id;
  const carriers = carrierChoices(store.hosts.value, store.person.value?.id, mac);
  const aws = reconnecting?.aws;
  const [carrier, setCarrier] = useState(carrierStart(reconnecting, carriers));
  const [account, setAccount] = useState(aws?.account ?? "");
  const [regions, setRegions] = useState<string[]>([]);
  const [region, setRegion] = useState(aws?.region ?? "us-east-1");
  const [tagKey, setTagKey] = useState(aws?.tagKey ?? defaultTag);
  const [tagValue, setTagValue] = useState(aws?.tagValue ?? "");
  const [sshUser, setSSHUser] = useState(aws?.sshUser ?? defaultUser);
  const [attempt, setAttempt] = useState<ProviderAWSAttempt>();
  const [roleArn, setRoleArn] = useState(aws?.roleArn ?? "");
  const [accessKeyID, setAccessKeyID] = useState("");
  const [secretAccessKey, setSecretAccessKey] = useState("");
  const [working, setWorking] = useState(false);
  const [checking, setChecking] = useState(false);
  const [failure, setFailure] = useState<string>();

  useEffect(() => {
    void store.providers.awsRegions().then((list) => {
      setRegions(list);
      setRegion((now) => (list.length && !list.includes(now) ? (list.includes("us-east-1") ? "us-east-1" : list[0]!) : now));
    });
  }, []);

  const noCarrier = !carrier && !reconnecting?.machine;
  const locked = working || !!attempt;

  /** Continue (or Start Again): reserve the attempt and show the admin's steps. The same scope gets the same attempt back. */
  const start = async () => {
    const id = accountID(account);
    if (!id) return;
    setWorking(true);
    setFailure(undefined);
    const request: ProviderAWSConnectStart = { account: id, region: region.trim(), tagKey: tagKey.trim() };
    if (!reconnecting && carrier) request.machine = carrier as MachineRef;
    if (reconnecting) request.id = reconnecting.id;
    else request.name = awsProviderName(id, region.trim());
    if (tagValue.trim()) request.tagValue = tagValue.trim();
    if (sshUser.trim()) request.sshUser = sshUser.trim();
    const now = await store.providers.awsConnectStart(request);
    setWorking(false);
    if ("refused" in now) return setFailure(now.refused);
    setAttempt(now);
    if (!roleArn && now.roleArn) setRoleArn(now.roleArn);
  };

  /** Change…: fence the attempt, and edit the scope again. */
  const change = async () => {
    if (!attempt) return;
    setWorking(true);
    await store.providers.awsConnectCancel({ attempt: attempt.attempt, expectedRevision: attempt.revision });
    setWorking(false);
    setAttempt(undefined);
    setFailure(undefined);
  };

  const send = async (request: ProviderAWSConnectCheck) => {
    setWorking(true);
    setChecking(!!request.roleArn);
    setFailure(undefined);
    const now = await store.providers.awsConnectCheck(request);
    setWorking(false);
    setChecking(false);
    if ("refused" in now) {
      const said = awsRefusal(now.reason, now.refused, attempt);
      setFailure(said.text);
      if (said.fix === "startAgain" && attempt && now.reason) setAttempt({ ...attempt, reason: now.reason as NonNullable<ProviderAWSAttempt["reason"]> });
      return;
    }
    setAttempt(now);
    if (now.state === "validated") done(now.provider?.id ?? reconnecting?.id);
  };

  const giveKey = () => {
    if (!attempt) return;
    const sourceKey = { accessKeyId: accessKeyID.trim(), secretAccessKey };
    setAccessKeyID("");
    setSecretAccessKey("");
    void send({ attempt: attempt.attempt, expectedRevision: attempt.revision, sourceKey });
  };

  const check = () => {
    if (!attempt || !roleArn.trim()) return;
    void send({ attempt: attempt.attempt, expectedRevision: attempt.revision, roleArn: roleArn.trim() });
  };

  const keeper = carriers.length === 0 ? <p class="sheet-note attention">{words.noMachine}</p>
    : carriers.length === 1 ? (
      <p class="small">{words.keeps}: <span class="strong">{carriers[0]!.name}</span><br /><span class="quiet">{words.keepsHelp}</span></p>
    ) : (
      <label>{words.keeps}
        <select value={carrier ?? ""} disabled={locked} aria-describedby="aws-keeps-help" onChange={(e) => setCarrier((e.target as HTMLSelectElement).value)}>
          {carriers.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
        </select>
        <small class="quiet field-help" id="aws-keeps-help">{words.keepsHelp}</small>
      </label>
    );

  const handoff = (a: ProviderAWSAttempt) => {
    const steps = a.instructions;
    return (
      <>
        <p class="sheet-note attention">{adminTitle(a)}</p>
        <p class="small">{sourceLine(a)}</p>
        {a.sourceKeyGiven === true && <p class="small quiet">{words.keyKept(a.machineName)}</p>}
        <CodeLine title={words.roleName} value={steps.roleName} />
        <CodeLine title={words.externalID} value={a.externalId} />
        {a.sourcePrincipal && <CodeLine title={words.trustedEntity} value={a.sourcePrincipal} />}
        {steps.trustPolicy && <CodeBlock title={words.trustPolicy} value={steps.trustPolicy} />}
        <CodeBlock title={words.permissionsPolicy} value={steps.permissionsPolicy} />
        <CodeBlock title={words.sourcePolicy} value={steps.sourcePolicy} help={words.sourcePolicyHelp} />
        <p class="do-connect">
          <a class="small" href={steps.consoleUrl} target="_blank" rel="noopener noreferrer">{words.openConsole}</a>
          <button type="button" onClick={() => copy(adminSteps(a))}>{words.copyAll}</button>
        </p>
        <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (!working) check(); }}>
          <label>{words.roleARN}
            <input type="text" value={roleArn} placeholder={words.roleARNPrompt} disabled={working} autocomplete="off" spellcheck={false}
              aria-describedby="aws-role-help" onInput={(e) => setRoleArn((e.target as HTMLInputElement).value)} />
          </label>
          <small class="quiet field-help" id="aws-role-help">{words.roleARNHelp}</small>
          <button type="submit" hidden />
        </form>
        <Expires attempt={a} />
      </>
    );
  };

  const userKey = (a: ProviderAWSAttempt) => (
    <>
      <p class="small">{words.userKeyLead(a.machineName)}</p>
      <CodeBlock title={words.sourcePolicy} value={a.instructions.sourcePolicy} help={words.sourcePolicyHelp} />
      <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (!working && accessKeyID.trim() && secretAccessKey) giveKey(); }}>
        <label>{words.accessKeyID}
          <input type="text" value={accessKeyID} disabled={working} autocomplete="off" spellcheck={false}
            onInput={(e) => setAccessKeyID((e.target as HTMLInputElement).value)} />
        </label>
        <label>{words.secretAccessKey}
          <input type="password" value={secretAccessKey} disabled={working} autocomplete="new-password"
            onInput={(e) => setSecretAccessKey((e.target as HTMLInputElement).value)} />
        </label>
        <button type="submit" hidden />
      </form>
    </>
  );

  const checks = (a: ProviderAWSAttempt) => (
    <section aria-labelledby="aws-check">
      <h4 class="section-head" id="aws-check">Check</h4>
      {checking && <p><span class="spinner" aria-hidden="true" /> {words.checking(a.machineName)}</p>}
      <ol class="setup-steps" aria-live="polite">
        {(a.checks ?? []).map((each) => {
          const state = each.state === "passed" ? "done" : each.state === "failed" ? "failed" : "waiting";
          return (
            <li key={each.name} class={`setup-step ${state}`}>
              <Icon name={marks[state]} class="setup-mark" />
              <span class="setup-words">
                <span>{checkName(each.name)}</span>
                <span class="small quiet setup-line">{checkLine(each)}</span>
              </span>
            </li>
          );
        })}
      </ol>
      {!checking && a.reason && <p class="sheet-note failure">{awsRefusal(a.reason, a.problem, a).text}</p>}
    </section>
  );

  const fix = attempt?.reason ? awsRefusal(attempt.reason, attempt.problem, attempt).fix : undefined;
  const primary = !attempt ? (
    <button type="button" class="prominent" disabled={working || !accountID(account) || !region.trim() || !tagKey.trim() || noCarrier} onClick={() => void start()}>
      {working ? <><span class="spinner" aria-hidden="true" /> {words.starting}</> : words.continueToRole}
    </button>
  ) : fix === "startAgain" || attempt.state === "expired" || attempt.state === "cancelled" ? (
    <button type="button" class="prominent" disabled={working} onClick={() => { setAttempt(undefined); void start(); }}>{words.startAgain}</button>
  ) : needsSourceKey(attempt) ? (
    <button type="button" class="prominent" disabled={working || !accessKeyID.trim() || !secretAccessKey} onClick={giveKey}>
      {working ? <><span class="spinner" aria-hidden="true" /> Giving…</> : words.giveKey}
    </button>
  ) : (
    <button type="button" class="prominent" disabled={working || !roleArn.trim()} onClick={check}>
      {checking ? <><span class="spinner" aria-hidden="true" /> Checking…</> : attempt.checks?.length ? words.checkAgain : words.check}
    </button>
  );

  return (
    <>
      <div class="provider-head">
        <Icon name="server" class="provider-icon" />
        <div class="grow">
          <p class="strong">{reconnecting?.name ?? words.title}</p>
          <p class="small quiet">{words.intro}</p>
          <p class="small quiet">Step 1 of 3 · {words.steps[0]}</p>
        </div>
        <a class="small" href={choiceDocs("aws")} target="_blank" rel="noopener noreferrer">{words.howItWorks}</a>
      </div>
      <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (!attempt && !working && accountID(account) && !noCarrier) void start(); }}>
        {!reconnecting && <fieldset>{keeper}</fieldset>}
        <fieldset>
          <label>{words.account}
            <input type="text" inputMode="numeric" value={account} placeholder={words.accountPrompt} disabled={locked} autocomplete="off"
              spellcheck={false} aria-describedby="aws-account-help" onInput={(e) => setAccount((e.target as HTMLInputElement).value)} />
          </label>
          <small class="quiet field-help" id="aws-account-help">{words.accountHelp}</small>
          <label>{words.region}
            {regions.length ? (
              <select value={region} disabled={locked} onChange={(e) => setRegion((e.target as HTMLSelectElement).value)}>
                {regions.map((r) => <option key={r} value={r}>{r}</option>)}
              </select>
            ) : (
              <input type="text" value={region} disabled={locked} autocomplete="off" spellcheck={false}
                onInput={(e) => setRegion((e.target as HTMLInputElement).value)} />
            )}
          </label>
          <span class="aws-tag">
            <label>{words.tagKey}
              <input type="text" value={tagKey} disabled={locked} autocomplete="off" spellcheck={false} aria-describedby="aws-tag-help"
                onInput={(e) => setTagKey((e.target as HTMLInputElement).value)} />
            </label>
            <span class="quiet" aria-hidden="true">=</span>
            <label>{words.tagValue}
              <input type="text" value={tagValue} placeholder={words.tagValuePrompt} disabled={locked} autocomplete="off" spellcheck={false}
                onInput={(e) => setTagValue((e.target as HTMLInputElement).value)} />
            </label>
          </span>
          <small class="quiet field-help" id="aws-tag-help">{words.tagHelp}</small>
          <label>{words.sshUser}
            <input type="text" value={sshUser} disabled={locked} autocomplete="off" spellcheck={false}
              onInput={(e) => setSSHUser((e.target as HTMLInputElement).value)} />
          </label>
        </fieldset>
        <button type="submit" hidden />
      </form>
      {attempt && (
        <div class="do-step" role="status" aria-live="polite">
          {needsSourceKey(attempt) ? userKey(attempt) : handoff(attempt)}
        </div>
      )}
      {attempt && (checking || !!attempt.checks?.length || !!attempt.reason) && checks(attempt)}
      {!attempt && !reconnecting && manual && (
        <details class="do-token">
          <summary>{words.manualInstead}</summary>
          <p class="small">{words.manualLead}</p>
          <p class="do-connect"><button type="button" onClick={manual}>{words.useAccessKey}</button></p>
        </details>
      )}
      {failure && <p class="small failure" role="alert">{failure}</p>}
      <div class="sheet-actions">
        {back && !attempt && <button type="button" class="leading" disabled={working} onClick={back}>Back</button>}
        {attempt && <button type="button" class="leading link" disabled={working} onClick={() => void change()}>{words.change}</button>}
        <button type="button" onClick={cancel}>Cancel</button>
        {primary}
      </div>
    </>
  );
}
