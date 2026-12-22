// A connector's tools, each with Allow, Ask or Off, and one switch for every tool that writes (#4099), as
// the window's ConnectorToolsList: written to your layer for a connector of yours and to the folder's
// .agents/policy.json for one of the folder's. A layer above can only make them tighter, so a looser
// choice is kept and the cap's line says why it does not apply.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type {
  ConnectorActionDestination, ConnectorActionGrant, ConnectorActionGrants, ConnectorToolLevel, MCPToolsAnswer,
} from "../protocol/generated";
import {
  byDefault, capped, defaultToolLevel, eachTool, noTools, toolLevelHelp, toolLevels, toolLevelTitle, writesChip, writesTitle,
} from "../model/connectorTools";

const projectActions = [
  { name: "forge/issues", label: "List issues" },
  { name: "forge/issue", label: "Read an issue", item: "issue" },
  { name: "forge/pulls", label: "List pull requests" },
  { name: "forge/pull", label: "Read a pull request", item: "pr" },
  { name: "forge/checks", label: "Read checks" },
  { name: "forge/comment", label: "Comment on a pull request", item: "pr", writes: true },
] as const;

const destinationKey = (destination: ConnectorActionDestination) => `${destination.connection}/${destination.target.container}`;

export function ProjectConnectorGrants({ store, project, sourceRevision }: { store: Store; project: string; sourceRevision: number }) {
  const [answer, setAnswer] = useState<ConnectorActionGrants>();
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [targetKey, setTargetKey] = useState("");
  const [operation, setOperation] = useState("forge/issues");
  const [kind, setKind] = useState<ConnectorActionGrant["caller"]["kind"]>("person");
  const [caller, setCaller] = useState("");
  const [item, setItem] = useState("");
  const [level, setLevel] = useState<ConnectorToolLevel>("ask");
  useEffect(() => {
    let active = true;
    void store.link.call("projects/actionGrants", { project }).then((value) => {
      if (active) setAnswer(value);
    }, () => { if (active) setAnswer(undefined); });
    return () => { active = false; };
  }, [store, project, sourceRevision]);
  const destinations = answer?.destinations ?? [];
  if (!answer?.scope || !answer.person || (destinations.length === 0 && answer.grants.length === 0)) return null;
  const chosen = destinations.find((candidate) => destinationKey(candidate) === targetKey) ?? destinations[0];
  const action = projectActions.find((candidate) => candidate.name === operation);
  const itemKind = action && "item" in action ? action.item : undefined;
  const valid = !!chosen && !!action && (kind === "person" || !!caller.trim()) &&
    (!itemKind || !item || /^[1-9][0-9]*$/.test(item));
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
      } catch { /* Keep the refusal visible if the project is unavailable. */ }
    } finally {
      setBusy(false);
    }
  };
  const add = () => {
    if (!chosen || !action || !answer.scope || !answer.person || !valid) return;
    const id = crypto.randomUUID();
    void update(id, {
      id, connector: chosen.connector, connection: chosen.connection, revision: chosen.revision,
      target: { ...chosen.target, ...(itemKind && item && { item: `${itemKind}:${item}` }) },
      caller: { scope: answer.scope, person: answer.person, kind, id: kind === "person" ? answer.person : caller.trim() },
      operation: { name: action.name, writes: "writes" in action },
      level,
    });
  };
  return (
    <>
      <h2 class="setup-heading">Project action grants</h2>
      <div class="setup-card">
        {answer.grants.map((grant) => {
          const destination = destinations.find((entry) => entry.connection === grant.connection && entry.target.container === grant.target.container);
          const label = projectActions.find((entry) => entry.name === grant.operation.name)?.label ?? grant.operation.name;
          return (
            <div key={grant.id} class="setup-row">
              <div class="grow">
                <p class="strong">{label} · {destination?.label ?? `Repository ${grant.target.container}`}</p>
                <p class="quiet small">Installation {grant.target.account}{grant.target.item ? ` · ${grant.target.item}` : ""}
                  {" · "}{grant.caller.kind === "person" ? "Project owner" : grant.caller.id} · {toolLevelTitle(grant.level)}</p>
              </div>
              <button disabled={busy} onClick={() => void update(grant.id)}>Revoke</button>
            </div>
          );
        })}
        {chosen && <form class="connect-sheet" onSubmit={(event) => { event.preventDefault(); add(); }}>
          <label class="field">GitHub repository
            <select value={destinationKey(chosen)} disabled={busy} onChange={(event) => setTargetKey(event.currentTarget.value)}>
              {destinations.map((option) => <option key={destinationKey(option)} value={destinationKey(option)}>
                {option.label} · Installation {option.target.account}
              </option>)}
            </select>
          </label>
          <label class="field">Action
            <select value={operation} disabled={busy} onChange={(event) => { setOperation(event.currentTarget.value); setItem(""); }}>
              {projectActions.map((option) => <option key={option.name} value={option.name}>{option.label}</option>)}
            </select>
          </label>
          {itemKind && <label class="field">{itemKind === "pr" ? "Pull request number" : "Issue number"} (optional)
            <input inputMode="numeric" value={item} disabled={busy} onInput={(event) => setItem(event.currentTarget.value)} />
          </label>}
          <label class="field">Caller
            <select value={kind} disabled={busy} onChange={(event) => setKind(event.currentTarget.value as typeof kind)}>
              <option value="person">Project owner</option>
              <option value="session">Session</option>
              <option value="workflow">Project workflow</option>
            </select>
          </label>
          {kind !== "person" && <label class="field">{kind === "session" ? "Session ID" : "Workflow ID"}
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
