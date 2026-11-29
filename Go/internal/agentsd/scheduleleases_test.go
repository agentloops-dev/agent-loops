package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestScheduleLeaseIsConsumedOnceWhenTheClaimReplyIsLost(t *testing.T) {
	t.Parallel()
	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	told, err := json.Marshal(wire.MachineUser{User: "person", Kind: "person"})
	must(t, err)
	d.toldHostUser(told)

	due := time.Now().Truncate(time.Hour).Add(-time.Hour)
	fr := fireRequest{folder: "/project", id: "daily-checks", dueAt: &due}
	w := parseWorkflow("---\nname: Checks\non:\n  - schedule:\n      at: \":00\"\n---\nCheck.\n", fr.id, fr.folder)
	leaseDue := nextSchedule(w, due)
	if leaseDue == nil {
		t.Fatal("no next occurrence")
	}
	d.SetControlAsk(func(_ context.Context, method string, params any) (json.RawMessage, error) {
		claim := params.(wire.WorkflowClaim)
		if method != wire.CallWorkflowsClaimRun.Name || claim.Schedule.NextDue == nil ||
			!claim.Schedule.NextDue.Time().Equal(leaseDue.Time()) {
			t.Errorf("bad reservation request: %s, %+v", method, claim)
		}
		return json.Marshal(wire.WorkflowClaimed{Won: true, Reserved: new(true)})
	})
	if !d.claimSchedule(personalWorkflowFolder, fr, w, nil) {
		t.Fatal("the first claim failed")
	}
	d.SetControlAsk(func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("the control plane did not answer")
	})
	next := leaseDue.Time()
	fr.dueAt = &next
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 2 {
		wg.Go(func() {
			if d.claimSchedule(personalWorkflowFolder, fr, w, nil) {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d offline attempts won, want one", wins.Load())
	}
	d.SetControlAsk(nil)
	if d.claimSchedule(personalWorkflowFolder, fr, w, nil) {
		t.Fatal("the occurrence was still available after its lease was consumed on disk")
	}
}
