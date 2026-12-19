package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Session labels were removed (#9844, #9848): a session links to work only by its refs. A
// client or an agent from before the removal can still ask for them; it gets this refusal,
// not "method not found" or a crash.

// removedLabelsTool is the app tool that went with them.
const removedLabelsTool = "set_session_labels"

// removedLabelMethods are the methods that went with them.
var removedLabelMethods = []string{"agents/setLabels", "agents/labelVocabulary"}

func labelsRemoved() *Error {
	return Invalid("Session labels were removed. Use work refs (set_session_refs, or agents/setRefs) to link a session to an issue or a pull request.")
}

// registerRemovedLabels answers the removed methods with labelsRemoved, whatever they carry.
func (d *Daemon) registerRemovedLabels() {
	for _, name := range removedLabelMethods {
		On(d, wire.Method[json.RawMessage, wire.Empty]{Name: name}, func(context.Context, *Client, json.RawMessage) (wire.Empty, error) {
			return wire.Empty{}, labelsRemoved()
		})
	}
}

// refuseStartLabels wraps agents/start: a person's client from before the removal that sends
// labels is told they were removed. Empty labels, which such a client always sends, and a start
// another machine passes on (its starter's labels; that machine may be older) go on as before.
func (d *Daemon) refuseStartLabels() {
	name := wire.CallAgentsStart.Name
	next := d.handlers[name]
	d.handlers[name] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
		var old struct {
			Labels      []string        `json:"labels"`
			StartedFrom json.RawMessage `json:"startedFrom"`
		}
		if json.Unmarshal(raw, &old) == nil && len(old.Labels) > 0 && len(old.StartedFrom) == 0 {
			return nil, labelsRemoved()
		}
		return next(ctx, c, raw)
	}
}

// refuseWorkflowSettingsLabels wraps workflows/settings: a client from before the workflow's
// labels were removed (#9859) that sends some is told they were removed. Empty labels, which
// such a client sends with every other change, go on as before.
func (d *Daemon) refuseWorkflowSettingsLabels() {
	name := wire.CallWorkflowsSettings.Name
	next := d.handlers[name]
	d.handlers[name] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
		var old struct {
			Labels   []string `json:"labels"`
			Settings struct {
				Labels []string `json:"labels"`
			} `json:"settings"`
		}
		if json.Unmarshal(raw, &old) == nil && (len(old.Labels) > 0 || len(old.Settings.Labels) > 0) {
			return nil, workflowLabelsRemoved()
		}
		return next(ctx, c, raw)
	}
}

func workflowLabelsRemoved() *Error {
	return Invalid("A workflow's labels were removed with session labels. A session it starts links to its work by work refs.")
}
