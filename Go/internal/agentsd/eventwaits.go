package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/repoalias"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Agents waiting for something to happen, as DaemonCore+EventWaits keeps them on the Swift
// host. wait_for_event holds the call open up to eventHoldLimit; an event inside that
// answers it, and after it the call says "still waiting" and the agent may end its turn.
// An event after that ends the wait and queues the app's prompt that says so in one write,
// so an agent is started again once for one wait, across a restart as much as within one.
// The words are EventWords', the event names EventCatalogue's (Go/wire/event-catalogue.json).

// eventHoldLimit is how long a wait_for_event call is held open (LeaseLimits.waitLimit).
var eventHoldLimit = 45 * time.Second

// waitLooksBack is how far back a new wait looks for a server's event it missed (#4716):
// a forge reports an event about 25 s after it happens, so a pull request that merged a
// few seconds before the wait was made comes in after the wait's `from`, or was raised
// while no wait held its subscription.
const waitLooksBack = 15 * time.Minute

// timeReached is the wait on a time alone (#4843): a marker, not an event. Nothing raises
// it on the bus; a wait on it ends at its until_minutes, and the agent is told the time has
// come. It goes alone, and a workflow trigger refuses it: a schedule runs at a time.
const timeReached = "time.reached"

const (
	waitMinutesLow  = 1
	waitMinutesHigh = 1440
	waitSymbol      = "◷"
)

// eventKind is one entry of the catalogue.
type eventKind struct {
	Name          string          `json:"name"`
	Scope         string          `json:"scope"`
	MacOnly       bool            `json:"macOnly"`
	Meaning       string          `json:"meaning"`
	InputSchema   json.RawMessage `json:"inputSchema"`
	PayloadSchema json.RawMessage `json:"payloadSchema"`
}

var catalogue = sync.OnceValues(func() ([]eventKind, string) {
	var c struct {
		Kinds    []eventKind `json:"kinds"`
		ListText string      `json:"listText"`
	}
	if err := json.Unmarshal(wire.EventCatalogue, &c); err != nil {
		log.Printf("event catalogue: %v", err)
	}
	return c.Kinds, c.ListText
})

func kindNamed(name string) *eventKind {
	kinds, _ := catalogue()
	for i := range kinds {
		if kinds[i].Name == name {
			return &kinds[i]
		}
	}
	return nil
}

var eventSubjects = []string{"agent", "autopilot", "folder", "workflow", "branch", "ci", "file", "followon", "lease", "mac", "machine", "person", "cost", "server", "system"}

func isSubject(s string) bool {
	for _, x := range eventSubjects {
		if x == s {
			return true
		}
	}
	return false
}

// isServerEventName is EventCatalogue.isServerEventName: noun.verbed, not the app's.
func isServerEventName(name string) bool {
	if !serverNameShape.MatchString(name) || kindNamed(name) != nil {
		return false
	}
	noun, _, _ := strings.Cut(name, ".")
	return !isSubject(noun) && noun != "custom"
}

// isServerPattern is EventWait.isServerPattern.
func isServerPattern(name string) bool {
	return isServerEventName(name) || strings.HasSuffix(name, ".*") && !isSubject(strings.TrimSuffix(name, ".*"))
}

// forPersonEventNames are server events always raised about the connected account, never
// the repo (#2034): review.requested and issue.assigned, the same names on GitHub and
// GitLab. Waiting on one is waiting for something only that person can settle, so it
// shows as needing them (#3051), unlike an ownership filter such as mine, which only
// narrows which PRs to watch.
var forPersonEventNames = map[string]bool{"review.requested": true, "issue.assigned": true}

// isForPersonEvent is whether a wait on this event name can only be settled by the
// connected person.
func isForPersonEvent(name string) bool { return forPersonEventNames[name] }

// hostIsMac is whether this host runs on a Mac, where every Mac-only event is raised (#3288).
// Tests set it to see what a Linux server says.
var hostIsMac = goruntime.GOOS == "darwin"

// neverRaisedHere is whether this host never raises the event: a Mac-only one on a server.
func neverRaisedHere(name string) bool { return !hostIsMac && isMacOnly(name) }

// isMacOnly is EventCatalogue.isMacOnly.
func isMacOnly(name string) bool {
	kinds, _ := catalogue()
	if subject, ok := strings.CutSuffix(name, ".*"); ok {
		n := 0
		for _, k := range kinds {
			if strings.HasPrefix(k.Name, subject+".") {
				if !k.MacOnly {
					return false
				}
				n++
			}
		}
		return n > 0
	}
	if k := kindNamed(name); k != nil {
		return k.MacOnly
	}
	return false
}

