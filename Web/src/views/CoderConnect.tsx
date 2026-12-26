// The guided Coder set-up's Connect (#7805; W2, W2b–W2f of #7791), as the window's CoderConnect.swift
// (#7801): the deployment, the machine that keeps the connection, then the ways in that its
// discovery found: Sign In with Coder (OAuth on the carrier, #9829), a scoped token made with the
// Coder CLI, a session token (its rights said first), or the Coder CLI on the carrier. This page
// never keeps a credential: a token goes once to the carrier (providers/stage) and the OAuth code
// goes to it (providers/oauthFinish), from the shared hand-back page, as DigitalOcean's does.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { MachineRef, ProviderDiscovered, ProviderID, ProviderOAuthStarted, ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import type { OAuthRefusal } from "../model/providers";
import { carrierChoices, carrierStart, choiceDocs } from "../model/machineProviders";
import {
  adminSteps, checkedLine, coderPreset, coderProviderName, coderRefusal, coderWords as words, createScopes, method, operateScopes,
  tokenCommand, type CoderFix,
} from "../model/coderSetup";
import { doCallback } from "../model/digitalOceanConnect";
import { oauthCallbackOrigin } from "../model/connectorSetup";
import { oauthChannel } from "../oauthHandBack";
import { Icon } from "./Icon";

const signInWindow = "agents-coder";

type Check = { kind: "none" } | { kind: "checking" } | { kind: "checked"; found: ProviderDiscovered } | { kind: "failed"; words: string };
type SignIn =
  | { kind: "ready" }
  | { kind: "starting" }
  | { kind: "waiting"; started: ProviderOAuthStarted }
  | { kind: "finishing" }
  | { kind: "refused"; text: string; fix: CoderFix };
type Manual = "token" | "session" | "cli";

function copy(text: string): void { void navigator.clipboard?.writeText(text).catch(() => undefined); }

function CodeLine({ command }: { command: string }) {
  return (
    <p class="coder-code">
      <code class="grow">{command}</code>
      <button type="button" onClick={() => copy(command)}>{words.copy}</button>
    </p>
  );
}

