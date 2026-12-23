// Every MCP server in one mcp.json and how each is doing (#753), as the window's MCPServersView and
// the Remote's MCPServersListView: the person's own under Machines, a project's on its own page from
// its row in the sidebar, read in one of its folders (#3407). A folder's page opens with its set-up (#1336), and Connectors with
// the person's connections. Read-only but for Check Now, Remove… (#2154) and each tool's Allow, Ask or Off (#4099):
// servers are edited in Settings.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { MCPLevels } from "../protocol/generated";
import {
  approvedFromLine, connectorLevels, fileProblem, healthKind, healthLastError, healthLine, healthReadAt, healthTone, levelsSentence,
  notApproved, notRemoved, notRemovedOffline, personalServers, connectorRows, folderIntro, folderServers, removesCommitted, removesWords,
} from "../model/hostedMCP";
import { BackToList } from "./BackToList";
import { ConnectorTools } from "./ConnectorTools";
import { ConnectorSetupSection } from "./ConnectorSetup";
import { go } from "../route";
import { Capability } from "../protocol/capabilities.generated";
import { hostNeedsUpdate } from "../model/capabilities";
import { ask } from "./MessageKinds";
import { LastUpdate } from "./LastUpdate";
import { ListPage } from "./ListPage";
import { listEmptyWords } from "../model/listPage";

/** One host's servers from one file: the person's (no folder) or a folder's. */
export function MCPServersList({ store, host, folder, only }: { store: Store; host: string; folder?: string; only?: string }) {
  const snapshot = store.mcpHealthOf(host);
  const all = folder === undefined ? personalServers(snapshot) : folderServers(snapshot, folder);
  // The list page opens one connector (#10252): only it is drawn.
  const servers = only === undefined ? all : all.filter((s) => s.name === only);
  const problem = fileProblem(snapshot, folder);
  const [checking, setChecking] = useState(false);
  const [removeProblem, setRemoveProblem] = useState<string | undefined>();
  // The connectors whose Tools are open (#4099), on a host that has them.
  const [toolsOpen, setToolsOpen] = useState<ReadonlySet<string>>(new Set());
  const hasTools = store.has(host, Capability.mcpToolLevels1);
  const toggleTools = (name: string) => {
    const next = new Set(toolsOpen);
    if (next.has(name)) next.delete(name);
    else next.add(name);
    setToolsOpen(next);
  };
  // The folder's connectors approved from another of the person's machines (#5813), read again with each check.
  const [approvedFrom, setApprovedFrom] = useState<Record<string, string>>({});
  useEffect(() => {
    if (folder === undefined) return;
    let live = true;
    void store.connectorsApprovedFrom(host, folder).then((found) => { if (live) setApprovedFrom(found); });
    return () => { live = false; };
  }, [host, folder, snapshot]);
  const checkable = servers.some((s) => !s.hosted);
  // The oldest check, in place of a time on each row (#5145).
  const readAt = healthReadAt(servers);
  // Every connector (#2154), one written by hand in mcp.json too; asked first, as the window's sheet.
  // A server's is named (#2266); the Mac's is not.
  const machine = store.isMac(host) ? undefined : store.hosts.value.find((h) => h.id === host)?.name ?? host;
  const remove = async (name: string) => {
    const inFolder = folder !== undefined;
    if (!await ask(`Remove ${name}? ${removesWords(name, inFolder, machine)}${inFolder ? ` ${removesCommitted}` : ""}`)) return;
    const why = await store.removeConnector(host, name, folder);
    if (why === undefined) setRemoveProblem(undefined);
    else setRemoveProblem(store.hostIsOnline(host) ? notRemoved(name, why) : notRemovedOffline(name, machine ?? "This Mac"));
  };
  const approve = async (name: string) => {
    const why = await store.approveConnector(host, name, folder, (entry) => ask(`Approve ${name.replace(/\s+/g, " ")}?\n\n${entry}`));
    setRemoveProblem(why === undefined ? undefined : notApproved(name, why));
  };
  const checkNow = () => {
    setChecking(true);
    void store.checkMCPHealth(host, folder).finally(() => setChecking(false));
  };
  return (
    <div class="resources mcp-servers">
      {readAt !== undefined && <p><LastUpdate at={readAt} /></p>}
      {problem && <p class="small failure">{problem}</p>}
      {removeProblem && <p class="small failure">{removeProblem}</p>}
      {servers.length > 0 && (
        <ul>
          {servers.map((server) => {
            const tone = healthTone(server);
            const error = healthLastError(server);
            const from = folder !== undefined && server.check !== "waiting" ? approvedFrom[server.name] : undefined;
            return (
              <li class="resource" key={`${server.folder ?? "~"}|${server.name}`}>
                <p>
                  <span class={`mcp-dot ${tone}`} aria-hidden="true" />{" "}
                  <span class="strong">{server.name}</span>{" "}
                  <span class="quiet small">{healthKind(server)}</span>
                </p>
                <p class="quiet small">{healthLine(server)}</p>
                {error && <p class={tone === "failing" ? "small failure" : "quiet small"}>{error}</p>}
                {from && <p class="quiet small">{approvedFromLine(from)}</p>}
                <ConnectorLevels levels={server.levels} />
                {hasTools && (
                  <button class="small" aria-expanded={toolsOpen.has(server.name)} title="Allow, Ask or Off for each of its tools"
                    onClick={() => toggleTools(server.name)}>{toolsOpen.has(server.name) ? "Hide Tools" : "Tools"}</button>
                )}{" "}
                {server.check === "waiting" && (
                  <>
                    <button class="small" disabled={!store.hostIsOnline(host)} title={folder === undefined ? `Start ${server.name} in sessions on this machine` : `Start ${server.name} in this folder's sessions`}
                      onClick={() => void approve(server.name)}>Approve</button>{" "}
                  </>
                )}
                <button class="small" disabled={!store.hostIsOnline(host)} title={`Take ${server.name} out of its mcp.json`}
                  onClick={() => void remove(server.name)}>Remove…</button>
                {hasTools && toolsOpen.has(server.name) && <ConnectorTools store={store} host={host} name={server.name} folder={folder} />}
              </li>
            );
          })}
        </ul>
      )}
      {checkable && (
        <button disabled={checking || !store.hostIsOnline(host)} title="Check every connector that is not hosted again now"
          onClick={checkNow}>Check Now</button>
      )}
    </div>
  );
}