type jsonSchema struct {
	Type                 any                   `json:"type"`
	Enum                 []string              `json:"enum"`
	Properties           map[string]jsonSchema `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties *bool                 `json:"additionalProperties"`
}

// inputSchemaFor is EventCatalogue.inputSchema(for:): a kind's own, or for subject.* those
// of every kind in the subject.
func inputSchemaFor(name string) jsonSchema {
	closed := false
	if k := kindNamed(name); k != nil {
		var s jsonSchema
		_ = json.Unmarshal(k.InputSchema, &s) // the catalogue's own schema; a bad one has no properties
		return s
	}
	out := jsonSchema{Properties: map[string]jsonSchema{}, AdditionalProperties: &closed}
	if subject, ok := strings.CutSuffix(name, ".*"); ok && isSubject(subject) {
		kinds, _ := catalogue()
		for _, k := range kinds {
			if strings.HasPrefix(k.Name, subject+".") {
				var s jsonSchema
				_ = json.Unmarshal(k.InputSchema, &s) // the catalogue's own schema; a bad one has no properties
				for key, p := range s.Properties {
					if _, had := out.Properties[key]; !had {
						out.Properties[key] = p
					}
				}
			}
		}
	}
	return out
}

// schemaProblem is JSONSchemaSubset.check for an object of text values.
func schemaProblem(values map[string]string, s jsonSchema, name string) string { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	takes := func(problem string) string { return schemaTakesWords(&s, name, problem) }
	for _, r := range s.Required {
		if _, ok := values[r]; !ok {
			return takes(r + " is needed")
		}
	}
	if s.AdditionalProperties != nil && !*s.AdditionalProperties {
		for _, k := range keys {
			if _, ok := s.Properties[k]; !ok {
				return takes(`"` + k + `" is not one of its arguments`)
			}
		}
	}
	for _, k := range keys {
		p, ok := s.Properties[k]
		if !ok || len(p.Enum) == 0 {
			continue
		}
		found := false
		for _, e := range p.Enum {
			if e == values[k] {
				found = true
			}
		}
		if !found {
			return name + ": " + k + " is one of " + strings.Join(p.Enum, ", ") + ", not " + values[k] + "."
		}
	}
	return ""
}

// schemaTakesWords says the problem, after the arguments that s takes.
func schemaTakesWords(s *jsonSchema, name, problem string) string {
	var listed []string
	props := make([]string, 0, len(s.Properties))
	for k := range s.Properties {
		props = append(props, k)
	}
	sort.Strings(props)
	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}
	for _, k := range props {
		if required[k] {
			listed = append(listed, k+" (required)")
		} else {
			listed = append(listed, k)
		}
	}
	t := "takes no arguments"
	if len(listed) > 0 {
		t = "takes " + strings.Join(listed, ", ")
	}
	return name + " " + t + "; " + problem + "."
}

// waitPattern is EventPattern on the Go side: a name, and the values each detail may take.
type waitPattern struct {
	name    string
	filters map[string][]string
	// bus is what it says of the envelope (#4730).
	bus busFilter
}

func (p waitPattern) wire() wire.EventPattern { //nolint:gocritic // hugeParam: callers pass values that have no address
	w := wire.EventPattern{Name: p.name, Filters: map[string]string{}}
	p.bus.setOn(&w)
	for k, vs := range p.filters {
		w.Filters[k] = strings.Join(vs, "|")
		if len(vs) > 1 {
			if w.AnyOf == nil {
				w.AnyOf = map[string][]string{}
			}
			w.AnyOf[k] = vs
		}
	}
	return w
}

func patternOf(w *wire.EventPattern) waitPattern {
	p := waitPattern{name: w.Name, filters: map[string][]string{}, bus: filterOfPattern(w)}
	for k, v := range w.Filters {
		p.filters[k] = []string{v}
	}
	for k, vs := range w.AnyOf {
		if len(vs) > 0 {
			p.filters[k] = vs
		}
	}
	return p
}

// label is EventPattern.label: "branch.moved branch main|develop".
func (p *waitPattern) label() string {
	parts := []string{p.name}
	keys := make([]string, 0, len(p.filters))
	for k := range p.filters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k+" "+strings.Join(p.filters[k], "|"))
	}
	if p.bus.provider != "" {
		parts = append(parts, "provider "+p.bus.provider)
	}
	if len(p.bus.topics) > 0 {
		parts = append(parts, "topic "+strings.Join(p.bus.topics, "|"))
	}
	if p.bus.subject != nil {
		parts = append(parts, "subject "+p.bus.subject.String())
	}
	return strings.Join(parts, " ")
}

func (p *waitPattern) matches(e wire.Event) bool { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	// A time, not an event (#4843): no event wakes it, whatever its name.
	if p.name == timeReached {
		return false
	}
	if subject, ok := strings.CutSuffix(p.name, ".*"); ok {
		if isSubject(subject) {
			if !strings.HasPrefix(e.Name, subject+".") {
				return false
			}
		} else if !strings.HasPrefix(e.Name, subject+".") || !isServerEventName(e.Name) {
			return false
		}
	} else if e.Name != p.name {
		return false
	}
	if !p.bus.envelopeMatches(e) {
		return false
	}
	// From another machine an event has its envelope only (#4730): a pattern that names
	// the envelope and nothing of its own hears it.
	if fromBus(&e) {
		return p.bus.wide() && len(p.filters) == 0
	}
	for k, vs := range p.filters {
		// A file event's paths are globs, and it matches when one of its files does (#3795).
		if k == "paths" && strings.HasPrefix(e.Name, "file.") {
			if !fileEventPathsMatch(&e, vs) {
				return false
			}
			continue
		}
		v, ok := e.Details[k]
		if !ok || !contains(vs, v) && !(repoKeys[k] && sameRepoDetail(&e, vs, v)) {
			return false
		}
	}
	return true
}

// fileEventPathsMatch is whether one of a file event's files matches one of the globs.
func fileEventPathsMatch(e *wire.Event, globs []string) bool {
	for _, rel := range eventPaths(e) {
		if matchesAnyGlob(rel, globs) {
			return true
		}
	}
	return false
}

// repoKeys are the details that name a forge's repo, which an owner's move renames (#4957).
var repoKeys = map[string]bool{"repo": true, "project": true, "repository": true}

// sameRepoDetail is whether v names one of vs's repos, by the repo's name now (#4957).
func sameRepoDetail(e *wire.Event, vs []string, v string) bool {
	provider := "github"
	if e.Provider != nil {
		provider = *e.Provider
	} else if p := e.Details["provider"]; p != "" {
		provider = p
	}
	return slices.ContainsFunc(vs, func(w string) bool { return repoalias.SameRepo(provider, w, v) })
}

func contains(vs []string, v string) bool {
	for _, x := range vs {
		if x == v {
			return true
		}
	}
	return false
}

// levenshtein is EventPatternProblem.distance.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// closestEvent is EventPatternProblem.closest.
func closestEvent(name string) string {
	kinds, _ := catalogue()
	best, score := "", -1
	for _, k := range kinds {
		if d := levenshtein(name, k.Name); score < 0 || d < score {
			best, score = k.Name, d
		}
	}
	if score >= 0 && score <= max(2, len([]rune(name))/4) {
		return best
	}
	noun, verb, ok := strings.Cut(name, ".")
	if !ok || verb == "" || !(isSubject(noun) || noun == "custom") {
		return ""
	}
	var same []string
	for _, k := range kinds {
		if strings.HasSuffix(k.Name, "."+verb) {
			same = append(same, k.Name)
		}
	}
	if len(same) == 1 {
		return same[0]
	}
	return ""
}

// parsePattern is EventPattern.parse, with its problem's message.
func parsePattern(given string, filters map[string][]string) (waitPattern, string) {
	name := strings.ToLower(strings.TrimSpace(given))
	clean := map[string][]string{}
	for k, vs := range filters {
		var out []string
		for _, v := range vs {
			out = append(out, strings.TrimSpace(v))
		}
		clean[strings.TrimSpace(k)] = out
	}
	p := waitPattern{name: name, filters: clean}
	if name == timeReached {
		return p, timeReachedTriggerWords
	}
	if name == "custom" || strings.HasPrefix(name, "custom.") {
		return p, `"` + name + `" is never raised: agents no longer publish events, so there are no custom.* events to wait or trigger on. ` +
			"Use one the app raises, such as agent.ended or branch.moved; to wait for particular agents, use agent.ended with agent."
	}
	unknown := func() (waitPattern, string) { return p, unknownEventWords(name) }
	if subject, ok := strings.CutSuffix(name, ".*"); ok {
		if !isSubject(subject) {
			if isServerEventName(subject + ".any") {
				return p, ""
			}
			return unknown()
		}
	} else if kindNamed(name) == nil {
		if isServerEventName(name) {
			return p, ""
		}
		return unknown()
	}
	// A file event says which files it watches (#3795): only those are raised.
	if words := fileGlobsWords(&p); words != "" {
		return p, words
	}
	if problem := patternSchemaProblem(clean, name); problem != "" {
		if strings.HasPrefix(name, "agent.") {
			problem += " To wait for particular agents, use agent.ended with agent."
		}
		return p, problem
	}
	// any says which ones (#3797), every one; no event carries it as a detail.
	delete(p.filters, "any")
	return p, ""
}

// unknownEventWords says that name is not an event, and which events are.
func unknownEventWords(name string) string {
	kinds, _ := catalogue()
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		names = append(names, k.Name)
	}
	guess := ""
	if g := closestEvent(name); g != "" {
		guess = " Did you mean " + g + "?"
	}
	return `"` + name + `" is not an event.` + guess + " Events you can wait on: " + strings.Join(names, ", ") +
		", or a subject with .* such as agent.*. To wait until a time with no event, use time.reached alone."
}

// patternSchemaProblem checks each value of the filters against the event's schema: the
// first value of each key together, then every other value alone. It is the first
// problem, or "".
func patternSchemaProblem(clean map[string][]string, name string) string {
	schema := inputSchemaFor(name)
	first := map[string]string{}
	for k, vs := range clean {
		first[k] = vs[0]
	}
	if problem := schemaProblem(first, schema, name); problem != "" {
		return problem
	}
	keys := make([]string, 0, len(clean))
	for k := range clean {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range clean[k][1:] {
			if problem := schemaProblem(map[string]string{k: v}, schema, name); problem != "" {
				return problem
			}
		}
	}
	return ""
}

// appWhereKeys is the where keys that the app's own events in names take (#6032), and
// whether names has a server's event, which says for itself which keys it takes. An event
// whose schema is open takes every key.
func appWhereKeys(names []string, filters map[string][]string) (map[string]bool, bool) {
	taken := map[string]bool{}
	hasServer := false
	for _, n := range names {
		name := strings.ToLower(strings.TrimSpace(n))
		if name == timeReached {
			continue
		}
		if isServerPattern(name) {
			hasServer = true
			continue
		}
		schema := inputSchemaFor(name)
		for k := range filters {
			key := strings.TrimSpace(k)
			if _, ok := schema.Properties[key]; ok || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
				taken[key] = true
			}
		}
	}
	return taken, hasServer
}

// ownWhere is the part of one where for several events that the app's event name takes
// (#6032): a key it does not take is left out when another event in the list takes it, as
// lease.granted leaves pr to pr.merged. A key that no event takes stays, so the event
// refuses it and says what it takes.
func ownWhere(name string, filters map[string][]string, appTaken map[string]bool, hasServer bool) map[string][]string {
	schema := inputSchemaFor(strings.ToLower(strings.TrimSpace(name)))
	open := schema.AdditionalProperties == nil || *schema.AdditionalProperties
	own := map[string][]string{}
	for k, v := range filters {
		key := strings.TrimSpace(k)
		if _, ok := schema.Properties[key]; ok || open || !appTaken[key] && !hasServer {
			own[k] = v
		}
	}
	return own
}

// unnamedBranchWords is why a wait on branch.moved that names no branch, and does not set
// any: true, is refused (#3797), or "": it woke on every branch an agent works on.
func unnamedBranchWords(p *waitPattern, filters map[string][]string) string {
	if p.name != "branch.moved" && p.name != "branch.*" {
		return ""
	}
	if _, named := filters["branch"]; named {
		return ""
	}
	if all := filters["any"]; len(all) == 1 && all[0] == "true" {
		return ""
	}
	return p.name + ": Name the branch (`branch`), or set `any: true` to wake on every branch in the folder. Nothing is waiting."
}

// endedWaitWords is why a wait that names agent.ended, or sets wake_on, is refused (#3799),
// or "": agent.ended names the sessions it waits for in agent, or sets any: true, and waits
// on its own; wake_on is for agent.ended with agent alone.
func endedWaitWords(names []string, filters map[string][]string, wakeOn string) string {
	ended := false
	for _, n := range names {
		ended = ended || strings.EqualFold(strings.TrimSpace(n), "agent.ended")
	}
	_, named := filters["agent"]
	if wakeOn != "" && (!ended || !named) {
		return "wake_on is only for agent.ended with the sessions named in agent. Nothing is waiting."
	}
	if wakeOn != "" && wakeOn != "all" && wakeOn != "any" {
		return "wake_on has to be all or any. Nothing is waiting."
	}
	if !ended {
		return ""
	}
	if !named {
		if all := filters["any"]; len(all) == 1 && all[0] == "true" {
			return ""
		}
		return "agent.ended: Name the sessions (`agent`, by id or exact title), or set `any: true` to wake when any session in the folder ends. Nothing is waiting."
	}
	if len(names) > 1 {
		return "agent.ended with agent waits on its own: call wait_for_event with events [\"agent.ended\"] alone. Nothing is waiting."
	}
	return ""
}

// The wait on the agent's record, and its words.

func waitPatterns(w *wire.EventWait) []waitPattern {
	out := make([]waitPattern, 0, len(w.Patterns))
	for _, p := range w.Patterns {
		out = append(out, patternOf(&p))
	}
	return out
}

// waitLabel is EventWait.label: a server's event says the servers it was subscribed to; a
// place in a lease's line, "your turn with build" (#2361).
func waitLabel(w *wire.EventWait) string {
	if len(w.Patterns) == 1 {
		p := patternOf(&w.Patterns[0])
		if who := p.filters["agent"]; len(who) == 1 {
			if name, ok := lineWaitResource(w, wire.UUID(who[0])); ok {
				return "your turn with " + string(name)
			}
		}
	}
	var labels []string
	for _, p := range waitPatterns(w) {
		label := p.label()
		for _, se := range w.ServerEvents {
			if se.Trigger.Event == p.name {
				label = waitServerLabel(se)
				break
			}
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, " or ")
}

// waitMatches is EventWait.matches: a server's event matches by the subscription that
// raised it (#577), never by its details, since its `where` went to the server.
func waitMatches(w *wire.EventWait, e *wire.Event) bool {
	if e.Position <= w.From {
		return false
	}
	patterns := waitPatterns(w)
	for _, se := range w.ServerEvents {
		if mcpTriggerOfWire(se.Trigger).matches(e) && waitBus(patterns, se.Trigger.Event).envelopeMatches(*e) {
			return true
		}
	}
	for _, p := range patterns {
		if (len(w.ServerEvents) == 0 || !isServerPattern(p.name) || fromBus(e)) && p.matches(*e) {
			return true
		}
	}
	return false
}

// waitBus is the filter of the wait's pattern for name.
func waitBus(patterns []waitPattern, name string) busFilter {
	for _, p := range patterns {
		if p.name == name {
			return p.bus
		}
	}
	return busFilter{}
}

// waitDebounce is how long the wait holds a burst (#4730); 0 for none.
func waitDebounce(w *wire.EventWait) time.Duration {
	var most time.Duration
	for _, p := range waitPatterns(w) {
		most = max(most, p.bus.debounce)
	}
	return most
}

func detailsLine(e *wire.Event) string {
	keys := make([]string, 0, len(e.Details))
	for k := range e.Details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		if _, structured := yamlBlock(e.Details[k]); structured {
			continue // said below the line, as YAML (#3569)
		}
		parts = append(parts, k+"="+e.Details[k])
	}
	return strings.Join(parts, ", ")
}

// structuredDetails is each detail whose value is a JSON object or list (an MCP event's
// payload), as YAML under its key, one after another; "" when there is none (#3569).
func structuredDetails(e *wire.Event) string {
	keys := make([]string, 0, len(e.Details))
	for k := range e.Details {
		if _, ok := yamlBlock(e.Details[k]); ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	blocks := make([]string, 0, len(keys))
	for _, k := range keys {
		blocks = append(blocks, detailWords(k, e.Details[k]))
	}
	return strings.Join(blocks, "\n")
}

func matchedWords(e *wire.Event, waited *int) string {
	after := ""
	if waited != nil {
		after = fmt.Sprintf(" after waiting %d s", *waited)
	}
	details := ""
	if l := detailsLine(e); l != "" {
		details = ". " + l
	}
	message := ""
	if e.Message != nil {
		message = ". Message: " + *e.Message
	}
	said := fmt.Sprintf("%s happened at %s (position %d)%s: %s%s%s.", e.Name, clock(e.At), e.Position, after,
		e.Sentence, details, message)
	hint := ""
	if h := hintWords(e); h != "" {
		hint = " " + h
	}
	if blocks := structuredDetails(e); blocks != "" {
		return said + "\n" + blocks + "\nYou can carry on." + hint
	}
	return said + " You can carry on." + hint
}

// timeReachedTriggerWords is why a trigger on time.reached is refused (#4843).
const timeReachedTriggerWords = `"time.reached" is never raised: it is only for wait_for_event, alone, to wait until its until_minutes. ` +
	"For a workflow that runs at a time, use a schedule."

// timeReachedMixedWords is why a wait on time.reached and other events is refused (#4843).
const timeReachedMixedWords = "time.reached goes alone: every wait already ends at its until_minutes, so wait on the other events " +
	"without it. Nothing is waiting."

// isTimeWait says the wait is on a time alone: time.reached (#4843).
func isTimeWait(w *wire.EventWait) bool {
	return w != nil && len(w.Patterns) == 1 && w.Patterns[0].Name == timeReached
}

func stillWaitingWords(w *wire.EventWait) string {
	if isTimeWait(w) && w.Deadline != nil {
		return "Waiting until " + clock(*w.Deadline) + ", since " + clock(w.Since) +
			". Your place is kept; you can end your turn. You'll be started again at that time."
	}
	until := ""
	if w.Deadline != nil {
		until = ", until " + clock(*w.Deadline)
	}
	return "Still waiting for " + waitLabel(w) + ", since " + clock(w.Since) + until +
		". Your place is kept; you can end your turn. You'll be started again when it happens."
}

func replacedWords(w *wire.EventWait) string {
	return "Replaced your earlier wait on " + waitLabel(w) + ". "
}

func deadlineRequiredWords() string {
	return fmt.Sprintf("until_minutes is required: say how long to wait, from %d minute to 24 hours (%d). "+
		"When it runs out you are started again and can wait again.", waitMinutesLow, waitMinutesHigh)
}

func neverHereWords(names []string) string {
	if len(names) == 1 {
		return names[0] + " is only raised on a Mac, and this machine is a Linux server, so it never happens here."
	}
	return strings.Join(names, ", ") + " are only raised on a Mac, and this machine is a Linux server, so they never happen here."
}

func wakeWords(e *wire.Event, extra int) string {
	lines := []string{"The event you were waiting for happened.", "",
		fmt.Sprintf("%s at %s (position %d)", e.Name, clock(e.At), e.Position), e.Sentence}
	keys := make([]string, 0, len(e.Details))
	for k := range e.Details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var fields []string
	for _, k := range keys {
		if k == "agent_title" {
			continue
		}
		v := e.Details[k]
		if t, ok := e.Details["agent_title"]; k == "agent" && ok {
			v = t + " (" + v + ")"
		}
		fields = append(fields, detailWords(k, v))
	}
	if e.Publisher != nil {
		fields = append(fields, "published by: "+e.Publisher.Title)
	}
	if e.Message != nil {
		fields = append(fields, "message: "+*e.Message)
	}
	if len(fields) > 0 {
		// A fenced block, so the chat draws the details as YAML, not as one run of prose.
		lines = append(lines, "", yamlFence(fields))
	}
	if extra > 0 {
		more := fmt.Sprintf("%d more matches arrived", extra)
		if extra == 1 {
			more = "1 more match arrived"
		}
		lines = append(lines, "", more+" before you resumed; they are in this folder's events.")
	}
	if hint := hintWords(e); hint != "" {
		lines = append(lines, "", hint)
	}
	return strings.Join(lines, "\n")
}

func timedOutWords(w *wire.EventWait, at wire.Date) string {
	if isTimeWait(w) {
		// A time that came while the Mac was off or asleep, or Agents stopped (#4966): past
		// the grace, the agent hears that it passed, and how late it is.
		if w.Deadline != nil {
			late := at.Time().Sub(w.Deadline.Time())
			if late > onceGrace {
				return "The time you asked for (" + clock(*w.Deadline) + ") passed while Dragon Rider was off or the Mac was asleep: it is now " +
					clock(at) + ", " + lateWords(late) + " late. Check the state of what you were waiting for now: what you meant to do " +
					"at that time may no longer fit, so carry on, wait again, or tell the person."
			}
			if late >= time.Minute {
				return "The time you asked for has come (" + clock(*w.Deadline) + "), " + lateWords(late) + " late, as Dragon Rider was off or the Mac " +
					"was asleep. Check the state of what you were waiting for now, then carry on or wait again."
			}
		}
		return "The time you asked for has come (" + clock(at) + "). Check the state of what you were waiting for now, " +
			"then carry on or wait again."
	}
	return "Your wait for " + waitLabel(w) + " timed out at " + clock(at) + " with no match. No event is not proof that nothing " +
		"happened (the bus is best effort): check the state now, by its ref, before you go on."
}

func endedWords(w *wire.EventWait, by wire.EventWaitEndingCanceller) string {
	l := waitLabel(w)
	switch by {
	case "person":
		// End Wait means the same whether this call is still open or not (#3152): nothing
		// starts the agent again for it. Carry On is the person's way to say carry on.
		return "The person ended your wait for " + l + ". Do not carry on with what needed it, and do not wait for it again: end your turn. The person will tell you when to go on."
	case "prompt":
		return "The person sent you a message, which cancelled your wait for " + l + "."
	case "stopped":
		return "You were stopped, which ended your wait for " + l + "."
	case "archived":
		return "You were archived, which ended your wait for " + l + "."
	case "archiveRequested":
		return "You asked to be archived, which ended your wait for " + l + "."
	case wire.EventWaitEndingCancellerAgent:
		// Nothing to do for these.
	}
	return "Stopped waiting for " + l + "."
}

// waitStatus is WaitStatus.of for an event wait.
func (d *Daemon) waitStatus(a *wire.Agent) *wire.WaitStatus {
	w := a.EventWait
	if w == nil || w.Ending != nil {
		// A block on agents reads the same, and goes when the person prompts.
		if isOpenBlock(a.Report) && a.Report.Block != nil && len(a.Report.Block.Waits) > 0 {
			names := make([]string, 0, len(a.Report.Block.Waits))
			for _, w := range a.Report.Block.Waits {
				names = append(names, "\u201C"+d.waitName(w)+"\u201D")
			}
			what := listWords(names) + " to finish"
			return &wire.WaitStatus{Line: waitSymbol + " Waiting for " + what, Mark: waitSymbol + " Waiting for " + what}
		}
		return nil
	}
	if isTimeWait(w) && w.Deadline != nil {
		until := waitSymbol + " Waiting until " + clock(*w.Deadline)
		return &wire.WaitStatus{Line: until + " · since " + clock(w.Since), Mark: until, Cancellable: true}
	}
	what := waitLabel(w)
	ps := waitPatterns(w)
	var finishing []string
	for _, p := range ps {
		if v := p.filters["agent"]; p.name == "agent.finished" && len(p.filters) == 1 && len(v) == 1 {
			name := v[0]
			if other := d.Store.Agent(wire.UUID(v[0])); other != nil && other.Title != nil {
				name = *other.Title
			}
			finishing = append(finishing, "“"+name+"”")
		}
	}
	if len(finishing) == len(ps) && len(ps) > 0 {
		what = listWords(finishing) + " to finish"
	}
	line := waitSymbol + " Waiting for " + what + " · since " + clock(w.Since)
	if w.Deadline != nil {
		line += " · until " + clock(*w.Deadline)
	}
	return &wire.WaitStatus{Line: line, Mark: waitSymbol + " Waiting for " + what, Cancellable: true}
}

// waitingAgents is the Events page's Waiting now strip, oldest wait first.
func (d *Daemon) waitingAgents() []wire.WaitingAgent {
	type row struct {
		w     wire.WaitingAgent
		since wire.Date
	}
	var rows []row
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		if a.State == wire.AgentStateArchived {
			continue
		}
		s := d.waitStatus(&a)
		if s == nil {
			continue
		}
		title := "Untitled"
		if a.Title != nil {
			title = *a.Title
		}
		since := a.LastActivityAt
		if a.EventWait != nil {
			since = a.EventWait.Since
		}
		rows = append(rows, row{wire.WaitingAgent{AgentID: a.ID, Title: title, Folder: store.FolderURL(folderPath(&a)), Status: *s}, since})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].since < rows[j].since })
	out := make([]wire.WaitingAgent, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.w)
	}
	return out
}

// The calls held open, and the one deadline timer.

type openEventCall struct {
	waitID  wire.UUID
	answer  chan string
	started time.Time
	// answerNow is set, under waitMu, by a sleep or a wake that came while the call was
	// parked but its record did not say it waited yet (#6495): eventHoldReached skips such
	// a call, so the call answers itself once the record says it waits.
	answerNow bool
}

type eventWaitState struct {
	waitMu    sync.Mutex
	openWaits map[wire.UUID]*openEventCall // by agent
	// wokeAt is the position of the last event that woke each agent, so a wait's look back
	// (#4716) never wakes it again on what it was told. Not kept across a restart.
	wokeAt     map[wire.UUID]int64
	waitTimer  *time.Timer
	blockTimer *time.Timer
	// blockFires is how many times blockTimer fired: a test's count (#4687).
	blockFires atomic.Int64
	// retakes is, by agent, a working place taken back after its wait_for_event call
	// answered (#8355).
	retakes map[wire.UUID]*placeRetake
}

func (d *Daemon) inScope(e *wire.Event, a *wire.Agent) bool {
	return e.Scope.Mac != nil || e.Scope.Folder != nil && store.FolderPath(e.Scope.Folder.Value) == folderPath(a)
}

// woke records that an event woke the agent: a later wait looks back only after it.
func (d *Daemon) woke(agent wire.UUID, position int64) {
	d.waitMu.Lock()
	defer d.waitMu.Unlock()
	if d.wokeAt == nil {
		d.wokeAt = map[wire.UUID]int64{}
	}
	if position > d.wokeAt[agent] {
		d.wokeAt[agent] = position
	}
}

// missedServerEvent is a server's event that a wait made now would have matched and that
// came in a short time before it (#4716): after the last event that woke the agent, raised
// at most waitLooksBack ago. Only a server's events are looked back on: the daemon raises
// its own events at once, and an old one (a lease.granted the agent was given by its
// call) is not news. floor is wokeAt's; the caller holds eventMu.
func (d *Daemon) missedServerEvent(w *wire.EventWait, a *wire.Agent, floor int64, at time.Time) *wire.Event {
	if len(w.ServerEvents) == 0 {
		return nil
	}
	back := *w
	back.From = floor
	since := at.Add(-waitLooksBack)
	start := len(d.eventList)
	for start > 0 {
		e := d.eventList[start-1]
		if e.Position <= floor || e.At.Time().Before(since) {
			break
		}
		start--
	}
	for i := range d.eventList[start:] {
		e := &d.eventList[start:][i]
		if e.Details["server"] != "" && d.inScope(e, a) && waitMatches(&back, e) {
			c := copyEvent(*e)
			return &c
		}
	}
	return nil
}

func (d *Daemon) takeOpenWait(agent wire.UUID) *openEventCall {
	d.waitMu.Lock()
	defer d.waitMu.Unlock()
	c := d.openWaits[agent]
	delete(d.openWaits, agent)
	return c
}

// defaultBranch is origin/HEAD's branch, else main, else master.
func defaultBranch(dir string) string {
	if out, err := git(dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); b != "" {
			return b
		}
	}
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/heads/main"); err == nil {
		return "main"
	}
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/heads/master"); err == nil {
		return "master"
	}
	return "main"
}

// waitForEvent is wait_for_event on events. The call is held open up to eventHoldLimit.
func (d *Daemon) waitForEvent(agent wire.UUID, args map[string]json.RawMessage) (string, error) {
	// The hold counts from the call's start, not from the end of its checks (#6310): the
	// client counts from when it asked.
	entered := time.Now()
	a := d.Store.Agent(agent)
	if a == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: leaseNoCall}
	}
	req, err := readEventWaitRequest(args)
	if err != nil {
		return "", err
	}
	patterns, serverNames, appTaken, err := eventWaitPatterns(&req)
	if err != nil {
		return "", err
	}
	if err := bindLeaseGrantWaits(agent, patterns); err != nil {
		return "", err
	}
	if name := d.queuedGrantResource(agent, patterns); name != "" {
		return "You are already in line for " + string(name) + ". End your turn. You will be started again when you get the lease.", nil
	}
	// agent.ended on named sessions is a block on them (#3799), as a wait on sessions was:
	// it reaches every session of the project, on every machine, and wakes on all or any.
	if len(patterns) == 1 && patterns[0].name == "agent.ended" {
		if who := patterns[0].filters["agent"]; len(who) > 0 {
			return d.waitForEnded(agent, who, req.wakeOn, req.minutes, argString(args, "message"))
		}
	}
	neverHereWarning, err := d.eventWaitRefusal(a, req.filters, patterns)
	if err != nil {
		return "", err
	}
	servers, sourceWarning, err := d.eventWaitSources(patterns, serverNames, &req, folderPath(a), appTaken)
	if err != nil {
		return "", err
	}
	warning := neverHereWarning + sourceWarning
	d.eventMu.Lock()
	from := d.eventHead()
	d.eventMu.Unlock()
	// Take the event position before reading state. A result that arrives during
	// the read can still answer the wait.
	if req.checkMachineSetup {
		result, err := d.currentMachineSetupResult(agent, req.filters["machine"][0])
		if err != nil {
			return "", err
		}
		if result != "" {
			d.endWait(agent, "agent", true)
			return warning + result, nil
		}
	}
	at := now()
	wait := newEventWait(from, at, req.minutes, patterns, serverNames, servers)

	// Something already after from, or a server's event that came in a short time before
	// (#4716): answered now, and nothing is left waiting.
	if hit := d.eventWaitHitNow(agent, a, &wait, at); hit != nil {
		d.woke(agent, hit.Position)
		prev := d.endWait(agent, "agent", true)
		replaced := ""
		if prev != nil {
			replaced = replacedWords(prev)
		}
		return warning + replaced + matchedWords(hit, nil), nil
	}
	prev := d.endWait(agent, "agent", true)
	// Only one of EventWait and an open Block is ever current (#3094): the chat draws one
	// card at the foot of the chat, not both.
	d.dropBlock(agent)
	call := &openEventCall{waitID: wait.ID, answer: make(chan string, 1), started: time.Now()}
	// Parked before the record says it waits, so an event in the next instant finds the
	// call to answer rather than starting the agent again.
	d.waitMu.Lock()
	if d.openWaits == nil {
		d.openWaits = map[wire.UUID]*openEventCall{}
	}
	d.openWaits[agent] = call
	d.waitMu.Unlock()
	// What the files it watches are now is not raised as added (#3795). It is taken before the
	// record says it waits (#6410): a file that goes once it waits was seen, so it is removed.
	followed := d.followStartingFileWait(folderPath(a), waitFileGlobs(patterns))
	recorded := d.change(agent, func(a *wire.Agent) { a.EventWait = &wait })
	followed()
	if recorded == nil {
		d.takeOpenWait(agent)
		return "", &Error{Code: CodeNoSuchAgent, Message: "That agent is not here."}
	}
	d.addEventWaitRequestWaiters(agent, patterns)
	d.startMCPWait(servers)
	d.tellEvents(nil)
	d.armWaitTimer()
	prefix := warning + subscribedWords(servers.events)
	if prev != nil {
		prefix += replacedWords(prev)
	}
	// In a dark wake, held only a moment: the next sleep comes soon (#6541).
	holdFor := d.waitHold()
	hold := time.AfterFunc(max(0, holdFor-time.Since(entered)), d.jobFunc("eventwaits timer", func() { d.eventHoldReached(agent, wait.ID) }))
	defer hold.Stop()
	d.waitMu.Lock()
	answerNow := call.answerNow
	d.waitMu.Unlock()
	if answerNow {
		d.eventHoldReached(agent, wait.ID)
	}
	// The runtime cannot advance while the host holds its call, so its turn gives back the
	// project's working place for the wait and takes one again before the answer goes (#8081).
	// A place still being taken back after the last call (#8355) is given up instead: this
	// call takes it back in its turn.
	done := d.live(agent).turnDoneSignal()
	blocked := done != nil && (d.stopRetaking(agent) || d.blockAdmittedTurn(agent))
	var text string
	select {
	case text = <-call.answer:
	case <-d.ctx.Done():
		return prefix + stillWaitingWords(&wait), nil
	}
	if blocked && !d.retakeWorkingPlace(agent, done, entered.Add(holdFor)) {
		text += " " + noPlaceYetWords
	}
	return prefix + text, nil
}

// eventWaitRequest is what a wait_for_event call asks for, after its checks.
type eventWaitRequest struct {
	names             []string
	minutes           int
	timeOnly          bool
	checkMachineSetup bool
	filters           map[string][]string
	bus               busFilter
	wakeOn            string
}

// eventWaitNames is the events a wait_for_event call names, each once.
func eventWaitNames(args map[string]json.RawMessage) []string {
	var names []string
	// type is the word for it everywhere (#4730), and name is read for one release.
	for _, key := range []string{"events", "type", "name"} {
		s, err := stringList(args, key)
		if err != nil {
			continue
		}
		for _, n := range s {
			if n = strings.TrimSpace(n); n != "" && !contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names
}

// readEventWaitRequest reads and checks a wait_for_event call's arguments. The error is
// the refusal.
func readEventWaitRequest(args map[string]json.RawMessage) (eventWaitRequest, error) {
	req := eventWaitRequest{names: eventWaitNames(args)}
	if len(req.names) == 0 {
		return req, eventRefused(`Say what to wait for in events, e.g. ["agent.finished"]. Unknown events and filters say what is offered.`)
	}
	minutes, ok := argInt(args, "until_minutes")
	if !ok {
		return req, eventRefused(deadlineRequiredWords())
	}
	if minutes < waitMinutesLow || minutes > waitMinutesHigh {
		return req, eventRefused(fmt.Sprintf("until_minutes has to be from %d to %d.", waitMinutesLow, waitMinutesHigh))
	}
	req.minutes = minutes
	// A wait on a time alone (#4843): with other events it is refused, since every wait
	// already ends at its deadline, so the agent learns the rule.
	for _, n := range req.names {
		if strings.EqualFold(n, timeReached) {
			req.timeOnly = true
		}
	}
	if req.timeOnly && len(req.names) > 1 {
		return req, eventRefused(timeReachedMixedWords)
	}
	filters, problem := readFilters(args["where"])
	if problem != "" {
		return req, eventRefused(problem)
	}
	req.filters = filters
	bus, problem := waitBusFilter(args)
	if problem != "" {
		return req, eventRefused(problem + " Nothing is waiting.")
	}
	req.bus = bus
	req.checkMachineSetup = argBool(args, "check_machine_setup")
	if req.checkMachineSetup && (len(req.names) != 2 || !contains(req.names, machineReady) ||
		!contains(req.names, machineSetupFailed) || len(filters) != 1 || len(filters["machine"]) != 1 || bus.wide()) {
		return req, eventRefused("check_machine_setup needs machine.ready and machine.setup_failed, with one machine name in where. Nothing is waiting.")
	}
	if req.timeOnly && (len(filters) > 0 || bus.wide() || argString(args, "wake_on") != "") {
		return req, eventRefused("time.reached takes no where, provider, topic, subject or wake_on: it is a time, not an event. Nothing is waiting.")
	}
	req.wakeOn = strings.ToLower(strings.TrimSpace(argString(args, "wake_on")))
	if words := endedWaitWords(req.names, filters, req.wakeOn); words != "" {
		return req, eventRefused(words)
	}
	return req, nil
}

// eventWaitPatterns is the pattern for each name of the wait, the names that are a
// server's events, and the where keys the app's events take. The error is the refusal.
func eventWaitPatterns(req *eventWaitRequest) ([]waitPattern, []string, map[string]bool, error) {
	var patterns []waitPattern
	var serverNames []string
	appTaken, hasServer := appWhereKeys(req.names, req.filters)
	for _, n := range req.names {
		if req.timeOnly {
			patterns = append(patterns, waitPattern{name: timeReached, filters: map[string][]string{}})
			continue
		}
		own := req.filters
		if len(req.names) > 1 && !isServerPattern(strings.ToLower(strings.TrimSpace(n))) {
			own = ownWhere(n, req.filters, appTaken, hasServer)
		}
		p, problem := parsePattern(n, own)
		if problem != "" {
			return nil, nil, nil, eventRefused(problem)
		}
		if words := unnamedBranchWords(&p, req.filters); words != "" {
			return nil, nil, nil, eventRefused(words)
		}
		p.bus = req.bus
		if isServerPattern(p.name) {
			// A server's event is matched by its subscription, not its details: `where`
			// goes to the server (#577). One that names the envelope keeps its where, so
			// the bus, which cannot check it, does not wake it (#4730).
			patterns = append(patterns, waitPattern{name: p.name, filters: serverWaitWhere(req.bus, req.filters), bus: req.bus})
			serverNames = append(serverNames, p.name)
			continue
		}
		patterns = append(patterns, p)
	}
	return patterns, serverNames, appTaken, nil
}

// serverWaitWhere is the where that a server's event pattern keeps: none, or, when it
// names the envelope, all but the server's name.
func serverWaitWhere(bus busFilter, filters map[string][]string) map[string][]string {
	kept := map[string][]string{}
	if !bus.wide() {
		return kept
	}
	for k, v := range filters {
		if k != mcpServerKey {
			kept[k] = v
		}
	}
	return kept
}

func projectChatWaitQuestion(pattern *waitPattern) string {
	if pattern.name != googlechatmcp.AnswerEvent || pattern.bus.subject != nil || len(pattern.bus.topics) != 1 ||
		wire.VerifiedEventTopicId(pattern.bus.topics[0]).Organisation() == "" ||
		pattern.bus.provider != "" && pattern.bus.provider != googlechatmcp.ProjectProvider &&
			pattern.bus.provider != whatsappmcp.Provider && pattern.bus.provider != slackmcp.Provider ||
		len(pattern.filters) != 1 {
		return ""
	}
	ids := pattern.filters["question"]
	if len(ids) == 1 && wire.ValidProjectChatQuestionID(ids[0]) {
		return ids[0]
	}
	return ""
}

func (d *Daemon) eventWaitSources(patterns []waitPattern, names []string, req *eventWaitRequest, folder string, appTaken map[string]bool) (mcpWaitCheck, string, error) {
	if len(patterns) == 1 && projectChatWaitQuestion(&patterns[0]) != "" {
		if !d.controlHas(wire.CapProjectsChatQuestions1) {
			return mcpWaitCheck{}, "", eventRefused("This connection cannot receive project chat answers.")
		}
		return mcpWaitCheck{}, "", nil
	}
	servers, warning, err := d.checkEventWaitServersWithin(eventHoldLimit, names, *req, folder, appTaken)
	if req.bus.wide() && len(req.filters) > 0 {
		warning = "From the person's other machines, where is not checked, so their events do not wake this wait: name the thing in subject to hear them. " + warning
	}
	return servers, warning, err
}

// eventWaitRefusal refuses a wait that nothing would end. Else it is the warning for
// the events that this machine never raises, or "".
func (d *Daemon) eventWaitRefusal(a *wire.Agent, filters map[string][]string, patterns []waitPattern) (string, error) {
	// A wait for its own background commands that nothing would end (#4577).
	if onlyBackgroundEnded(patterns) {
		if words := d.backgroundWaitWords(a); words != "" {
			return "", eventRefused(words)
		}
	}
	if words := branchMovedOnDefaultWords(a, filters, patterns); words != "" {
		return "", eventRefused(words)
	}
	// A server never raises what only a Mac does: a wait on nothing else is refused.
	var neverHere []string
	for _, p := range patterns {
		if neverRaisedHere(p.name) {
			neverHere = append(neverHere, p.name)
		}
	}
	if len(neverHere) > 0 && len(neverHere) == len(patterns) {
		return "", eventRefused(neverHereWords(neverHere) + " Nothing is waiting.")
	}
	if len(neverHere) > 0 {
		return neverHereWords(neverHere) + " ", nil
	}
	return "", nil
}

// branchMovedOnDefaultWords refuses a branch.moved wait on the default branch, or is "".
func branchMovedOnDefaultWords(a *wire.Agent, filters map[string][]string, patterns []waitPattern) string {
	branches, ok := filters["branch"]
	if !ok {
		return ""
	}
	for _, p := range patterns {
		if p.name != "branch.moved" {
			continue
		}
		if main := defaultBranch(folderPath(a)); contains(branches, main) {
			return "branch.moved is not raised for " + main + ", the default branch: this Mac's copy moves only when someone " +
				"pulls. To wait for a pull request to land, wait for pr.merged (or pr.closed) with its pr. Nothing is waiting."
		}
	}
	return ""
}

// checkEventWaitServers checks a wait's server events against what the folder's servers
// offer, `where` as their arguments. It is the check and its warning. One that names the
// envelope also hears the bus (#4730), so a server here that cannot give it is said, not
// refused.
func (d *Daemon) checkEventWaitServers(serverNames []string, req *eventWaitRequest, folder string, appTaken map[string]bool) (mcpWaitCheck, string, error) {
	warning := ""
	servers, err := d.checkMCPWait(serverNames, req.bus.localWhere(req.filters), folder, appTaken)
	if err != nil && req.bus.wide() {
		words := err.Error()
		if e, ok := err.(*Error); ok {
			words = e.Message
		}
		warning += "This folder's servers do not give it (" + strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(words, "Nothing is waiting.")), ".") +
			"), so it is heard from the person's other machines only. "
		servers, err = mcpWaitCheck{}, nil
	}
	if err != nil {
		return servers, "", err
	}
	return servers, warning + servers.warning, nil
}

// newEventWait is the wait record for patterns, from the event at from to minutes after at.
func newEventWait(from int64, at wire.Date, minutes int, patterns []waitPattern, serverNames []string, servers mcpWaitCheck) wire.EventWait {
	deadline := wire.DateOf(at.Time().Add(time.Duration(minutes) * time.Minute))
	wait := wire.EventWait{ID: store.NewUUID(), From: from, Deadline: &deadline, Since: at}
	if len(serverNames) > 0 {
		wait.ServerEvents = servers.events
	}
	for _, p := range patterns {
		wait.Patterns = append(wait.Patterns, p.wire())
	}
	for _, n := range serverNames {
		if isForPersonEvent(n) {
			forPerson := true
			wait.ForPerson = &forPerson
			break
		}
	}
	return wait
}

// eventWaitHitNow is an event that already answers the wait, or nil: one after its from,
// or a server's event that came in a short time before (#4716).
func (d *Daemon) eventWaitHitNow(agent wire.UUID, a *wire.Agent, wait *wire.EventWait, at wire.Date) *wire.Event {
	var hit *wire.Event
	d.waitMu.Lock()
	floor := d.wokeAt[agent]
	d.waitMu.Unlock()
	d.eventMu.Lock()
	for i := range d.eventList {
		e := &d.eventList[i]
		if d.inScope(e, a) && waitMatches(wait, e) {
			c := copyEvent(*e)
			hit = &c
			break
		}
	}
	if hit == nil {
		hit = d.missedServerEvent(wait, a, floor, at.Time())
	}
	d.eventMu.Unlock()
	return hit
}

// addEventWaitRequestWaiters makes the agent a waiter of each request its wait names (#3863).
func (d *Daemon) addEventWaitRequestWaiters(agent wire.UUID, patterns []waitPattern) {
	for _, p := range patterns {
		if !strings.HasPrefix(p.name, "request.") {
			continue
		}
		for _, id := range p.filters["request"] {
			d.addRequestWaiter(wire.UUID(id), agent)
		}
		for _, item := range []string{"pr", "issue"} {
			for _, n := range p.filters[item] {
				d.addForgeRequestWaiter(item, n, agent)
			}
		}
	}
}

// waitBusFilter is wait_for_event's provider, topic, subject and debounce (#4730).
func waitBusFilter(args map[string]json.RawMessage) (busFilter, string) {
	values := map[string][]string{}
	for k := range busKeys {
		raw, ok := args[k]
		if !ok || string(raw) == "null" {
			continue
		}
		var n float64
		if k == "debounce" && json.Unmarshal(raw, &n) == nil {
			values[k] = []string{strconv.FormatFloat(n, 'f', -1, 64)}
			continue
		}
		vs, err := stringList(args, k)
		if err != nil {
			return busFilter{}, "`" + k + "` is text, or for topic a list of text."
		}
		values[k] = vs
	}
	return readBusFilter(values)
}

func argBool(args map[string]json.RawMessage, key string) bool {
	raw, ok := args[key]
	if !ok || string(raw) == "null" {
		return false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b
	}
	return false
}

func argInt(args map[string]json.RawMessage, key string) (int, bool) {
	raw, ok := args[key]
	if !ok || string(raw) == "null" {
		return 0, false
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil && n == float64(int(n)) {
		return int(n), true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// readFilters is each where key's value, one or a list (WorkflowTrigger.filter).
func readFilters(raw json.RawMessage) (map[string][]string, string) {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return map[string][]string{}, ""
	}
	scalar := func(r json.RawMessage) (string, bool) {
		var s string
		if json.Unmarshal(r, &s) == nil {
			return s, true
		}
		var b bool
		if json.Unmarshal(r, &b) == nil {
			return strconv.FormatBool(b), true
		}
		var n float64
		if json.Unmarshal(r, &n) == nil && n == float64(int64(n)) {
			return strconv.FormatInt(int64(n), 10), true
		}
		return "", false
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string][]string{}
	for _, k := range keys {
		if one, ok := scalar(obj[k]); ok {
			out[k] = []string{one}
			continue
		}
		var items []json.RawMessage
		var vs []string
		if json.Unmarshal(obj[k], &items) == nil && len(items) > 0 {
			for _, it := range items {
				if v, ok := scalar(it); ok {
					vs = append(vs, v)
				}
			}
		}
		if len(vs) == 0 || len(vs) != len(items) {
			return nil, `Nothing is waited for: the "` + k + `" in where is not a value. A value is text, ` +
				`a number, true or false, or a list of those, e.g. {"branch": ["main", "develop"]}.`
		}
		out[k] = vs
	}
	return out, ""
}

// cancelWait is cancel_wait.
func (d *Daemon) cancelWait(agent wire.UUID, _ map[string]json.RawMessage) (string, error) {
	if d.Store.Agent(agent) == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: leaseNoCall}
	}
	w := d.endWait(agent, "agent", false)
	if w == nil {
		return "", &Error{Code: wire.FailureNoWait, Message: "You weren't waiting on anything."}
	}
	return "Stopped waiting for " + waitLabel(w) + ".", nil
}

// endWait ends an agent's open wait without waking it; a call still open hears why. It is
// the wait that ended, or nil.
func (d *Daemon) endWait(agent wire.UUID, by wire.EventWaitEndingCanceller, quietly bool) *wire.EventWait {
	a := d.Store.Agent(agent)
	if a == nil || a.EventWait == nil || a.EventWait.Ending != nil {
		return nil
	}
	c, ended := d.endOpenWait(agent, a.EventWait.ID, nil, nil)
	if ended == nil {
		// A match or a deadline ended it first, and that ending wakes the agent (#8156).
		return nil
	}
	w := *ended
	// Stop Waiting, or cancel_wait, on a place in a line leaves the line (#2361); a wait
	// that replaces it keeps the place.
	if name, ok := lineWaitResource(&w, agent); ok && !quietly && (by == "person" || by == "agent") {
		d.leaveLine(agent, name)
	}
	if c != nil {
		if quietly {
			c.answer <- replacedWords(&w)
		} else {
			c.answer <- endedWords(&w, by)
		}
	}
	d.tellEvents(nil)
	d.armWaitTimer()
	return &w
}

// matchWaits is every wait this event satisfies: the call answered when it is still open,
// else the wait ended and the wake queued in one write.
func (d *Daemon) matchWaits(e *wire.Event) {
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		w := a.EventWait
		if w == nil || !d.wakesOn(&a, w, *e) {
			continue
		}
		if w.Ending == nil {
			// A burst on one subject and type is held, and wakes it once (#4730).
			if hold := waitDebounce(w); hold > 0 {
				id, waitID := a.ID, w.ID
				if d.holdBurst("wait:"+string(waitID), hold, *e, func(last wire.Event, n int) { d.wakeHeld(id, waitID, &last, n, hold) }) {
					continue
				}
			}
			d.wakeWait(&a, w, *e, "")
		} else if m := w.Ending.Matched; m != nil && w.ResumePromptID != nil && e.Position != m.Position {
			d.countExtraWakeMatch(&a, w, m, e)
		}
	}
}

// wakesOn is whether e answers the agent's wait w. An agent's own events do not wake it,
// but for its own grant, which is the one thing its place in a line waits for (#2361), and
// the end of its own background commands, which wakes only it (#4577).
func (d *Daemon) wakesOn(a *wire.Agent, w *wire.EventWait, e wire.Event) bool { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if waitID := e.Details["project_event_wait"]; waitID != "" {
		topic := wire.VerifiedEventTopicId(e.Details["project_event_topic"])
		scope := wire.ProjectDeliveryScope{OrganisationId: topic.Organisation(), ProjectId: e.Details["project_event_project"]}
		return w.Ending == nil && e.Position > w.From && string(w.ID) == waitID && d.inScope(&e, a) &&
			slices.ContainsFunc(projectWaitsOf(a), func(wait wire.ProjectEventWait) bool {
				return wait.Matches(scope, topic, e.Name)
			})
	}
	if e.Name == googlechatmcp.AnswerEvent {
		for _, pattern := range waitPatterns(w) {
			if projectChatWaitQuestion(&pattern) != "" {
				return false
			}
		}
	}
	own := e.Details["agent"] == string(a.ID)
	return d.inScope(&e, a) && waitMatches(w, &e) && (!own || e.Name == "lease.granted" || e.Name == backgroundEndedEvent) &&
		(own || e.Name != backgroundEndedEvent)
}

// countExtraWakeMatch counts e in the wake prompt of a wait that was woken by the match m
// and is not running yet: the prompt it will read says so.
func (d *Daemon) countExtraWakeMatch(a *wire.Agent, w *wire.EventWait, m *wire.EventWaitEndingMatched, e *wire.Event) {
	first := d.event(m.Position)
	if first == nil {
		return
	}
	promptID := *w.ResumePromptID
	notice := d.restartNotice(w)
	d.woke(a.ID, e.Position)
	d.change(a.ID, func(a *wire.Agent) {
		if a.EventWait == nil || a.EventWait.Ending == nil || a.EventWait.Ending.Matched == nil {
			return
		}
		// Copied, not written through: the record's parts are shared with readers.
		prompts := append([]wire.QueuedPrompt{}, a.QueuedPrompts...)
		for i := range prompts {
			if prompts[i].ID == promptID {
				w, ending, matched := *a.EventWait, *a.EventWait.Ending, *a.EventWait.Ending.Matched
				matched.ExtraMatches++
				ending.Matched, w.Ending = &matched, &ending
				a.EventWait = &w
				prompts[i].Text = wakeWords(first, int(matched.ExtraMatches)) + notice
			}
		}
		a.QueuedPrompts = prompts
	})
}

// wakeWait ends the wait on e: the call answered when it is still open, else the wake
// queued. burst says what a debounce held, or "".
func (d *Daemon) wakeWait(a *wire.Agent, w *wire.EventWait, e wire.Event, burst string) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	title := "Untitled"
	if a.Title != nil {
		title = *a.Title
	}
	if burst != "" {
		burst = " " + burst
	}
	prompt := wire.QueuedPrompt{ID: store.NewUUID(), Text: wakeWords(&e, 0) + burst + d.restartNotice(w), QueuedAt: now(), From: wire.PromptOriginApp,
		Attachments: []wire.Attachment{}}
	c, ended := d.endOpenWait(a.ID, w.ID, &wire.EventWaitEnding{Matched: &wire.EventWaitEndingMatched{Position: e.Position}}, &prompt)
	if ended == nil {
		// A deadline, a cancel or another event ended it after matchWaits read it (#8156).
		return
	}
	d.woke(a.ID, e.Position)
	if c != nil {
		waited := int(time.Since(c.started).Round(time.Second).Seconds())
		c.answer <- matchedWords(&e, &waited) + burst + d.restartNotice(w)
	} else {
		id, pos := a.ID, e.Position
		d.goJob("event wake", func() { d.sendEventResume(id, prompt.ID, &pos) })
	}
	d.addConsequence(wire.Consequence{Woke: &wire.ConsequenceWoke{AgentID: a.ID, Title: title}}, e.Position)
	d.tellEvents(nil)
	d.armWaitTimer()
}

// wakeHeld wakes the wait on the last of a burst, when it is still the open wait.
func (d *Daemon) wakeHeld(id, waitID wire.UUID, last *wire.Event, n int, held time.Duration) {
	a := d.Store.Agent(id)
	if a == nil || a.EventWait == nil || a.EventWait.ID != waitID || a.EventWait.Ending != nil {
		return
	}
	d.wakeWait(a, a.EventWait, *last, burstWords(n, held))
}

// sendEventResume sends a queued wake; one that cannot go drops the wait, records that the
// agent could not be woken, and says in its chat what it missed.
func (d *Daemon) sendEventResume(id, promptID wire.UUID, position *int64) {
	a := d.Store.Agent(id)
	if a == nil {
		return
	}
	err := d.refuseToRun(a)
	if err == nil {
		err = d.needsSignIn(a.RuntimeID)
	}
	if err == nil {
		d.live(id).kick()
		return
	}
	why := err.Error()
	if e, ok := err.(*Error); ok {
		why = e.Message
	}
	d.change(id, func(a *wire.Agent) {
		kept := a.QueuedPrompts[:0:0]
		for _, q := range a.QueuedPrompts {
			if q.ID != promptID {
				kept = append(kept, q)
			}
		}
		a.QueuedPrompts = kept
		if a.EventWait != nil {
			w := *a.EventWait
			w.Ending = &wire.EventWaitEnding{CouldNotWake: &wire.EventWaitEndingCouldNotWake{Reason: why}}
			a.EventWait = &w
		}
	})
	var e *wire.Event
	if position != nil {
		e = d.event(*position)
	}
	if e == nil {
		d.record(id, runtimeNote("Could not be started again when its wait ended: "+why+"."))
	} else {
		d.record(id, runtimeNote("Missed "+e.Name+" at "+clock(e.At)+" ("+e.Sentence+"): could not be started again, "+why+"."))
		title := "Untitled"
		if a.Title != nil {
			title = *a.Title
		}
		d.addConsequence(wire.Consequence{CouldNotWake: &wire.ConsequenceCouldNotWake{AgentID: id, Title: title, Reason: why}}, *position)
	}
	d.tellEvents(nil)
}

// eventHoldReached answers a call held as long as a call may: still waiting, and the
// agent is waiting now.
func (d *Daemon) eventHoldReached(agent, waitID wire.UUID) {
	a := d.Store.Agent(agent)
	if a == nil || a.EventWait == nil || a.EventWait.ID != waitID || a.EventWait.Ending != nil {
		return
	}
	d.waitMu.Lock()
	c := d.openWaits[agent]
	if c == nil || c.waitID != waitID {
		d.waitMu.Unlock()
		return
	}
	delete(d.openWaits, agent)
	d.waitMu.Unlock()
	c.answer <- stillWaitingWords(a.EventWait)
	label := waitLabel(a.EventWait)
	d.raiseAgentEvent("agent.waiting", agent, "is waiting for "+label+".", map[string]string{"waiting_on": label})
}

// armWaitTimer aims the one timer at the earliest deadline of any open wait.
func (d *Daemon) armWaitTimer() {
	// A wait that ended may have held a server's subscription (#577).
	d.kickMCPEvents()
	var next *time.Time
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if w := a.EventWait; w != nil && w.Ending == nil && w.Deadline != nil {
			t := w.Deadline.Time()
			if next == nil || t.Before(*next) {
				next = &t
			}
		}
	}
	d.waitMu.Lock()
	defer d.waitMu.Unlock()
	if d.waitTimer != nil {
		d.waitTimer.Stop()
		d.waitTimer = nil
	}
	if next == nil || d.ctx.Err() != nil {
		return
	}
	d.waitTimer = time.AfterFunc(max(0, time.Until(*next))+20*time.Millisecond, d.jobFunc("eventwaits timer", d.waitDeadlinesPassed))
}

// waitDeadlineDue says an open wait's deadline has come by at.
func (d *Daemon) waitDeadlineDue(at time.Time) bool {
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if w := a.EventWait; w != nil && w.Ending == nil && w.Deadline != nil && !w.Deadline.Time().After(at) {
			return true
		}
	}
	return false
}

// waitDeadlinesPassed ends every open wait whose deadline has come, timed out: an open call
// hears it, and an agent whose turn has ended is started again to be told.
func (d *Daemon) waitDeadlinesPassed() {
	at := now()
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		w := a.EventWait
		if w == nil || w.Ending != nil || w.Deadline == nil || w.Deadline.Time().After(at.Time()) {
			continue
		}
		d.endWaitWithNoMatch(a.ID, w, timedOutWords(w, at)+d.serverTroubleWords(w))
	}
	d.tellEvents(nil)
	d.armWaitTimer()
}

// endWaitWithNoMatch ends an open wait as a time-out does, with words: an open call hears
// them, and an agent whose turn has ended is started again to be told.
func (d *Daemon) endWaitWithNoMatch(id wire.UUID, w *wire.EventWait, words string) {
	prompt := wire.QueuedPrompt{ID: store.NewUUID(), Text: words + d.restartNotice(w), QueuedAt: now(), From: wire.PromptOriginApp,
		Attachments: []wire.Attachment{}}
	c, ended := d.endOpenWait(id, w.ID, &wire.EventWaitEnding{TimedOut: &struct{}{}}, &prompt)
	switch {
	case ended == nil:
		// An event or a cancel ended it after this read it (#8156).
	case c != nil:
		c.answer <- prompt.Text
	default:
		d.goJob("event timeout", func() { d.sendEventResume(id, prompt.ID, nil) })
	}
}

// endOpenWait ends the open wait waitID in one write, only when the record still shows it
// open (#8156): a match, a deadline and a cancel read the record without a common lock, so
// the check in the write is what lets only one of them end it. A parked call is taken in the
// same write and the wait cleared; with no call, the wait gets ending and prompt is queued,
// and with no ending (a cancel) it is cleared. ended is the wait as it was, or nil when
// another ending came first; c is the call to answer, or nil.
func (d *Daemon) endOpenWait(id, waitID wire.UUID, ending *wire.EventWaitEnding, prompt *wire.QueuedPrompt) (c *openEventCall, ended *wire.EventWait) {
	var was wire.EventWait
	_, err := d.editAgentRecord(id, true, false, func(a *wire.Agent) (bool, error) {
		if a.EventWait == nil || a.EventWait.ID != waitID || a.EventWait.Ending != nil {
			return false, nil
		}
		was = *a.EventWait
		ended = &was
		// waitMu is a leaf lock: nothing that holds it takes agentMu.
		if c = d.takeOpenWait(id); c != nil || ending == nil {
			a.EventWait = nil
			return true, nil
		}
		w := was
		w.Ending, w.ResumePromptID = ending, &prompt.ID
		a.EventWait = &w
		a.QueuedPrompts = append(append([]wire.QueuedPrompt{}, a.QueuedPrompts...), *prompt)
		return true, nil
	})
	if err != nil && c == nil {
		// The write did not save, so nothing is queued to send.
		return nil, nil
	}
	return c, ended
}

// resumeEventWaits is resumeEventWaitsAfterRestart: no call survives a restart, so every
// open wait is an agent to start when its event comes; a wake queued and never sent is
// sent once; a deadline that passed while the host was down ends now.
func (d *Daemon) resumeEventWaits() {
	latest := wire.DateOf(time.Now().Add(waitMinutesHigh * time.Minute))
	for _, a := range d.Store.Agents() { //nolint:gocritic // rangeValCopy: the body changes its own copy
		w := a.EventWait
		if w == nil {
			continue
		}
		if w.Ending == nil && w.Deadline == nil {
			d.change(a.ID, func(a *wire.Agent) {
				if a.EventWait != nil {
					w := *a.EventWait
					w.Deadline = &latest
					a.EventWait = &w
				}
			})
			w = d.Store.Agent(a.ID).EventWait
		}
		if w.Ending == nil {
			d.rematchWait(a.ID, w)
			continue
		}
		if w.ResumePromptID != nil && len(a.QueuedPrompts) > 0 && a.QueuedPrompts[0].ID == *w.ResumePromptID {
			var pos *int64
			if m := w.Ending.Matched; m != nil {
				p := m.Position
				pos = &p
			}
			d.sendEventResume(a.ID, *w.ResumePromptID, pos)
		}
	}
	d.waitDeadlinesPassed()
}

// rematchWait wakes an open wait on the first logged event that answers it (#8157): the
// last host logged the event and stopped before matchWaits ran. An event after the
// deadline does not count, as the deadline would have ended the wait first.
func (d *Daemon) rematchWait(id wire.UUID, w *wire.EventWait) {
	a := d.Store.Agent(id)
	if a == nil || a.State == wire.AgentStateArchived {
		return
	}
	var hits []wire.Event
	d.eventMu.Lock()
	for i := range d.eventList {
		e := &d.eventList[i]
		if w.Deadline != nil && e.At.Time().After(w.Deadline.Time()) {
			continue
		}
		if d.wakesOn(a, w, *e) {
			hits = append(hits, copyEvent(*e))
		}
	}
	d.eventMu.Unlock()
	if len(hits) == 0 {
		return
	}
	d.wakeWait(a, w, hits[0], "")
	for i := range hits[1:] {
		e := &hits[1:][i]
		a := d.Store.Agent(id)
		if a == nil || a.EventWait == nil || a.EventWait.ID != w.ID || a.EventWait.Ending == nil ||
			a.EventWait.Ending.Matched == nil || a.EventWait.ResumePromptID == nil {
			return
		}
		d.countExtraWakeMatch(a, a.EventWait, a.EventWait.Ending.Matched, e)
	}
}

func (d *Daemon) stopEventWaits() {
	d.waitMu.Lock()
	defer d.waitMu.Unlock()
	if d.waitTimer != nil {
		d.waitTimer.Stop()
		d.waitTimer = nil
	}
	if d.blockTimer != nil {
		d.blockTimer.Stop()
		d.blockTimer = nil
	}
}

func (d *Daemon) registerEventWaits() {
	// events/cancelWait: the person, from a window. Nothing starts the agent again for it.
	On(d, wire.CallEventsCancelWait, func(ctx context.Context, c *Client, r wire.CancelWaitRequest) ([]wire.WaitingAgent, error) {
		if d.Store.Agent(r.AgentID) == nil {
			return nil, &Error{Code: CodeNoSuchAgent, Message: "That agent is not here."}
		}
		if d.endWait(r.AgentID, "person", false) == nil {
			return nil, &Error{Code: wire.FailureNoWait, Message: "That agent is not waiting on anything."}
		}
		return d.waitingAgents(), nil
	})
}
