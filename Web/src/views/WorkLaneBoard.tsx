import { useEffect, useRef, useState } from "preact/hooks";
import { describe } from "../model/errors";
import { flagOn } from "../model/featureFlags";
import {
  emptyLaneWords, type LaneMember, leadsFlag, leftMembers, leftWords, memberLead, updateWords,
} from "../model/leadTargets";
import { Capability } from "../protocol/capabilities.generated";
import { route, routeHash } from "../route";
import { leadMachine, leadOpens, OpenLead, WorkLeadCard } from "./WorkLeadCard";
import { type PlanningEdit, WorkPlanningPage } from "./WorkPlanningPage";
import type { Store } from "../model/store";
import type { WorkLaneColumn, WorkLaneIssue, WorkLeadAnswer } from "../protocol/generated";
import { type PlanningRecord, PlanningIssue, readyLine, WorkPlanningSplit } from "./WorkPlanningSplit";
import { usePlanningRows } from "./usePlanningRows";

async function readLanes(store: Store, project: string, host: string) {
  const { lanes, resolving } = await store.link.call("work/lane-board", { project }, host);
  return { items: lanes, resolving };
}

/** The members on a page of a lane with its leads (#8106). */
const lanePageSize = 50;

/** A lane as a machine with lane leads read it (#8106): the machine, to start its leads and read its next pages. */
type LaneItem = WorkLaneColumn & {
  host: string;
  leadsUnavailable?: boolean | undefined;
  tracked: Map<string, LaneMember>;
  left: LaneMember[];
};

/** The lanes with the first page of each one's members and their leads (#8106), from a machine that has lead targets;
 *  from one that has not, the lanes as before. One read of the project's leads; no forge call. */
async function readLaneLeads(store: Store, project: string, host: string, previous: readonly LaneItem[]) {
  const leads = store.has(host, Capability.workLeadTargets1);
  const before = new Map(previous.map((lane) => [lane.ref, lane]));
  const checkMembers: Record<string, string[]> = Object.fromEntries(previous
    .filter((lane) => lane.tracked.size > 0).map((lane) => [lane.ref, [...lane.tracked.keys()]]));
  const answer = await store.link.call("work/lane-board", leads ? {
    project, leads: true, page: 1, pageSize: lanePageSize, checkMembers,
  } : { project }, host);
  return {
    items: answer.lanes.map((lane) => readLaneItem(lane, host, answer.leadsUnavailable, before.get(lane.ref))),
    resolving: answer.resolving,
  };
}

export function readLaneItem(lane: WorkLaneColumn, host: string, leadsUnavailable?: boolean, before?: LaneItem): LaneItem {
  const tracked = new Map(before?.tracked);
  const visible = new Set(lane.issues.map((issue) => issue.ref));
  let left = before?.left ?? [];
  if (lane.missingMembers !== undefined) {
    const missing = new Set(lane.missingMembers);
    left = [...tracked.values()].filter((member) => missing.has(member.ref));
  } else if (lane.page && lane.page.total === lane.issues.length) {
    // A full read still confirms departures on older hosts.
    left = leftMembers([...tracked.values()], lane.issues);
  }
  rememberLeads(tracked, lane.issues, leadsUnavailable);
  return { ...lane, host, leadsUnavailable, tracked, left: left.filter((member) => !visible.has(member.ref)) };
}

export function rememberLeads(tracked: Map<string, LaneMember>, issues: WorkLaneIssue[], leadsUnavailable?: boolean) {
  for (const { ref, title, lead } of issues) {
    if (lead && lead.state !== "ended") tracked.set(ref, { ref, title, lead });
    else if (!leadsUnavailable) tracked.delete(ref);
  }
}

export function useLaneBoard(store: Store, project: string, hostKey: string, refresh: number) {
  return usePlanningRows(store, project, hostKey, refresh, readLanes);
}

/** Work ▸ Lanes (#8027): each lane, and the selected one's rationale, document and the open issues its query matches, in
 *  its own order. With the person's lane-leads flag (#8106), the lane lead card over them, and each member's issue lead. */
export function WorkLanesPage({ store }: { store: Store }) {
  if (flagOn(leadsFlag)) {
    return <WorkPlanningPage store={store} kind="lanes" capability={Capability.workLaneBoard1} read={readLaneLeads}
      render={(items, edit) => <WorkPlanningSplit kind="lanes" records={items.map((lane) => laneLeadRecord(lane, edit))} edit={edit}
        initial={route.value.section === "lanes" ? route.value.item : undefined} />} />;
  }
  return <WorkPlanningPage store={store} kind="lanes" capability={Capability.workLaneBoard1} read={readLanes}
    render={(items, edit) => <WorkPlanningSplit kind="lanes" records={items.map(laneRecord)} edit={edit} />} />;
}

export function laneRecord(lane: WorkLaneColumn): PlanningRecord {
  return {
    ref: lane.ref,
    title: lane.title,
    line: lane.readyCount === undefined ? undefined : readyLine(lane.readyCount),
    description: lane.description,
    document: lane.document,
    docRef: lane.docRef,
    issues: lane.issues,
    note: lane.incomplete ? "Results incomplete" : undefined,
  };
}

