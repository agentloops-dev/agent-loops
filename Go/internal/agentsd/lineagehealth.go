package agentsd

import (
	"encoding/json"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Health signals (#3585, spec 3579-outer-loop): the health stage of the outer loop, as a
// node.
//
//   - Kind health, ref sentry:<org>/<issue id>, from the sentry events server's
//     health.issue_new and health.issue_regressed (#3583); ref betterstack:<incident id>, from
//     the betterstack events server's health.incident_started (#3655).
//   - Health back into work (#3586): a workflow run that a health.* event started links
//     health started the run's session, and an issue that session works on (the File a bug
//     from Sentry workflow labels its session with the bug it filed or commented on)
//     reports the health signal.
//   - The release a health signal was seen in (seen-in) was removed with deployment (#10661).

// healthPayload is what health.issue_new and health.issue_regressed say.
type healthPayload struct {
	Org   string `json:"org"`
	Issue struct {
		ID string `json:"id"`
	} `json:"issue"`
}

// incidentPayload is what health.incident_started and health.incident_resolved say.
type incidentPayload struct {
	Incident struct {
		ID string `json:"id"`
	} `json:"incident"`
}

// incidentOf is a Better Stack event's payload and its health node.
func incidentOf(e *wire.Event) (incidentPayload, wire.LineageNode, bool) {
	var p incidentPayload
	if e.Name != "health.incident_started" && e.Name != "health.incident_resolved" ||
		json.Unmarshal([]byte(e.Details["payload"]), &p) != nil || p.Incident.ID == "" {
		return p, wire.LineageNode{}, false
	}
	return p, lineage.NodeOf(lineage.KindHealth, wire.Ref{Provider: "betterstack", Type: "incident", ID: p.Incident.ID}), true
}

// healthNode is the health node a health.* event names, from any health source.
func healthNode(e *wire.Event) (wire.LineageNode, bool) {
	if _, n, ok := healthOf(e); ok {
		return n, true
	}
	_, n, ok := incidentOf(e)
	return n, ok
}

// healthOf is a Sentry health.* event's payload and its health node.
func healthOf(e *wire.Event) (healthPayload, wire.LineageNode, bool) {
	var p healthPayload
	if e.Name != "health.issue_new" && e.Name != "health.issue_regressed" ||
		json.Unmarshal([]byte(e.Details["payload"]), &p) != nil || p.Org == "" || p.Issue.ID == "" {
		return p, wire.LineageNode{}, false
	}
	return p, lineage.NodeOf(lineage.KindHealth, wire.Ref{Provider: "sentry", Type: "issue", Topic: strings.ToLower(p.Org), ID: p.Issue.ID}), true
}

// lineageHealthStarted links health started session, for the session a health.* event's
// workflow run started.
func (d *Daemon) lineageHealthStarted(e wire.Event, session wire.UUID) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if health, ok := healthNode(&e); ok {
		d.lineageDo(func() { d.link(health, d.sessionNode(session), lineage.RelStarted, lineage.SourceHelper) })
	}
}

// lineageReportsHealth links issue reports health for each health signal that started the
// session s, which now works on issue. It runs in lineageDo.
func (d *Daemon) lineageReportsHealth(s, issue wire.LineageNode) {
	if issue.Kind != lineage.KindIssue {
		return
	}
	for _, l := range d.lineage().Links(s).Links {
		if l.To == s && l.Rel == lineage.RelStarted && l.From.Kind == lineage.KindHealth {
			d.link(issue, l.From, lineage.RelReports, lineage.SourceAgent)
		}
	}
}