export function CoderConnect({ store, reconnecting, back, cancel, done }: {
  store: Store; reconnecting?: ProviderSummary | undefined; back?: (() => void) | undefined; cancel: () => void; done: (id: string | undefined) => void;
}) {
  const mac = store.hosts.value.find((h) => store.isMac(h.id))?.id;
  const carriers = carrierChoices(store.hosts.value, store.person.value?.id, mac);
  const [carrier, setCarrier] = useState(carrierStart(reconnecting, carriers));
  const [deployment, setDeployment] = useState(reconnecting?.coder?.deployment ?? "");
  const [check, setCheck] = useState<Check>({ kind: "none" });
  const [signIn, setSignIn] = useState<SignIn>({ kind: "ready" });
  const [manual, setManual] = useState<Manual>();
  const [create, setCreate] = useState(reconnecting?.coder?.capabilities?.includes("create") ?? false);
  const [usesApp, setUsesApp] = useState(false);
  const [clientID, setClientID] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [token, setToken] = useState("");
  const [understood, setUnderstood] = useState(false);
  const stopListening = useRef<(() => void) | undefined>(undefined);
  // Each discover's number: an answer to an older one is dropped.
  const asked = useRef(0);
  useEffect(() => () => stopListening.current?.(), []);
  useEffect(() => { if (reconnecting?.coder) void discover(create); }, []);

  const machine = (reconnecting?.machine ?? carrier) as MachineRef | undefined;
  const carrierName = store.hosts.value.find((h) => h.id === machine)?.name ?? reconnecting?.machineName ?? "this machine";
  const typed = deployment.trim();
  const busy = check.kind === "checking" || signIn.kind === "starting" || signIn.kind === "finishing";
  const waiting = signIn.kind === "waiting";
  const noCarrier = !machine;

  const discover = async (makeToo = create) => {
    if (!typed && !reconnecting?.coder) return;
    stopListening.current?.();
    const n = ++asked.current;
    setCheck({ kind: "checking" });
    setSignIn({ kind: "ready" });
    const request: Parameters<Store["providers"]["coderDiscover"]>[0] = { preset: coderPreset, deployment: typed || reconnecting!.coder!.deployment };
    if (makeToo) request.create = true;
    if (machine) request.machine = machine;
    const answer = await store.providers.coderDiscover(request);
    if (n !== asked.current) return;
    if ("refused" in answer) setCheck({ kind: "failed", words: answer.refused });
    else setCheck({ kind: "checked", found: answer });
  };

  const refuse = (r: OAuthRefusal) => {
    const said = coderRefusal(r.reason, r.refused, typed);
    setSignIn({ kind: "refused", text: said.text, fix: said.fix });
  };

  const connect = async () => {
    stopListening.current?.();
    // Opened in the click, so the browser lets it; its address comes once the machine answers.
    const popup = window.open("about:blank", signInWindow);
    setSignIn({ kind: "starting" });
    const app = usesApp && !!clientID.trim();
    const request: Parameters<Store["providers"]["oauthStart"]>[0] = { preset: coderPreset, deployment: typed, origin: location.origin };
    if (machine) request.machine = machine;
    if (reconnecting) request.id = reconnecting.id;
    if (app) request.clientId = clientID.trim();
    if (app && clientSecret.trim()) request.clientSecret = clientSecret.trim();
    if (create) request.create = true;
    const started = await store.providers.oauthStart(request);
    setClientSecret("");
    if ("refused" in started) {
      popup?.close();
      refuse(started);
      return;
    }
    let over = false;
    const listen = (event: MessageEvent) => {
      const answer = doCallback(event, started.state);
      if (!answer || over) return;
      over = true;
      stopListening.current?.();
      setSignIn({ kind: "finishing" });
      void store.providers.oauthFinish(answer).then((ended) => {
        if ("refused" in ended) refuse(ended);
        else done(ended.id);
      });
    };
    window.addEventListener("message", listen);
    // A page that cuts the window off from this one (Cross-Origin-Opener-Policy) leaves the
    // hand-back page to send the answer to this origin's address, and that tab gives it here.
    const channel = typeof BroadcastChannel === "undefined" ? undefined : new BroadcastChannel(oauthChannel);
    if (channel) channel.onmessage = (event) => listen({ origin: oauthCallbackOrigin, data: event.data } as MessageEvent);
    stopListening.current = () => {
      window.removeEventListener("message", listen);
      channel?.close();
      stopListening.current = undefined;
    };
    setSignIn({ kind: "waiting", started });
    if (popup && !popup.closed) popup.location.href = started.url;
    else open(started);
  };

  /** Open Coder Again: the same consent page; the sign-in it started still waits. */
  const open = (started: ProviderOAuthStarted) => {
    if (!window.open(started.url, signInWindow)) setSignIn({ kind: "refused", text: words.popupBlocked, fix: "signIn" });
  };

  /** A scoped token, a session token or the carrier's own Coder CLI: providers/stage, then add. */
  const stage = async (way: Manual) => {
    stopListening.current?.();
    setSignIn({ kind: "finishing" });
    const secret = way === "cli" ? undefined : token.trim();
    setToken("");
    const request: Parameters<Store["providers"]["coderConnect"]>[0] = { preset: coderPreset, deployment: typed, method: way };
    if (secret) request.token = secret;
    if (create) request.create = true;
    if (machine) request.machine = machine;
    if (reconnecting) request.id = reconnecting.id as ProviderID;
    const answer = await store.providers.coderConnect(request, reconnecting?.name ?? coderProviderName(typed));
    if ("refused" in answer) refuse(answer);
    else done(answer.id);
  };

  const signInButton = (
    <p class="do-connect">
      <button type="button" class="prominent" disabled={busy || noCarrier} title={noCarrier ? words.noMachine : undefined}
        onClick={() => void connect()}>{words.signIn}</button>
    </p>
  );

  const appFields = (
    <details class="coder-app" open={usesApp} onToggle={(e) => setUsesApp((e.currentTarget as HTMLDetailsElement).open)}>
      <summary>{words.oauthApp}</summary>
      <label>{words.clientID}
        <input type="text" value={clientID} autocomplete="off" spellcheck={false} onInput={(e) => setClientID((e.target as HTMLInputElement).value)} />
      </label>
      <label>{words.clientSecret}
        <input type="password" value={clientSecret} autocomplete="new-password" onInput={(e) => setClientSecret((e.target as HTMLInputElement).value)} />
      </label>
      <small class="quiet field-help">{words.clientHelp}</small>
    </details>
  );

  const signInPart = (found: ProviderDiscovered) => {
    const oauth = method(found, "oauth");
    const toggle = (
      <label class="toggle">
        <input type="checkbox" checked={create} disabled={busy || waiting}
          onChange={(e) => { const on = (e.target as HTMLInputElement).checked; setCreate(on); void discover(on); }} />
        {words.makeToo}
      </label>
    );
    if (!oauth?.available) {
      const steps = adminSteps(oauth, found.deployment);
      return (
        <>
          {toggle}
          <p class="sheet-note attention">{words.adminTitle(found.deployment)}</p>
          <p class="small">{words.adminIntro}</p>
          <pre class="small quiet coder-steps">{steps}</pre>
          {oauth?.reason && <p class="small quiet">{oauth.reason}</p>}
          <p class="do-connect">
            <button type="button" onClick={() => copy(steps)}>{words.copySteps}</button>
            <button type="button" onClick={() => void discover()}>{words.checkAgain}</button>
            {oauth?.page && <a class="small" href={oauth.page} target="_blank" rel="noopener noreferrer">{words.oauthApps}</a>}
          </p>
          <p class="small quiet">{words.adminAfter}</p>
        </>
      );
    }
    switch (signIn.kind) {
      case "ready": case "starting":
        return <>{toggle}{signInButton}<p class="small quiet">{create ? words.consentCreate : words.consent}</p>{appFields}</>;
      case "waiting":
        return (
          <>
            <p><span class="spinner" aria-hidden="true" /> {words.waiting(found.deployment)}</p>
            <p class="small quiet">{words.waitingHelp}</p>
            {oauth.scopes && <p class="small quiet">{words.asksFor(oauth.scopes)}</p>}
            <p class="small quiet">{words.keeps}: {signIn.started.machineName ?? carrierName}</p>
            <p class="do-connect">
              <button type="button" onClick={() => open(signIn.started)}>{words.openAgain}</button>
              <button type="button" onClick={() => { stopListening.current?.(); setSignIn({ kind: "ready" }); }}>Cancel</button>
            </p>
          </>
        );
      case "finishing":
        return <p><span class="spinner" aria-hidden="true" /> {words.waiting(found.deployment)}</p>;
      case "refused":
        return (
          <>
            {!manual && <p class="failure">⚠ {signIn.text}</p>}
            {signIn.fix === "signIn" && <>{signInButton}{appFields}</>}
            {signIn.fix === "checkAgain" && <p class="do-connect"><button type="button" onClick={() => void discover()}>{words.checkAgain}</button></p>}
            {signIn.fix === "token" && <p class="do-connect"><button type="button" onClick={() => setManual("token")}>{words.useToken}</button></p>}
          </>
        );
    }
  };

  const disclosure = (title: string, way: Manual, body: ComponentChildren) => (
    <details class="do-token" open={manual === way}
      onToggle={(e) => { const isOpen = (e.currentTarget as HTMLDetailsElement).open; setManual(isOpen ? way : manual === way ? undefined : manual); }}>
      <summary>{title}</summary>
      {body}
    </details>
  );

  const manualPart = (found: ProviderDiscovered) => {
    const tokenWay = method(found, "token");
    const sessionPage = method(found, "session")?.page;
    return (
      <>
        {disclosure(words.tokenInstead, "token", (
          <>
            <p class="small">{words.tokenLead}</p>
            <p class="small"><code>{(tokenWay?.scopes ?? (create ? createScopes : operateScopes)).join(" · ")}</code></p>
            {tokenWay?.available === false && tokenWay.reason && <p class="small attention">{tokenWay.reason}</p>}
            <p class="small quiet">{words.tokenRun}</p>
            <CodeLine command={tokenCommand(tokenWay, found.deployment, create)} />
            <label>{words.tokenField}
              <input type="password" value={token} disabled={busy} placeholder={words.required} autocomplete="new-password"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <small class="quiet field-help">{words.tokenHelp(carrierName)}</small>
            <p class="do-connect">
              <button type="button" class="prominent" disabled={busy || !token.trim() || noCarrier} onClick={() => void stage("token")}>{words.connectWithToken}</button>
            </p>
          </>
        ))}
        {disclosure(words.sessionInstead, "session", (
          <>
            <p class="sheet-note attention">{words.sessionWarning(found.deployment)}</p>
            <label>{words.sessionField}
              <input type="password" value={token} disabled={busy} placeholder={words.required} autocomplete="new-password"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <small class="quiet field-help">{words.sessionHelp}</small>
            {sessionPage && <p class="small"><a href={sessionPage} target="_blank" rel="noopener noreferrer">{words.tokensInCoder}</a></p>}
            <label class="toggle">
              <input type="checkbox" checked={understood} onChange={(e) => setUnderstood((e.target as HTMLInputElement).checked)} />
              {words.sessionUnderstood}
            </label>
            <p class="do-connect">
              <button type="button" class="prominent" disabled={busy || !token.trim() || !understood || noCarrier}
                onClick={() => void stage("session")}>{words.connectWithSession}</button>
            </p>
          </>
        ))}
        {(!reconnecting || reconnecting.coder?.method === "cli") && disclosure(words.cliInstead, "cli", (
          <>
            <p class="small">{words.cliLead(carrierName)}</p>
            <p class="small quiet">{words.cliRun(carrierName)}</p>
            <CodeLine command={words.cliCommand(found.deployment)} />
            <p class="do-connect">
              <button type="button" class="prominent" disabled={busy || noCarrier} onClick={() => void stage("cli")}>{words.useCLI}</button>
            </p>
          </>
        ))}
        {manual && signIn.kind === "refused" && <p class="small failure">{signIn.text}</p>}
      </>
    );
  };

  const keeper = carriers.length === 0 ? <p class="small">{words.noMachine}</p>
    : carriers.length === 1 ? (
      <p class="small">{words.keeps}: <span class="strong">{carriers[0]!.name}</span><br /><span class="quiet">{words.keepsHelp}</span></p>
    ) : (
      <label>{words.keeps}
        <select value={carrier ?? ""} disabled={busy || waiting} aria-describedby="coder-keeps-help"
          onChange={(e) => { setCarrier((e.target as HTMLSelectElement).value); setCheck({ kind: "none" }); }}>
          {carriers.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
        </select>
        <small class="quiet field-help" id="coder-keeps-help">{words.keepsHelp}</small>
      </label>
    );

  return (
    <>
      <div class="provider-head">
        <Icon name="square-terminal" class="provider-icon" />
        <div class="grow">
          <p class="strong">{reconnecting?.name ?? words.title}</p>
          <p class="small quiet">{words.intro}</p>
          <p class="small quiet">Step 1 of 3 · {words.steps[0]}</p>
        </div>
        <a class="small" href={choiceDocs("coder")} target="_blank" rel="noopener noreferrer">{words.howItWorks}</a>
      </div>
      <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (!busy && typed && !noCarrier) void discover(); }}>
        <label>{words.deployment}
          <input type="url" value={deployment} placeholder={words.deploymentPrompt} disabled={!!reconnecting || busy} autocomplete="off"
            autocapitalize="off" spellcheck={false} aria-describedby="coder-deployment-line"
            onInput={(e) => { setDeployment((e.target as HTMLInputElement).value); if (check.kind !== "checking") setCheck({ kind: "none" }); }} />
        </label>
        <small class="quiet field-help" id="coder-deployment-line" role="status" aria-live="polite">
          {check.kind === "checking" && <><span class="spinner" aria-hidden="true" /> {words.checking(carrierName, typed)}</>}
          {check.kind === "checked" && checkedLine(check.found)}
          {check.kind === "failed" && <span class="failure">{check.words}</span>}
        </small>
        {!reconnecting && <fieldset>{keeper}</fieldset>}
        <button type="submit" hidden />
      </form>
      {check.kind === "checked" && (
        <>
          <div class="do-step" role="status" aria-live="polite">{signInPart(check.found)}</div>
          {manualPart(check.found)}
        </>
      )}
      <div class="sheet-actions">
        {back && <button type="button" class="leading" disabled={busy} onClick={() => { stopListening.current?.(); back(); }}>{words.back}</button>}
        <button type="button" onClick={() => { stopListening.current?.(); cancel(); }}>Cancel</button>
        {check.kind !== "checked" && (
          <button type="button" class="prominent" disabled={busy || !typed || noCarrier} onClick={() => void discover()}>
            {check.kind === "checking" ? <><span class="spinner" aria-hidden="true" /> Checking…</> : check.kind === "none" ? words.check : words.checkAgain}
          </button>
        )}
      </div>
    </>
  );
}
