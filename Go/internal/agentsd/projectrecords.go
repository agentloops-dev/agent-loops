package agentsd

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A record named by its ID (a forge or lineage node, a meeting, a request, a doc) is checked
// against the project the call is made in (#8959, epic #8952): a call that names a project
// reaches only that project's records, and one for another project's is refused with
// notInProject. A call that names no project (an old client) is not checked, as before.

// notInProject is the failure for a record that is not in the project the call names.
func notInProject(what string) *Error {
	return &Error{Code: wire.FailureNotInProject, Message: what + " is not in this project."}
}

// askedProject is the project a call names: "" for none. A project that is not a project ID is
// invalid params.
func askedProject(project *string) (string, error) {
	if project == nil || *project == "" {
		return "", nil
	}
	if !wire.ValidProjectID(*project) {
		return "", Invalid("%q is not a project id.", *project)
	}
	return *project, nil
}

// folderInProject checks that a record kept in folder is in the project the call names.
func folderInProject(project *string, folder, what string) error {
	id, err := askedProject(project)
	if err != nil || id == "" {
		return err
	}
	if folder == "" || projectOfFolder(folder) != id {
		return notInProject(what)
	}
	return nil
}

// nodesInProject checks that each node is in the project the call names: a session's node
// by its session's folder, and a node on a forge by a folder of its repository that is in
// the project. A node of neither (a commit's or file's ref with no repository) names no
// folder, so it is not refused.
func (d *Daemon) nodesInProject(project *string, nodes ...wire.LineageNode) error {
	id, err := askedProject(project)
	if err != nil || id == "" {
		return err
	}
	var repoProjects map[forgeRepo]map[string]bool
	for _, n := range nodes {
		if n.Kind == lineage.KindSession {
			if !d.sessionNodeIn(n, id) {
				return notInProject(n.Ref)
			}
			continue
		}
		repo, _, ok := repoOfRef(n)
		if !ok {
			continue
		}
		if repoProjects == nil {
			repoProjects = d.repoProjects()
		}
		if !repoProjects[repo][id] {
			return notInProject(n.Ref)
		}
	}
	return nil
}

// sessionNodeIn says if a session's node is a session of a folder in project.
func (d *Daemon) sessionNodeIn(n wire.LineageNode, project string) bool {
	r, ok := lineage.RefOf(n)
	if !ok {
		return false
	}
	folder, err := d.agentFolder(wire.UUID(r.ID))
	return err == nil && projectOfFolder(folder) == project
}

// repoProjects is, for each repository of this machine's folders, the projects of its folders.
func (d *Daemon) repoProjects() map[forgeRepo]map[string]bool {
	out := map[forgeRepo]map[string]bool{}
	for _, f := range d.folderPaths() {
		repo := d.folderRepo(f)
		if repo == (forgeRepo{}) {
			continue
		}
		id := projectOfFolder(f)
		if id == "" {
			continue
		}
		if out[repo] == nil {
			out[repo] = map[string]bool{}
		}
		out[repo][id] = true
	}
	return out
}

// recordKind is how a method names its record, and so how its project is found.
type recordKind int

const (
	recordNode      recordKind = iota // node: a forge or lineage node
	recordBlockedBy                   // node, add and remove: forge/blocked-by
	recordFromTo                      // from and to: a lineage link
	recordNodes                       // nodes: lineage/plan
	recordMeeting                     // meetingID
	recordRequest                     // id: a request
	recordDoc                         // ref: a doc
)

// recordMethods are the methods that name a record by its ID (spike #8953's group 4) and what
// names it. workflows/write is not here: it writes the person's own workflows, which are in
// no project. lineage/sessions names an issue by its number only, so it narrows its answer
// to the project's repositories instead (lineagesessions.go).
var recordMethods = map[string]recordKind{
	wire.CallForgeAddChild.Name:          recordNode,
	wire.CallForgeApprove.Name:           recordNode,
	wire.CallForgeAssign.Name:            recordNode,
	wire.CallForgeBlockedBy.Name:         recordBlockedBy,
	wire.CallForgeCancelAutoMerge.Name:   recordNode,
	wire.CallForgeClose.Name:             recordNode,
	wire.CallForgeComment.Name:           recordNode,
	wire.CallForgeDiff.Name:              recordNode,
	wire.CallForgeHold.Name:              recordNode,
	wire.CallForgeIssue.Name:             recordNode,
	wire.CallForgeLabel.Name:             recordNode,
	wire.CallForgeLabels.Name:            recordNode,
	wire.CallForgeLog.Name:               recordNode,
	wire.CallForgeMerge.Name:             recordNode,
	wire.CallForgePlan.Name:              recordNode,
	wire.CallForgePriority.Name:          recordNode,
	wire.CallForgePull.Name:              recordNode,
	wire.CallForgeReady.Name:             recordNode,
	wire.CallForgeRelease.Name:           recordNode,
	wire.CallForgeRequestChanges.Name:    recordNode,
	wire.CallForgeRerun.Name:             recordNode,
	wire.CallLineageCost.Name:            recordNode,
	wire.CallLineageEnd.Name:             recordFromTo,
	wire.CallLineageEstimate.Name:        recordNode,
	wire.CallLineageFigures.Name:         recordNode,
	wire.CallLineageLink.Name:            recordFromTo,
	wire.CallLineageLinks.Name:           recordNode,
	wire.CallLineagePlan.Name:            recordNodes,
	wire.CallLineageSetEpicEstimate.Name: recordNode,
	wire.CallLineageWalk.Name:            recordNode,
	wire.CallMeetingsAppend.Name:         recordMeeting,
	wire.CallMeetingsRead.Name:           recordMeeting,
	wire.CallMeetingsSegments.Name:       recordMeeting,
	wire.CallMeetingsSetActionItem.Name:  recordMeeting,
	wire.CallMeetingsSetNotes.Name:       recordMeeting,
	wire.CallMeetingsSetSpeaker.Name:     recordMeeting,
	wire.CallMeetingsSetState.Name:       recordMeeting,
	wire.CallRequestsAnswer.Name:         recordRequest,
	wire.CallRequestsDefer.Name:          recordRequest,
	wire.CallRequestsDrop.Name:           recordRequest,
	wire.CallRequestsUndefer.Name:        recordRequest,
	wire.CallDocsRead.Name:               recordDoc,
}

