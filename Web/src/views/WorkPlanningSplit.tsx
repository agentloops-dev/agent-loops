// Work ▸ Goals and Work ▸ Lanes (#8027): the list of goals or lanes, and the selected one's
// title, description, document and ordered open issues. Wide, the list is a column at the left
// and the detail fills the rest; under 700 px the list fills the page, and a selection opens the
// detail at full width with Back to the list. The description is the goal's intended outcome or
// the lane's rationale, and the document is the rest of the file, so no prose shows twice.
import { useState } from "preact/hooks";
import { shortRef } from "../model/work";
import type { WorkLaneIssue } from "../protocol/generated";
import { type PageLinks, renderMarkdown } from "../render/markdown";
import { go, routeHash } from "../route";
import { Icon } from "./Icon";
import { LeadState } from "./WorkPlan";
import { OnHoldChip, PriorityChip } from "./WorkParts";

export interface PlanningRecord {
  ref: string;
  title: string;
  /** The row's second line: "2 of 5 done · In progress", "3 open issues". */
  line: string;
  description?: string | undefined;
  document?: string | undefined;
  issues: WorkLaneIssue[];
  /** A line over the issues, as "Results incomplete". */
  note?: string | undefined;
  /** The document as Docs names it (`<forge>:doc:<repo>#<path>`), which a relative link in it is read against (#8175). */
  docRef?: string | undefined;
}

/** A relative link in the document opens the document it names in Docs (#8175); with no ref, it stays words. */
export function planningLinks(docRef: string | undefined): PageLinks | undefined {
  const hash = docRef?.indexOf("#") ?? -1;
  if (!docRef || hash < 0 || hash === docRef.length - 1) return undefined;
  return {
    document: docRef.slice(hash + 1),
    open: (path) => go({ nav: "work", section: "docs", item: docRef.slice(0, hash + 1) + path }),
  };
}

export function WorkPlanningSplit({ kind, records }: { kind: "goals" | "lanes"; records: PlanningRecord[] }) {
  const [selection, setSelection] = useState<string>();
  // On a narrow page, whether the detail is open over the list.
  const [opened, setOpened] = useState(false);
  const selected = records.find((record) => record.ref === selection) ?? records[0];
  const name = kind === "goals" ? "Goals" : "Lanes";
  return (
    <div class="work-planning" data-opened={opened ? "" : undefined}>
      <ul class="work-planning-list" aria-label={name}>
        {records.map((record) => (
          <li key={record.ref}>
            <button type="button" class={record.ref === selected?.ref ? "work-planning-row chosen" : "work-planning-row"}
              aria-current={record.ref === selected?.ref ? "true" : undefined}
              onClick={() => { setSelection(record.ref); setOpened(true); }}>
              <strong>{record.title}</strong>
              <span>{record.line}</span>
            </button>
          </li>
        ))}
      </ul>
      {selected && <PlanningDetail key={selected.ref} name={name} record={selected} back={() => setOpened(false)} />}
    </div>
  );
}

function PlanningDetail({ name, record, back }: { name: string; record: PlanningRecord; back: () => void }) {
  return (
    <article class="work-planning-detail" aria-labelledby="work-planning-title">
      <button type="button" class="work-planning-back" onClick={back}>
        <Icon name="chevron-left" />{name}
      </button>
      <h2 id="work-planning-title">{record.title}</h2>
      {record.description && <div class="markdown work-planning-description">{renderMarkdown(record.description, undefined, undefined, undefined, planningLinks(record.docRef))}</div>}
      {record.document && <div class="markdown work-planning-document">{renderMarkdown(record.document, undefined, undefined, undefined, planningLinks(record.docRef))}</div>}
      <section class="work-planning-issues" aria-labelledby="work-planning-issues-title">
        <h3 id="work-planning-issues-title">Open issues</h3>
        {record.note && <p class="work-planning-note">{record.note}</p>}
        {record.issues.length === 0
          ? <p class="work-planning-empty">No open issues</p>
          : <ol>{record.issues.map((issue) => <PlanningIssue key={issue.ref} issue={issue} />)}</ol>}
      </section>
    </article>
  );
}

function PlanningIssue({ issue }: { issue: WorkLaneIssue }) {
  return (
    <li>
      <a href={routeHash({ nav: "work", section: "issue", item: issue.ref })}>{issue.title || issue.ref}</a>
      <div class="work-lane-tags">
        <span class="work-planning-ref">{shortRef(issue.ref)}</span>
        {/* Its state as Work ▸ Next shows it (#8027): the priority, on hold, then blocked. */}
        <PriorityChip priority={issue.priority} />
        <OnHoldChip onHold={issue.onHold} />
        {issue.blocked && <span>Blocked</span>}
        {issue.blockers.map((blocker) => [
          blocker.unresolved && <span key={blocker.ref}>Blocker pending · {shortRef(blocker.ref)}</span>,
          ...blocker.lanes.map((lane) => <span key={`${blocker.ref} ${lane.ref}`}>Blocked by {lane.title}</span>),
        ])}
      </div>
      {/* Its open sessions (#8027): the title and the state, as the Plan's lead line says them. */}
      {issue.sessions?.map((session) => (
        <div key={session.id} class="work-planning-session small">“{session.title}” <LeadState state={session.state} /></div>
      ))}
    </li>
  );
}

