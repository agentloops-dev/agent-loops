// The lane lead and issue lead card (#8106, the approved UX of #7948): Start lane lead or Start issue lead when the
// target has no lead, Open lane lead or Open issue lead when it has one, Open queued session while it waits for a place.
// Start changes the button at once (Starting…); a start that fails puts the old state back with the reason and Try
// again. Behind the person's `lane-leads` flag (#6254). work/start-lead reserves one lead for the target in the whole
// project, so a second start from any page or machine gets the same session.
import { useEffect, useRef, useState } from "preact/hooks";
import { describe } from "../model/errors";
import {
  type ClaimTimes, type LeadCardState, type LeadKind, autopilotFailedWords, autopilotWords, claimLine, claimsOf, confirmFailedWords, confirmNote, confirmTitle,
  confirmWords, confirmingWords, conflictChooseWords, conflictNoticeWords, conflictReviewWords, conflictTitle, failedWords, leadImportWait, leadLine, newRequestId,
  noLeadWords, noSubIssuesWords, openClaimWords, openQueuedWords, openWords, readState, requestingWords, startAnswered, startFailed, startingWords,
  startWords, tryAgainWords, updateWords, waits,
} from "../model/leadTargets";
import { sessionHost } from "../model/lineage";
import { Capability } from "../protocol/capabilities.generated";
import { fromWireDate } from "../protocol/dates";
import type { URLString, UUID, WireDate, WorkLead, WorkLeadAnswer, WorkLeadClaim } from "../protocol/generated";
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
  /** The last scope status from work/lead. */
  answer: WorkLeadAnswer | undefined;
  readProblem?: string | undefined;
  /** The machine that starts it (one of the person's with work.lead-targets/1), and a folder of it on the target's
   *  repo; with neither, the card has no Start. */
  host: string | undefined;
  folder: URLString | undefined;
  /** A line under the title when there is no lead, as "The lead will work from this issue." */
  note?: string | undefined;
  /** Read again after a start. */
  reload: () => void;
}

export function WorkLeadCard({ store, kind, target, title, lead, answer, readProblem, host, folder, note, reload }: LeadCardProps) {
  const [state, setState] = useState<LeadCardState>(() => readState(lead));
  // One request ID until a lead comes back: Try again after a link failure gets the session the first try made.
  const request = useRef<UUID | undefined>(undefined);
  // A new read replaces what the card shows, unless a start is in flight or its failure is on show.
  useEffect(() => {
    setState((now) => now.kind === "starting" || now.kind === "failed" ? now : readState(lead));
  }, [lead?.session, lead?.state, lead?.version]);
  const shown = state.kind === "failed" ? state.before : state.kind === "lead" ? state.lead : undefined;
  const canStart = host !== undefined && folder !== undefined;
  const checksImport = canStart && store.has(host, Capability.workLeadMigration1);
  const wait = leadImportWait(checksImport ? answer : undefined, (id) => machineName(store, id));
  const blocked = checksImport && answer?.cutover !== true;
  const deferred = state.kind === "failed" && state.deferred;

  const start = async () => {
    if (!host || !folder || blocked) return;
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
          : wait && !deferred ? <p role="status">{wait}</p>
          : blocked && !answer && !readProblem ? <p role="status">Checking earlier leads…</p>
          : <p>{noLeadWords(kind)}{!blocked && note ? ` · ${note}` : ""}</p>}
      </div>
      {state.kind === "starting"
        ? <button type="button" disabled>{startingWords}</button>
        : shown ? <OpenLead store={store} kind={kind} lead={shown} />
        : canStart && <button type="button" class={state.kind === "failed" && !blocked ? undefined : "prominent"}
          disabled={blocked} onClick={() => void start()}>
          {state.kind === "failed" && !blocked ? tryAgainWords : startWords(kind)}</button>}
      {state.kind === "failed" && <p class="work-lead-card-problem" role="alert">
        {failedWords(deferred && wait ? `${wait}.` : state.problem)}
      </p>}
    </section>
  );
}

function chatOfSession(store: Store, session: UUID) {
  const id = session.toUpperCase();
  const host = sessionHost(store.agents.value, id);
  return host ? { host, chat: store.agent(host, id) } : undefined;
}

function chatOf(store: Store, lead: WorkLead) {
  return chatOfSession(store, lead.session);
}

function machineName(store: Store, machine: string): string | undefined {
  return store.hosts.value.find((h) => h.id === machine)?.name;
}

