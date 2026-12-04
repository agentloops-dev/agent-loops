import { useState } from "preact/hooks";
import { describe } from "../model/errors";
import { flagOn } from "../model/featureFlags";
import {
  emptyLaneWords, type LaneMember, leadsFlag, leftMembers, leftWords, memberLeadWords, updateWords, waits,
} from "../model/leadTargets";
import { Capability } from "../protocol/capabilities.generated";
import { route, routeHash } from "../route";
import { WorkLeadCard, OpenLead } from "./WorkLeadCard";
import { type PlanningEdit, WorkPlanningPage } from "./WorkPlanningPage";
import type { Store } from "../model/store";
import type { WorkLaneColumn, WorkLaneIssue } from "../protocol/generated";
import { type PlanningRecord, PlanningIssue, readyLine, WorkPlanningSplit } from "./WorkPlanningSplit";
import { usePlanningRows } from "./usePlanningRows";

async function readLanes(store: Store, project: string, host: string) {
  const { lanes, resolving } = await store.link.call("work/lane-board", { project }, host);
  return { items: lanes, resolving };
}

/** The members on a page of a lane with its leads (#8106). */
const lanePageSize = 50;

/** A lane as a machine with lane leads read it (#8106): the machine, to start its leads and read its next pages. */
type LaneItem = WorkLaneColumn & { host: string; leadsUnavailable?: boolean };

/** The lanes with the first page of each one's members and their leads (#8106), from a machine that has lead targets;
 *  from one that has not, the lanes as before. One read of the project's leads; no forge call. */
async function readLaneLeads(store: Store, project: string, host: string) {
  const leads = store.has(host, Capability.workLeadTargets1);
  const answer = await store.link.call("work/lane-board", leads ? { project, leads: true, page: 1, pageSize: lanePageSize } : { project }, host);
  return {
    items: answer.lanes.map((lane): LaneItem => ({ ...lane, host, ...answer.leadsUnavailable ? { leadsUnavailable: true } : {} })),
    resolving: answer.resolving,
  };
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

// The members of each lane at its last full read, and those that left with an issue lead (#8106): the lane says they
// left, and their lead stays theirs, on the issue's page. Kept while the page is open, as the reads are.
const lastMembers = new Map<string, { membership: string; members: LaneMember[]; left: LaneMember[] }>();

/** The members that left the lane since an earlier read, when this read and the earlier one each had every member. */
export function laneLeft(lane: WorkLaneColumn): LaneMember[] {
  const page = lane.page;
  if (!page || page.total > lane.issues.length) return lastMembers.get(lane.ref)?.left ?? [];
  const kept = lastMembers.get(lane.ref);
  if (kept?.membership === page.membership) return kept.left;
  const now = new Set(lane.issues.map((issue) => issue.ref));
  const left = kept ? [...kept.left.filter((member) => !now.has(member.ref)), ...leftMembers(kept.members, lane.issues)] : [];
  lastMembers.set(lane.ref, { membership: page.membership, left, members: lane.issues.map(({ ref, title, lead }) => ({ ref, title, lead })) });
  return left;
}

function laneLeadRecord(lane: LaneItem, edit: PlanningEdit): PlanningRecord {
  const leads = lane.page !== undefined;
  if (!leads) return laneRecord(lane);
  const left = laneLeft(lane);
  const folder = lane.folder;
  const update = updateWords(edit.reading, edit.at);
  return {
    ...laneRecord(lane),
    empty: emptyLaneWords,
    head: (
      <div class="work-lane-leads">
        {update && <p class="work-planning-note" role="status">{update}</p>}
        {lane.leadsUnavailable && <p class="work-planning-note" role="alert">The project's leads cannot be read now.</p>}
        <WorkLeadCard store={edit.store} kind="lane" target={lane.ref} title={`${lane.title} lead`} lead={lane.lead}
          host={lane.host} folder={folder} reload={edit.reload} />
        {left.map((member) => (
          <p key={member.ref} class="work-planning-note">
            {leftWords(member)} <a href={routeHash({ nav: "work", section: "issue", item: member.ref })}>Open its issue lead</a>.
          </p>
        ))}
      </div>
    ),
    issueTail: (issue) => <MemberLead store={edit.store} issue={issue} />,
    more: lane.page && lane.page.total > lane.issues.length
      ? <LaneMore key={lane.page.membership} lane={lane} edit={edit} /> : undefined,
  };
}

/** A member's issue lead (#8106): Open issue lead, Open queued session while it waits, or No issue lead. */
function MemberLead({ store, issue }: { store: Store; issue: WorkLaneIssue }) {
  const lead = issue.lead;
  return (
    <div class="work-planning-session small">
      {lead && lead.state !== "ended" ? <OpenLead store={store} kind="issue" lead={lead} link />
        : <span>{memberLeadWords(lead)}</span>}
      {lead && waits(lead) && <span class="quiet">{memberLeadWords(lead)}</span>}
    </div>
  );
}

/** The next pages of a lane's members (#8106), a page of 50 at a time; when the members changed since the first page,
 *  the page reads again from page 1. */
function LaneMore({ lane, edit }: { lane: LaneItem; edit: PlanningEdit }) {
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
