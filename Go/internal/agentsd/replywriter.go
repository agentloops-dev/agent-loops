package agentsd

import (
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// stampReply records on an agent reply the runtime, model and effort that write it (#10035),
// as the session has them now, so a transcript shows which reply came from which model after
// the person picks another one, Auto picks another runtime or an account takes over. A reply
// that already has them, or a session with none known, is left as it is.
func (d *Daemon) stampReply(id wire.UUID, m *wire.TranscriptEntryKindAgentMessage) {
	if m.RuntimeID != nil || m.Model != nil || m.Effort != nil {
		return
	}
	a := d.Store.Agent(id)
	if a == nil {
		return
	}
	runtime, model, effort := replyWriter(a)
	if runtime != "" {
		m.RuntimeID = &runtime
	}
	if model != "" {
		m.Model = &model
	}
	if effort != "" {
		m.Effort = &effort
	}
}

// replyWriter is a's runtime, and the model and effort it writes with, each by its name in the
// runtime's choices, else its value; "" for what is not known.
func replyWriter(a *wire.Agent) (runtime, model, effort string) {
	return a.RuntimeID, choiceName(a, modelOptionID(a.AdvertisedOptions)), choiceName(a, effortOptionID(a.AdvertisedOptions))
}

// choiceName is the name of the value of the agent's select option id: the chosen value, or the
// runtime's current one.
func choiceName(a *wire.Agent, optionID string) string {
	if optionID == "" {
		return ""
	}
	value := stringValue(a.StartOptions.Values[optionID])
	if value == "" {
		for _, o := range a.AdvertisedOptions {
			if o.ID == optionID {
				value = stringValue(o.CurrentValue)
			}
		}
	}
	if value == "" {
		return ""
	}
	for _, c := range optionValues(a.AdvertisedOptions, optionID) {
		if c.Value == value && c.Name != "" {
			return c.Name
		}
	}
	return value
}

// optionValues is the values of the select option id, flat or in groups, or nil.
func optionValues(options []wire.ConfigOption, id string) []modelChoice {
	for _, o := range options {
		if o.ID != id {
			continue
		}
		var items []struct {
			modelChoice
			Options []modelChoice `json:"options"`
		}
		if json.Unmarshal(o.Options, &items) != nil {
			return nil
		}
		var out []modelChoice
		for _, it := range items {
			if it.Value != "" {
				out = append(out, it.modelChoice)
			}
			out = append(out, it.Options...)
		}
		return out
	}
	return nil
}