function laneLeadRecord(lane: LaneItem, edit: PlanningEdit): PlanningRecord {
  const leads = lane.page !== undefined;
  if (!leads) return laneRecord(lane);
  const update = updateWords(edit.reading, edit.at);
  return {
    ...laneRecord(lane),
    empty: emptyLaneWords,
    head: (
      <div class="work-lane-leads">
        {update && <p class="work-planning-note" role="status">{update}</p>}
        {lane.leadsUnavailable && <p class="work-planning-note" role="alert">The project's leads cannot be read now.</p>}
        <LaneLead key={JSON.stringify([lane.host, lane.folder, lane.ref])} lane={lane} edit={edit} />
        {lane.left.map((member) => (
          <p key={member.ref} class="work-planning-note">
            {leftWords(member)} <a href={routeHash({ nav: "work", section: "issue", item: member.ref })}>Open its issue lead</a>.
          </p>
        ))}
      </div>
    ),
    issueTail: (issue) => <MemberLead store={edit.store} issue={issue} />,
    more: lane.page && lane.page.total > lane.issues.length
      ? <LaneMore key={JSON.stringify([edit.project, lane.host, lane.ref, lane.page.membership])} lane={lane} edit={edit} /> : undefined,
  };
}

/** Read the scope status only for the selected lane. The board reads the member leads in batches. */
function LaneLead({ lane, edit }: { lane: LaneItem; edit: PlanningEdit }) {
  const { store, at, reload } = edit;
  const { host, folder, ref } = lane;
  const [answer, setAnswer] = useState<WorkLeadAnswer>();
  const [problem, setProblem] = useState<string>();
  const checksImport = store.has(host, Capability.workLeadMigration1);
  useEffect(() => {
    if (!folder || !checksImport) return;
    let active = true;
    store.link.call("work/lead", { target: { kind: "lane", ref }, folder }, host).then((next) => {
      if (!active) return;
      setAnswer(next);
      setProblem(undefined);
    }).catch((error: unknown) => { if (active) setProblem(describe(error)); });
    return () => { active = false; };
  }, [store, host, folder, ref, checksImport, at]);
  return (
    <>
      {problem && <p class="work-planning-note" role="alert">The lane's lead cannot be read now: {problem}</p>}
      <WorkLeadCard store={store} kind="lane" target={ref} title={`${lane.title} lead`} lead={lane.lead}
        host={host} folder={folder} answer={answer} readProblem={problem} reload={reload} />
    </>
  );
}

/** A member's issue lead (#8106): Open issue lead, Open queued session while it waits, or No issue lead. A lead whose
 *  chat this page does not have shows the card's line, "Session on <machine>", and no button (#8448). */
function MemberLead({ store, issue }: { store: Store; issue: WorkLaneIssue }) {
  const lead = issue.lead;
  const live = lead && lead.state !== "ended" ? lead : undefined;
  const row = memberLead(lead, live ? leadOpens(store, live) : false, live && leadMachine(store, live));
  return (
    <div class="work-planning-session small">
      {live && row.open && <OpenLead store={store} kind="issue" lead={live} link />}
      {row.words && <span class={row.open ? "quiet" : undefined}>{row.words}</span>}
    </div>
  );
}

/** The next pages of a lane's members (#8106), a page of 50 at a time; when the members changed since the first page,
 *  the page reads again from page 1. */
function LaneMore({ lane, edit }: { lane: LaneItem; edit: PlanningEdit }) {
  const current = useRef(lane);
  current.current = lane;
  const [more, setMore] = useState<WorkLaneIssue[]>([]);
  const [page, setPage] = useState(1);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const total = lane.page?.total ?? 0;
  const shown = lane.issues.length + more.length;
  const next = async () => {
    setBusy(true);
    setProblem(undefined);
    try {
      const answer = await edit.store.link.call("work/lane-board", {
        project: edit.project, lane: lane.ref, page: page + 1, pageSize: lanePageSize, leads: true,
        ...lane.page ? { membership: lane.page.membership } : {},
      }, lane.host);
      const column = answer.lanes[0];
      if (!column || column.page?.restarted) {
        edit.reload();
        return;
      }
      rememberLeads(current.current.tracked, column.issues, answer.leadsUnavailable);
      setMore((previous) => [...previous, ...column.issues]);
      setPage(page + 1);
    } catch (e) {
      setProblem(describe(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      {more.length > 0 && (
        <ol start={lane.issues.length + 1}>
          {more.map((issue) => <PlanningIssue key={issue.ref} issue={issue} edit={edit}
            tail={(row) => <MemberLead store={edit.store} issue={row} />} />)}
        </ol>
      )}
      {problem && <p class="work-planning-note" role="alert">{problem}</p>}
      {shown < total && (
        <button type="button" class="work-lane-more" disabled={busy} onClick={() => void next()}>
          {busy ? "Loading…" : `Show more (${shown} of ${total})`}
        </button>
      )}
    </>
  );
}
