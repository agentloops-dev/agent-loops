// Package agentsettings reads the four settings for agents that stayed when policy went
// (#10659): commitTrailers, connectorTools, noticeLimits and helpers.mostNotArchived. They
// are plain settings: yours (agent-settings.json on this machine) and a folder's (its
// .agents/folder.json). A folder's value comes before yours, and yours before the default.
// Nothing checks for the tightest value. The package knows nothing of files.
package agentsettings

import (
	"errors"
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// From says where a value in force comes from.
type From string

const (
	FromFolder  From = "folder"
	FromYou     From = "you"
	FromDefault From = "default"
)

// Pair is a folder's settings and yours. Either may be nil.
type Pair struct {
	Folder *wire.AgentSettings
	Yours  *wire.AgentSettings
}

func (p Pair) each(fn func(*wire.AgentSettings, From) bool) {
	if p.Folder != nil && fn(p.Folder, FromFolder) {
		return
	}
	if p.Yours != nil {
		fn(p.Yours, FromYou)
	}
}

// MARK: commit trailers

// Trailer is one key of commitTrailers (#6365), in the order of a commit's block.
// Default is its value when nothing sets it: every key on, Cost off. A key this machine does
// not know is kept and has no effect: so are the old Made-by and Co-authored-by (#7174).
// Co-authored-by is the runtime's own line, never a key here.
type Trailer struct {
	Key     string
	Default bool
}

// Trailers are the keys of commitTrailers, in the order of a commit's block.
var Trailers = []Trailer{
	{"Managed-by", true},
	{"Runtime", true},
	{"Model", true},
	{"Cost", false},
	{"Tokens", true},
	{"Duration", true},
	{"Session", true},
	{"Fixes", true},
	{"Epic", true},
	{"Requested-by", true},
	{"Approved-by", true},
}

// TrailersOn is each trailer's value in force: the folder's, else yours, else its default.
func TrailersOn(p Pair) map[string]bool {
	out := make(map[string]bool, len(Trailers))
	for _, t := range Trailers {
		on, set := t.Default, false
		p.each(func(s *wire.AgentSettings, _ From) bool {
			switch s.CommitTrailers[t.Key] {
			case wire.CommitTrailerValueOn:
				on, set = true, true
			case wire.CommitTrailerValueOff:
				on, set = false, true
			}
			return set
		})
		out[t.Key] = on
	}
	return out
}

// MARK: connector tools

var connectorToolLevelOrder = map[wire.ConnectorToolLevel]int{
	wire.ConnectorToolLevelAllow: 0,
	wire.ConnectorToolLevelAsk:   1,
	wire.ConnectorToolLevelOff:   2,
}

// ConnectorToolLevelOrder ranks a tool's level, tighter higher: Allow, Ask, Off. An unknown
// level is Ask.
func ConnectorToolLevelOrder(v wire.ConnectorToolLevel) int {
	if r, ok := connectorToolLevelOrder[v]; ok {
		return r
	}
	return 1
}

// DefaultToolLevel is a tool's level when nothing names it: Ask when it writes, Allow when it
// only reads.
func DefaultToolLevel(writes bool) wire.ConnectorToolLevel {
	if writes {
		return wire.ConnectorToolLevelAsk
	}
	return wire.ConnectorToolLevelAllow
}

// OwnToolLevel is what one set of settings says for a tool: its own level, or, for a tool
// that writes, the connector's writes switch. ok is false when it says neither.
func OwnToolLevel(s *wire.AgentSettings, server, tool string, writes bool) (wire.ConnectorToolLevel, bool) {
	if s == nil {
		return "", false
	}
	rule, ok := s.ConnectorTools[server]
	if !ok {
		return "", false
	}
	if v, ok := rule.Tools[tool]; ok {
		return v, true
	}
	if writes && rule.Writes != nil {
		return *rule.Writes, true
	}
	return "", false
}

// ToolLevel is a tool's level in force, and where it comes from.
func ToolLevel(p Pair, server, tool string, writes bool) (wire.ConnectorToolLevel, From) {
	level, from := DefaultToolLevel(writes), FromDefault
	p.each(func(s *wire.AgentSettings, f From) bool {
		if v, ok := OwnToolLevel(s, server, tool, writes); ok {
			level, from = v, f
			return true
		}
		return false
	})
	return level, from
}

// MARK: helpers and notices

// DefaultMostNotArchived is the session total for starts by agents and automation when
// nothing sets one.
const DefaultMostNotArchived int64 = 5

// MostNotArchived is the session total in force, and where it comes from.
func MostNotArchived(p Pair) (int64, From) {
	total, from := DefaultMostNotArchived, FromDefault
	p.each(func(s *wire.AgentSettings, f From) bool {
		if s.Helpers != nil && s.Helpers.MostNotArchived != nil {
			total, from = *s.Helpers.MostNotArchived, f
			return true
		}
		return false
	})
	return total, from
}

// MARK: validation

// Validate refuses a value out of range or a level or trailer value this machine does not
// know.
func Validate(s *wire.AgentSettings) error {
	if s == nil {
		return nil
	}
	for k, v := range s.CommitTrailers {
		if k == "" {
			return errors.New("agentsettings: commitTrailers has an empty name")
		}
		if v != wire.CommitTrailerValueOn && v != wire.CommitTrailerValueOff {
			return fmt.Errorf("agentsettings: unknown commitTrailers.%s %q", k, v)
		}
	}
	known := func(v wire.ConnectorToolLevel) bool { _, ok := connectorToolLevelOrder[v]; return ok }
	for server, rule := range s.ConnectorTools {
		if server == "" {
			return errors.New("agentsettings: connectorTools has an empty name")
		}
		if rule.Writes != nil && !known(*rule.Writes) {
			return fmt.Errorf("agentsettings: unknown connectorTools.%s.writes %q", server, *rule.Writes)
		}
		for tool, v := range rule.Tools {
			if tool == "" {
				return fmt.Errorf("agentsettings: connectorTools.%s.tools has an empty name", server)
			}
			if !known(v) {
				return fmt.Errorf("agentsettings: unknown connectorTools.%s.tools.%s %q", server, tool, v)
			}
		}
	}
	if s.Helpers != nil {
		if err := inRange("helpers.mostNotArchived", s.Helpers.MostNotArchived, 1, sessionadmission.MaxSessions); err != nil {
			return err
		}
	}
	if s.NoticeLimits != nil {
		if err := inRange("noticeLimits.burst", s.NoticeLimits.Burst, 1, 20); err != nil {
			return err
		}
		if err := inRange("noticeLimits.waitMinutes", s.NoticeLimits.WaitMinutes, 1, 1440); err != nil {
			return err
		}
	}
	return nil
}

func inRange(name string, v *int64, lo, hi int64) error {
	if v != nil && (*v < lo || *v > hi) {
		return fmt.Errorf("agentsettings: %s is %d, not %d to %d", name, *v, lo, hi)
	}
	return nil
}
