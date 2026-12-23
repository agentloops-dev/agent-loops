// A connector's tools, each with Allow, Ask or Off, and one switch for every tool that writes (#4099), as
// the window's ConnectorToolsList: written to your layer for a connector of yours and to the folder's
// .agents/policy.json for one of the folder's. A layer above can only make them tighter, so a looser
// choice is kept and the cap's line says why it does not apply.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type {
  ConnectorActionDestination, ConnectorActionGrant, ConnectorActionGrants, ConnectorToolLevel, LockFingerprint, MCPToolsAnswer, OwnerLockPinRefusal, TeamPerson, UserConnectorGrants, UserConnectorMemberApprove, UserConnectorMemberMachine, WireDate,
} from "../protocol/generated";
import {
  byDefault, callApprovalLine, callApprovalsTitle, capped, defaultToolLevel, eachTool, grantEnd, grantEndHasPassed, leaderChoices, noTools, toolLevelHelp, toolLevels, toolLevelTitle, memberMachineLine, fingerprintGroups, lockFingerprintHint, lockFingerprintNone, lockFingerprintTitle, lockPinAction, lockPinNoOwner, lockPinOwnerLabel, lockPinRefusalLine, lockPinRefusalsTitle, lockPinRootLabel, lockPinsHint, lockPinsNone, lockPinsTitle, lockRootInput, lockUnpinAction, userGrantAddHint, userGrantConnectorLabel, userGrantEndLabel, userGrantEndPast, userGrantLeaderLabel, userGrantMemberHint, userGrantMemberLabel, userGrantNoMachines, userGrantNoMember, userGrantToolsLabel, userGrantLine, userGrantNoMachineTicked, userGrantRefusal, userGrantsTitle, userRefusalLine, userRefusalsTitle, writesChip, writesTitle,
} from "../model/connectorTools";

const projectActions = [
  { name: "forge/issues", label: "List issues" },
  { name: "forge/issue", label: "Read an issue", item: "issue" },
  { name: "forge/pulls", label: "List pull requests" },
  { name: "forge/pull", label: "Read a pull request", item: "pr" },
  { name: "forge/checks", label: "Read checks" },
  { name: "forge/comment", label: "Comment on a pull request", item: "pr", writes: true },
  { name: "forge/labels", label: "List available labels" },
  { name: "forge/label", label: "Change labels", writes: true },
  { name: "forge/close", label: "Change item status", writes: true },
  { name: "forge/approve", label: "Approve a pull request", item: "pr", writes: true },
  { name: "forge/request-changes", label: "Request changes on a pull request", item: "pr", writes: true },
  { name: "forge/assign", label: "Change assignees", writes: true },
  { name: "forge/diff", label: "Read a pull request diff", item: "pr" },
  { name: "forge/log", label: "Read failed check logs", item: "pr" },
  { name: "forge/merge", label: "Merge a pull request", item: "pr", writes: true },
  { name: "forge/rerun", label: "Rerun failed checks", item: "pr", writes: true },
  { name: "forge/cancel-auto-merge", label: "Cancel auto-merge", item: "pr", writes: true },
  { name: "forge/ready", label: "Mark a pull request ready", item: "pr", writes: true },
  { name: "forge/releases", label: "List releases" },
  { name: "forge/release", label: "Read a release", item: "release" },
] as const;

const emailProjectActions = [
  { name: "email/read", label: "Read messages" },
  { name: "email/mark", label: "Mark a message read or unread", writes: true },
  { name: "email/move", label: "Move a message", writes: true },
] as const;

const chatProjectActions = [
  { name: "googlechat/read_message", label: "Read a message" },
  { name: "googlechat/send_message", label: "Start a thread", writes: true },
  { name: "googlechat/reply_message", label: "Reply in a thread", item: "thread", writes: true },
  { name: "googlechat/ask_question", label: "Ask a question in a new thread", writes: true },
  { name: "googlechat/ask_in_thread", label: "Ask a question in a thread", item: "thread", writes: true },
] as const;