/** The five levels a connector reaches (#1428), as the window's ConnectorLevels. */
export function ConnectorLevels({ levels }: { levels: MCPLevels | undefined }) {
  const sentence = levelsSentence(levels);
  return (
    <p class="connector-levels" title={sentence} aria-label={sentence} role="img">
      {connectorLevels(levels).map((l) => (
        <span key={l.name} class={l.reached ? "reached" : undefined} aria-hidden="true">{l.name}</span>
      ))}
    </p>
  );
}

/** A project's MCP servers, in the chat's place: its repository's .agents/mcp.json (#3407), on the list page pattern (#10252):
 * Find, a table of Name, Kind and State, and a + button that opens the catalogue and the sign-ins to add one. A row opens
 * the connector's health, tools and Remove. */
export function MCPServersPage({ store, host, folder, folderName }: {
  store: Store; host: string; folder: string; folderName: string;
}) {
  const [chosen, setChosen] = useState<string | undefined>(undefined);
  const [adding, setAdding] = useState(false);
  const servers = folderServers(store.mcpHealthOf(host), folder);
  const problem = fileProblem(store.mcpHealthOf(host), folder);
  const project = store.shownProjectName.value ?? folderName;
  const canSetUp = store.has(host, Capability.connectorsSetup1);
  return (
    <section class="chat activity-page mcp-page" aria-label={`${folderName}: Connectors`}>
      <header class="column-head"><BackToList /><h1>{folderName}: Connectors</h1></header>
      <div class="scroll">
        <div class="activity-body">
          {problem && <p class="small failure">{problem}</p>}
          <ListPage title="Connectors" findPrompt="Find connectors" addTitle="Add Connector…"
            addHelp={store.hostIsOnline(host) ? undefined : "This project's connectors are added on the machine that holds its folder"}
            emptyMessage={listEmptyWords("connectors", project, false)} noMatchesMessage={listEmptyWords("connectors", project, true)}
            rows={connectorRows(servers)} open={(id) => { setChosen(id === chosen ? undefined : id); }}
            add={store.hostIsOnline(host) ? () => setAdding(!adding) : undefined}>
            {chosen !== undefined && <MCPServersList store={store} host={host} folder={folder} only={chosen} />}
            {adding && (
              // On a host too old to have it (#1748), the line that says so in its place (#1866).
              canSetUp
                ? <ConnectorSetupSection store={store} host={host} folder={folder} folderName={folderName}
                  go={(workflow) => go({ host, folder: folder, workflow })} />
                : <p class="hint">{hostNeedsUpdate}</p>
            )}
          </ListPage>
          <p class="hint">{folderIntro}</p>
        </div>
      </div>
    </section>
  );
}
