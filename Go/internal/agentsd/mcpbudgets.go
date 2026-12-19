package agentsd

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A forge server's API budgets (#6179). Each forge server counts its calls to the forge and
// keeps what the forge last said is left of each rate limit (apicalls, #6164); each answer to
// events/poll carries them as `budgets`. The daemon keeps the newest of each server, by its
// mcp.json entry, in memory only, and shows them on the server's mcp/health row and in
// manage_connectors list, so a person or an agent sees a budget run low before it runs out.

const (
	// mcpBudgetsKept is the most budgets kept for one server: GitHub has about ten resources.
	mcpBudgetsKept = 16
	// mcpBudgetResourceLen is the longest resource name kept.
	mcpBudgetResourceLen = 64
)

// mcpPolledBudget is one of events/poll's `budgets`.
type mcpPolledBudget struct {
	Resource  string  `json:"resource"`
	Limit     int64   `json:"limit"`
	Remaining int64   `json:"remaining"`
	ResetAt   *string `json:"resetAt"`
	At        *string `json:"at"`
}

// mcpBudgetsOf is polled as the wire's, in resource order; a budget without a resource, or
// with a limit or remaining below zero, is left out. A missing or unreadable `at` is now.
func mcpBudgetsOf(polled []mcpPolledBudget, now time.Time) []wire.MCPAPIBudget {
	var out []wire.MCPAPIBudget
	for _, p := range polled {
		resource := strings.TrimSpace(p.Resource)
		if resource == "" || p.Limit < 0 || p.Remaining < 0 || len(out) >= mcpBudgetsKept {
			continue
		}
		if len(resource) > mcpBudgetResourceLen {
			resource = resource[:mcpBudgetResourceLen]
		}
		b := wire.MCPAPIBudget{Resource: resource, Limit: p.Limit, Remaining: p.Remaining, At: wire.DateOf(now)}
		if t, ok := parseBudgetTime(p.At); ok {
			b.At = wire.DateOf(t)
		}
		if t, ok := parseBudgetTime(p.ResetAt); ok {
			r := wire.DateOf(t)
			b.ResetAt = &r
		}
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Resource < out[j].Resource })
	return out
}

func parseBudgetTime(s *string) (time.Time, bool) {
	if s == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, *s)
	return t, err == nil
}

// keepMCPBudgets keeps the budgets a poll of s carried, the newest for its entry.
func (d *Daemon) keepMCPBudgets(s *eventServer, polled []mcpPolledBudget) {
	budgets := mcpBudgetsOf(polled, time.Now())
	if len(budgets) == 0 {
		return
	}
	d.healthMu.Lock()
	defer d.healthMu.Unlock()
	if d.budgets == nil {
		d.budgets = map[string][]wire.MCPAPIBudget{}
	}
	d.budgets[s.scope+"|"+s.name] = budgets
}

// mcpBudgets is the newest budgets of the server name in folder's mcp.json, else the person's.
func (d *Daemon) mcpBudgets(folder, name string) []wire.MCPAPIBudget {
	d.healthMu.Lock()
	defer d.healthMu.Unlock()
	if b := d.budgets[folder+"|"+name]; len(b) > 0 {
		return b
	}
	return d.budgets[healthID(nil, name)]
}

// mcpBudgetWords is b as a person reads it: "graphql: 900 of 5000 left, full again in 12 min".
func mcpBudgetWords(b wire.MCPAPIBudget, now time.Time) string {
	s := fmt.Sprintf("%s: %d of %d left", b.Resource, b.Remaining, b.Limit)
	if b.ResetAt == nil {
		return s
	}
	reset := b.ResetAt.Time()
	if !reset.After(now) {
		return s + ", full again by now"
	}
	mins := int((reset.Sub(now) + time.Minute - 1) / time.Minute)
	return s + fmt.Sprintf(", full again in %d min", mins)
}
