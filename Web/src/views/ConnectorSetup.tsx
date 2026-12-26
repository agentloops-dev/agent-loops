// A folder's Connectors set-up (#1336, frames A, C, F and G), the one Connect sheet for GitHub
// (frame B) and Linear (#1343, frame H), and Connectors ▸ Connections (frame E), as the
// window's ConnectorSetupView, ConnectGitHubSheet and YourConnectionsView. The state is the host's, so all three clients
// show the same ticks. The page draws the Mac's grid; Where agents run says the machine the
// folder is on, and has Add a Machine… and Add Provider… in place (#2131).
import { Fragment } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type {
  Connection, ConnectionBotStart, ConnectionProvider, ConnectionSignIn, ConnectorSetup, ConnectorSetupReading, ConnectorSlot, ConnectorSlotKind, UUID,
} from "../protocol/generated";
import { folderPath } from "../model/hostedMCP";
import { Capability } from "../protocol/capabilities.generated";
import * as words from "../model/connectorSetup";
import {
  boardForge, boardsWith, boardsWithout, boardWords, projectSlotFrom, projectsNotRead, projectWords, setByProject, slotLine, slotsOwner,
} from "../model/projects";
import type {
  PlatformWebhookSetup, Project, ProjectBoard, ProjectConnector, ProjectConnectorEventSource, ProjectConnectorHealth,
} from "../protocol/generated";
import { addMachineWords, whereAgentsRun } from "../model/addMachine";
import { Modal } from "./Modal";
import { AddMachineDialog } from "./AddMachineDialog";
import { OwnerLockPins, ProjectConnectorGrants } from "./ConnectorTools";
import { ask } from "./MessageKinds";

