package agentsd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// issueLaneInput contains the fields a lane query can use. A draft can supply
// these fields before the forge assigns the issue a ref.
type issueLaneInput struct {
	repo            forgeRepo
	state           string
	labels          []string
	labelsTruncated bool
	hasParent       *bool
}

// resolveIssueLane accepts the lane documents in the issue's project. An explicit
// ref takes precedence over queries. A missing result includes the reason.
func (c *laneFilterCache) resolveIssueLane(issue *issueLaneInput, explicit string, lanes []lineage.Snapshot) (ref, reason string) {
	if explicit != "" {
		return explicit, ""
	}
	if issue.repo.forge != "github" {
		return "", "Lane queries are unavailable for this forge."
	}
	if issue.state != lineage.SnapshotOpen && issue.state != lineage.SnapshotClosed {
		return "", "The issue state is unknown or the issue was deleted."
	}

	uncertain := false
	for i := range lanes {
		lane := &lanes[i]
		if lane.Type != lineage.KindLane || lane.State != lineage.SnapshotOpen {
			continue
		}
		match, unknown := c.matchIssueLane(issue, *lane)
		uncertain = uncertain || unknown
		if match {
			if ref != "" && ref != lane.Ref {
				return "", "More than one lane query matches the issue."
			}
			ref = lane.Ref
		}
	}
	if uncertain {
		return "", "The issue labels are incomplete, so the lane cannot be determined."
	}
	if ref == "" {
		return "", "No lane query matches the issue."
	}
	return ref, ""
}

func (c *laneFilterCache) matchIssueLane(issue *issueLaneInput, lane lineage.Snapshot) (match, uncertain bool) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	filter, err := c.filter(&lane)
	if err != nil || !strings.EqualFold(filter.topic, issue.repo.path) {
		return false, false
	}
	return filter.matches(issue.state, issue.labels, issue.labelsTruncated, issue.hasParent)
}

// stampIssuePlanning adds attribution to a draft body. The caller supplies the goal
// refs and optional explicit lane. If no lane can be determined, the goals still
// appear in the body and the caller gets the reason for the missing lane.
func (c *laneFilterCache) stampIssuePlanning(body string, goals []string, explicitLane string, issue *issueLaneInput, lanes []lineage.Snapshot) (stamped, reason string, err error) {
	lines := make([]string, 0, len(goals)+1)
	seen := make(map[string]bool, len(goals))
	for _, goal := range goals {
		ref, err := issuePlanningRef(goal, lineage.KindGoal)
		if err != nil {
			return body, "", err
		}
		if !seen[ref] {
			lines = append(lines, "Goal: "+ref)
			seen[ref] = true
		}
	}

	lane, reason := c.resolveIssueLane(issue, explicitLane, lanes)
	if lane != "" {
		ref, err := issuePlanningRef(lane, lineage.KindLane)
		if err != nil {
			return body, "", err
		}
		lines = append(lines, "Lane: "+ref)
	}
	if len(lines) == 0 {
		return body, reason, nil
	}
	if body != "" {
		body += "\n\n"
	}
	return body + strings.Join(lines, "\n"), reason, nil
}

func issuePlanningRef(raw, kind string) (string, error) {
	ref, err := wire.ParseRef(raw)
	if err != nil || ref.Type != kind || ref.Topic == "" || !planningSlug.MatchString(ref.ID) {
		return "", fmt.Errorf("expected a full %s ref, got %q", kind, raw)
	}
	return ref.String(), nil
}

// Agents choose a goal from its intended outcome and success criteria. This also
// covers writes that go directly to a forge, outside the hosted GitHub connector.
const issuePlanningBrief = "Before you file an issue, read the applicable goal and lane documents in " +
	"docs/goals and docs/lanes (planning/goals and planning/lanes in a project that has not moved them). " +
	"Add a Goal: line with the full goal ref for each goal the issue serves. " +
	"Add a Lane: line with the full lane ref if a lane is explicitly chosen or exactly one lane query " +
	"matches the new issue. Use the refs from the documents and leave uncertain attribution open."

