package agentsd

import (
	"fmt"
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
}

// resolveIssueLane accepts the lane documents in the issue's project. An explicit
// ref takes precedence over queries. A missing result includes the reason.
func (c *laneFilterCache) resolveIssueLane(issue issueLaneInput, explicit string, lanes []lineage.Snapshot) (ref, reason string) {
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
	for _, lane := range lanes {
		if lane.Type != lineage.KindLane || lane.State != lineage.SnapshotOpen {
			continue
		}
		filter, err := c.filter(lane)
		if err != nil || !strings.EqualFold(filter.topic, issue.repo.path) {
			continue
		}
		match, unknown := filter.matches(issue.state, issue.labels, issue.labelsTruncated)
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

// stampIssuePlanning adds attribution to a draft body. The caller supplies the goal
// refs and optional explicit lane. If no lane can be determined, the goals still
// appear in the body and the caller gets the reason for the missing lane.
func (c *laneFilterCache) stampIssuePlanning(body string, goals []string, explicitLane string, issue issueLaneInput, lanes []lineage.Snapshot) (stamped, reason string, err error) {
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