function why(e: unknown): string {
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

export function postGitHubManifest(started: ConnectionBotStart, target: string) {
  // GitHub's manifest flow takes a form post, not an address.
  const form = document.createElement("form");
  form.method = "post";
  form.action = started.action;
  form.target = target;
  const field = document.createElement("input");
  field.type = "hidden";
  field.name = "manifest";
  field.value = started.manifest;
  form.appendChild(field);
  document.body.appendChild(form);
  form.submit();
  form.remove();
}

function openOut(address: string) {
  window.open(address, "_blank", "noopener");
}

/** The set-up at the top of a folder's Connectors page. */
export function ConnectorSetupSection({ store, host, folder, folderName, go }: {
  store: Store; host: string; folder: string; folderName: string;
  /** Opens a workflow of this folder. */
  go: (workflowID: string) => void;
}) {
  const [setup, setSetup] = useState<ConnectorSetup>();
  const [problem, setProblem] = useState<string>();
  const [reading, setReading] = useState(false);
  const [sourceRevision, setSourceRevision] = useState(0);
  const platformSection = useRef<HTMLElement>(null);
  const sourcesChanged = () => setSourceRevision((revision) => revision + 1);
  const [connecting, setConnecting] = useState<ConnectionProvider>();
  /** Whether the person's Linear connection is there, for the Tasks slot (#1682); unknown until read. */
  const [linearConnected, setLinearConnected] = useState<boolean>();
  /** The same for the Atlassian connection, for the Tasks slot's Jira (#3304). */
  const [jiraConnected, setJiraConnected] = useState<boolean>();
  /** The same for the email connection, for the Messaging slot's Email (#1787). */
  const [emailConnected, setEmailConnected] = useState<boolean>();
  const path = folderPath(folder);
  /** Add a Machine… or Add Provider…, in place (#2131). */
  const [adding, setAdding] = useState<"machine" | "provider">();
  useEffect(() => { if (store.providers.list.peek() === null) void store.providers.load(); }, []);
  // Where agents run (#2131): the machine the folder is on, and what else is yours.
  const hosts = store.hosts.value;
  const administerPlatform = !!setup?.project && !!store.person.value && store.person.value.role !== "member";
  const githubPlatform = administerPlatform && !!setup?.repository && (!setup.forge || setup.forge === "github")
    && store.has(host, Capability.connectorsGithubPlatform1) && store.planeHas(Capability.connectorsGithubPlatform1);
  const slackPlatform = administerPlatform
    && store.has(host, Capability.connectorsSlackPlatform1) && store.planeHas(Capability.connectorsSlackPlatform1);
  const whatsAppPlatform = administerPlatform
    && store.has(host, Capability.connectorsWhatsappPlatform1) && store.planeHas(Capability.connectorsWhatsappPlatform1);
  const showPlatform = githubPlatform || slackPlatform || whatsAppPlatform;
  useEffect(() => {
    if (showPlatform && new URLSearchParams(location.hash.split("?")[1]).get("platform") === "1") {
      platformSection.current?.scrollIntoView();
    }
  }, [showPlatform, host, folder]);
  const place = {
    title: whereAgentsRun.title(false, hosts.find((h) => h.id === host)?.name),
    line: whereAgentsRun.line(hosts.filter((h) => h.id !== host).map((h) => h.name),
      (store.providers.list.value ?? []).map((p) => p.name)),
  };

  const readLinear = async () => {
    try {
      const { connections } = await store.link.call("connections/list", {}, host);
      setLinearConnected(connections.some((c) => c.provider === "linear" && c.state === "connected"));
      setJiraConnected(connections.some((c) => c.provider === "atlassian" && c.state === "connected"));
      setEmailConnected(connections.some((c) => c.provider === "email" && c.state === "connected"));
    } catch {
      // Unknown: the slot says what it said before.
    }
  };

  const load = async (how: ConnectorSetupReading) => {
    setReading(true);
    try {
      setSetup(await store.link.call("connectors/setup", { folder: path, reading: how }, host));
      setProblem(undefined);
    } catch (e) {
      setProblem(why(e));
    } finally {
      setReading(false);
    }
  };
  const skip = async (slot: ConnectorSlotKind, skipped: boolean) => {
    try {
      setSetup(await store.link.call("connectors/setup/skip", { folder: path, slot, skipped }, host));
      setProblem(undefined);
    } catch (e) {
      setProblem(why(e));
    }
  };
  useEffect(() => {
    void load("cached");
    void readLinear();
    // Back from github.com (an install, a grant): read again.
    const back = () => {
      if (document.visibilityState === "visible") { void load("cached"); void readLinear(); sourcesChanged(); }
    };
    document.addEventListener("visibilitychange", back);
    return () => document.removeEventListener("visibilitychange", back);
  }, [host, path]);

  return (
    <div class="connector-setup">
      <p class="hint">{words.intro(folderName, setup?.repository, setup?.site)}</p>
      {problem && <p class="small failure">{problem}</p>}
      {setup && (
        <>
          <ConnectionCard setup={setup} connect={() => setConnecting(words.forgeOf(setup))} />
          <h2 class="setup-heading">{words.setUpHeading(setup)}</h2>
          <div class="slot-grid">
            {setup.slots.map((slot) => (
              <SlotCard key={slot.slot} slot={slot} setup={setup} folderName={folderName} reading={reading}
                tryAgain={() => void load("fresh")} skip={(s) => void skip(slot.slot, s)}
                linearConnected={linearConnected} connectLinear={() => setConnecting("linear")}
                jiraConnected={jiraConnected} connectJira={() => setConnecting("atlassian")}
                emailConnected={emailConnected} connectEmail={() => setConnecting("email")}
                place={place} admin={store.person.value?.role !== "member"} add={setAdding} hasMac={store.hasMac.value} />
            ))}
          </div>
          {setup.project && <ProjectSlots store={store} setup={setup} changed={() => void load("cached")} />}
          {setup.project && store.planeHas(Capability.projectsConnectors1) &&
            <ProjectPollingConnectors key={setup.project} store={store} project={setup.project}
              sourceRevision={sourceRevision} health={setup.projectConnectors ?? []} refresh={() => { sourcesChanged(); void load("cached"); }} />}
          {setup.project && store.planeHas(Capability.projectsConnectorActions1) &&
            <ProjectConnectorGrants key={setup.project} store={store} project={setup.project} host={host} sourceRevision={sourceRevision} />}
          {setup.project && store.has(host, Capability.hostLockPins1) && <OwnerLockPins key={`pins:${host}`} store={store} host={host} />}
          {setup.project && showPlatform && <section ref={platformSection} aria-labelledby="platform-connectors">
            <h2 id="platform-connectors" class="setup-heading">Platform connectors</h2>
            {githubPlatform && setup.repository && <ProjectGitHubSetup key={`${host}:${setup.project}`} store={store} host={host}
              project={setup.project} repository={setup.repository} changed={sourcesChanged} />}
            {slackPlatform && <ProjectSlackSetup key={`${host}:${setup.project}`} store={store} host={host}
              project={setup.project} changed={sourcesChanged} />}
            {whatsAppPlatform && <ProjectWhatsAppSetup key={`${host}:${setup.project}`} store={store} host={host}
              project={setup.project} changed={sourcesChanged} />}
          </section>}
          {(setup.connection || setup.events.state !== "off") && (
            <>
              <h2 class="setup-heading">Events</h2>
              <div class="setup-card">
                <p>
                  {words.eventsLead(setup.events, words.forgeOf(setup))}{" "}
                  {setup.events.state === "on" && <code title={setup.events.names.join(", ")}>{words.eventNouns(setup.events.names).join(" ")}</code>}
                </p>
                {setup.events.state === "on" && (
                  <p class="quiet small">
                    {words.workflowsLead(setup.events)}{" "}
                    {setup.events.workflows.map((w, i) => (
                      <span key={w.id}>
                        <button class="link" onClick={() => go(w.id)}>{w.name}</button>
                        {i < setup.events.workflows.length - 1 ? ", " : "."}
                      </span>
                    ))}
                  </p>
                )}
              </div>
            </>
          )}
        </>
      )}
      {!setup && !problem && <p class="quiet small">Reading…</p>}
      {connecting && (
        <ConnectDialog store={store} host={host} provider={connecting} folder={path}
          connected={() => void (connecting === "linear" || connecting === "atlassian" || connecting === "email" ? readLinear() : load("fresh"))}
          close={() => setConnecting(undefined)} />
      )}
      {adding && (
        <AddMachineDialog store={store} start={adding === "provider" ? { kind: "addProvider" } : { kind: "choose" }}
          close={() => setAdding(undefined)} />
      )}
    </div>
  );
}

const projectConnectorStatus = (health?: ProjectConnectorHealth) => {
  switch (health?.state) {
    case "ready": return "Ready on this machine";
    case "waiting": return "Approve on this machine in Needs You";
    case "denied": return "Declined on this machine";
    case "missingSecret": return `Missing secrets: ${health.missingSecrets?.join(", ") ?? ""}`;
    case "offline": return "Project connection unavailable";
    default: return "Waiting for this machine";
  }
};

function ProjectPollingConnectors({ store, project, sourceRevision, health, refresh }: {
  store: Store; project: string; sourceRevision: number; health: ProjectConnectorHealth[]; refresh: () => void;
}) {
  const [entries, setEntries] = useState<ProjectConnector[]>([]);
  const [eventSources, setEventSources] = useState<ProjectConnectorEventSource[]>([]);
  const [editing, setEditing] = useState<ProjectConnector>();
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const isChat = editing?.definition.kind === "googlechat";
  const isSentry = editing?.definition.kind === "sentry";
  const isBetterStack = editing?.definition.kind === "betterstack";
  const forge = editing ? projectEventForges.find((entry) => entry.kind === editing.definition.kind) : undefined;
  useEffect(() => {
    let active = true;
    void store.link.call("projects/connectors", { project }).then((answer) => {
      if (active) {
        setEntries(answer.connectors);
        setEventSources(answer.eventSources ?? []);
      }
    }, (error: unknown) => { if (active) setProblem(why(error)); });
    return () => { active = false; };
  }, [project, sourceRevision]);

  const save = async (entry: ProjectConnector, remove = false) => {
    setBusy(true);
    setProblem(undefined);
    try {
      const answer = await store.link.call("projects/setConnector", {
        project, name: entry.name.trim(), revision: entry.revision, ...(!remove && { definition: entry.definition }),
      });
      setEntries(answer.connectors);
      setEventSources(answer.eventSources ?? []);
      setEditing(undefined);
      refresh();
    } catch (error) {
      setProblem(why(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <h2 class="setup-heading">Project connectors</h2>
      <div class="setup-card">
        {entries.map((entry) => <div class="setup-row" key={entry.name}>
          <div class="grow"><p class="strong">{entry.definition.kind === "slack" ? "Slack" :
            entry.definition.kind === "whatsapp" ? "WhatsApp" : entry.name}</p>
            <p class="quiet small">{projectConnectorStatus(health.find((state) => state.name === entry.name))}</p>
            {entry.topicId && <p class="quiet small">Event topic <code>{entry.topicId}</code></p>}</div>
          {(!["slack", "whatsapp"].includes(entry.definition.kind)) &&
            <button onClick={() => setEditing(entry)} disabled={busy}>Edit…</button>}
        </div>)}
        <button onClick={() => setEditing({ name: "", revision: 0, definition: {
          kind: "email", endpoint: "", userSecret: "", passwordSecret: "",
        } })} disabled={busy}>Add Email…</button>
        <button onClick={() => setEditing({ name: "", revision: 0, definition: {
          kind: "googlechat", endpoint: "", userSecret: "", passwordSecret: "", subscription: "",
        } })} disabled={busy}>Add Google Chat…</button>
        <button onClick={() => setEditing({ name: "", revision: 0, definition: {
          kind: "sentry", endpoint: "", userSecret: "", passwordSecret: "",
        } })} disabled={busy}>Add Sentry…</button>
        <button onClick={() => setEditing({ name: "", revision: 0, definition: {
          kind: "betterstack", endpoint: "", userSecret: "", passwordSecret: "",
        } })} disabled={busy}>Add Better Stack…</button>
        <select aria-label="Add forge events" value="" disabled={busy} onChange={(event) => {
          const option = projectEventForges.find((entry) => entry.kind === event.currentTarget.value);
          if (option) setEditing({ name: "", revision: 0, definition: { kind: option.kind, endpoint: "", userSecret: "", passwordSecret: "" } });
        }}>
          <option value="" disabled>Add forge events</option>
          {projectEventForges.map((option) => <option key={option.kind} value={option.kind}>{option.label}…</option>)}
        </select>
        {problem && !editing && <p class="small failure" role="alert">{problem}</p>}
      </div>
      {eventSources.length > 0 && <>
        <h2 class="setup-heading">Event sources</h2>
        <div class="setup-card">
          {eventSources.map((source) => <div class="setup-row" key={source.topicId}>
            <div class="grow">
              <p class="strong">{eventSourceProvider(source.provider)} · {source.label}</p>
              <p class="quiet small">
                {source.level === "platform" ? "Platform" : "Project"} · {source.owner} · {eventSourceState(source.state)}
              </p>
              {source.machine && <p class="quiet small">{source.machine}</p>}
              <p class="quiet small"><code>{source.topicId}</code></p>
            </div>
          </div>)}
        </div>
      </>}
      {editing && <Modal label={isChat ? "Project Google Chat connector" : isSentry ? "Project Sentry events" :
        isBetterStack ? "Project Better Stack events" : forge ? `Project ${forge.label} events` : "Project email connector"}
        close={() => { if (!busy) setEditing(undefined); }}>
        <form class="sheet-body connect-sheet" onSubmit={(event) => { event.preventDefault(); void save(editing); }}>
          <label class="field">Name
            <input value={editing.name} disabled={busy || editing.revision > 0} required
              onInput={(e) => setEditing({ ...editing, name: e.currentTarget.value })} />
          </label>
          <label class="field">{isChat ? "Space" : isSentry ? "Organisation and project" : isBetterStack ? "Team and monitor ID" : forge ? "Scope" : "IMAP server"}
            <input value={editing.definition.endpoint} placeholder={isChat ? "spaces/…" : isSentry ? "organisation/project" :
              isBetterStack ? "team/123" : forge ? forge.scope : "imap.example.com"}
              disabled={busy} required
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, endpoint: e.currentTarget.value } })} />
          </label>
          <label class="field">{isChat ? "Credentials secret name" : isSentry || forge ? "Event token secret name" :
            isBetterStack ? "Uptime token secret name" : "User secret name"}
            <input value={editing.definition.userSecret} disabled={busy} required
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, userSecret: e.currentTarget.value.trim() } })} />
          </label>
          {isChat ? <label class="field">Dedicated Pub/Sub subscription
            <input value={editing.definition.subscription ?? ""} placeholder="projects/…/subscriptions/…" disabled={busy} required
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, subscription: e.currentTarget.value.trim() } })} />
          </label> : !isSentry && !isBetterStack && !forge && <label class="field">Password secret name
            <input value={editing.definition.passwordSecret} disabled={busy} required
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, passwordSecret: e.currentTarget.value.trim() } })} />
          </label>}
          {forge && "identity" in forge && <label class="field">Account email secret name (optional)
            <input value={editing.definition.identitySecret ?? ""} disabled={busy}
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, identitySecret: e.currentTarget.value.trim() } })} />
          </label>}
          {forge && "server" in forge && <label class="field">{forge.server === "required" ? "HTTPS server" : "HTTPS server (optional)"}
            <input value={editing.definition.server ?? ""} disabled={busy} required={forge.server === "required"}
              onInput={(e) => setEditing({ ...editing, definition: { ...editing.definition, server: e.currentTarget.value.trim() } })} />
          </label>}
          {problem && <p class="small failure" role="alert">{problem}</p>}
          <div class="sheet-actions">
            {editing.revision > 0 && <button class="destructive" type="button" disabled={busy}
              onClick={() => void save(editing, true)}>Remove</button>}
            <span class="grow" />
            <button type="button" disabled={busy} onClick={() => setEditing(undefined)}>Cancel</button>
            <button type="submit" class="prominent" disabled={busy}>Save</button>
          </div>
        </form>
      </Modal>}
    </>
  );
}