const slackProjectActions = [
  { name: "slack/read_messages", label: "Read messages", item: "timestamp" },
  { name: "slack/send_message", label: "Start a thread", writes: true },
  { name: "slack/reply_message", label: "Reply in a thread", item: "timestamp", writes: true },
  { name: "slack/ask_question", label: "Ask a question in a new thread", writes: true },
  { name: "slack/ask_in_thread", label: "Ask a question in a thread", item: "timestamp", writes: true },
] as const;

const whatsAppProjectActions = [
  { name: "whatsapp/read_messages", label: "Read messages" },
  { name: "whatsapp/send_message", label: "Send a message", writes: true },
  { name: "whatsapp/reply_message", label: "Reply to a message", writes: true },
  { name: "whatsapp/send_template", label: "Send a template", item: "template", writes: true },
  { name: "whatsapp/ask_question", label: "Ask a question", writes: true },
  { name: "whatsapp/ask_reply", label: "Ask a question in a reply", item: "message", writes: true },
] as const;

const destinationKey = (destination: ConnectorActionDestination) =>
  `${destination.connection}/${destination.target.account}/${destination.target.container}`;

export function ProjectConnectorGrants({ store, project, host, sourceRevision }: { store: Store; project: string; host: string; sourceRevision: number }) {
  const [answer, setAnswer] = useState<ConnectorActionGrants>();
  const [userGrants, setUserGrants] = useState<UserConnectorGrants>();
  const [readFailure, setReadFailure] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [targetKey, setTargetKey] = useState("");
  const [operation, setOperation] = useState("forge/issues");
  const [kind, setKind] = useState<ConnectorActionGrant["caller"]["kind"]>("person");
  const [caller, setCaller] = useState("");
  const [item, setItem] = useState("");
  const [folder, setFolder] = useState("");
  const [level, setLevel] = useState<ConnectorToolLevel>("ask");
  const [userConnector, setUserConnector] = useState("");
  const [userTools, setUserTools] = useState("");
  const [userEnd, setUserEnd] = useState("");
  const [leader, setLeader] = useState("");
  const [leaders, setLeaders] = useState<{ id: string; name: string }[]>([]);
  // Another member's machines the owner may approve (#10308): the people to pick from, the one picked,
  // the machines read from that member's lock, and the ones ticked.
  const [members, setMembers] = useState<TeamPerson[]>([]);
  const [memberID, setMemberID] = useState("");
  const [memberMachines, setMemberMachines] = useState<UserConnectorMemberMachine[]>([]);
  const [ticked, setTicked] = useState<string[]>([]);
  useEffect(() => {
    let active = true;
    setAnswer(undefined);
    setUserGrants(undefined);
    setReadFailure(undefined);
    setFailure(undefined);
    void store.link.call("projects/actionGrants", { project }).then((value) => {
      if (active) setAnswer(value);
    }, (error: unknown) => {
      if (active) setReadFailure(error instanceof Error ? error.message : String(error));
    });
    // Only the project's owner may read user grants: any failure leaves the section out.
    void store.link.call("projects/userGrants", { project }).then((value) => {
      if (active) setUserGrants(value);
      void store.link.call("people/forViews", {}).then((list) => {
        if (active) setMembers(list.people.filter((person) => person.kind === "person" && person.you !== true));
      }, () => undefined);
    }, () => undefined);
    // The machines of the person with a folder in the project may sign (#10338).
    void store.link.call("projects/list", {}).then((list) => {
      const folders = list.projects.find((entry) => entry.id === project)?.folders ?? [];
      if (active) setLeaders(leaderChoices(folders, store.hosts.value, host));
    }, () => undefined);
    return () => { active = false; };
  }, [store, project, sourceRevision]);
  const destinations = answer?.destinations ?? [];
  if (!answer?.scope || !answer.person || (destinations.length === 0 && answer.grants.length === 0 && !userGrants)) {
    const problem = failure ?? readFailure;
    return problem ? <p class="small failure" role="alert">{problem}</p> : null;
  }
  const chosen = destinations.find((candidate) => destinationKey(candidate) === targetKey) ?? destinations[0];
  const mail = chosen?.target.provider === "email";
  const chat = chosen?.target.provider === "googlechat";
  const slack = chosen?.target.provider === "slack";
  const whatsApp = chosen?.target.provider === "whatsapp";
  const github = chosen?.target.provider === "github";
  const tracker = ["azureboards", "linear", "jira"].some((kind) => chosen?.target.provider === kind);
  const azureRepos = chosen?.target.provider === "azuredevops";
  const keyed = chosen?.target.provider === "linear" || chosen?.target.provider === "jira";
  const forge = github || tracker || azureRepos || ["gitlab", "forgejo", "bitbucket"].some((kind) => chosen?.target.provider === kind);
  const forgeActions = projectActions.filter((action) => {
    if (action.name === "forge/checks") return github;
    if (action.name === "forge/label" || action.name === "forge/labels" || action.name === "forge/close") return !github;
    if (action.name === "forge/diff" || action.name === "forge/log" || action.name === "forge/merge" || action.name === "forge/rerun" ||
        action.name === "forge/cancel-auto-merge" || action.name === "forge/ready") {
      return azureRepos || chosen?.target.provider === "gitlab" ||
        chosen?.target.provider === "bitbucket" && action.name !== "forge/cancel-auto-merge" ||
        chosen?.target.provider === "forgejo" && action.name !== "forge/log" && action.name !== "forge/rerun";
    }
    if (action.name === "forge/approve" || action.name === "forge/request-changes") {
      return azureRepos || chosen?.target.provider === "bitbucket" || chosen?.target.provider === "forgejo" ||
        chosen?.target.provider === "gitlab" && action.name === "forge/approve";
    }
    if (action.name === "forge/release" || action.name === "forge/releases" || action.name === "forge/assign") {
      return chosen?.target.provider === "gitlab" || chosen?.target.provider === "forgejo";
    }
    if (action.name === "forge/pull" || action.name === "forge/pulls") return !tracker;
    if (action.name === "forge/issue" || action.name === "forge/issues") return !azureRepos;
    return true;
  });
  const actions = whatsApp ? whatsAppProjectActions : slack ? slackProjectActions : chat ? chatProjectActions : mail ? emailProjectActions : forgeActions;
  const action = actions.find((candidate) => candidate.name === operation) ?? actions[0];
  const itemKind = tracker && action?.name === "forge/comment" ? "issue" : action && "item" in action ? action.item : undefined;
  const ownerAllowed = forge;
  const callerKind = !ownerAllowed && kind === "person" ? "session" : kind;
  const resourceItem = itemKind === "thread" || itemKind === "timestamp" || itemKind === "template" || itemKind === "message" ? item.trim() :
    itemKind && item ? `${itemKind === "pr" && chosen?.target.provider === "gitlab" ? "mr" : itemKind}:${keyed ? item.toUpperCase() : item}` : undefined;
  const validItem = itemKind === "thread" ? item.trim().startsWith(`${chosen?.target.container}/threads/`) :
    itemKind === "timestamp" ? /^[0-9]{1,12}\.[0-9]{6}$/.test(item.trim()) : itemKind === "template" ?
      /^[a-z0-9_]{1,512}$/.test(item.trim()) : itemKind === "message" ? /^wamid\.[A-Za-z0-9_+=.\/-]{1,256}$/.test(item.trim()) :
        itemKind === "release" ? /^\S+$/.test(item) :
        keyed ? /^[a-z0-9_]+-[1-9][0-9]*$/i.test(item) : /^[1-9][0-9]*$/.test(item);
  const valid = !!chosen && !!action && (callerKind === "person" || !!caller.trim()) &&
    (mail ? !!folder.trim() : (!whatsApp || /^[0-9]{6,15}$/.test(folder.trim())) && (!itemKind || !item || validItem));
  const update = async (id: string, grant?: ConnectorActionGrant) => {
    setBusy(true);
    setFailure(undefined);
    try {
      const next = await store.link.call("projects/setActionGrant", { project, id, revision: answer.revision, ...(grant && { grant }) });
      setAnswer({ ...answer, revision: next.revision, grants: next.grants });
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
      try {
        setAnswer(await store.link.call("projects/actionGrants", { project }));
      } catch {
        setAnswer(undefined);
      }
    } finally {
      setBusy(false);
    }
  };
  const add = () => {
    if (!chosen || !action || !answer.scope || !answer.person || !valid) return;
    const id = crypto.randomUUID();
    void update(id, {
      id, connector: chosen.connector, connection: chosen.connection, revision: chosen.revision,
      target: { ...chosen.target, ...(mail && { container: /^inbox$/i.test(folder.trim()) ? "INBOX" : folder.trim() }),
        ...(whatsApp && { container: folder.trim() }),
        ...(resourceItem && { item: resourceItem }) },
      caller: { scope: answer.scope, person: answer.person, kind: callerKind, id: callerKind === "person" ? answer.person : caller.trim() },
      operation: { name: action.name, writes: "writes" in action },
      level,
    });
  };
  // The machine signs the grant with its key and names itself the leader; the owner then sends it (#10278).
  const changeUserGrant = async (id: string, approve?: { connector: string; operations: string[]; members: UserConnectorMemberApprove[]; expires?: WireDate | undefined }) => {
    if (!userGrants) return;
    setBusy(true);
    setFailure(undefined);
    try {
      let request = { project, id, revision: userGrants.revision };
      const { expires, ...asked } = approve ?? { connector: "", operations: [] };
      if (approve) request = await store.link.call("mcp/approveUserGrant", { project, ...asked, ...(expires !== undefined && { expires }) }, signer) as typeof request;
      setUserGrants(await store.link.call("projects/setUserGrant", request));
      if (approve) { setUserConnector(""); setUserTools(""); setUserEnd(""); void pickMember(""); }
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
      try {
        setUserGrants(await store.link.call("projects/userGrants", { project }));
      } catch {
        setUserGrants(undefined);
      }
    } finally {
      setBusy(false);
    }
  };
  // Nothing is ticked until the owner has checked a fingerprint with the member.
  const pickMember = async (person: string) => {
    setMemberID(person);
    setMemberMachines([]);
    setTicked([]);
    if (person === "") return;
    try {
      const read = await store.link.call("mcp/memberMachines", { project, person }, host);
      setMemberMachines(read.machines);
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
    }
  };
  // The owner decides one pending call approval, for that exact call (#10285).
  const decideCall = async (id: string, decision: "approved" | "denied") => {
    setBusy(true);
    setFailure(undefined);
    try {
      setUserGrants(await store.link.call("projects/decideUserCall", { project, id, decision }));
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
      try {
        setUserGrants(await store.link.call("projects/userGrants", { project }));
      } catch {
        setUserGrants(undefined);
      }
    } finally {
      setBusy(false);
    }
  };
  const signers = leaders.filter((entry) => store.hostIsOnline(entry.id));
  const signer = signers.some((entry) => entry.id === leader) ? leader : signers[0]?.id ?? host;
  const userEnded = grantEndHasPassed(userEnd, new Date());
  const memberNames = Object.fromEntries(members.map((person) => [person.id, person.name]));
  const needsMachine = memberID !== "" && ticked.length === 0;
  const userToolNames = userTools.split(/[\s,]+/).filter((name) => name !== "");
  const now = new Date();
  return (
    <>
      {userGrants && <>
        <h2 class="setup-heading">{userGrantsTitle}</h2>
        <div class="setup-card">
          {userGrants.grants.map((grant) => {
            const refusal = userGrantRefusal(grant, userGrants, now);
            return (
              <div key={grant.id} class="setup-row">
                <div class="grow">
                  <p class="strong">{grant.connector}</p>
                  <p class="quiet small">{userGrantLine(grant, memberNames)}</p>
                  {refusal && <p class="small failure" role="status">{refusal}</p>}
                </div>
                <button disabled={busy} onClick={() => void changeUserGrant(grant.id)}>Revoke</button>
              </div>
            );
          })}
          <form class="connect-sheet" onSubmit={(event) => { event.preventDefault(); if (userConnector.trim() && userToolNames.length > 0 && !needsMachine && !userEnded) void changeUserGrant(crypto.randomUUID(), { connector: userConnector.trim(), operations: userToolNames, expires: grantEnd(userEnd), members: memberMachines.filter((machine) => ticked.includes(machine.id)).map((machine) => ({ person: memberID, machine: machine.id, fingerprint: machine.fingerprint })) }); }}>
            <label class="field">{userGrantConnectorLabel}
              <input required value={userConnector} disabled={busy} onInput={(event) => setUserConnector(event.currentTarget.value)} />
            </label>
            <label class="field">{userGrantToolsLabel}
              <input required value={userTools} disabled={busy} onInput={(event) => setUserTools(event.currentTarget.value)} />
            </label>
            {signers.length > 1 && <label class="field">{userGrantLeaderLabel}
              <select value={signer} disabled={busy} onChange={(event) => setLeader(event.currentTarget.value)}>
                {signers.map((entry) => <option key={entry.id} value={entry.id}>{entry.name}</option>)}
              </select>
            </label>}
            <label class="field">{userGrantEndLabel}
              <input type="date" value={userEnd} disabled={busy} onInput={(event) => setUserEnd(event.currentTarget.value)} />
            </label>
            {userEnded && <p class="small failure" role="status">{userGrantEndPast}</p>}
            <p class="quiet small">{userGrantAddHint}</p>
            {members.length > 0 && <>
              <label class="field">{userGrantMemberLabel}
                <select value={memberID} disabled={busy} onChange={(event) => void pickMember(event.currentTarget.value)}>
                  <option value="">{userGrantNoMember}</option>
                  {members.map((person) => <option key={person.id} value={person.id}>{person.name}</option>)}
                </select>
              </label>
              {memberID !== "" && memberMachines.length === 0 && <p class="quiet small">{userGrantNoMachines}</p>}
              {memberMachines.map((machine) => (
                <label key={machine.id} class="field">
                  <input type="checkbox" checked={ticked.includes(machine.id)} disabled={busy}
                    onChange={(event) => setTicked(event.currentTarget.checked ? [...ticked, machine.id] : ticked.filter((id) => id !== machine.id))} />
                  {memberMachineLine(machine)}
                </label>
              ))}
              {memberID !== "" && <p class="quiet small">{needsMachine ? userGrantNoMachineTicked : userGrantMemberHint}</p>}
            </>}
            <button type="submit" disabled={busy || !userConnector.trim() || userToolNames.length === 0 || needsMachine || userEnded}>Approve Grant</button>
          </form>
        </div>
      </>}
      {userGrants?.approvals && userGrants.approvals.length > 0 && <>
        <h2 class="setup-heading">{callApprovalsTitle}</h2>
        <div class="setup-card">
          {userGrants.approvals.map((approval) => (
            <div key={approval.id} class="setup-row">
              <div class="grow">
                <p class="strong">{approval.connector}</p>
                <p class={approval.status === "pending" ? "small failure" : "quiet small"}>{callApprovalLine(approval)}</p>
              </div>
              {approval.status === "pending" && <>
                <button disabled={busy} onClick={() => void decideCall(approval.id, "approved")}>Approve</button>
                <button disabled={busy} onClick={() => void decideCall(approval.id, "denied")}>Deny</button>
              </>}
            </div>
          ))}
        </div>
      </>}
      {userGrants?.refusals && userGrants.refusals.length > 0 && <>
        <h2 class="setup-heading">{userRefusalsTitle}</h2>
        <div class="setup-card">
          {userGrants.refusals.slice(0, 10).map((refusal, index) => (
            <div key={index} class="setup-row"><p class="quiet small">{userRefusalLine(refusal)}</p></div>
          ))}
        </div>
      </>}
      <h2 class="setup-heading">Project action grants</h2>
      <div class="setup-card">
        {answer.grants.map((grant) => {
          const destination = destinations.find((entry) => entry.connection === grant.connection &&
            entry.target.account === grant.target.account &&
            (grant.target.provider === "email" || grant.target.provider === "whatsapp" || entry.target.container === grant.target.container));
          const label = [...projectActions, ...emailProjectActions, ...chatProjectActions, ...slackProjectActions, ...whatsAppProjectActions]
            .find((entry) => entry.name === grant.operation.name)?.label ?? grant.operation.name;
          const resource = grant.target.provider === "email" ? `Folder ${grant.target.container}` :
            grant.target.provider === "googlechat" || grant.target.provider === "slack" ? grant.target.container :
              grant.target.provider === "whatsapp" ? `Conversation ${grant.target.container}` : grant.target.provider === "github" ?
                `Installation ${grant.target.account}` : grant.target.container;
          return (
            <div key={grant.id} class="setup-row">
              <div class="grow">
                <p class="strong">{label} · {destination?.label ?? grant.connector}</p>
                <p class="quiet small">{resource}{grant.target.item ? ` · ${grant.target.item}` : ""}
                  {" · "}{grant.caller.kind === "person" ? "Project owner" : grant.caller.id} · {toolLevelTitle(grant.level)}</p>
              </div>
              <button disabled={busy} onClick={() => void update(grant.id)}>Revoke</button>
            </div>
          );
        })}
        {chosen && <form class="connect-sheet" onSubmit={(event) => { event.preventDefault(); add(); }}>
          <label class="field">Connector account
            <select value={destinationKey(chosen)} disabled={busy} onChange={(event) => { setTargetKey(event.currentTarget.value); setItem(""); setFolder(""); }}>
              {destinations.map((option) => <option key={destinationKey(option)} value={destinationKey(option)}>
                {option.target.provider === "email" ? `Email · ${option.label}` : option.target.provider === "googlechat" ?
                  `${option.label} · ${option.target.container}` : option.target.provider === "slack" ?
                    `Slack · ${option.target.container}` : option.target.provider === "whatsapp" ?
                      `WhatsApp · ${option.label}` : option.target.provider === "github" ?
                        `${option.label} · Installation ${option.target.account}` : `${option.target.provider} · ${option.label}`}
              </option>)}
            </select>
          </label>
          <label class="field">Action
            <select value={action?.name ?? ""} disabled={busy} onChange={(event) => { setOperation(event.currentTarget.value); setItem(""); }}>
              {actions.map((option) => <option key={option.name} value={option.name}>{option.label}</option>)}
            </select>
          </label>
          {itemKind && <label class="field">{itemKind === "thread" ? "Thread name" : itemKind === "timestamp" ? "Thread timestamp" :
            itemKind === "template" ? "Template name" : itemKind === "message" ? "Quoted message ID" : itemKind === "release" ? "Release tag" :
              itemKind === "pr" ? "Pull request number" : keyed ? "Issue key" : "Issue number"} (optional)
            <input inputMode={!keyed && (itemKind === "pr" || itemKind === "issue") ? "numeric" : "text"} value={item} disabled={busy} onInput={(event) => setItem(event.currentTarget.value)} />
          </label>}
          {mail && <label class="field">Mailbox folder
            <input required value={folder} disabled={busy} onInput={(event) => setFolder(event.currentTarget.value)} />
          </label>}
          {whatsApp && <label class="field">Conversation number with country code
            <input inputMode="numeric" required value={folder} disabled={busy} onInput={(event) => setFolder(event.currentTarget.value)} />
          </label>}
          <label class="field">Caller
            <select value={callerKind} disabled={busy} onChange={(event) => setKind(event.currentTarget.value as typeof kind)}>
              {ownerAllowed && <option value="person">Project owner</option>}
              <option value="session">Session</option>
              <option value="workflow">Project workflow</option>
            </select>
          </label>
          {callerKind !== "person" && <label class="field">{callerKind === "session" ? "Session ID" : "Workflow ID"}
            <input required value={caller} disabled={busy} onInput={(event) => setCaller(event.currentTarget.value)} />
          </label>}
          <label class="field">Permission
            <select value={level} disabled={busy} onChange={(event) => setLevel(event.currentTarget.value as ConnectorToolLevel)}>
              {toolLevels.map((option) => <option key={option} value={option}>{toolLevelTitle(option)}</option>)}
            </select>
          </label>
          <button type="submit" disabled={busy || !valid}>Add Grant</button>
        </form>}
        {failure && <p class="small failure" role="alert">{failure}</p>}
      </div>
    </>
  );
}

