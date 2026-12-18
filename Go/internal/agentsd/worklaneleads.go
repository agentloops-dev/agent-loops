package agentsd

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/leadtargets"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The lane board's target, pages and leads (#8106, build step 3 of #7946). A caller that asks
// for none of them gets the board as before.

const (
	// lanePageSize is a page's members when the caller gives no size; laneMostPageSize is the most.
	lanePageSize     = 50
	laneMostPageSize = 100
)

// laneFolders is, for each planning scope of the project (a repo, or a folder with no remote),
// the first of this machine's folders on it: where a lane's leads start.
func (d *Daemon) laneFolders(project string, st lineage.Store) map[string]string {
	out := map[string]string{}
	folders := d.folderPaths()
	slices.Sort(folders)
	for _, folder := range folders {
		if projectOfFolder(folder) != project {
			continue
		}
		ref, err := wire.ParseRef(d.docRefPrefix(folder) + "-")
		if err != nil {
			continue
		}
		ref.Type = lineage.KindLane
		scope := planningScope(st.Canon(lineage.NodeOf(lineage.KindLane, ref)).Ref)
		if _, ok := out[scope]; !ok {
			out[scope] = folder
		}
	}
	return out
}

// laneMembership names a column's members, in any order: a page sent with an older one starts
// again from page 1.
func laneMembership(issues []wire.WorkLaneIssue) string {
	refs := make([]string, 0, len(issues))
	for _, issue := range issues {
		refs = append(refs, issue.Ref)
	}
	slices.Sort(refs)
	h := sha256.New()
	for _, ref := range refs {
		h.Write([]byte(ref))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// pageLane keeps one page of the column's members. The order is the lane's (forge/next's, which
// ends on the issue's number); equal keys keep the ref order, so a page is the same each read.
func pageLane(lane *wire.WorkLaneColumn, r wire.WorkLaneBoardRequest) {
	size := int64(lanePageSize)
	if r.PageSize != nil && *r.PageSize > 0 {
		size = min(*r.PageSize, laneMostPageSize)
	}
	page := int64(1)
	if r.Page != nil {
		page = max(*r.Page, 1)
	}
	membership := laneMembership(lane.Issues)
	restarted := r.Membership != nil && *r.Membership != "" && *r.Membership != membership
	if restarted {
		page = 1
	}
	total := int64(len(lane.Issues))
	from := min((page-1)*size, total)
	lane.Issues = lane.Issues[from:min(from+size, total)]
	lane.Page = &wire.WorkLanePage{Page: page, PageSize: size, Total: total, Membership: membership}
	if restarted {
		lane.Page.Restarted = new(true)
	}
}

// laneLeadBatch is the columns of one scope, and the targets whose leads they show.
type laneLeadBatch struct {
	scope   admissionScope
	targets []leadtargets.Target
	lanes   []int
}

// joinLaneLeads gives each column its folder, and the column and each member issue on its page
// their live lead: one read of each scope's leads, with no forge call. false says a scope's
// leads could not be read; the columns of that scope have no lead.
func (d *Daemon) joinLaneLeads(project string, st lineage.Store, lanes []wire.WorkLaneColumn) bool {
	all := true
	for _, b := range d.laneLeadBatches(project, st, lanes) {
		leads, ok := d.lookupLeads(b.scope, b.targets)
		if !ok {
			all = false
			continue
		}
		for _, i := range b.lanes {
			setLaneLeads(&lanes[i], leads)
		}
	}
	return all
}

// laneLeadBatches gives each column with a folder of this machine its folder, and groups the
// columns by the scope of that folder.
func (d *Daemon) laneLeadBatches(project string, st lineage.Store, lanes []wire.WorkLaneColumn) []*laneLeadBatch {
	folders := d.laneFolders(project, st)
	byScope := map[string]*laneLeadBatch{}
	var out []*laneLeadBatch
	for i := range lanes {
		lane := &lanes[i]
		folder, ok := folders[planningScope(lane.Ref)]
		if !ok {
			continue
		}
		lane.Folder = new(store.FolderURL(folder))
		scope := d.admissionScope(folder)
		b := byScope[scope.key]
		if b == nil {
			b = &laneLeadBatch{scope: scope}
			byScope[scope.key] = b
			out = append(out, b)
		}
		b.lanes = append(b.lanes, i)
		b.targets = append(b.targets, leadtargets.Target{Kind: leadtargets.KindLane, Ref: lane.Ref})
		for _, issue := range lane.Issues {
			b.targets = append(b.targets, leadtargets.Target{Kind: leadtargets.KindIssue, Ref: issue.Ref})
		}
	}
	return out
}

// lookupLeads reads the live leads of targets from the scope's authority with one call (#8442):
// each call reads the scope's whole record, and on the control plane its joined folders too. Up
// to MaxLookup targets it is a lookup-many, which answers with their leads alone; a larger board
// (many lanes, or pages of 100) takes one snapshot of the scope's leads, at most MaxLeads, and
// keeps the live leads of its targets.
func (d *Daemon) lookupLeads(scope admissionScope, targets []leadtargets.Target) (map[leadtargets.Target]wire.WorkLead, bool) {
	targets = uniqueTargets(targets)
	request := leadtargets.Request{Operation: leadtargets.OpLookupMany, Targets: targets}
	if len(targets) > leadtargets.MaxLookup {
		request = leadtargets.Request{Operation: leadtargets.OpSnapshot, All: true}
	}
	answer, err := d.leadCall(scope, request)
	if err == nil {
		err = answer.Err()
	}
	if err != nil {
		return nil, false
	}
	wanted := make(map[leadtargets.Target]bool, len(targets))
	for _, t := range targets {
		wanted[t] = true
	}
	leads := map[leadtargets.Target]wire.WorkLead{}
	for i := range answer.Leads {
		lead := &answer.Leads[i]
		if wanted[lead.Target] && lead.Live() {
			leads[lead.Target] = workLeadOf(*lead)
		}
	}
	return leads, true
}

func setLaneLeads(lane *wire.WorkLaneColumn, leads map[leadtargets.Target]wire.WorkLead) {
	if lead, there := leads[leadtargets.Target{Kind: leadtargets.KindLane, Ref: lane.Ref}]; there {
		lane.Lead = &lead
	}
	for j := range lane.Issues {
		if lead, there := leads[leadtargets.Target{Kind: leadtargets.KindIssue, Ref: lane.Issues[j].Ref}]; there {
			lane.Issues[j].Lead = &lead
		}
	}
}

func uniqueTargets(targets []leadtargets.Target) []leadtargets.Target {
	seen := map[leadtargets.Target]bool{}
	out := targets[:0:0]
	for _, t := range targets {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
