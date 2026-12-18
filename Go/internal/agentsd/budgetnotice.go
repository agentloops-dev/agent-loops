package agentsd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A budget's notice (#5523): the control plane sends, with machine/user, every budget at a
// warning or reached that covers the person's work. This machine posts each one once a crossing
// (a budget, its state and its period) when the person works on what it covers here: every turn,
// their turns in no project, or a project one of this machine's folders is in. Like a disk
// notice (#3682) it belongs to no chat, asks nothing and is not taken from the person's notice
// bucket: it comes once per crossing, at 80% and at 100%. It is withdrawn when the budget is no
// longer told (raised, or its period ended), or after noticeLife. The clients read the same
// list from cost/state for the prompt bar and New Session.

// budgetNoticePrefix starts a budget notice's id; the rest is the budget's id, its state and
// when its period ends.
const budgetNoticePrefix = "budget:"

// budgetNoticeKey is one crossing of a budget: its state in one period.
func budgetNoticeKey(n wire.BudgetNotice) string {
	return string(n.State) + "@" + n.Until.Time().UTC().Format(time.RFC3339)
}

// budgetNoticeTitle is a budget notice's title, under "Budget".
func budgetNoticeTitle(n wire.BudgetNotice) string {
	if n.Stopped != nil && *n.Stopped {
		return "Budget reached: new turns stopped"
	}
	if n.State == wire.BudgetStateReached {
		return "Budget reached"
	}
	return fmt.Sprintf("Budget at %d%%", n.Percent)
}

// budgetNotices is the budgets told that are in their period now.
func (d *Daemon) budgetNotices(at time.Time) []wire.BudgetNotice {
	u := d.user()
	if u == nil {
		return nil
	}
	var out []wire.BudgetNotice
	for i := range u.BudgetNotices {
		n := &u.BudgetNotices[i]
		if at.Before(n.Until.Time()) {
			out = append(out, *n)
		}
	}
	return out
}

// budgetCoversHere says the person works here on what a budget covers: every turn, their turns
// in no project, or a project that a folder on this machine is in.
func budgetCoversHere(n wire.BudgetNotice, projects func() []string) bool {
	if n.All != nil && *n.All || n.NoProject != nil && *n.NoProject {
		return true
	}
	for _, p := range projects() {
		if slices.Contains(n.Projects, p) {
			return true
		}
	}
	return false
}

// projectsHere is the projects this machine's folders are in, each once.
func (d *Daemon) projectsHere() []string {
	var out []string
	for _, f := range d.folderPaths() {
		if p := projectOfFolder(f); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// noteBudgetNotices posts the notice of each budget crossing not yet posted, withdraws those no
// longer told, and tells the clients the budgets changed. It remembers what it posted in
// events-state.json, so a restart or the same machine/user again does not post it twice.
func (d *Daemon) noteBudgetNotices() {
	at := nowFunc()
	told := d.budgetNotices(at)
	var projects []string
	read := false
	here := func() []string {
		if !read {
			projects, read = d.projectsHere(), true
		}
		return projects
	}
	var post []wire.BudgetNotice
	current := map[string]string{}
	d.eventMu.Lock()
	posted := d.eventStateNow.BudgetNotices
	for i := range told {
		n := &told[i]
		key := budgetNoticeKey(*n)
		if posted[n.Budget] == key {
			current[n.Budget] = key
			continue
		}
		if !budgetCoversHere(*n, here) {
			continue
		}
		current[n.Budget] = key
		post = append(post, *n)
	}
	changed := len(current) != len(posted)
	for k, v := range current {
		changed = changed || posted[k] != v
	}
	if changed {
		d.eventStateNow.BudgetNotices = current
		d.saveEventStateLocked()
	}
	d.eventMu.Unlock()

	d.attentionMu.Lock()
	kept := d.notices[:0]
	gone := false
	for _, n := range d.notices {
		if budget, ok := strings.CutPrefix(n.id, budgetNoticePrefix); ok && current[budgetOfNoticeID(budget)] == "" {
			gone = true
			continue
		}
		kept = append(kept, n)
	}
	d.notices = kept
	for i := range post {
		n := &post[i]
		id := budgetNoticePrefix + n.Budget + "#" + budgetNoticeKey(*n)
		// A crossing to the next state takes the place of the budget's notice before it.
		d.notices = slices.DeleteFunc(d.notices, func(p postedNotice) bool {
			return strings.HasPrefix(p.id, budgetNoticePrefix+n.Budget+"#")
		})
		d.notices = append(d.notices, postedNotice{id: id, budget: budgetNoticeTitle(*n), h3: n.Words, raised: wire.DateOf(at)})
	}
	d.attentionMu.Unlock()
	if gone || len(post) > 0 {
		d.reconsider()
	}
	d.tellCost()
}

// budgetOfNoticeID is the budget's id in what follows budgetNoticePrefix.
func budgetOfNoticeID(rest string) string {
	id, _, _ := strings.Cut(rest, "#")
	return id
}