const projectEventForges = [
  { kind: "gitlab", label: "GitLab", scope: "owner/repository", server: "optional" },
  { kind: "forgejo", label: "Forgejo", scope: "owner/repository", server: "optional" },
  { kind: "bitbucket", label: "Bitbucket", scope: "workspace/repository", identity: true },
  { kind: "azuredevops", label: "Azure Repos and Pipelines", scope: "organisation/project/repository", server: "optional" },
  { kind: "azureboards", label: "Azure Boards", scope: "organisation/project", server: "optional" },
  { kind: "linear", label: "Linear", scope: "workspace/TEAM" },
  { kind: "jira", label: "Jira", scope: "PROJECT", server: "required", identity: true },
] as const;

function eventSourceProvider(provider: string): string {
  switch (provider) {
    case "github": return "GitHub";
    case "slack": return "Slack";
    case "whatsapp": return "WhatsApp";
    case "email": return "Email";
    case "googlechat": return "Google Chat";
    default: return provider;
  }
}

function eventSourceState(state: ProjectConnectorEventSource["state"]): string {
  switch (state) {
    case "available": return "Available";
    case "waitingForLeader": return "Waiting for a polling machine";
    default: return "Source unavailable";
  }
}

function ProjectSlackSetup({ store, host, project, changed }: { store: Store; host: string; project: string; changed: () => void }) {
  const [setup, setSetup] = useState<PlatformWebhookSetup>();
  const [channel, setChannel] = useState("");
  const [botTokenSecret, setBotTokenSecret] = useState("SLACK_BOT_TOKEN");
  const [signingSecret, setSigningSecret] = useState("SLACK_SIGNING_SECRET");
  const [topic, setTopic] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);

  const prepare = async () => {
    setBusy(true);
    setProblem(undefined);
    try { setSetup(await store.link.call("connections/slackPlatformPrepare", {}, host)); }
    catch (error) { setProblem(why(error)); }
    finally { setBusy(false); }
  };

  const verify = async (draft: PlatformWebhookSetup) => {
    setBusy(true);
    setProblem(undefined);
    try {
      const route = await store.link.call("connections/slackPlatformVerify", {
        projectId: project, hook: draft.hook, channel: channel.trim(), botTokenSecret: botTokenSecret.trim(),
        signingSecret: signingSecret.trim(),
      }, host);
      setTopic(route.topicId);
      changed();
    } catch (error) {
      setProblem(why(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <h2 class="setup-heading">Project Slack app</h2>
      <div class="setup-card">
        {!setup && <button onClick={() => void prepare()} disabled={busy}>Prepare Slack Webhook</button>}
        {setup && (topic ? <>
          <p>Set the Slack Events API request URL to <code>{setup.webhookUrl}</code>.</p>
          <p>Event topic <code>{topic}</code></p>
        </> : <>
          <label class="field">Slack channel or app inbox ID
            <input value={channel} disabled={busy} onInput={(e) => setChannel(e.currentTarget.value)} />
          </label>
          <label class="field">Bot token secret name
            <input value={botTokenSecret} disabled={busy} onInput={(e) => setBotTokenSecret(e.currentTarget.value)} />
          </label>
          <label class="field">Signing secret name
            <input value={signingSecret} disabled={busy} onInput={(e) => setSigningSecret(e.currentTarget.value)} />
          </label>
          <button onClick={() => void verify(setup)} disabled={busy || !channel.trim() || !signingSecret.trim() || !botTokenSecret.trim()}>
            Verify Slack Channel
          </button>
        </>)}
        {problem && <p class="small failure" role="alert">{problem}</p>}
      </div>
    </>
  );
}

function ProjectWhatsAppSetup({ store, host, project, changed }: { store: Store; host: string; project: string; changed: () => void }) {
  const [setup, setSetup] = useState<PlatformWebhookSetup>();
  const [fields, setFields] = useState({
    businessAccount: "", phoneNumber: "", accessTokenSecret: "WHATSAPP_TOKEN",
    appSecretName: "WHATSAPP_APP_SECRET", verifyTokenSecret: "WHATSAPP_VERIFY_TOKEN",
  });
  const labels: Record<keyof typeof fields, string> = {
    businessAccount: "Business account ID", phoneNumber: "Phone-number ID", accessTokenSecret: "Access token secret name",
    appSecretName: "App secret name", verifyTokenSecret: "Verification token secret name",
  };
  const [topic, setTopic] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);

  const prepare = async () => {
    setBusy(true);
    setProblem(undefined);
    try { setSetup(await store.link.call("connections/whatsAppPlatformPrepare", {}, host)); }
    catch (error) { setProblem(why(error)); }
    finally { setBusy(false); }
  };

  const verify = async (draft: PlatformWebhookSetup) => {
    setBusy(true);
    setProblem(undefined);
    try {
      const route = await store.link.call("connections/whatsAppPlatformVerify", {
        ...fields, projectId: project, hook: draft.hook,
      }, host);
      setTopic(route.topicId);
      changed();
    } catch (error) {
      setProblem(why(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <h2 class="setup-heading">Project WhatsApp inbox</h2>
      <div class="setup-card">
        {!setup && <button onClick={() => void prepare()} disabled={busy}>Prepare WhatsApp Webhook</button>}
        {setup && (topic ? <>
          <p>Use <code>{setup.webhookUrl}</code> as the Meta callback URL.</p>
          <p>Event topic <code>{topic}</code></p>
        </> : <>
          {(Object.keys(labels) as (keyof typeof fields)[]).map((field) => <label key={field} class="field">
            {labels[field]}
            <input value={fields[field]} disabled={busy}
              onInput={(e) => setFields({ ...fields, [field]: e.currentTarget.value.trim() })} />
          </label>)}
          <button onClick={() => void verify(setup)} disabled={busy || Object.values(fields).some((value) => !value)}>
            Verify WhatsApp Inbox
          </button>
        </>)}
        {problem && <p class="small failure" role="alert">{problem}</p>}
      </div>
    </>
  );
}

function ProjectGitHubSetup({ store, host, project, repository, changed }: {
  store: Store; host: string; project: string; repository: string; changed: () => void;
}) {
  const [organisation, setOrganisation] = useState(repository.split("/")[0] ?? "");
  const [install, setInstall] = useState<string>();
  const [topic, setTopic] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const stop = useRef<(() => void) | undefined>(undefined);
  useEffect(() => () => stop.current?.(), []);
  useEffect(() => {
    let current = true;
    void store.link.call("connections/githubPlatformStatus", { projectId: project, repository }, host).then((status) => {
      if (current) { setInstall(status.installUrl); setTopic(status.topicId); }
    }, (e: unknown) => { if (current) setProblem(why(e)); });
    return () => { current = false; };
  }, [host, project, repository]);

  const start = async () => {
    const target = "agentloops-project-github-app";
    const popup = window.open("about:blank", target);
    if (!popup) { setProblem("Allow pop-up windows to set up the GitHub App."); return; }
    setProblem(undefined);
    setBusy(true);
    try {
      const manifest = await store.link.call("connections/githubPlatformStart", {
        organisation: organisation.trim(), origin: location.origin,
      }, host);
      const listen = (event: MessageEvent) => {
        if (event.source !== popup) return;
        const callback = words.githubAppCallback(event, manifest.state);
        if (!callback) return;
        stop.current?.();
        setBusy(true);
        void store.link.call("connections/githubPlatformComplete", callback, host).then(
          (app) => setInstall(app.installUrl), (e: unknown) => setProblem(why(e)),
        ).finally(() => setBusy(false));
      };
      const closed = window.setInterval(() => {
        if (popup.closed) stop.current?.();
      }, 500);
      stop.current = () => {
        window.removeEventListener("message", listen);
        window.clearInterval(closed);
        stop.current = undefined;
        setBusy(false);
      };
      window.addEventListener("message", listen);
      postGitHubManifest(manifest, target);
    } catch (e) {
      popup.close();
      stop.current?.();
      setProblem(why(e));
      setBusy(false);
    }
  };

  const verify = async () => {
    setProblem(undefined);
    setBusy(true);
    try {
      const route = await store.link.call("connections/githubPlatformInstall", { projectId: project, repository }, host);
      setTopic(route.topicId);
      changed();
    } catch (e) {
      setProblem(why(e));
      setTopic(undefined);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <h2 class="setup-heading">Project GitHub App</h2>
      <div class="setup-card">
        <p>{repository}</p>
        {topic ? <p>Event topic <code>{topic}</code></p> : <>
          {!install && <label class="field">GitHub organisation
            <input value={organisation} onInput={(event) => setOrganisation(event.currentTarget.value)} disabled={busy} />
          </label>}
          <div class="setup-row">
            {install
              ? <button onClick={() => openOut(install)}>Install on GitHub</button>
              : <button onClick={() => void start()} disabled={busy || !organisation.trim()}>Create GitHub App…</button>}
            <button onClick={() => void verify()} disabled={busy}>Verify Repository</button>
          </div>
        </>}
        {busy && <p class="quiet small" role="status">Waiting for GitHub…</p>}
        {problem && <p class="small failure" role="alert">{problem}</p>}
      </div>
    </>
  );
}

function ConnectionCard({ setup, connect }: { setup: ConnectorSetup; connect: () => void }) {
  const c = setup.connection;
  // A newer host's forge (#3802): this page can't connect it, so it offers no Connect.
  if (words.unknownForgeOf(setup)) return <div class="setup-card connection"><p class="quiet small grow">{words.unknownForge(setup)}</p></div>;
  if (c && c.state === "connected") {
    return (
      <div class="setup-card connection">
        <span class="connector-mark soft" aria-hidden="true">{(c.login ?? "G").slice(0, 1).toUpperCase()}</span>
        <div class="grow">
          <p class="strong">{words.connected(c)}</p>
          <p class="quiet small">{words.connectedNote(setup)}</p>
          {setup.installed === false && setup.repository && (
            <p class="small attention">
              {words.notInstalled(setup.repository)}{" "}
              {setup.installURL && <button class="link" onClick={() => openOut(setup.installURL!)}>Install on github.com</button>}
            </p>
          )}
        </div>
        <a class="small" href="#/a/mcp">Manage in Connectors…</a>
      </div>
    );
  }
  const forge = words.forgeOf(setup);
  return (
    <div class="setup-card connection">
      <span class="connector-mark" aria-hidden="true">{words.letters(forge)}</span>
      <div class="grow">
        <p class="strong">{c?.state === "signInAgain" ? words.connectAgain(forge) : words.connectTitleFor(forge)}</p>
        <p class="quiet small">{words.connectNoteFor(forge)}</p>
      </div>
      <button class="prominent" onClick={connect}>{words.connectButtonFor(forge)}</button>
    </div>
  );
}

function SlotMark({ slot, reading }: { slot: ConnectorSlot; reading: boolean }) {
  const label = {
    read: "Read", failed: "Couldn't read", refused: "Refused", skipped: "Skipped", notRead: "Reading",
    notConnected: "Not connected", noRemote: words.noRemote,
  }[slot.state];
  const mark = slot.state === "read" ? "✓"
    : slot.state === "failed" || slot.state === "refused" ? "!"
    : slot.state === "notRead" && reading ? "…" : "";
  return <span class={`slot-mark ${slot.state}`} role="img" aria-label={label}>{mark}</span>;
}

function SlotCard({ slot, setup, folderName, reading, tryAgain, skip, linearConnected, connectLinear, jiraConnected, connectJira,
  emailConnected, connectEmail, place, admin, add, hasMac }: {
  slot: ConnectorSlot; setup: ConnectorSetup; folderName: string; reading: boolean;
  tryAgain: () => void; skip: (skipped: boolean) => void;
  /** Tasks only: whether Linear is connected, unknown until read (#1682). */
  linearConnected: boolean | undefined; connectLinear: () => void;
  /** Tasks only: whether the Atlassian connection is there, for Jira (#3304). */
  jiraConnected: boolean | undefined; connectJira: () => void;
  /** Messaging only: whether the email connection is there, for its connector (#1787). */
  emailConnected: boolean | undefined; connectEmail: () => void;
  /** Where agents run only (#2131): its machine and line, and Add a Machine… or Add Provider…. */
  place: { title: string; line: string }; admin: boolean; add: (what: "machine" | "provider") => void;
  /** Whether the person has a Mac (#3425): what only the Mac app adds is sent there, or said to be missing here. */
  hasMac: boolean;
}) {
  const [changing, setChanging] = useState(false);
  const workspace = slot.slot === "workspace";
  const fromProject = slot.fromProject === true;
  const talk = slot.slot === "messaging";
  const hasServers = (slot.servers ?? []).length > 0;
  const canChange = workspace || talk || (!fromProject && ["read", "refused", "failed"].includes(slot.state));
  const proof = slot.proof;
  const title = workspace ? place.title : words.title(slot);
  return (
    <div class={`setup-card slot ${changing ? "changing" : ""}`} aria-label={`${words.heading(slot.slot)}: ${title}`}>
      <p class="slot-head">
        <SlotMark slot={slot} reading={reading} />
        <span class="slot-kind">{words.heading(slot.slot)}</span>
        {canChange && !changing && <button class="link small" onClick={() => setChanging(true)}>Change…</button>}
      </p>
      <p class="strong">{title}</p>
      {talk && slot.state !== "skipped" && slot.messagingServers?.length ? (
        // Each messaging connector with its one real read and its events (#1787), in the place of the slot's one proof.
        slot.messagingServers.map((s) => <p key={s.name} class="quiet small">{words.messaging.serverLine(s)}</p>)
      ) : proof ? (
        <p class="quiet small">
          {words.proofLead(slot.slot)}:{" "}
          {proof.number != null && (proof.url
            ? <a href={proof.url} target="_blank" rel="noopener">#{proof.number}</a>
            : <>#{proof.number}</>)}{" "}
          {words.proofText(proof)}
        </p>
      ) : (
        <p class={`small ${["failed", "refused", "noRemote"].includes(slot.state) ? "attention" : "quiet"}`}>
          {workspace ? place.line : words.line(slot, folderName, setup.repository, false, words.forgeOf(setup))}
        </p>
      )}
      {!talk && (slot.docsServers?.length
        ? slot.docsServers.map((s) => <p key={s.name} class="quiet small">{words.docs.serverLine(s)}</p>)
        : words.docs.servers(slot.servers ?? []) && <p class="quiet small">{words.docs.servers(slot.servers ?? [])}</p>)}
      {fromProject && <p class="quiet small">{setByProject(setup.projectName ?? projectWords.title)}</p>}
      <p class="slot-actions small">
        {(slot.state === "notConnected" || slot.state === "noRemote") && slot.slot === "tasks" && (
          <>
            {linearConnected === false && <button class="link" onClick={connectLinear}>{words.connectLinear}</button>}
            {jiraConnected === false && <button class="link" onClick={connectJira}>{words.connectJira}</button>}
            <span class="quiet">{words.otherTrackers(linearConnected !== false, hasMac)}</span>
          </>
        )}
        {!fromProject && (slot.state === "notConnected" || slot.state === "noRemote") && <button class="link" onClick={() => skip(true)}>Skip</button>}
        {slot.state === "failed" && <button onClick={tryAgain}>Try Again</button>}
        {slot.state === "refused" && (
          <>
            {words.grantURL(setup) && <button onClick={() => openOut(words.grantURL(setup)!)}>{words.grantButton(setup)}</button>}
            <button onClick={tryAgain}>Try Again</button>
          </>
        )}
        {talk && slot.state === "skipped" && !hasServers && emailConnected === false && (
          <button class="link" onClick={connectEmail}>{words.connectEmail}</button>
        )}
        {!fromProject && slot.state === "skipped" && (!talk || hasServers) && <button class="link" onClick={() => skip(false)}>Set Up</button>}
      </p>
      {changing && workspace && (
        <div class="slot-change">
          <button title={whereAgentsRun.hereNote} onClick={() => setChanging(false)}>{place.title}</button>
          <button title={whereAgentsRun.addMachineNote} onClick={() => { add("machine"); setChanging(false); }}>{addMachineWords.menuItem}</button>
          {admin && (
            <button title={whereAgentsRun.addProviderNote} onClick={() => { add("provider"); setChanging(false); }}>{addMachineWords.addProvider}</button>
          )}
          {words.forgeOf(setup) === "github" && setup.repository && setup.connection?.state === "connected" && (
            <p class="quiet small">{words.codespacesElsewhere(hasMac)}</p>
          )}
          <button class="link" onClick={() => setChanging(false)}>Cancel</button>
          <p class="quiet small">{addMachineWords.providersYours}</p>
        </div>
      )}
      {changing && !workspace && (
        <div class="slot-change">
          {slot.slot === "docs" && <p class="strong">{words.docs.question}</p>}
          {talk && <p class="strong">{words.messaging.question}</p>}
          {(!talk || hasServers) && (
            <button onClick={() => { if (slot.state === "skipped") skip(false); setChanging(false); }}>{slot.choice}</button>
          )}
          {talk && emailConnected === false && (
            <button onClick={() => { connectEmail(); setChanging(false); }}>{words.connectEmail}</button>
          )}
          {slot.slot === "tasks" && linearConnected === false && (
            <button onClick={() => { connectLinear(); setChanging(false); }}>{words.connectLinear}</button>
          )}
          {slot.slot === "tasks" && jiraConnected === false && (
            <button title={words.jira.tasksNote(hasMac)} onClick={() => { connectJira(); setChanging(false); }}>{words.connectJira}</button>
          )}
          {(!talk || (hasServers && slot.state !== "skipped")) && (
            <button onClick={() => { skip(true); setChanging(false); }}>None (skip)</button>
          )}
          <button class="link" onClick={() => setChanging(false)}>Cancel</button>
          {slot.slot === "docs" && <p class="quiet small">{words.docs.addElsewhere(hasMac)}</p>}
          {talk && <p class="quiet small">{words.messaging.addElsewhere(hasMac)}</p>}
        </div>
      )}
    </div>
  );
}

/**
 * The folder's project's tools (#2669), as the window's ProjectSlotsCard: Tasks, Code review and
 * CI are the project's, and its owner or an admin makes a folder's own slot the project's, or
 * gives one back to each folder. The project's boards (#3282) follow, with a control plane that keeps them.
 */
function ProjectSlots({ store, setup, changed }: { store: Store; setup: ConnectorSetup; changed: () => void }) {
  const [project, setProject] = useState<Project>();
  const [problem, setProblem] = useState<string>();
  // Why the project could not be read (#2756): its rows wait on it, so say so.
  const [notRead, setNotRead] = useState<string>();
  const [asking, setAsking] = useState(false);
  const load = () => {
    void store.link.call("projects/list", {}).then((l) => {
      setProject(l.projects.find((p) => p.id === setup.project));
      setNotRead(undefined);
    }).catch((e) => {
      const said = projectsNotRead(e);
      setNotRead(said);
      if (said === undefined) setProject(undefined);
    });
  };
  useEffect(load, [setup.project]);
  const name = project?.name ?? setup.projectName ?? projectWords.title;
  const set = async (slot: ConnectorSlotKind, value: ReturnType<typeof projectSlotFrom>) => {
    if (!setup.project) return;
    setAsking(true);
    try {
      setProject(await store.link.call("projects/setSlot", { id: setup.project, slot, ...(value ? { value } : {}) }));
      setProblem(undefined);
      // The machine hears it from the control plane (machine/projects): give it a moment.
      setTimeout(changed, 400);
    } catch (e) {
      setProblem(why(e));
    } finally {
      setAsking(false);
    }
  };
  return (
    <>
      <div class="setup-card project-slots">
        <p class="quiet small">{slotsOwner(name)}</p>
        {project?.mayChange && setup.slots.filter((s) => words.isProjects(s.slot)).map((slot) => {
          const value = projectSlotFrom(setup, slot);
          return (
            <p key={slot.slot} class="small project-slot">
              <span class="slot-kind">{words.heading(slot.slot)}</span>{" "}
              <span>{slotLine(slot, name)}</span>{" "}
              {slot.fromProject
                ? <button class="link" disabled={asking} onClick={() => void set(slot.slot, undefined)}>{projectWords.useFolderOwn}</button>
                : value && <button class="link" disabled={asking} onClick={() => void set(slot.slot, value)}>{projectWords.useForProject}</button>}
            </p>
          );
        })}
        {notRead && (
          <p class="small failure">
            {notRead}{" "}
            <button class="link" onClick={load}>{projectWords.tryAgain}</button>
          </p>
        )}
        {problem && <p class="small failure">{problem}</p>}
      </div>
      {project && store.planeHas(Capability.projectsBoards1) && <ProjectBoards store={store} project={project} changed={setProject} />}
    </>
  );
}

/**
 * The boards in the project's Tasks slot (#3282), as the window's ProjectBoardsCard: each with
 * Remove, and Add a board, for the owner or an admin. Each change sends the whole list.
 */
function ProjectBoards({ store, project, changed }: { store: Store; project: Project; changed: (project: Project) => void }) {
  const [name, setName] = useState("");
  const [url, setURL] = useState("");
  const [problem, setProblem] = useState<string>();
  const [asking, setAsking] = useState(false);
  const boards = project.boards ?? [];
  const set = async (next: ProjectBoard[]) => {
    setAsking(true);
    try {
      changed(await store.link.call("projects/setBoards", { id: project.id, boards: next }));
      setProblem(undefined);
      return true;
    } catch (e) {
      setProblem(why(e));
      return false;
    } finally {
      setAsking(false);
    }
  };
  const adding = boardsWith(boards, name, url);
  const add = async (e: Event) => {
    e.preventDefault();
    if (!adding || asking) return;
    if (await set(adding)) { setName(""); setURL(""); }
  };
  return (
    <div class="setup-card project-boards">
      <p class="small strong">{boardWords.heading}</p>
      <p class="quiet small">{boardWords.note}</p>
      {boards.length === 0 ? <p class="quiet small">{boardWords.none}</p> : (
        <ul>
          {boards.map((b) => (
            <li key={b.url}>
              <span class="board-name">{b.name}</span>{" "}
              {boardForge(b) && <span class="quiet small">{boardForge(b)}</span>}{" "}
              <a class="quiet small" href={b.url} target="_blank" rel="noopener noreferrer">{b.url}</a>{" "}
              {project.mayChange && (
                <button class="link" disabled={asking} onClick={() => void set(boardsWithout(boards, b.url))}>{boardWords.remove}</button>
              )}
            </li>
          ))}
        </ul>
      )}
      {project.mayChange ? (
        <form class="board-add" aria-label={boardWords.add} onSubmit={(e) => void add(e)}>
          <input type="text" aria-label={boardWords.namePrompt} placeholder={boardWords.namePrompt} value={name} disabled={asking}
            onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
          <input type="text" aria-label="Address" placeholder={boardWords.addressPrompt} value={url} disabled={asking}
            onInput={(e) => setURL((e.currentTarget as HTMLInputElement).value)} />
          <button type="submit" disabled={asking || !adding}>{boardWords.add}</button>
        </form>
      ) : <p class="quiet small">{boardWords.onlyOwner}</p>}
      {problem && <p class="small failure">{problem}</p>}
    </div>
  );
}

/** The name of the window that the Linear sign-in opens, so the hand-back page has an opener. */
const signInWindow = "agents-sign-in";

/**
 * Connect GitHub (frame B): the host's device flow, with the code, in a sheet. Connect Linear
 * (frame H): the same sheet. The host gives an authorize address; the page opens it in a window,
 * and the hand-back page sends the code back here by postMessage. Connect GitLab (#1630): the
 * device flow on gitlab.com, or an access token on any GitLab, which goes to the host only.
 * Connect GitHub has the same second way (#3945): a personal access token, for an organisation
 * that does not let the App in.
 * Connect Jira (#3304): Linear's code flow on Atlassian Cloud, or a token on one Jira site, and it
 * ends on the site's newest issue, which proves it. Connect Email (#1780): an IMAP server, a user and an app password, which go to the host only.
 * Connect Forgejo (#3752), Connect Bitbucket (#3785) and Connect Azure DevOps (#3802): one token sheet
 * (GitLab's access token way alone), with each provider's one field beside the token: Forgejo's
 * address, Bitbucket's Atlassian email, Azure DevOps's organization. Connect Azure DevOps has a
 * second way (#3921): Microsoft Entra's device flow for the organization, on dev.azure.com.
 */
export function ConnectDialog({ store, host, provider, folder, again, connected, close }: {
  store: Store; host: string; provider: ConnectionProvider; folder?: string;
  /** The ended connection Connect Again… is for: GitLab's opens the way it was made, with its address (#1865). */
  again?: Connection | undefined; connected: () => void; close: () => void;
}) {
  /** Forgejo, Bitbucket and Azure DevOps: the one token sheet, its field in address. */
  const sheet = words.tokenSheet(provider);
  const opening = provider === "gitlab" && again ? words.gitlabAgain(again)
    : provider === "github" && again?.byToken ? { withToken: true, address: "" }
    : provider === "azuredevops" && again ? { withToken: !words.azureDevOps.againWithEntra(again), address: sheet?.again(again) ?? "" }
    : sheet ? { withToken: true, address: again ? sheet.again(again) : "" } : undefined;
  type Step = { kind: "asking" } | { kind: "starting" } | { kind: "waiting"; flow: ConnectionSignIn }
    | { kind: "finishing" } | { kind: "install"; login: string; repository: string; url: string }
    | { kind: "checking" } | { kind: "jira"; connection: Connection } | { kind: "failed"; why: string };
  const [step, setStep] = useState<Step>({ kind: "asking" });
  /** GitLab (#1630), GitHub (#3945) and Jira: an access token instead of the sign-in. */
  const [withToken, setWithToken] = useState(opening?.withToken ?? false);
  const [address, setAddress] = useState(opening?.address ?? "");
  const [token, setToken] = useState("");
  /** Jira only (#3304): the account's email, for a Jira Cloud API token. */
  const [jiraEmail, setJiraEmail] = useState("");
  /** Email only (#1780). The app password stays in this state, and is cleared after the sign-in. */
  const [server, setServer] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const isEmail = provider === "email";
  const isJira = provider === "atlassian";
  const isGitHub = provider === "github";
  /** Azure DevOps (#3921): a token, or Microsoft Entra's device flow for the organization. */
  const isAzure = provider === "azuredevops";
  /** The authorization code with PKCE, handed back by postMessage: Linear and Atlassian. */
  const codeFlow = provider === "linear" || isJira;
  const busy = step.kind === "starting" || step.kind === "waiting" || step.kind === "finishing" || step.kind === "checking";
  const [flowID, setFlowID] = useState<UUID>();
  /** Removes the message listener of the sign-in under way. */
  const stopListening = useRef<(() => void) | undefined>(undefined);
  const providerName = words.name(provider);

  useEffect(() => () => {
    // Closed while the provider was still out: the host stops polling for it.
    if (flowID) void store.link.call("connections/sign-in/cancel", { flowID }, host).catch(() => null);
  }, [flowID]);
  useEffect(() => () => stopListening.current?.(), []);

  const start = async () => {
    stopListening.current?.();
    // Open the window now, in the click, so that the browser does not block it. Without
    // noopener: the hand-back page sends the code to its opener.
    const popup = codeFlow ? window.open("about:blank", signInWindow) : null;
    setStep({ kind: "starting" });
    let flow: ConnectionSignIn;
    try {
      flow = await store.link.call("connections/sign-in",
        codeFlow ? { provider, origin: location.origin } : isAzure ? { provider, url: address.trim() } : { provider }, host);
    } catch (e) {
      popup?.close();
      setStep({ kind: "failed", why: why(e) });
      return;
    }
    setFlowID(flow.flowID);
    setStep({ kind: "waiting", flow });
    // The first answer that ends the sign-in wins: the hand-back page's code, or the long poll
    // (another client can finish the sign-in too).
    let over = false;
    const end = async (done: ConnectionSignIn) => {
      if (over) return;
      over = true;
      stopListening.current?.();
      setFlowID(undefined);
      if (done.status === "connected") {
        connected();
        if (isJira && done.connection) {
          setStep({ kind: "jira", connection: done.connection });
          return;
        }
        if (folder && provider === "github") {
          const setup = await store.link.call("connectors/setup", { folder, reading: "fresh" }, host).catch(() => null);
          if (setup?.installed === false && setup.repository && setup.installURL) {
            setStep({ kind: "install", login: done.connection?.login ?? "you", repository: setup.repository, url: setup.installURL });
            return;
          }
        }
        close();
        return;
      }
      if (done.status === "cancelled") return;
      setStep({ kind: "failed", why: words.sheetStatus(done) });
    };
    const fail = (e: unknown) => {
      if (over) return;
      over = true;
      stopListening.current?.();
      setStep({ kind: "failed", why: why(e) });
    };

    if (flow.grant === "authorizationCode") {
      const id = flow.flowID;
      const state = words.authorizeState(flow.verificationURL);
      const listen = (event: MessageEvent) => {
        const answer = words.oauthCallback(event, id, state);
        if (!answer || over) return;
        stopListening.current?.();
        setStep({ kind: "finishing" });
        store.link.call("connections/sign-in/complete", answer, host)
          .then((done) => { if (done.status !== "waiting") void end(done); }, fail);
      };
      window.addEventListener("message", listen);
      stopListening.current = () => {
        window.removeEventListener("message", listen);
        stopListening.current = undefined;
      };
      if (popup && !popup.closed) popup.location.href = flow.verificationURL;
      else window.open(flow.verificationURL, signInWindow);
    } else {
      if (flow.userCode) void navigator.clipboard?.writeText(flow.userCode).catch(() => null);
      openOut(flow.verificationURL);
    }
    for (;;) {
      try {
        flow = await store.link.call("connections/sign-in/wait", { flowID: flow.flowID }, host);
      } catch (e) {
        fail(e);
        return;
      }
      if (over) return;
      if (flow.status === "waiting") continue;
      await end(flow);
      return;
    }
  };

  const connectWithToken = async () => {
    const typed = token.trim();
    if (!typed || busy) return;
    const jiraRequest = isJira ? words.jiraTokenRequest(address, jiraEmail, typed)
      : sheet ? words.tokenRequest(sheet, address, typed) : undefined;
    if ((isJira || sheet) && !jiraRequest) return;
    setStep({ kind: "checking" });
    const url = address.trim();
    try {
      const answer = await store.link.call("connections/sign-in/token",
        jiraRequest ?? (url ? { provider, url, token: typed } : { provider, token: typed }), host);
      if (answer.connection) {
        setToken("");
        connected();
        if (isJira) {
          setStep({ kind: "jira", connection: answer.connection });
          return;
        }
        close();
        return;
      }
      setStep({ kind: "failed", why: answer.error ?? `${providerName} did not take the token.` });
    } catch (e) {
      setStep({ kind: "failed", why: why(e) });
    }
  };

  const connectWithEmail = async () => {
    const request = words.emailRequest(server, user, password);
    if (!request || busy) return;
    setStep({ kind: "checking" });
    try {
      const answer = await store.link.call("connections/sign-in/email", request, host);
      if (answer.connection) {
        setPassword("");
        connected();
        close();
        return;
      }
      setStep({ kind: "failed", why: answer.error || words.email.failed });
    } catch (e) {
      setStep({ kind: "failed", why: why(e) });
    }
  };

  const openAgain = (flow: ConnectionSignIn) => {
    if (flow.grant === "authorizationCode") window.open(flow.verificationURL, signInWindow);
    else openOut(flow.verificationURL);
  };

  return (
    <Modal label={isJira ? words.jira.title : `Connect ${providerName}`} close={close}>
      <div class="sheet-body connect-sheet">
        <div class="connection">
          <span class="connector-mark" aria-hidden="true">{words.letters(provider)}</span>
          <div>
            <p class="strong">{isJira ? words.jira.title : `Connect ${providerName}`}</p>
            <p class="quiet small">{words.sheetSubtitleFor(provider)}</p>
          </div>
        </div>
        {step.kind === "jira" && (
          <div class="sign-in-code">
            <p class="strong">{words.jiraConnected(step.connection)}</p>
            <p class="small">{words.jiraProof(step.connection)}</p>
            {step.connection.newest?.url && <button class="link small" onClick={() => openOut(step.connection.newest!.url!)}>Open in Jira</button>}
          </div>
        )}
        {step.kind !== "jira" && <>
        {(provider === "gitlab" || isGitHub || isJira || isAzure) && (
          <div class="button-group" role="radiogroup" aria-label="Connect with">
            {(isAzure ? [true, false] as const : [false, true] as const).map((t) => (
              <button key={String(t)} type="button" role="radio" aria-checked={withToken === t} class={withToken === t ? "on" : ""}
                disabled={busy} onClick={() => { setWithToken(t); if (step.kind === "failed") setStep({ kind: "asking" }); }}>
                {isJira ? (t ? words.jira.tokenWay : words.jira.signInWay)
                  : isAzure ? (t ? words.azureDevOps.tokenWay : words.azureDevOps.signInWay)
                  : isGitHub ? (t ? words.githubTokens.tokenWay : words.githubTokens.signInWay)
                  : (t ? words.gitlab.tokenWay : words.gitlab.signInWay)}
              </button>
            ))}
          </div>
        )}
        <h2 class="setup-heading">Agents will be able to</h2>
        <ul class="abilities">{words.abilitiesFor(provider).map((a) => <li key={a}>{a}</li>)}</ul>
        {withToken && isJira && (
          <form id="connect-token" class="token-form" onSubmit={(e) => { e.preventDefault(); void connectWithToken(); }}>
            <p class="small">{words.jira.tokenIntro}</p>
            <label>{words.jira.siteLabel}
              <input type="text" value={address} placeholder={words.jira.sitePrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setAddress((e.target as HTMLInputElement).value)} />
            </label>
            <label>{words.jira.emailLabel}
              <input type="email" value={jiraEmail} placeholder={words.jira.emailPrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setJiraEmail((e.target as HTMLInputElement).value)} />
            </label>
            <label>{words.jira.tokenLabel}
              <input type="password" value={token} placeholder={words.jira.tokenPrompt} disabled={busy} autocomplete="off"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <button type="button" class="link small" onClick={() => openOut(words.jira.newTokenURL)}>{words.jira.newTokenButton}</button>
          </form>
        )}
        {isAzure && !withToken && (
          <form id="connect-entra" class="token-form" onSubmit={(e) => { e.preventDefault(); if (address.trim() && !busy) void start(); }}>
            <p class="small">{words.azureDevOps.signInIntro}</p>
            <label>{words.azureDevOps.addressLabel}
              <input type="text" value={address} placeholder={words.azureDevOps.addressPrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setAddress((e.target as HTMLInputElement).value)} />
            </label>
          </form>
        )}
        {sheet && (!isAzure || withToken) && (
          <form id="connect-token" class="token-form" onSubmit={(e) => { e.preventDefault(); void connectWithToken(); }}>
            <p class="small">{sheet.intro}</p>
            <label>{sheet.fieldLabel}
              {/* One of url, email and text: Preact's types take only a single literal here. */}
              <input type={sheet.fieldType as "text"} value={address} placeholder={sheet.fieldPrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setAddress((e.target as HTMLInputElement).value)} />
            </label>
            <label>{sheet.tokenLabel}
              <input type="password" value={token} placeholder={sheet.tokenPrompt} disabled={busy} autocomplete="off"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <button type="button" class="link small" onClick={() => openOut(sheet.newTokenURL(address))}>{sheet.newTokenButton}</button>
          </form>
        )}
        {withToken && isGitHub && (
          <form id="connect-token" class="token-form" onSubmit={(e) => { e.preventDefault(); void connectWithToken(); }}>
            <p class="small">{words.githubTokens.tokenIntro}</p>
            <p class="small attention">{words.githubTokens.tokenCost}</p>
            <label>{words.githubTokens.tokenLabel}
              <input type="password" value={token} placeholder={words.githubTokens.tokenPrompt} disabled={busy} autocomplete="off"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <button type="button" class="link small" onClick={() => openOut(words.githubTokens.newTokenURL)}>{words.githubTokens.newTokenButton}</button>
          </form>
        )}
        {withToken && provider === "gitlab" && (
          <form id="connect-token" class="token-form" onSubmit={(e) => { e.preventDefault(); void connectWithToken(); }}>
            <p class="small">{words.gitlab.tokenIntro}</p>
            <label>{words.gitlab.addressLabel}
              <input type="url" value={address} placeholder={words.gitlab.addressPrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setAddress((e.target as HTMLInputElement).value)} />
            </label>
            <label>{words.gitlab.tokenLabel}
              <input type="password" value={token} placeholder={words.gitlab.tokenPrompt} disabled={busy} autocomplete="off"
                onInput={(e) => setToken((e.target as HTMLInputElement).value)} />
            </label>
            <button type="button" class="link small" onClick={() => openOut(words.newGitLabTokenURL(address))}>Make a Token on GitLab</button>
          </form>
        )}
        {isEmail && (
          <form id="connect-email" class="token-form" onSubmit={(e) => { e.preventDefault(); void connectWithEmail(); }}>
            <p class="small">{words.email.intro}</p>
            <label>{words.email.serverLabel}
              <input type="text" value={server} placeholder={words.email.serverPrompt} disabled={busy}
                autocomplete="off" autocapitalize="off" spellcheck={false}
                onInput={(e) => setServer((e.target as HTMLInputElement).value)} />
            </label>
            <label>{words.email.userLabel}
              <input type="email" value={user} placeholder={words.email.userPrompt} disabled={busy}
                autocomplete="username" autocapitalize="off" spellcheck={false}
                onInput={(e) => setUser((e.target as HTMLInputElement).value)} />
            </label>
            <label>{words.email.passwordLabel}
              <input type="password" value={password} placeholder={words.email.passwordPrompt} disabled={busy} autocomplete="current-password"
                onInput={(e) => setPassword((e.target as HTMLInputElement).value)} />
            </label>
          </form>
        )}
        {/* The repositories are chosen on github.com for the App only, not for a token. */}
        {!(isGitHub && withToken) && <p class="quiet small">{isAzure && !withToken ? words.azureDevOps.signInChoose : words.sheetChooseFor(provider)}</p>}
        </>}
        {step.kind === "starting" && (
          <p class="quiet small">{codeFlow ? "Starting the sign-in…" : isAzure ? words.azureDevOps.starting : `Asking ${providerName} for a code…`}</p>
        )}
        {step.kind === "waiting" && (
          <div class="sign-in-code">
            {step.flow.userCode && (
              <p><span class="quiet small">Your code</span> <code class="user-code">{step.flow.userCode}</code>{" "}
                <button onClick={() => void navigator.clipboard?.writeText(step.flow.userCode!)}>Copy</button></p>
            )}
            <p class="small">{words.sheetStatus(step.flow)}</p>
            <button class="link small" onClick={() => openAgain(step.flow)}>
              {isAzure ? words.azureDevOps.openAgain : `Open ${words.site(step.flow.provider)} Again`}
            </button>
          </div>
        )}
        {step.kind === "finishing" && <p class="quiet small">{words.linear.finishing}</p>}
        {step.kind === "checking" && <p class="quiet small">{isEmail ? words.email.checking : isJira ? words.jira.checking : isGitHub ? words.githubTokens.checking : sheet ? sheet.checking : words.gitlab.checking}</p>}
        {step.kind === "install" && (
          <div class="sign-in-code">
            <p class="strong">Connected as {step.login}.</p>
            <p class="small">{words.notInstalled(step.repository)} Install it there, then come back.</p>
          </div>
        )}
        {step.kind === "failed" && <p class="small failure">{step.why}</p>}
        <div class="sheet-actions">
          <span class="quiet small grow">{provider === "email" ? words.email.sheetFoot : words.sheetFoot}</span>
          {step.kind === "jira" ? (
            <button class="prominent" onClick={close}>{words.jira.done}</button>
          ) : step.kind === "install" ? (
            <>
              <button onClick={close}>Done</button>
              <button class="prominent" onClick={() => { if (step.kind === "install") openOut(step.url); close(); }}>Install on github.com</button>
            </>
          ) : (
            <>
              <button onClick={close}>Cancel</button>
              {isEmail
                ? (step.kind === "asking" || step.kind === "failed") &&
                  <button type="submit" form="connect-email" class="prominent"
                    disabled={!words.emailRequest(server, user, password)}>{words.email.button}</button>
                : withToken
                ? (step.kind === "asking" || step.kind === "failed") &&
                  <button type="submit" form="connect-token" class="prominent"
                    disabled={!token.trim() || (isJira && !address.trim())}>{words.gitlab.tokenButton}</button>
                : <>
                  {step.kind === "asking" && (isAzure
                    ? <button type="submit" form="connect-entra" class="prominent" disabled={!address.trim()}>{words.azureDevOps.signInButton}</button>
                    : <button class="prominent" onClick={() => void start()}>{words.continueButtonFor(provider)}</button>)}
                  {step.kind === "failed" && <button class="prominent" onClick={() => void start()}>Try Again</button>}
                </>}
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}

/** Activity ▸ Connectors: Connections, with Disconnect (frame E), and a row to connect each provider that is not connected. */
export function YourConnections({ store, host }: { store: Store; host: string }) {
  const [connections, setConnections] = useState<Connection[]>();
  /** What the host says it connects (#3824); undefined from an older host. */
  const [hostProviders, setHostProviders] = useState<string[]>();
  const [problem, setProblem] = useState<string>();
  const [connecting, setConnecting] = useState<ConnectionProvider>();
  /** The ended connection Connect Again… is for, so its dialog opens the way it was made. */
  const [again, setAgain] = useState<Connection>();
  const load = async () => {
    try {
      const answer = await store.link.call("connections/list", {}, host);
      // A connection to a provider this page does not know (a newer host's) is left out, as on the Mac.
      const list = words.knownConnections(answer.connections);
      setConnections(list);
      setHostProviders(answer.providers);
      store.knowConnections(host, list);
      setProblem(undefined);
    } catch (e) {
      setConnections([]);
      setProblem(why(e));
    }
  };
  useEffect(() => { void load(); }, [host]);
  const disconnect = async (c: Connection) => {
    if (!await ask(`Disconnect ${words.connectionTitle(c)}? ${words.disconnectNoteFor(c.provider)}`)) return;
    try {
      const answer = await store.link.call("connections/disconnect", { provider: c.provider }, host);
      setProblem(answer.error);
    } catch (e) {
      setProblem(why(e));
    }
    await load();
  };
  // Only what the host connects (#3824); from an older host, Email only with connections.email/1 (#1780).
  const notConnected = connections ? words.providersFor(store.has(host, Capability.connectionsEmail1), hostProviders).filter((p) => !connections.some((c) => c.provider === p)) : [];
  return (
    <div class="connections">
      <p class="setup-row">
        <span class="setup-heading grow">Connections</span>
      </p>
      {problem && <p class="small failure">{problem}</p>}
      <ul class="setup-card list">
        {connections?.map((c) => (
          <Fragment key={c.provider}>
          <li class="connection">
            <span class="connector-mark soft" aria-hidden="true">{(c.login ?? words.letters(c.provider)).slice(0, 1).toUpperCase()}</span>
            <div class="grow">
              <p class="strong">{words.connectionTitle(c)}</p>
              <p class={`small ${c.state === "signInAgain" ? "attention" : "quiet"}`}>{words.connectionNote(c)}</p>
            </div>
            {c.state === "signInAgain"
              ? <button onClick={() => { setAgain(c); setConnecting(c.provider); }}>Connect Again…</button>
              : c.provider === "github" && <button class="link small" onClick={() => openOut(words.installationsURL)}>Repositories on github.com</button>}
            <button class="destructive" onClick={() => void disconnect(c)}>Disconnect</button>
          </li>
          </Fragment>
        ))}

        {notConnected.map((p) => (
          <li key={p} class="connection">
            <span class="connector-mark" aria-hidden="true">{words.letters(p)}</span>
            <div class="grow">
              <p class="strong">{words.name(p)}</p>
              <p class="small quiet">{words.notConnectedNote(p)}</p>
            </div>
            <button onClick={() => { setAgain(undefined); setConnecting(p); }}>{words.connectButtonFor(p)}</button>
          </li>
        ))}
      </ul>
      {connecting && (
        <ConnectDialog store={store} host={host} provider={connecting} again={again} connected={() => void load()} close={() => setConnecting(undefined)} />
      )}
    </div>
  );
}
