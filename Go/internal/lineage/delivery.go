package lineage

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The approval wait (#4553): from the first review requested from the person on a PR
// (review.requested, #5803; its opening when no request is known) to its first answer by a
// person. Median and P90, over the DeliveryWindow before now, with a series of its weeks,
// 7 days each back from now. The repo's delivery figures (the DORA keys, #4552) were removed
// with deployment (#10661).

const (
	// DeliveryWindow is the approval wait's window: 4 weeks.
	DeliveryWindow = 4 * deliveryWeek
	deliveryWeek   = 7 * 24 * time.Hour
	// FilesKept bounds a PR's files on its node; FilesKeep is how long after its merge they
	// are kept.
	FilesKept = 100
	FilesKeep = 60 * 24 * time.Hour
)

// RevertsIn is the PR a revert's body says it reverts: "Reverts owner/repo#12", or "Reverts
// #12" in repo (github:owner/repo). "" when it names none.
func RevertsIn(repo, body string) string {
	m := revertsBody.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	if m[1] == "" {
		return repo + "#" + m[2]
	}
	scheme, _, _ := strings.Cut(repo, ":")
	return scheme + ":" + m[1] + "#" + m[2]
}

var revertsBody = regexp.MustCompile(`(?i)\breverts\s+([\w.-]+/[\w.-]+)?#([0-9]{1,9})\b`)

// sample is one figure's value at a time.
type sample struct {
	at wire.Date
	v  float64
}

// ApprovalWait is the seconds a PR waited for a person's answer (#4553): from the review
// requested from the person (#5803), else its opening, to its first answer. Not ok with no answer, no
// start, or an answer before the start.
func ApprovalWait(n *wire.LineageCostNode) (float64, bool) {
	if n.Node.Kind != KindPR || n.AnsweredAt == nil {
		return 0, false
	}
	start := n.AskedAt
	if start == nil {
		start = n.OpenedAt
	}
	if start == nil || *n.AnsweredAt < *start {
		return 0, false
	}
	return float64(*n.AnsweredAt - *start), true
}

// ApprovalWaitOf is the approval wait over every node, of any repo, in the DeliveryWindow
// before now: Reports ▸ Time's line (#4553).
func ApprovalWaitOf(nodes []wire.LineageCostNode, now time.Time) wire.LineageDeliveryFigure {
	return approvalWaitIn(nodes, wire.DateOf(now.Add(-DeliveryWindow)), wire.DateOf(now))
}

// approvalWaitIn is the approval wait's figure, the median and P90, by the answer's time.
func approvalWaitIn(nodes []wire.LineageCostNode, since, at wire.Date) wire.LineageDeliveryFigure {
	var waits []sample
	for ix := range nodes {
		n := &nodes[ix]
		if w, ok := ApprovalWait(n); ok {
			waits = append(waits, sample{*n.AnsweredAt, w})
		}
	}
	f := figureOf(waits, since, at, median)
	if v := valuesIn(waits, since, at+1); len(v) > 0 {
		p := percentile(v, 0.9)
		f.P90 = &p
	}
	return f
}

// figureOf is samples' figure over [since, at], and over each of its weeks, by agg.
func figureOf(samples []sample, since, at wire.Date, agg func([]float64) float64) wire.LineageDeliveryFigure {
	week := wire.Date(deliveryWeek.Seconds())
	n := int(math.Round(float64(at-since) / float64(week)))
	f := wire.LineageDeliveryFigure{Weeks: make([]wire.LineageDeliveryWeek, 0, n)}
	// The last week takes at itself.
	all := valuesIn(samples, since, at+1)
	f.Count = int64(len(all))
	if len(all) > 0 {
		v := agg(all)
		f.Value = &v
	}
	for i := range n {
		from := since + wire.Date(i)*week
		to := from + week
		if i == n-1 {
			to = at + 1
		}
		w := wire.LineageDeliveryWeek{Since: from}
		if v := valuesIn(samples, from, to); len(v) > 0 {
			w.Count = int64(len(v))
			x := agg(v)
			w.Value = &x
		}
		f.Weeks = append(f.Weeks, w)
	}
	return f
}

// valuesIn is the values of the samples at from or later and before to, sorted.
func valuesIn(samples []sample, from, to wire.Date) []float64 {
	var v []float64
	for _, s := range samples {
		if s.at >= from && s.at < to {
			v = append(v, s.v)
		}
	}
	sort.Float64s(v)
	return v
}
