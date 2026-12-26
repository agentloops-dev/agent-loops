// The guided Google Compute Engine set-up's Connect on the web (#7803; W-G1 of
// specs/7796-gce-guided-setup), as the window's GoogleConnect.swift (#7800): the machine that
// keeps the connection first, because it decides whether its own identity is a way (attached);
// then the project and the zone; then one way: that machine's identity, Google sign-in (with the
// unverified-app warning), or under Use another way a credential configuration file or a service
// account key. This page never keeps a credential: a key or a file goes once to the carrier
// (providers/add), and the OAuth code goes to it (providers/oauthFinish) from the shared hand-back
// page, as DigitalOcean's and Coder's do.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { MachineRef, ProviderAdd, ProviderDiscovered, ProviderID, ProviderOAuthStarted, ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import type { OAuthRefusal } from "../model/providers";
import { carrierChoices, carrierStart, choiceDocs } from "../model/machineProviders";
import {
  attachedLine, configFile, configSecret, defaultZone, firstWay, found, googleCommands, googlePreset, googleProviderName, googleRefusal,
  googleWords as words, keyFile, keySecret, projectID, wayOf, wayTitles, ways as waysOf, zoneName, type GoogleWay,
} from "../model/googleSetup";
import { doCallback } from "../model/digitalOceanConnect";
import { oauthCallbackOrigin } from "../model/connectorSetup";
import { oauthChannel } from "../oauthHandBack";
import { Icon } from "./Icon";

const signInWindow = "agents-google";

