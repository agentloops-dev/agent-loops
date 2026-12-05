// A machine page's Dragon Rider sections (#5273, spec 5239 board 6), as the window's and the Remote's MachineAgentsSections:
// the version the machine runs, since when, and the changes since the version before, newest first, with Show all; and the
// versions this machine ran (#8011 took out the other machines). Read from the control plane with machines/agents when the page opens, so it says when (#5139). How the machine updates itself (#6114) is read
// from the machine every few seconds while the page is open and the tab is seen.
import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { AgentsChange, AgentsChanges, MachineAgents as Agents, MachineRef, SelfUpdate } from "../protocol/generated";
import {
  agentsTitle, changeLabel, changeLink, dayWords, listHeading, noVersion,
  shortVersion, showAllWords, sinceLine, versionParts, whenWords,
} from "../model/agentsVersions";
import { automaticUpdates, updateFailed, updateLine, updateNoAnswer, updateValue } from "../model/selfUpdate";
import { LastUpdate } from "./LastUpdate";

export function MachineAgents({ store, host, name, asksUpdate }: { store: Store; host: string; name: string; asksUpdate: boolean }) {
  const [agents, setAgents] = useState<Agents | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [readAt, setReadAt] = useState<number | null>(null);
  const [all, setAll] = useState<AgentsChanges | null>(null);
  const [asking, setAsking] = useState<string | null>(null);
  // How often the machine came back with another version: an update, so the section is read again.
  const [updates, setUpdates] = useState(0);
  const [update, setUpdate] = useState<SelfUpdate | null>(null);
  const [updateGone, setUpdateGone] = useState(false);
  useEffect(() => {
    setUpdate(null); setUpdateGone(false);
    if (!asksUpdate) return;
    let gone = false;
    let running: string | null = null;
    const read = () => {
      if (document.visibilityState !== "visible") return;
      store.link.call("selfUpdate/status", {}, host).then(
        (u) => {
          if (gone) return;
          setUpdate(u); setUpdateGone(false);
          if (running !== null && running !== u.running) setUpdates((n) => n + 1);
          running = u.running;
        },
        () => { if (!gone) { setUpdate(null); setUpdateGone(true); } });
    };
    read();
    const timer = setInterval(read, 3_000);
    return () => { gone = true; clearInterval(timer); };
  }, [store, host, asksUpdate]);
  useEffect(() => {
    let gone = false;
    setAgents(null); setFailure(null); setReadAt(null); setAll(null);
    store.link.call("machines/agents", { host: host as MachineRef }).then(
      (a) => { if (!gone) { setAgents(a); setReadAt(Date.now()); } },
      () => { if (!gone) setFailure("The control plane can’t say which version runs here now."); });
    return () => { gone = true; };
  }, [store, host, updates]);

  const showAll = (a: Agents) => {
    if (a.previous === undefined) return;
    setAsking("all");
    store.link.call("machines/agentsChanges", { base: a.previous, head: a.version }).then(
      (c) => { setAll(c); setAsking(null); }, () => setAsking(null));
  };

  const shown = all ?? agents?.changes;
  const parts = agents ? versionParts(agents.version) : null;
  return (
    <>
      <section class="machine-agents" aria-labelledby="machine-agents">
        <h3 class="section-head" id="machine-agents" title="The version of Dragon Rider this machine runs">{agentsTitle}</h3>
        {!agents ? <p class="hint">{failure ?? "Loading…"}</p> : agents.version === "" ? <p class="hint">{noVersion}</p> : (
          <>
            <p class="agents-version"><span class="strong">{parts!.name}</span>{parts!.build && <span class="quiet"> {parts!.build}</span>}</p>
            {sinceLine(agents) && <p class="quiet small">{sinceLine(agents)}</p>}
          </>
        )}
        {update && (
          <>
            <div class="setting"><span>{automaticUpdates}</span><span>{updateValue(update)}</span></div>
            <p class={`small ${updateFailed(update) ? "failure" : "quiet"}`}>{updateLine(update)}</p>
          </>
        )}
        {updateGone && <p class="quiet small">{updateNoAnswer(name)}</p>}
        {readAt !== null && <p class="quiet small"><LastUpdate at={readAt} /></p>}
      </section>
      {agents && shown && shown.changes.length > 0 && (
        <section aria-labelledby="machine-agents-changes">
          <h3 class="section-head" id="machine-agents-changes">{listHeading(shown)}</h3>
          <ul class="agents-changes">{shown.changes.map((c) => <ChangeRow key={c.sha} change={c} />)}</ul>
          {showAllWords(shown) && (
            <p><button type="button" class="link small" disabled={asking === "all"} onClick={() => showAll(agents)}>{showAllWords(shown)}</button></p>
          )}
        </section>
      )}
      {agents && agents.history.length > 1 && (
        <section aria-labelledby="machine-agents-history">
          <h3 class="section-head" id="machine-agents-history">History</h3>
          {agents.history.map((past, i) => (
            <div class="setting" key={`${past.version}-${i}`}>
              <span>{shortVersion(past.version)}</span>
              {past.since !== undefined && <span class="quiet">{whenWords(past.since)}</span>}
            </div>
          ))}
        </section>
      )}
    </>
  );
}

/** One change: its PR's number, which opens it on GitHub, its title and its day. */
function ChangeRow({ change }: { change: AgentsChange }) {
  return (
    <li class="agents-change">
      <a href={changeLink(change)} target="_blank" rel="noopener noreferrer">{changeLabel(change)}</a>
      <span class="agents-change-title">{change.title}</span>
      {change.date !== undefined && <span class="quiet small">{dayWords(change.date)}</span>}
    </li>
  );
}
