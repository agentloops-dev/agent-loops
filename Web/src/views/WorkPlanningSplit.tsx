// Work ▸ Goals and Work ▸ Lanes (#8027): the list of goals or lanes, and the selected one's
// title, description, document and ordered open issues. Wide, the list is a column at the left
// and the detail fills the rest; under 700 px the list fills the page, and a selection opens the
// detail at full width with Back to the list. The description is the goal's intended outcome or
// the lane's rationale, and the document is the rest of the file, so no prose shows twice.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { describe } from "../model/errors";
import { couldNotSetPriority, holdToggleWords, priorityChoices, priorityChoiceWords, priorityTitle } from "../model/forgeNextOrder";
import { shortRef } from "../model/work";
import type { WorkLaneIssue } from "../protocol/generated";
import { type PageLinks, renderMarkdown } from "../render/markdown";
import { go, routeHash } from "../route";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { Icon } from "./Icon";
import type { PlanningEdit } from "./WorkPlanningPage";
import { LeadState } from "./WorkPlan";
import { OnHoldChip, PriorityChip } from "./WorkParts";

export interface PlanningRecord {
  ref: string;
  title: string;
  /** The ready count, when the issue rows are available. */
  line?: string | undefined;
  description?: string | undefined;
  document?: string | undefined;
  issues: WorkLaneIssue[];
  /** A line over the issues, as "Results incomplete". */
  note?: string | undefined;
  /** The document as Docs names it (`<forge>:doc:<repo>#<path>`), which a relative link in it is read against (#8175). */
  docRef?: string | undefined;
  /** Over the description (#8106): the lane lead card, its Last update and the members that left. */
  head?: ComponentChildren;
  /** After an issue row's tags (#8106): its issue lead. */
  issueTail?: ((issue: WorkLaneIssue) => ComponentChildren) | undefined;
  /** Under the issues (#8106): the members' next pages. */
  more?: ComponentChildren;
  /** The words for no issues; "No open issues" when absent. */
  empty?: string | undefined;
}

export function readyLine(count: number): string {
  return count === 1 ? "1 issue ready" : `${count} issues ready`;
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

export function WorkPlanningSplit({ kind, records, edit, initial }: {
  kind: "goals" | "lanes"; records: PlanningRecord[]; edit?: PlanningEdit; initial?: string | undefined;
}) {
  const [selection, setSelection] = useState<string | undefined>(initial);
  // On a narrow page, whether the detail is open over the list; a linked lane opens it.
  const [opened, setOpened] = useState(initial !== undefined);
  useEffect(() => {
    if (initial === undefined) return;
    setSelection(initial);
    setOpened(true);
  }, [initial]);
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
              {record.line && <span>{record.line}</span>}
            </button>
          </li>
        ))}
      </ul>
      {selected && <PlanningDetail key={selected.ref} name={name} record={selected} back={() => setOpened(false)} edit={edit} />}
    </div>
  );
}

function PlanningDetail({ name, record, back, edit }: { name: string; record: PlanningRecord; back: () => void; edit: PlanningEdit | undefined }) {
  return (
    <article class="work-planning-detail" aria-labelledby="work-planning-title">
      <button type="button" class="work-planning-back" onClick={back}>
        <Icon name="chevron-left" />{name}
      </button>
      <h2 id="work-planning-title">{record.title}</h2>
      {record.head}
      {record.description && <div class="markdown work-planning-description">{renderMarkdown(record.description, undefined, undefined, undefined, planningLinks(record.docRef))}</div>}
      {record.document && <div class="markdown work-planning-document">{renderMarkdown(record.document, undefined, undefined, undefined, planningLinks(record.docRef))}</div>}
      <section class="work-planning-issues" aria-labelledby="work-planning-issues-title">
        <h3 id="work-planning-issues-title">Open issues</h3>
        {record.note && <p class="work-planning-note">{record.note}</p>}
        {record.issues.length === 0
          ? <p class="work-planning-empty">{record.empty ?? "No open issues"}</p>
          : <ol>{record.issues.map((issue) => <PlanningIssue key={issue.ref} issue={issue} edit={edit} tail={record.issueTail} />)}</ol>}
        {record.more}
      </section>
    </article>
  );
}

/** An issue row's right-click menu (#8239), as Work ▸ Issues has (#6192): Priority (High, Medium, None, Low) and On hold. A
 * choice shows at once and writes with forge/priority or forge/hold; a failed write puts the old value back and says why. */
export function PlanningIssue({ issue, edit, tail }: {
  issue: WorkLaneIssue; edit: PlanningEdit | undefined; tail?: ((issue: WorkLaneIssue) => ComponentChildren) | undefined;
}) {
  const [shown, setShown] = useState<{ priority: WorkLaneIssue["priority"]; onHold: boolean | undefined }>(
    { priority: issue.priority, onHold: issue.onHold });
  const [problem, setProblem] = useState<string>();
  // The read after a write has the forge's own value.
  useEffect(() => setShown({ priority: issue.priority, onHold: issue.onHold }), [issue.priority, issue.onHold]);
  const node = { kind: "issue", ref: issue.ref };
  const write = async (method: "forge/priority" | "forge/hold", params: object, to: typeof shown) => {
    if (!edit?.host) return;
    const old = shown;
    setProblem(undefined);
    setShown(to);
    try {
      await edit.store.link.call(method, params as never, edit.host);
      edit.reload();
    } catch (e) {
      setShown(old);
      setProblem(`${couldNotSetPriority}: ${describe(e)}`);
    }
  };
  const menu = (): MenuItem[] => edit?.host ? [
    { label: priorityTitle, heading: true, run: () => {} },
    ...priorityChoices.map((choice): MenuItem => ({
      label: priorityChoiceWords(choice), checked: choice === shown.priority || (!choice && !shown.priority),
      run: () => { if (choice !== shown.priority) void write("forge/priority", choice ? { node, priority: choice } : { node }, { ...shown, priority: choice }); },
    })),
    { label: holdToggleWords, checked: shown.onHold === true,
      run: () => void write("forge/hold", { node, on: shown.onHold !== true }, { ...shown, onHold: shown.onHold !== true }) },
  ] : [];
  return (
    <li onContextMenu={(e) => openContextMenu(e, menu())} onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, menu()); }} {...holdForMenu(menu)}>
      <a href={routeHash({ nav: "work", section: "issue", item: issue.ref })}>{issue.title || issue.ref}</a>
      <div class="work-lane-tags">
        <span class="work-planning-ref">{shortRef(issue.ref)}</span>
        <PriorityChip priority={shown.priority} />
        <OnHoldChip onHold={shown.onHold} />
      </div>
      {tail?.(issue)}
      {problem && <p class="work-planning-note" role="alert">{problem}</p>}
      {/* Its open sessions (#8027): the title and the state, as the Plan's lead line says them. */}
      {issue.sessions?.map((session) => (
        <div key={session.id} class="work-planning-session small">“{session.title}” <LeadState state={session.state} /></div>
      ))}
    </li>
  );
}