export function GoogleConnect({ store, reconnecting, back, cancel, done }: {
  store: Store; reconnecting?: ProviderSummary | undefined; back?: (() => void) | undefined; cancel: () => void; done: (id: string | undefined) => void;
}) {
  const mac = store.hosts.value.find((h) => store.isMac(h.id))?.id;
  const carriers = carrierChoices(store.hosts.value, store.person.value?.id, mac);
  const own = wayOf(reconnecting?.credential?.method);
  const [carrier, setCarrier] = useState(carrierStart(reconnecting, carriers));
  const [discovered, setDiscovered] = useState<ProviderDiscovered>();
  const [discovering, setDiscovering] = useState(false);
  const [way, setWay] = useState<GoogleWay>(own ?? "oauth");
  const [otherWays, setOtherWays] = useState(false);
  const [project, setProject] = useState("");
  const [zone, setZone] = useState(defaultZone);
  /** The chosen file's text and what it names; the page drops it once it is sent. */
  const [file, setFile] = useState<{ text: string; account: string }>();
  const [working, setWorking] = useState(false);
  const [waiting, setWaiting] = useState<ProviderOAuthStarted>();
  const [failure, setFailure] = useState<string>();
  /** The provider of that project on that carrier (spec §6): Use It opens it. */
  const [existing, setExisting] = useState<string>();
  const stopListening = useRef<(() => void) | undefined>(undefined);
  const picker = useRef<HTMLInputElement>(null);
  // Each discover's number: an answer to an older one is dropped.
  const asked = useRef(0);
  useEffect(() => () => stopListening.current?.(), []);

  const machine = (reconnecting?.machine ?? carrier) as MachineRef | undefined;
  const noCarrier = !machine;

  /** The carrier says whether it is a Compute Engine VM with an identity (spec §2). */
  useEffect(() => {
    if (!machine) return;
    const n = ++asked.current;
    setDiscovering(true);
    void store.providers.googleDiscover(machine).then((answer) => {
      if (n !== asked.current) return;
      setDiscovering(false);
      // An older carrier: no attached way; sign-in, the file and the key are refused there in words.
      if ("refused" in answer) return setDiscovered(undefined);
      setDiscovered(answer);
      if (!reconnecting) {
        setWay(firstWay(answer));
        const suggested = found(answer, "attached")?.project;
        if (suggested) setProject((now) => now || suggested);
      }
    });
  }, [machine]);

  /** Reconnect offers the provider's own way only, since its commands stay. */
  const offered = own ? [own] : waysOf(discovered);
  const attached = found(discovered, "attached");

  const ready = (() => {
    if (working || noCarrier) return false;
    if (!reconnecting && (!projectID(project) || !zoneName(zone))) return false;
    switch (way) {
      case "federation": case "serviceAccountKey": return !!file;
      case "attached": return attached?.available === true;
      default: return true;
    }
  })();

  const choose = (each: GoogleWay) => {
    if (each === way) return;
    setWay(each);
    setFile(undefined);
    setFailure(undefined);
    setExisting(undefined);
    if (each === "federation" || each === "serviceAccountKey") setOtherWays(true);
  };

  /** A key or a credential configuration file, read once: only its account shows. */
  const read = async (chosen: File | undefined) => {
    if (picker.current) picker.current.value = "";
    if (!chosen) return;
    const text = await chosen.text().catch(() => "");
    if (way === "serviceAccountKey") {
      const key = keyFile(text);
      if (!key) return setFailure(words.notKey);
      setFile({ text, account: key.account });
      if (key.project) setProject((now) => now || key.project!);
    } else {
      const audience = configFile(text);
      if (!audience) return setFailure(words.notConfig);
      setFile({ text, account: audience });
    }
    setFailure(undefined);
  };

  const refuse = (r: OAuthRefusal) => {
    setFailure(googleRefusal(r.reason, r.refused));
    if (r.reason !== "exists") return;
    const id = projectID(project);
    const same = (store.providers.list.peek() ?? []).filter((p) => p.preset === googlePreset && p.machine === machine);
    setExisting((same.find((p) => id && p.name === googleProviderName(id)) ?? same[0])?.id);
  };

  const stop = () => {
    stopListening.current?.();
    setWaiting(undefined);
  };

  const connect = async () => {
    setFailure(undefined);
    setExisting(undefined);
    if (way === "oauth") return signIn();
    setWorking(true);
    const id = projectID(project) ?? "";
    const secrets = file ? { [way === "serviceAccountKey" ? keySecret : configSecret]: file.text } : undefined;
    // Reconnect keeps the provider's own commands: only the way's secret changes.
    const request: ProviderAdd = reconnecting
      ? { id: reconnecting.id, name: reconnecting.name, kind: "commands", ...(secrets ? { secrets } : {}) }
      : { name: googleProviderName(id), kind: "commands", commands: googleCommands(id, zoneName(zone) ?? zone, way),
          ...(machine ? { machine } : {}), ...(secrets ? { secrets } : {}) };
    setFile(undefined);
    const saved = await store.providers.googleSave(request);
    setWorking(false);
    if ("refused" in saved) refuse(saved);
    else done(saved.id);
  };

  /** Connect Google… (as DigitalOcean's and Coder's, #6074): the consent page in a new window, the code to the carrier. */
  const signIn = async () => {
    stop();
    // Opened in the click, so the browser lets it; its address comes once the machine answers.
    const popup = window.open("about:blank", signInWindow);
    setWorking(true);
    const id = projectID(project) ?? "";
    const request: Parameters<Store["providers"]["oauthStart"]>[0] = { preset: googlePreset, origin: location.origin };
    if (machine) request.machine = machine;
    if (reconnecting) request.id = reconnecting.id as ProviderID;
    else request.commands = googleCommands(id, zoneName(zone) ?? zone, "oauth");
    const started = await store.providers.oauthStart(request);
    if ("refused" in started) {
      popup?.close();
      setWorking(false);
      return refuse(started);
    }
    let over = false;
    const listen = (event: MessageEvent) => {
      const answer = doCallback(event, started.state);
      if (!answer || over) return;
      over = true;
      stop();
      const finish = reconnecting || !projectID(project) ? answer : { ...answer, name: googleProviderName(projectID(project)!) };
      void store.providers.oauthFinish(finish).then((ended) => {
        setWorking(false);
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
    setWaiting(started);
    if (popup && !popup.closed) popup.location.href = started.url;
    else open(started);
  };

  /** Open the Page Again: the same consent page; the sign-in it started still waits. */
  const open = (started: ProviderOAuthStarted) => {
    if (!window.open(started.url, signInWindow)) {
      stop();
      setWorking(false);
      setFailure(words.popupBlocked);
    }
  };

  const keeper = carriers.length === 0 ? <p class="sheet-note attention">{words.noMachine}</p>
    : carriers.length === 1 ? (
      <p class="small">{words.keeps}: <span class="strong">{carriers[0]!.name}</span><br /><span class="quiet">{words.keepsHelp}</span></p>
    ) : (
      <label>{words.keeps}
        <select value={carrier ?? ""} disabled={working} aria-describedby="google-keeps-help" onChange={(e) => setCarrier((e.target as HTMLSelectElement).value)}>
          {carriers.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
        </select>
        <small class="quiet field-help" id="google-keeps-help">{words.keepsHelp}</small>
      </label>
    );

  const wayRow = (each: GoogleWay, detail: ComponentChildren, disabled = false) => (
    <li key={each}>
      <button type="button" role="radio" aria-checked={way === each} disabled={disabled || working}
        class={`provider-choice${way === each ? " on" : ""}`} onClick={() => choose(each)}>
        <Icon name={way === each ? "circle-dot" : "circle"} class="provider-icon" />
        <span class="grow"><span class="strong">{wayTitles[each]}</span>{detail}</span>
      </button>
    </li>
  );

  const fileLine = (line: string, each: GoogleWay) => (
    <>
      <span class="small quiet">{line}</span>
      {each === "serviceAccountKey" && <span class="small quiet">{words.keyRole}</span>}
    </>
  );

  const fileWays = (
    <>
      {offered.includes("federation") && wayRow("federation", fileLine(words.configLine, "federation"))}
      {offered.includes("serviceAccountKey") && wayRow("serviceAccountKey", fileLine(words.keyLine, "serviceAccountKey"))}
    </>
  );

  const filePicker = (way === "federation" || way === "serviceAccountKey") && (
    <p class="do-connect">
      <span class="small quiet grow">{file?.account ?? words.none}</span>
      <button type="button" disabled={working} onClick={() => picker.current?.click()}>
        {way === "serviceAccountKey" ? words.chooseKey : words.chooseConfig}
      </button>
      <input ref={picker} type="file" accept="application/json,.json" hidden aria-label={wayTitles[way]}
        onChange={(e) => void read((e.target as HTMLInputElement).files?.[0])} />
    </p>
  );

  return (
    <>
      <div class="provider-head">
        <Icon name="cpu" class="provider-icon" />
        <div class="grow">
          <p class="strong">{reconnecting?.name ?? words.title}</p>
          <p class="small quiet">{words.intro}</p>
          <p class="small quiet">Step 1 of 3 · {words.steps[0]}</p>
        </div>
        <a class="small" href={choiceDocs("compute")} target="_blank" rel="noopener noreferrer">{words.howItWorks}</a>
      </div>
      <form class="token-form" onSubmit={(e) => { e.preventDefault(); if (ready) void connect(); }}>
        {!reconnecting && (
          <fieldset>
            {keeper}
            <label>{words.project}
              <input type="text" value={project} placeholder={words.projectPrompt} disabled={working} autocomplete="off" spellcheck={false}
                aria-describedby="google-project-help" onInput={(e) => setProject((e.target as HTMLInputElement).value)} />
            </label>
            <small class="quiet field-help" id="google-project-help">{words.projectHelp}</small>
            <label>{words.zone}
              <input type="text" value={zone} disabled={working} autocomplete="off" spellcheck={false}
                aria-describedby="google-zone-help" onInput={(e) => setZone((e.target as HTMLInputElement).value)} />
            </label>
            <small class="quiet field-help" id="google-zone-help">{words.zoneHelp}</small>
          </fieldset>
        )}
        <button type="submit" hidden />
      </form>
      {discovering && <p class="small quiet"><span class="spinner" aria-hidden="true" /> {words.asking(discovered?.machineName)}</p>}
      <ul class="provider-choices" role="radiogroup" aria-label="Way to connect">
        {offered.includes("attached") && attached && wayRow("attached",
          <span class="small quiet">{attached.available ? attachedLine(attached, discovered?.machineName) : attached.reason ?? ""}</span>, !attached.available)}
        {offered.includes("oauth") && wayRow("oauth", <><span class="small quiet">{words.oauthLine}</span><span class="small quiet">{words.unverified}</span></>)}
        {reconnecting && fileWays}
      </ul>
      {!reconnecting && (
        <details class="do-token" open={otherWays} onToggle={(e) => setOtherWays((e.target as HTMLDetailsElement).open)}>
          <summary>{words.anotherWay}</summary>
          <ul class="provider-choices" role="radiogroup" aria-label={words.anotherWay}>{fileWays}</ul>
        </details>
      )}
      {filePicker}
      {waiting && (
        <div class="do-step" role="status" aria-live="polite">
          <p><span class="spinner" aria-hidden="true" /> {words.waiting}</p>
          <p class="small quiet">{words.waitingHelp}</p>
          <p class="do-connect"><button type="button" onClick={() => open(waiting)}>{words.openAgain}</button></p>
        </div>
      )}
      {failure && <p class="small failure" role="alert">{failure}</p>}
      {existing && <p class="do-connect"><button type="button" onClick={() => done(existing)}>{words.useIt}</button></p>}
      <div class="sheet-actions">
        {back && <button type="button" class="leading" disabled={working} onClick={() => { stop(); back(); }}>Back</button>}
        <button type="button" onClick={() => { stop(); cancel(); }}>Cancel</button>
        <button type="button" class="prominent" disabled={!ready} onClick={() => void connect()}>
          {working ? <><span class="spinner" aria-hidden="true" /> Connecting…</> : way === "oauth" ? wayTitles.oauth : words.connect}
        </button>
      </div>
    </>
  );
}
