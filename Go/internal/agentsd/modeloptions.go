package agentsd

import (
	"encoding/json"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A runtime's model and mode options, as the agent and its options say them (from the old
// policy.go, #10659).

// modelChoice is one value of a runtime's model option, with its name and description.
type modelChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// modelChoices is the model option's values, flat or in groups, or nil.
func modelChoices(options []wire.ConfigOption) []modelChoice {
	id := modelOptionID(options)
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

// claudeAliases is the Claude adapter's aliases for a family of models (#2274).
var claudeAliases = map[string]bool{"sonnet": true, "opus": true, "haiku": true, "fable": true}

// bareModel is a model value without its context suffix: opus[1m] is opus.
func bareModel(v string) string {
	if i := strings.IndexByte(v, '['); i > 0 {
		return v[:i]
	}
	return v
}

// modelSlug is a model's name as an id: "Sonnet 5" is sonnet-5, "Opus 5.5" opus-5-5.
func modelSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

// modelNames is every name a model can go by for a value (#2274): the
// value, the value without its context suffix and, for Claude, the model id that an alias
// stands for (from the option's name, such as Sonnet 5, and its family claude-sonnet).
// Claude's default goes by its description (Opus (1M context)) to the alias it names.
// It is nil when the value is default and the options do not say what it is. choices is
// the model option's values (modelChoices), read only for Claude.
func modelNames(runtimeID, value string, choices []modelChoice) []string {
	if runtimeID == "claude" && value == "default" {
		words := ""
		for _, c := range choices {
			if c.Value == value {
				words = c.Description
			}
		}
		alias, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(words)), " ")
		for _, c := range choices {
			if c.Value != value && bareModel(c.Value) == alias {
				return append([]string{value}, modelNames(runtimeID, c.Value, choices)...)
			}
		}
		if !claudeAliases[alias] {
			return nil
		}
		return []string{value, "claude-" + alias}
	}
	names := []string{value}
	bare := bareModel(value)
	if bare != value {
		names = append(names, bare)
	}
	if runtimeID != "claude" {
		return names
	}
	if claudeAliases[bare] {
		names = append(names, "claude-"+bare)
	}
	for _, c := range choices {
		if c.Value != value {
			continue
		}
		if slug := modelSlug(c.Name); slug != "" && claudeAliases[strings.SplitN(slug, "-", 2)[0]] {
			names = append(names, "claude-"+slug)
		}
	}
	return names
}

// runtimeModelChoices is modelChoices for Claude, the one runtime whose names come from
// them, and nil for the rest, which so never decode the list (#2426).
func runtimeModelChoices(runtimeID string, options []wire.ConfigOption) []modelChoice {
	if runtimeID != "claude" {
		return nil
	}
	return modelChoices(options)
}

// modelOptionID is the agent's model option's id.
func modelOptionID(options []wire.ConfigOption) string {
	for _, o := range options {
		if o.Type == "select" && o.Category != nil && *o.Category == "model" {
			return o.ID
		}
	}
	return "model"
}

// agentModel is the model an agent runs on: its chosen value, or its runtime's current one.
func agentModel(a *wire.Agent) string {
	id := modelOptionID(a.AdvertisedOptions)
	if v := stringValue(a.StartOptions.Values[id]); v != "" {
		return v
	}
	for _, o := range a.AdvertisedOptions {
		if o.ID == id {
			return stringValue(o.CurrentValue)
		}
	}
	return ""
}

// stopEveryTurn stops every running turn, as Stop does, with this line in its chat: a
// suspended person (#1002). Agents and their queues are kept.
func (d *Daemon) stopEveryTurn(line string) {
	d.stopMatchingTurns(func(wire.UUID) string { return line })
}

func (d *Daemon) stopMatchingTurns(notice func(wire.UUID) string) {
	d.mu.Lock()
	ls := make([]*live, 0, len(d.lives))
	for _, l := range d.lives {
		ls = append(ls, l)
	}
	d.mu.Unlock()
	for _, l := range ls {
		l.mu.Lock()
		in := l.inTurn
		l.mu.Unlock()
		if in {
			if line := notice(l.id); line != "" {
				d.record(l.id, runtimeNote(line))
				l.cancel()
			}
		}
	}
}
