package agentsd

import (
	"strings"
	"testing"
	"time"
)

func budgetText(s string) *string { return &s }

// A poll's budgets are kept for the server's entry and read as a person reads them (#6179).
func TestMCPBudgetsAreKeptAndSaid(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	polled := []mcpPolledBudget{
		{Resource: "graphql", Limit: 5000, Remaining: 900, ResetAt: budgetText("2026-12-05T10:12:00Z"), At: budgetText("2026-12-05T09:59:00Z")},
		{Resource: "", Limit: 1, Remaining: 1},
		{Resource: "core", Limit: 5000, Remaining: -1},
		{Resource: strings.Repeat("x", 100), Limit: 10, Remaining: 10, ResetAt: budgetText("not a time")},
	}
	got := mcpBudgetsOf(polled, now)
	if len(got) != 2 || got[0].Resource != "graphql" || len(got[1].Resource) != mcpBudgetResourceLen || got[1].ResetAt != nil {
		t.Fatalf("kept %+v", got)
	}
	if w := mcpBudgetWords(got[0], now); w != "graphql: 900 of 5000 left, full again in 12 min" {
		t.Fatalf("words %q", w)
	}
	if w := mcpBudgetWords(got[0], now.Add(time.Hour)); w != "graphql: 900 of 5000 left, full again by now" {
		t.Fatalf("words after the reset %q", w)
	}
	if w := mcpBudgetWords(got[1], now); strings.Contains(w, "full again") {
		t.Fatalf("no reset said: %q", w)
	}

	d := &Daemon{}
	d.keepMCPBudgets(&eventServer{name: "github", scope: "/f"}, polled)
	d.keepMCPBudgets(&eventServer{name: "gitlab", scope: "~"}, polled[:1])
	d.keepMCPBudgets(&eventServer{name: "jira", scope: "/f"}, nil)
	if b := d.mcpBudgets("/f", "github"); len(b) != 2 {
		t.Fatalf("folder's %+v", b)
	}
	if b := d.mcpBudgets("/f", "gitlab"); len(b) != 1 {
		t.Fatalf("the person's server, from a folder: %+v", b)
	}
	if b := d.mcpBudgets("/f", "jira"); b != nil {
		t.Fatalf("a poll with no budgets keeps none: %+v", b)
	}
	d.forgetUnlistedMCPHealthLocked(map[string]bool{"/f|github": true})
	if b := d.mcpBudgets("/g", "gitlab"); b != nil {
		t.Fatalf("an entry no longer listed is forgotten: %+v", b)
	}
}