/** Whether this page has the lead's chat, so Open can open it. */
export const leadOpens = (store: Store, lead: WorkLead) => chatOf(store, lead)?.chat !== undefined;

/** The name of the machine the lead runs on, where this page knows it. */
export const leadMachine = (store: Store, lead: WorkLead) => machineName(store, lead.machine);

function LeadText({ store, lead }: { store: Store; lead: WorkLead }) {
  const machine = machineName(store, lead.machine);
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
const issueLeads = new Map<string, { answer: WorkLeadAnswer; at: number }>();
const mostIssueLeads = 200;

function keepIssueLead(issue: string, answer: WorkLeadAnswer) {
  const next = { answer, at: Date.now() };
  issueLeads.delete(issue);
  issueLeads.set(issue, next);
  if (issueLeads.size > mostIssueLeads) issueLeads.delete(issueLeads.keys().next().value as string);
  return next;
}

/** The issue lead card on an issue's page (#8106): also for an issue with no sub-issues, whose lead works from the
 *  issue itself. Autopilot's checkbox and the two-claim pause and review are #8107. */
export function WorkIssueLead({ store, host, folder, issue, subIssues, asked }: {
  store: Store; host: string; folder: URLString | undefined; issue: string; subIssues: number; asked: number;
}) {
  const cacheKey = JSON.stringify([host, folder, issue]);
  const [read, setRead] = useState(() => issueLeads.get(cacheKey));
  const [reading, setReading] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [again, setAgain] = useState(0);
  const [reviewing, setReviewing] = useState(false);
  useEffect(() => {
    if (!folder) return;
    let active = true;
    setReading(true);
    store.link.call("work/lead", { target: { kind: "issue", ref: issue }, folder }, host).then((answer) => {
      if (!active) return;
      setRead(keepIssueLead(cacheKey, answer));
      setProblem(undefined);
    }).catch((e: unknown) => { if (active) setProblem(describe(e)); }).finally(() => { if (active) setReading(false); });
    return () => { active = false; };
  }, [store, host, folder, issue, cacheKey, asked, again]);
  const answer = read?.answer;
  const claims = claimsOf(answer);
  const migration = store.has(host, Capability.workLeadMigration1);
  useEffect(() => { if (claims.length < 2) setReviewing(false); }, [claims.length]);
  const update = updateWords(reading, read?.at);
  const apply = (next: WorkLeadAnswer) => { setRead(keepIssueLead(cacheKey, next)); setProblem(undefined); };
  return (
    <div class="work-issue-lead">
      {update && <p class="work-planning-note" role="status">{update}</p>}
      {problem && <p class="work-planning-note" role="alert">The issue's lead cannot be read now: {problem}</p>}
      {claims.length >= 2 ? (
        reviewing
          ? <LeadReview store={store} host={host} folder={folder} issue={issue} claims={claims}
              done={(next) => { apply(next); setReviewing(false); }} cancel={() => setReviewing(false)} />
          : <ConflictCard store={store} claims={claims} canReview={migration && folder !== undefined} onReview={() => setReviewing(true)} />
      ) : (
        <>
          <WorkLeadCard store={store} kind="issue" target={issue} title="Issue lead" lead={answer?.lead} host={folder ? host : undefined}
            folder={folder} answer={answer} readProblem={problem}
            note={subIssues === 0 ? noSubIssuesWords : `The lead will work on its ${subIssues === 1 ? "sub-issue" : `${subIssues} sub-issues`}.`}
            reload={() => setAgain((n) => n + 1)} />
          {migration && (
            <AutopilotToggle store={store} host={host} folder={folder} issue={issue} answer={answer} onChange={apply} />
          )}
        </>
      )}
    </div>
  );
}

/** The person's choice whether Autopilot may start or restart this issue's lead (#8107). */
function AutopilotToggle({ store, host, folder, issue, answer, onChange }: {
  store: Store; host: string; folder: URLString | undefined; issue: string; answer: WorkLeadAnswer | undefined;
  onChange: (answer: WorkLeadAnswer) => void;
}) {
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<string>();
  const checked = answer?.autopilot === true;
  const toggle = async () => {
    if (!folder) return;
    setSaving(true);
    setProblem(undefined);
    try {
      onChange(await store.link.call("work/set-issue-lead-autopilot", { target: { kind: "issue", ref: issue }, folder, autopilot: !checked }, host));
    } catch (e) {
      setProblem(describe(e));
    } finally {
      setSaving(false);
    }
  };
  return (
    <div class="work-lead-autopilot">
      <label>
        <input type="checkbox" checked={checked} disabled={saving || folder === undefined} onChange={() => void toggle()} />
        {autopilotWords}
      </label>
      {problem && <p class="work-lead-card-problem" role="alert">{autopilotFailedWords(problem)}</p>}
    </div>
  );
}

/** Two sessions claim the issue: new leads wait until a person confirms one, and both chats stay open (#8107). */
function ConflictCard({ store, claims, canReview, onReview }: {
  store: Store; claims: WorkLeadClaim[]; canReview: boolean; onReview: () => void;
}) {
  return (
    <section class="work-lead-card" aria-label={conflictTitle}>
      <div class="work-lead-card-text">
        <h3>{conflictTitle}</h3>
        <p class="work-lead-notice">{conflictNoticeWords}</p>
        <div class="work-lead-claims">
          {claims.map((claim) => (
            <ClaimLink key={claim.session} store={store} claim={claim}
              titled={claims.filter((c) => c.machine === claim.machine).length > 1} />
          ))}
        </div>
        <p>{conflictChooseWords}</p>
      </div>
      {canReview && <button type="button" class="link" onClick={onReview}>{conflictReviewWords}</button>}
    </section>
  );
}

/** Choose one of the issue's existing sessions as its lead (#8107); the other session stays open. */
function LeadReview({ store, host, folder, issue, claims, done, cancel }: {
  store: Store; host: string; folder: URLString | undefined; issue: string; claims: WorkLeadClaim[];
  done: (answer: WorkLeadAnswer) => void; cancel: () => void;
}) {
  const [chosen, setChosen] = useState<UUID | undefined>(claims[0]?.session);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const confirmLead = async () => {
    if (!folder || !chosen) return;
    setBusy(true);
    setProblem(undefined);
    try {
      done(await store.link.call("work/confirm-lead", { target: { kind: "issue", ref: issue }, folder, session: chosen }, host));
    } catch (e) {
      setProblem(describe(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section class="work-lead-card" aria-label={confirmTitle}>
      <div class="work-lead-card-text">
        <h3>{confirmTitle}</h3>
        <p>{confirmNote}</p>
      </div>
      <div class="work-lead-claims" role="radiogroup" aria-label="Existing leads">
        {claims.map((claim) => {
          const chat = chatOfSession(store, claim.session)?.chat;
          const titled = claims.filter((c) => c.machine === claim.machine).length > 1;
          return (
            <div key={claim.session} class="work-lead-claim">
              <label>
                <input type="radio" name={`lead-claim-${issue}`} checked={chosen === claim.session} onChange={() => setChosen(claim.session)} />
                {claimLine(claim, machineName(store, claim.machine), chat?.state, titled ? chat?.title : undefined,
                  titled ? claimTimes(chat) : undefined)}
              </label>
              <ClaimLink store={store} claim={claim} words="Open session" />
            </div>
          );
        })}
      </div>
      {problem && <p class="work-lead-card-problem" role="alert">{confirmFailedWords(problem)}</p>}
      <div class="work-lead-actions">
        <button type="button" class="link" onClick={cancel}>Cancel</button>
        <button type="button" class="prominent" disabled={busy || !chosen || folder === undefined} onClick={() => void confirmLead()}>
          {busy ? confirmingWords : confirmWords}
        </button>
      </div>
    </section>
  );
}

/** A link to one session that claims an issue, where this page can open it. */
function ClaimLink({ store, claim, words, titled }: { store: Store; claim: WorkLeadClaim; words?: string; titled?: boolean }) {
  const at = chatOfSession(store, claim.session);
  const text = words ?? openClaimWords(machineName(store, claim.machine) ?? "another machine", titled ? at?.chat?.title : undefined,
    titled ? claimTimes(at?.chat) : undefined);
  if (!at?.chat) return <span class="quiet" title="The session is on a machine this page cannot open">{text}</span>;
  const chat = at.chat;
  return (
    <button type="button" class="link"
      onClick={() => go({ host: at.host, folder: chat.worktree?.folder || chat.cwd, session: chat.id })}>{text}</button>
  );
}

/** When a claim's chat started and last did anything, where this page has the chat (#8447). */
function claimTimes(chat: { createdAt: WireDate; lastActivityAt: WireDate } | undefined): ClaimTimes | undefined {
  return chat ? { startedAt: fromWireDate(chat.createdAt), activeAt: fromWireDate(chat.lastActivityAt) } : undefined;
}