export function ConnectorTools({ store, host, name, folder }: { store: Store; host: string; name: string; folder?: string | undefined }) {
  const [answer, setAnswer] = useState<MCPToolsAnswer | undefined>();
  const [failure, setFailure] = useState<string | undefined>();
  useEffect(() => {
    void store.connectorTools(host, name, folder).then((got) => {
      if (typeof got === "string") setFailure(got);
      else setAnswer(got);
    });
  }, [host, name, folder]);
  const set = async (tool: string | undefined, raw: string) => {
    const level = raw === "" ? undefined : (raw as ConnectorToolLevel);
    const got = await store.setConnectorToolLevel(host, name, tool, level, folder);
    if (typeof got === "string") setFailure(got);
    else {
      setAnswer(got);
      setFailure(undefined);
    }
  };
  const online = store.hostIsOnline(host);
  return (
    <div class="connector-tools">
      {answer === undefined && failure === undefined && <p class="quiet small">Loading its tools…</p>}
      {answer && (
        <>
          <p class="connector-tool writes-switch">
            <span class="strong small">{writesTitle}</span>
            {answer.writesCapLine && <span class="quiet small">{answer.writesCapLine}</span>}
            <select aria-label={`${writesTitle} of ${name}`} disabled={!online} value={answer.writes ?? ""}
              onChange={(e) => void set(undefined, (e.target as HTMLSelectElement).value)}>
              <option value="">{eachTool}</option>
              {toolLevels.map((l) => <option key={l} value={l}>{toolLevelTitle(l)}</option>)}
            </select>
          </p>
          {answer.problem && <p class="quiet small">{answer.problem}</p>}
          {!answer.problem && answer.tools.length === 0 && <p class="quiet small">{noTools}</p>}
          <ul>
            {answer.tools.map((row) => (
              <li class="connector-tool" key={row.name} title={toolLevelHelp(row.level)}>
                <span class="small">{row.name}</span>
                {row.title && <span class="quiet small">{row.title}</span>}
                {row.writes && <span class="chip small">{writesChip}</span>}
                {capped(row) && row.capLine && <span class="quiet small">{row.capLine}</span>}
                <select aria-label={`${row.name} of ${name}`} disabled={!online} value={row.own ?? ""}
                  onChange={(e) => void set(row.name, (e.target as HTMLSelectElement).value)}>
                  <option value="">{byDefault(defaultToolLevel(row, answer.writes))}</option>
                  {toolLevels.map((l) => <option key={l} value={l}>{toolLevelTitle(l)}</option>)}
                </select>
              </li>
            ))}
          </ul>
        </>
      )}
      {failure && <p class="small failure">{failure}</p>}
    </div>
  );
}

