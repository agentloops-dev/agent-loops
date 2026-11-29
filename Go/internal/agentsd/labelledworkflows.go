package agentsd

import (
	"encoding/json"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/yamlnode"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Labelled workflows (#7599, epic #6951): a workflow with agent: labelled sends a message to
// the sessions with its labels. It is behind the person's flag labelled-workflows, off by
// default. The workflow's run (#6954) calls labelledWorkflowsOn first and, with the flag off,
// sends nothing and says errLabelledWorkflowsOff.

// labelledWorkflowsFlag is the person's flag that turns labelled workflows on, in the display
// settings.
const labelledWorkflowsFlag = "flag:labelled-workflows"

// labelledWorkflowsOn says whether the person turned the flag labelled-workflows on.
func (d *Daemon) labelledWorkflowsOn() bool { return d.flagOn(labelledWorkflowsFlag) }

var errLabelledWorkflowsOff = &Error{Code: CodeNotSupported,
	Message: "labelled workflows are off: turn on Labelled workflows in Settings ▸ This app ▸ Early Features"}

// flagOn says whether the person's flag key (flag:<name>) is true in the display settings. A
// flag that is absent, or not a bool, is off.
func (d *Daemon) flagOn(key string) bool {
	var on bool
	v, ok := d.preferences()[key]
	return ok && json.Unmarshal(v, &on) == nil && on
}

// workflowApplyLabelled reads to: and deliver: (#6954) for agent: labelled. The mode stays new
// on the wire, and to: beside it says labelled, so a client that does not know the mode still
// reads the list. It gives why the file cannot be read, or "".
func workflowApplyLabelled(w *wire.Workflow, m map[string]yamlnode.Node) string {
	named, _ := m["agent"].Text()
	toNode, hasTo := m["to"]
	deliverNode, hasDeliver := m["deliver"]
	if named != labelledMode {
		for _, k := range []string{"to", "deliver", "until", "for", "match", "end-message", "hold-starts", "hold-starts-except-high"} {
			if _, has := m[k]; has {
				return "`" + k + ":` is only for `agent: labelled`"
			}
		}
		return ""
	}
	if !hasTo {
		return "`agent: labelled` needs `to:`, with the labels of the sessions it sends to"
	}
	to, why := parseWorkflowTo(toNode)
	if why != "" {
		return why
	}
	w.To = &to
	if hasDeliver {
		t, _ := deliverNode.Text()
		switch d := wire.WorkflowDeliver(strings.TrimSpace(t)); d {
		case wire.WorkflowDeliverNextTurn, wire.WorkflowDeliverSteer, wire.WorkflowDeliverWake:
			w.Deliver = &d
		default:
			return "`deliver:` must be next-turn, steer or wake, not \"" + t + "\""
		}
	}
	if why := workflowApplyBroadcastEnd(w, m); why != "" {
		return why
	}
	if n, ok := m["hold-starts"]; ok {
		hold, isBool := n.TypedJSON().(bool)
		if !isBool {
			return "`hold-starts:` must be true or false"
		}
		if hold && w.For == nil {
			return "`hold-starts: true` needs `for:` to set the time limit"
		}
		w.HoldStarts = &hold
	}
	if n, ok := m["hold-starts-except-high"]; ok {
		except, isBool := n.TypedJSON().(bool)
		if !isBool {
			return "`hold-starts-except-high:` must be true or false"
		}
		if except && (w.HoldStarts == nil || !*w.HoldStarts) {
			return "`hold-starts-except-high: true` needs `hold-starts: true`"
		}
		w.HoldStartsExceptHigh = &except
	}
	return ""
}

// workflowApplyBroadcastEnd reads what ends a broadcast (#6955): until:, with the grammar of
// on:, for:, at most 7 days, match:, the details a start and an end share, and end-message:.
func workflowApplyBroadcastEnd(w *wire.Workflow, m map[string]yamlnode.Node) string {
	if n, ok := m["until"]; ok {
		ts, err := parseTriggers(n)
		if err != nil {
			return failureMessage(err, "`until:` could not be read")
		}
		for _, t := range ts {
			if t.Schedule != nil {
				return "`until:` takes events, not a schedule: `for:` says how long it lasts"
			}
			if !triggerSupported(t) {
				return "`until:` does not know the event \"" + triggerName(t) + "\""
			}
		}
		w.Until = ts
	}
	if n, ok := m["for"]; ok {
		t, isText := n.Text()
		if !isText || strings.TrimSpace(t) == "" {
			return "`for:` must be a length of time, like 4h or 2d"
		}
		seconds, err := parseCooldown(t)
		if err != nil {
			return strings.ReplaceAll(failureMessage(err, ""), "`cooldown:`", "`for:`")
		}
		if seconds > broadcastForMost.Seconds() {
			return "`for:` is at most 7 days (7d), not \"" + t + "\""
		}
		w.For = &seconds
	}
	if n, ok := m["match"]; ok {
		names, err := runsOnLabels(n)
		if err != nil || len(names) == 0 {
			return "`match:` must be a detail of the events, such as volume, or a list of them"
		}
		w.Match = names
	}
	if n, ok := m["end-message"]; ok {
		t, isText := n.Text()
		if !isText || strings.TrimSpace(t) == "" {
			return "`end-message:` must be the words to send when it ends"
		}
		t = strings.TrimSpace(t)
		w.EndMessage = &t
	}
	return ""
}

// parseWorkflowTo is to:: labels (at least one), not-labels, runtime and account.
func parseWorkflowTo(n yamlnode.Node) (wire.WorkflowTo, string) {
	to := wire.WorkflowTo{Labels: []string{}}
	if !n.IsMapping() {
		return to, "`to:` must have `labels:` or `event-credential:` in a mapping"
	}
	for key, v := range n.Mapping {
		switch key {
		case "labels", "not-labels":
			labels, err := runsOnLabels(v)
			if err != nil {
				return to, "`to: " + key + ":` must be a label or a list of labels"
			}
			if key == "labels" {
				to.Labels = labels
			} else {
				to.NotLabels = labels
			}
		case "event-credential":
			fromEvent, ok := v.TypedJSON().(bool)
			if !ok {
				return to, "`to: event-credential:` must be true or false"
			}
			to.EventCredential = &fromEvent
		case "runtime", "account":
			t, ok := v.Text()
			if t = strings.TrimSpace(t); !ok || t == "" {
				return to, "`to: " + key + ":` must be a name"
			}
			if key == "runtime" {
				to.Runtime = &t
			} else {
				to.Account = &t
			}
		default:
			return to, "`to:` does not know `" + key + ":`; it takes labels, not-labels, runtime, account and event-credential"
		}
	}
	if to.EventCredential != nil && *to.EventCredential {
		if to.Runtime != nil || to.Account != nil {
			return to, "`to: event-credential: true` takes the runtime and account from the event"
		}
	} else if len(to.Labels) == 0 {
		return to, "`to:` needs `labels:`, at least one, so that it sends to the sessions with them"
	}
	return to, ""
}