func (d *Daemon) attributeNewIssue(repo forgeRepo, labels []string, body string, parent wire.LineageNode) string {
	st := d.lineage()
	goals, lanes := d.issuePlanningDocs(repo, st)
	if len(goals) == 0 && len(lanes) == 0 {
		return body
	}
	// Existing references already carry attribution. Leave them in place.
	hasGoal := false
	for _, edge := range lineageForgeEdges(wire.ForgeItem{}, wire.ForgeItemDetail{Body: body}, nil) {
		switch edge.To.Kind {
		case lineage.KindGoal:
			hasGoal = true
		case lineage.KindLane:
			lanes = nil
		}
	}
	var selected []string
	if !hasGoal {
		if parent.Ref != "" {
			for _, edge := range st.ActiveFrom(st.Canon(parent), lineage.RelReferences) {
				if edge.To.Kind == lineage.KindGoal && slices.Contains(goals, edge.To.Ref) {
					selected = append(selected, edge.To.Ref)
				}
			}
		}
		if len(selected) == 0 && len(goals) == 1 {
			selected = goals
		}
	}
	slices.Sort(selected)
	input := issueLaneInput{repo: repo, state: lineage.SnapshotOpen, labels: labels, hasParent: new(parent.Ref != "")}
	stamped, _, err := d.laneFilters.stampIssuePlanning(body, selected, "", &input, lanes)
	if err != nil {
		return body
	}
	return stamped
}

// The repo's documents and the documents in its project can describe the new issue.
func (d *Daemon) issuePlanningDocs(repo forgeRepo, st lineage.Store) ([]string, []lineage.Snapshot) {
	prefix := repo.forge + ":"
	goalScopes := map[string]bool{prefix + "goal:" + repo.path: true}
	laneScopes := map[string]bool{prefix + "lane:" + repo.path: true}
	if folder := d.repoFolder(repo); folder != "" {
		if project := projectOfFolder(folder); project != "" {
			for scope := range d.planningScopes(project, lineage.KindGoal, st) {
				goalScopes[scope] = true
			}
			for scope := range d.planningScopes(project, lineage.KindLane, st) {
				laneScopes[scope] = true
			}
		}
	}
	var goals []string
	var lanes []lineage.Snapshot
	list := st.Snapshots()
	for i := range list {
		doc := &list[i]
		if doc.State != lineage.SnapshotOpen {
			continue
		}
		scope := planningScope(doc.Ref)
		switch {
		case doc.Type == lineage.KindGoal && goalScopes[scope]:
			goals = append(goals, doc.Ref)
		case doc.Type == lineage.KindLane && laneScopes[scope]:
			lanes = append(lanes, *doc)
		}
	}
	return goals, lanes
}

// Preserve the upstream tool's arguments and validation. Only its create action
// may get a body before the hosted connector sends the request to GitHub.
func (d *Daemon) stampGitHubIssueCall(params json.RawMessage) json.RawMessage {
	var call map[string]json.RawMessage
	var args map[string]json.RawMessage
	if json.Unmarshal(params, &call) != nil || json.Unmarshal(call["arguments"], &args) != nil {
		return params
	}
	var draft struct {
		Method string
		Owner  string
		Repo   string
		Body   string
		Labels []string
	}
	if json.Unmarshal(call["arguments"], &draft) != nil || draft.Method != "create" || draft.Owner == "" || draft.Repo == "" {
		return params
	}
	repo := forgeRepo{"github", strings.ToLower(draft.Owner + "/" + draft.Repo)}
	body := d.attributeNewIssue(repo, draft.Labels, draft.Body, wire.LineageNode{})
	if body == draft.Body {
		return params
	}
	args["body"], _ = json.Marshal(body)
	call["arguments"], _ = json.Marshal(args)
	stamped, _ := json.Marshal(call)
	return stamped
}
