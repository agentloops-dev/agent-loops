package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func budgetNoticeNeeds(t *testing.T, c *conn, id int) []wire.Need {
	t.Helper()
	var pending wire.AttentionPending
	must(t, json.Unmarshal(c.call(t, id, "attention/pending", nil), &pending))
	var out []wire.Need
	for i := range pending.Needs {
		n := &pending.Needs[i]
		if n.Kind == wire.NeedKindNotice && n.ID.Notice != nil && strings.HasPrefix(*n.ID.Notice, budgetNoticePrefix) {
			out = append(out, *n)
		}
	}
	return out
}

// #5523: a budget at a warning or reached is one notice of the machine's for each crossing, when
// the person works here on what it covers; the same machine/user again posts nothing; reached
// takes the warning's place; a budget no longer told is withdrawn. cost/state carries the list.
func TestBudgetNoticesOncePerCrossing(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	shop := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(shop, ".agents"), 0o750))
	must(t, os.WriteFile(filepath.Join(shop, ".agents", "folder.json"), []byte(`{"project":"p-shop"}`), 0o600))
	addFolder(t, c, 1, shop)

	until := wire.DateOf(time.Now().Add(time.Hour))
	shopWarn := wire.BudgetNotice{Budget: "project:p-shop:month", State: wire.BudgetStateWarning, Percent: 82,
		Words: "The project Shop has used 82% of this month's budget of $100.", Line: "82% used.", Until: until, Projects: []string{"p-shop"}}
	// Docs has no folder here: the person does not work on it on this machine.
	docsWarn := wire.BudgetNotice{Budget: "project:p-docs:month", State: wire.BudgetStateWarning, Percent: 90,
		Words: "Docs", Line: "90%", Until: until, Projects: []string{"p-docs"}}
	tell := func(n ...wire.BudgetNotice) {
		d.toldHostUser(mustJSON(wire.MachineUser{User: "sam", Kind: "person", Name: "Sam", Labels: []string{}, BudgetNotices: n}))
	}

	tell(shopWarn, docsWarn)
	tell(shopWarn, docsWarn)
	got := budgetNoticeNeeds(t, c, 2)
	if len(got) != 1 || got[0].AgentID != nil || got[0].Headline.H2 != "Budget at 82%" || got[0].Headline.H3 != shopWarn.Words {
		t.Fatalf("%+v", got)
	}
	if n := d.waitingCount(); n != 0 {
		t.Fatalf("a budget notice is a Needs you row: %d", n)
	}
	if st := d.costState(); len(st.Budgets) != 2 {
		t.Fatalf("cost/state: %+v", st.Budgets)
	}

	// A restart remembers the crossing: no second notice.
	d.attentionMu.Lock()
	d.notices = nil
	d.attentionMu.Unlock()
	tell(shopWarn, docsWarn)
	if got := budgetNoticeNeeds(t, c, 3); len(got) != 0 {
		t.Fatalf("posted again: %+v", got)
	}

	// Reached and stopped: a new notice in the warning's place.
	yes := true
	shopStop := shopWarn
	shopStop.State, shopStop.Percent, shopStop.Stopped, shopStop.Words = wire.BudgetStateReached, 104, &yes, "Stopped."
	tell(shopStop)
	got = budgetNoticeNeeds(t, c, 4)
	if len(got) != 1 || got[0].Headline.H2 != "Budget reached: new turns stopped" || got[0].Headline.H3 != "Stopped." {
		t.Fatalf("%+v", got)
	}

	// Raised: withdrawn, and cost/state has none.
	tell()
	if got := budgetNoticeNeeds(t, c, 5); len(got) != 0 {
		t.Fatalf("still posted: %+v", got)
	}
	if st := d.costState(); len(st.Budgets) != 0 {
		t.Fatalf("cost/state: %+v", st.Budgets)
	}

	// The organisation's covers every turn, on any machine.
	org := wire.BudgetNotice{Budget: "org:month", State: wire.BudgetStateWarning, Percent: 80, Words: "Org", Line: "80%", Until: until, All: &yes}
	tell(org)
	if got := budgetNoticeNeeds(t, c, 6); len(got) != 1 || got[0].Headline.H3 != "Org" {
		t.Fatalf("%+v", got)
	}
}

func addFolder(t *testing.T, c *conn, n int, dir string) string {
	t.Helper()
	c.call(t, n, "folders/add", map[string]any{"folder": store.FolderURL(dir)})
	return dir
}
