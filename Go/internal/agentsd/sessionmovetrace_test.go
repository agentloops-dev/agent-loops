package agentsd

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// TestSessionMoveLostAnswerTrace is the TLA+ trace check of a move whose answer is lost
// (specs/058-control-plane/model, #8043): the machine there restores the session, its
// answer does not come back, and this machine keeps the session too. It logs one TLC row
// per observation for validate-trace.sh; the model's OneHome fails on the last one.
func TestSessionMoveLostAnswerTrace(t *testing.T) {
	t.Parallel()

	here, there, c, _ := movingPairWith(t, nil, true)
	src := repo(t)
	sendGit(t, src, nil, "checkout", "-q", "-b", "fix-login")
	must(t, os.WriteFile(filepath.Join(src, "notes.txt"), []byte("not committed\n"), 0o600))
	a := seeded(t, here, src, nil)
	folder := filepath.Join(canonical(t.TempDir()), "app")

	row := func(actions []string, pc string) {
		t.Helper()
		quoted := make([]string, len(actions))
		for i, s := range actions {
			quoted[i] = strconv.Quote(s)
		}
		mine, theirs := here.Store.Agent(a.ID), there.Store.Agent(a.ID)
		runs := func(x *wire.Agent) bool { return x != nil && inFlight(x.State) }
		t.Log("TLC row [actions |-> <<" + strings.Join(quoted, ", ") + ">>, pc |-> " + strconv.Quote(pc) +
			", srcHas |-> " + tlaBool(mine != nil) + ", dstHas |-> " + tlaBool(theirs != nil) +
			", srcRun |-> " + tlaBool(runs(mine)) + ", dstRun |-> " + tlaBool(runs(theirs)) + "]")
	}
	row([]string{"Init"}, "idle")

	c.call(t, 1, "agents/moveToMachine", map[string]any{"agentID": a.ID, "machine": "pc-id", "machineName": "pc", "folder": folder})
	var last *wire.MoveNotification
	for last == nil || !last.Finished {
		if last = nextMove(c, 10*time.Second); last == nil {
			t.Fatal("no finished move/changed")
		}
	}
	if last.Problem == nil || !strings.Contains(*last.Problem, "did not answer") || !strings.HasSuffix(*last.Problem, "It stays here.") {
		t.Fatal(moveWords(last))
	}
	// The defect (#8165): both machines list the session now.
	if here.Store.Agent(a.ID) == nil || there.Store.Agent(a.ID) == nil {
		t.Fatalf("here %v, there %v", here.Store.Agent(a.ID) != nil, there.Store.Agent(a.ID) != nil)
	}
	row([]string{"Begin", "SendBranch", "Ask", "Deliver", "LoseReply", "Timeout"}, "failed")
}

// tlaBool is b as TLA+ writes it.
func tlaBool(b bool) string { return strings.ToUpper(strconv.FormatBool(b)) }
