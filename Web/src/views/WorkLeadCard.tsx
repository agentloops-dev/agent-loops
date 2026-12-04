// The lane lead and issue lead card (#8106, the approved UX of #7948): Start lane lead or Start issue lead when the
// target has no lead, Open lane lead or Open issue lead when it has one, Open queued session while it waits for a place.
// Start changes the button at once (Starting…); a start that fails puts the old state back with the reason and Try
// again. Behind the person's `lane-leads` flag (#6254). work/start-lead reserves one lead for the target in the whole
// project, so a second start from any page or machine gets the same session.
import { useEffect, useRef, useState } from "preact/hooks";
import { describe } from "../model/errors";
import {
  type LeadCardState, type LeadKind, failedWords, leadLine, newRequestId, noLeadWords, noSubIssuesWords, openQueuedWords, openWords,
  readState, requestingWords, startAnswered, startFailed, startingWords, startWords, tryAgainWords, updateWords, waits,
} from "../model/leadTargets";
import { sessionHost } from "../model/lineage";
import type { URLString, UUID, WorkLead } from "../protocol/generated";
import { go } from "../route";
import type { Store } from "../model/store";

export interface LeadCardProps {
  store: Store;
  kind: LeadKind;
  /** The lane's or the issue's ref, in the full form. */
  target: string;
  /** "Session coordination lead", "Issue lead". */
  title: string;
  /** The lead the last read gave; absent for none. */
  lead: WorkLead | undefined;
  /** The machine that starts it (one of the person's with work.lead-targets/1), and a folder of it on the target's
   *  repo; with neither, the card has no Start. */
  host: string | undefined;
  folder: URLString | undefined;
  /** A line under the title when there is no lead, as "The lead will work from this issue." */
  note?: string | undefined;
  /** Read again after a start. */
  reload: () => void;
}

export function WorkLeadCard({ store, kind, target, title, lead, host, folder, note, reload }: LeadCardProps) {
  const [state, setState] = useState<LeadCardState>(() => readState(lead));
  // One request ID until a lead comes back: Try again after a link failure gets the session the first try made.
  const request = useRef<UUID | undefined>(undefined);
  // A new read replaces what the card shows, unless a start is in flight or its failure is on show.
  useEffect(() => {
    setState((now) => now.kind === "starting" || now.kind === "failed" ? now : readState(lead));
  }, [lead?.session, lead?.state, lead?.version]);
  const shown = state.kind === "failed" ? state.before : state.kind === "lead" ? state.lead : undefined;
  const canStart = host !== undefined && folder !== undefined;

  const start = async () => {
    if (!host || !folder) return;
    const before = shown;
    request.current ??= newRequestId();
    setState({ kind: "starting" });
    try {
      const answer = await store.link.call("work/start-lead", { target: { kind, ref: target }, folder, requestId: request.current }, host);
      const next = startAnswered(answer, before);
      if (next.kind === "lead") request.current = undefined;
      setState(next);
      reload();
    } catch (e) {
      setState(startFailed(describe(e), before));
    }
  };

  return (
    <section class="work-lead-card" aria-label={kind === "lane" ? "Lane lead" : "Issue lead"}>
      <div class="work-lead-card-text">
        <h3>{title}</h3>
        {state.kind === "starting" ? <p role="status">{requestingWords}</p>
          : shown ? <LeadText store={store} lead={shown} />
          : <p>{noLeadWords(kind)}{note ? ` · ${note}` : ""}</p>}
      </div>
      {state.kind === "starting"
        ? <button type="button" disabled>{startingWords}</button>
        : shown ? <OpenLead store={store} kind={kind} lead={shown} />
        : canStart && <button type="button" class={state.kind === "failed" ? undefined : "prominent"} onClick={() => void start()}>
          {state.kind === "failed" ? tryAgainWords : startWords(kind)}</button>}
      {state.kind === "failed" && <p class="work-lead-card-problem" role="alert">{failedWords(state.problem)}</p>}
    </section>
  );
}

function chatOf(store: Store, lead: WorkLead) {
  const id = lead.session.toUpperCase();
  const host = sessionHost(store.agents.value, id);
  return host ? { host, chat: store.agent(host, id) } : undefined;
}

function LeadText({ store, lead }: { store: Store; lead: WorkLead }) {
  const machine = store.hosts.value.find((h) => h.id === lead.machine)?.name;
  return <p>{leadLine(lead, machine, chatOf(store, lead)?.chat?.state)}</p>;
}

/** Open lane lead (prominent), or Open queued session while it waits; it opens the chat where this page has it. */
export function OpenLead({ store, kind, lead, link }: { store: Store; kind: LeadKind; lead: WorkLead; link?: boolean }) {
  const at = chatOf(store, lead);
  const words = waits(lead) ? openQueuedWords : openWords(kind);
  const open = () => { if (at?.chat) go({ host: at.host, folder: at.chat.worktree?.folder || at.chat.cwd, session: at.chat.id }); };
  const why = at?.chat ? undefined : "The session is on a machine this page cannot open";
  return (
    <button type="button" class={link ? "link" : waits(lead) ? undefined : "prominent"} disabled={!at?.chat} title={why} onClick={open}>
      {words}
    </button>
  );
}

// The issue lead each issue page read last (#8106), drawn at once when the page opens again while a read goes out
// behind it. The read asks the person's machine, never the forge.
const issueLeads = new Map<string, { lead: WorkLead | undefined; at: number }>();
const mostIssueLeads = 200;

/** The issue lead card on an issue's page (#8106): also for an issue with no sub-issues, whose lead works from the
 *  issue itself. */
export function WorkIssueLead({ store, host, folder, issue, subIssues, asked }: {
  store: Store; host: string; folder: URLString | undefined; issue: string; subIssues: number; asked: number;
}) {
  const [read, setRead] = useState(() => issueLeads.get(issue));
  const [reading, setReading] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [again, setAgain] = useState(0);
  useEffect(() => {
    if (!folder) return;
    let active = true;
    setReading(true);
    store.link.call("work/lead", { target: { kind: "issue", ref: issue }, folder }, host).then((answer) => {
      if (!active) return;
      const next = { lead: answer.lead, at: Date.now() };
      issueLeads.delete(issue);
      issueLeads.set(issue, next);
      if (issueLeads.size > mostIssueLeads) issueLeads.delete(issueLeads.keys().next().value as string);
      setRead(next);
      setProblem(undefined);
    }).catch((e: unknown) => { if (active) setProblem(describe(e)); }).finally(() => { if (active) setReading(false); });
    return () => { active = false; };
  }, [store, host, folder, issue, asked, again]);
  const update = updateWords(reading, read?.at);
  return (
    <div class="work-issue-lead">
      {update && <p class="work-planning-note" role="status">{update}</p>}
      {problem && <p class="work-planning-note" role="alert">The issue's lead cannot be read now: {problem}</p>}
      <WorkLeadCard store={store} kind="issue" target={issue} title="Issue lead" lead={read?.lead} host={folder ? host : undefined}
        folder={folder} note={subIssues === 0 ? noSubIssuesWords : `The lead will work on its ${subIssues === 1 ? "sub-issue" : `${subIssues} sub-issues`}.`} reload={() => setAgain((n) => n + 1)} />
    </div>
  );
}