// The lock fingerprint, on both sides of a user connector (#10336): the owner reads theirs and tells a member
// out of band; the member pins it for the owner, sees the owners pinned and removes one.
export function OwnerLockPins({ store, host }: { store: Store; host: string }) {
  const [mine, setMine] = useState<LockFingerprint>();
  const [pins, setPins] = useState<LockFingerprint[]>([]);
  const [refusals, setRefusals] = useState<OwnerLockPinRefusal[]>([]);
  const [people, setPeople] = useState<TeamPerson[]>([]);
  const [owner, setOwner] = useState("");
  const [root, setRoot] = useState("");
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const readPins = async () => {
    try {
      const answer = await store.link.call("daemon/ownerLockPins", {}, host);
      setPins(answer.pins);
      setRefusals(answer.refusals ?? []);
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
    }
  };
  useEffect(() => {
    let active = true;
    setMine(undefined);
    void store.link.call("daemon/lockFingerprint", {}, host).then((value) => { if (active) setMine(value); }, () => undefined);
    void store.link.call("people/forViews", {}).then((list) => {
      if (active) setPeople(list.people.filter((person) => person.kind === "person" && person.you !== true));
    }, () => undefined);
    void readPins();
    return () => { active = false; };
  }, [store, host]);
  const digits = lockRootInput(root);
  const change = async (run: () => Promise<unknown>) => {
    setBusy(true);
    setFailure(undefined);
    try {
      await run();
    } catch (error) {
      setFailure(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
    await readPins();
  };
  return (
    <>
      <h2 class="setup-heading">{lockFingerprintTitle}</h2>
      <div class="setup-card">
        {mine ? <div class="setup-row">
          <div class="grow">
            <p class="strong"><code>{fingerprintGroups(mine.root)}</code></p>
            <p class="quiet small">{lockFingerprintHint}</p>
          </div>
          <button onClick={() => void navigator.clipboard.writeText(mine.root).then(() => setCopied(true))}>{copied ? "Copied" : "Copy"}</button>
        </div> : <p class="quiet small">{lockFingerprintNone}</p>}
      </div>
      <h2 class="setup-heading">{lockPinsTitle}</h2>
      <div class="setup-card">
        {pins.length === 0 && <p class="quiet small">{lockPinsNone}</p>}
        {pins.map((pin) => (
          <div key={pin.person} class="setup-row">
            <div class="grow">
              <p class="strong">{people.find((person) => person.id === pin.person)?.name ?? pin.person}</p>
              <p class="quiet small"><code>{fingerprintGroups(pin.root)}</code></p>
            </div>
            <button disabled={busy} onClick={() => void change(() => store.link.call("daemon/ownerLockUnpin", { person: pin.person }, host))}>{lockUnpinAction}</button>
          </div>
        ))}
        <form class="connect-sheet" onSubmit={(event) => {
          event.preventDefault();
          if (owner !== "" && digits) void change(async () => { await store.link.call("daemon/ownerLockPin", { person: owner, root: digits }, host); setOwner(""); setRoot(""); });
        }}>
          <label class="field">{lockPinOwnerLabel}
            <select value={owner} disabled={busy} onChange={(event) => setOwner(event.currentTarget.value)}>
              <option value="">{lockPinNoOwner}</option>
              {people.map((person) => <option key={person.id} value={person.id}>{person.name}</option>)}
            </select>
          </label>
          <label class="field">{lockPinRootLabel}
            <input value={root} disabled={busy} onInput={(event) => setRoot(event.currentTarget.value)} />
          </label>
          <p class="quiet small">{lockPinsHint}</p>
          <button type="submit" disabled={busy || owner === "" || !digits}>{lockPinAction}</button>
        </form>
        {refusals.length > 0 && <>
          <p class="strong">{lockPinRefusalsTitle}</p>
          {refusals.slice(0, 10).map((refusal, index) => (
            <p key={index} class="quiet small">{lockPinRefusalLine(refusal, people.find((person) => person.id === refusal.person)?.name ?? refusal.person)}</p>
          ))}
        </>}
        {failure && <p class="small failure" role="alert">{failure}</p>}
      </div>
    </>
  );
}