// recordAsk is what the methods of recordMethods say of their record.
type recordAsk struct {
	Project   *string            `json:"project"`
	Node      *wire.LineageNode  `json:"node"`
	From      *wire.LineageNode  `json:"from"`
	To        *wire.LineageNode  `json:"to"`
	Nodes     []wire.LineageNode `json:"nodes"`
	MeetingID wire.UUID          `json:"meetingID"`
	ID        wire.UUID          `json:"id"`
	Ref       string             `json:"ref"`
}

// blockedByAsk is forge/blocked-by's other nodes.
type blockedByAsk struct {
	Add    []wire.LineageNode `json:"add"`
	Remove []wire.LineageNode `json:"remove"`
}

// checkRecordsInProject wraps the handler of each method of recordMethods so that a call that
// names a project is refused notInProject for a record of another project. A call whose params
// do not read is left to its handler, which says what is wrong with them.
func (d *Daemon) checkRecordsInProject() {
	for method, kind := range recordMethods {
		h := d.handlers[method]
		if h == nil {
			continue
		}
		d.handlers[method] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
			var ask recordAsk
			if len(raw) > 0 && json.Unmarshal(raw, &ask) == nil {
				if err := d.recordInProject(kind, &ask, raw); err != nil {
					return nil, err
				}
			}
			return h(ctx, c, raw)
		}
	}
}

// recordInProject checks that the record a call names is in the project it names.
func (d *Daemon) recordInProject(kind recordKind, ask *recordAsk, raw json.RawMessage) error {
	id, err := askedProject(ask.Project)
	if err != nil || id == "" {
		return err
	}
	switch kind {
	case recordNode, recordBlockedBy:
		nodes := []wire.LineageNode{}
		if ask.Node != nil {
			nodes = append(nodes, *ask.Node)
		}
		if kind == recordBlockedBy {
			var more blockedByAsk
			if json.Unmarshal(raw, &more) == nil {
				nodes = append(append(nodes, more.Add...), more.Remove...)
			}
		}
		return d.nodesInProject(ask.Project, nodes...)
	case recordFromTo:
		nodes := []wire.LineageNode{}
		for _, n := range []*wire.LineageNode{ask.From, ask.To} {
			if n != nil {
				nodes = append(nodes, *n)
			}
		}
		return d.nodesInProject(ask.Project, nodes...)
	case recordNodes:
		return d.nodesInProject(ask.Project, ask.Nodes...)
	case recordMeeting:
		// A meeting that is not here is its handler's to say.
		if m, err := d.meetings().Read(ask.MeetingID); err == nil {
			return folderInProject(ask.Project, store.FolderPath(m.Meeting.Folder), "That meeting")
		}
	case recordRequest:
		if r := d.request(ask.ID); r != nil {
			return folderInProject(ask.Project, store.FolderPath(wire.URL(r.Folder)), "That request")
		}
	case recordDoc:
		if folder := d.docFolder(ask.Ref); folder != "" {
			return folderInProject(ask.Project, folder, "That doc")
		}
	}
	return nil
}

// docFolder is the folder a doc's ref is in, by its folder's docs or a connector its Docs slot
// reaches; "" for a ref of none.
func (d *Daemon) docFolder(ref string) string {
	src := d.docsSourcesOf(nil, nil)
	ref = lineage.FullRefText(lineage.KindDoc, ref, "")
	for _, f := range src.folders {
		prefix := d.docRefPrefix(f)
		if len(ref) > len(prefix) && strings.EqualFold(ref[:len(prefix)], prefix) {
			return f
		}
	}
	if c, _, ok := connectorFor(src.connectors, ref); ok {
		return c.folder
	}
	return ""
}
