package agentsd

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A wait only the connected person can settle (#3051) shows as needing them, as a
// question does, where an ordinary wait on events only shows as Waiting.
func TestAWaitForThePersonNeedsAttention(t *testing.T) {
	t.Parallel()

	id := wire.UUID("A0000000-0000-4000-8000-000000000001")
	yes := true
	personWait := &wire.EventWait{ID: wire.UUID("B0000000-0000-4000-8000-000000000001"),
		Patterns: []wire.EventPattern{{Name: "review.requested"}}, ForPerson: &yes}
	otherWait := &wire.EventWait{ID: wire.UUID("B0000000-0000-4000-8000-000000000002"),
		Patterns: []wire.EventPattern{{Name: "pr.merged"}}}
	for _, c := range []struct {
		name  string
		agent wire.Agent
		want  string
	}{
		{"finished, waiting for the person", wire.Agent{ID: id, State: wire.AgentStateFinished, EndedReason: reason(wire.EndedReasonEndTurn), EventWait: personWait}, "needsAttention"},
		{"finished, waiting on an ordinary event", wire.Agent{ID: id, State: wire.AgentStateFinished, EndedReason: reason(wire.EndedReasonEndTurn), EventWait: otherWait}, "waiting"},
		{"finished, a wait for the person already ended", wire.Agent{ID: id, State: wire.AgentStateFinished, EndedReason: reason(wire.EndedReasonEndTurn),
			EventWait: &wire.EventWait{ID: personWait.ID, Patterns: personWait.Patterns, ForPerson: &yes, Ending: &wire.EventWaitEnding{TimedOut: &struct{}{}}}}, "finished"},
	} {
		if got := Group(&c.agent); got != c.want {
			t.Errorf("%s: Group() = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestIsForPersonEvent(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		want bool
	}{
		{"review.requested", true},
		{"issue.assigned", true},
		{"pr.merged", false},
		{"issue.commented", false},
	} {
		if got := isForPersonEvent(c.name); got != c.want {
			t.Errorf("isForPersonEvent(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

// A session whose next turn project admission refused (#8418) waits for a place and runs by
// itself when one is free: Waiting, not Done or Paused, whatever its last turn said.
func TestASessionRefusedAPlaceIsWaiting(t *testing.T) {
	t.Parallel()

	id := wire.UUID("A0000000-0000-4000-8000-000000000002")
	why := "too many starts in the last 24 hours"
	done := &wire.WorkReport{Outcome: wire.WorkOutcomeDone}
	ask := &wire.WorkReport{Outcome: wire.WorkOutcomeNeedsAnswer}
	for _, c := range []struct {
		name  string
		agent wire.Agent
		want  string
	}{
		{"finished, done, refused a place", wire.Agent{ID: id, State: wire.AgentStateFinished, Report: done, CapacityWait: &why}, "waiting"},
		{"finished, asked a question, refused a place", wire.Agent{ID: id, State: wire.AgentStateFinished, Report: ask, CapacityWait: &why}, "waiting"},
		{"stopped by the person, refused a place", wire.Agent{ID: id, State: wire.AgentStateStopped, EndedReason: reason(wire.EndedReasonCancelled), CapacityWait: &why}, "waiting"},
		{"running after a wait", wire.Agent{ID: id, State: wire.AgentStateRunning, CapacityWait: &why}, "running"},
		{"finished, done, no wait", wire.Agent{ID: id, State: wire.AgentStateFinished, Report: done}, "finished"},
	} {
		if got := Group(&c.agent); got != c.want {
			t.Errorf("%s: Group() = %s, want %s", c.name, got, c.want)
		}
	}
}
