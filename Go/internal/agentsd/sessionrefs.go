package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	maxSessionRefs     = 32
	maxSessionRefBytes = 512
	sessionRefSource   = "session-ref"
)

func (d *Daemon) registerSessionRefs() {
	On(d, wire.CallAgentsSetRefs, func(_ context.Context, _ *Client, r wire.SetRefsRequest) (wire.Agent, error) {
		return d.setRefs(r, wire.SessionLabelOwnerPerson)
	})
}

func validRefPart(value string) bool {
	return value != "" && !strings.ContainsAny(value, "#?\\") && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func normalizedRefKey(key wire.SessionRefKey) (wire.SessionRefKey, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	key.Provider = strings.ToLower(key.Provider)
	key.Instance = strings.ToLower(key.Instance)
	if key.ScopeKind != "repository" && key.ScopeKind != "group" && key.ScopeKind != "project" && key.ScopeKind != "team" {
		return key, Invalid("Unknown work ref scope.")
	}
	switch key.ItemKind {
	case "issue", "pullRequest":
	case "release":
		// A release is a version tag of a repository, as v1.24.0 (#9856): its release node
		// carries a release session's cost (#4524).
		if key.ScopeKind != "repository" || !isReleaseTag(key.ItemID) {
			return key, Invalid("A release work ref names a repository and a version tag, as v1.24.0.")
		}
	default:
		return key, Invalid("Unknown work ref item kind.")
	}
	for _, value := range []string{key.Provider, key.Instance, key.ScopeID, key.ItemID} {
		if !validRefPart(value) || len(value) > maxSessionRefBytes {
			return key, Invalid("A work ref needs a bounded provider, instance, scope ID and item ID.")
		}
	}
	if strings.ContainsAny(key.Instance, "@/") || (wire.Ref{Provider: key.Provider, Type: "issue", ID: "1"}).Check() != nil {
		return key, Invalid("Use the forge host for the work ref instance.")
	}
	return key, nil
}

func normalizedRef(input wire.SessionRefInput) (wire.SessionRefInput, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	var err error
	input.Key, err = normalizedRefKey(input.Key)
	if err != nil {
		return input, err
	}
	for _, part := range []*string{input.ScopePath, input.ItemKey} {
		if part != nil && !validRefPart(*part) {
			return input, Invalid("Invalid work ref coordinates.")
		}
	}
	b, err := json.Marshal(input)
	if err != nil || len(b) > maxSessionRefBytes {
		return input, Invalid("A work ref can be at most %d bytes.", maxSessionRefBytes)
	}
	if _, err := wire.ParseRef(refNode(&input).Ref); err != nil {
		return input, Invalid("Invalid work ref coordinates.")
	}
	return input, nil
}

func refChanges(r *wire.SetRefsRequest) (map[wire.SessionRefKey]wire.SessionRefInput, map[wire.SessionRefKey]bool, error) {
	if len(r.Add) > maxSessionRefs || len(r.Remove) > maxSessionRefs || len(r.KeepLabels) > maxSessionRefs {
		return nil, nil, Invalid("A work ref edit can have at most %d entries in each list.", maxSessionRefs)
	}
	add := make(map[wire.SessionRefKey]wire.SessionRefInput)
	remove := make(map[wire.SessionRefKey]bool)
	for _, input := range r.Add {
		ref, err := normalizedRef(input)
		if err != nil {
			return nil, nil, err
		}
		if previous, ok := add[ref.Key]; ok && !sameRefInput(&previous, &ref) {
			return nil, nil, Invalid("An added work ref has conflicting coordinates.")
		}
		add[ref.Key] = ref
	}
	for _, input := range r.Remove {
		key, err := normalizedRefKey(input)
		if err != nil {
			return nil, nil, err
		}
		if _, both := add[key]; both {
			return nil, nil, Invalid("A work ref cannot be added and removed in the same change.")
		}
		remove[key] = true
	}
	return add, remove, nil
}

func sameRefInput(a, b *wire.SessionRefInput) bool {
	return a.Key == b.Key && refCoordinate(a.ScopePath) == refCoordinate(b.ScopePath) &&
		refCoordinate(a.ItemKey) == refCoordinate(b.ItemKey)
}

func refCoordinate(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func workRefKey(ref *wire.SessionWorkRef) wire.SessionRefKey { return ref.Ref.Key }

func scopeOfKey(k *wire.SessionRefKey) wire.SessionRefScope {
	return wire.SessionRefScope{Provider: k.Provider, Instance: k.Instance, ScopeKind: k.ScopeKind, ScopeID: k.ScopeID}
}

func (d *Daemon) startRefScope(folder string) *wire.SessionRefScope {
	repo := d.folderRepo(folder)
	remote, ok := d.folderOrigin(folder)
	origin, parsed := parseRemote(remote)
	if !ok || !parsed || repo.forge == "" || repo.path == "" || repo.forge == "azuredevops" {
		return nil
	}
	return &wire.SessionRefScope{Provider: repo.forge, Instance: strings.ToLower(origin.host), ScopeKind: "repository", ScopeID: repo.path}
}

func scopedLabelRef(scope wire.SessionRefScope, label string) (wire.SessionRefInput, bool) {
	kind := "issue"
	match := issueLabel.FindStringSubmatch(label)
	if match == nil {
		kind = "pullRequest"
		match = prLabel.FindStringSubmatch(label)
	}
	if match == nil {
		return wire.SessionRefInput{}, false
	}
	number, err := strconv.Atoi(match[1])
	if err != nil || number <= 0 {
		return wire.SessionRefInput{}, false
	}
	key := wire.SessionRefKey{Provider: scope.Provider, Instance: scope.Instance, ScopeKind: scope.ScopeKind,
		ScopeID: scope.ScopeID, ItemKind: kind, ItemID: strconv.Itoa(number)}
	ref, err := normalizedRef(wire.SessionRefInput{Key: key})
	return ref, err == nil
}

func refLabel(label string) bool {
	return issueLabel.MatchString(label) || prLabel.MatchString(label) ||
		linearLabel.MatchString(label) || abLabel.MatchString(label)
}

func legacyRefEvidence(edge *wire.LineageLink, label string) (wire.SessionRefInput, bool) {
	if edge.Rel != lineage.RelWorksOn || (edge.Source != lineage.SourceStart && edge.Source != lineage.SourcePerson && edge.Source != lineage.SourceAgent) {
		return wire.SessionRefInput{}, false
	}
	ref, ok := lineage.RefOf(edge.To)
	if !ok {
		return wire.SessionRefInput{}, false
	}
	// These legacy coordinates imply a single public instance. The other adapters'
	// older nodes did not distinguish self-hosted instances or tracker accounts.
	instance := publicRefInstance(ref.Provider)
	if instance == "" {
		return wire.SessionRefInput{}, false
	}
	scope := wire.SessionRefScope{Provider: ref.Provider, Instance: instance, ScopeKind: "repository", ScopeID: ref.Topic}
	input, ok := scopedLabelRef(scope, label)
	return input, ok && refNode(&input) == edge.To
}

func publicRefInstance(provider string) string {
	switch provider {
	case "github":
		return "github.com"
	case "bitbucket":
		return "bitbucket.org"
	default:
		return ""
	}
}

func migratedLabel(label *store.LegacyLabel, ref *wire.SessionRefInput) wire.SessionWorkRef {
	return wire.SessionWorkRef{Ref: *ref, Owner: label.Owner, AddedAt: label.AddedAt, LegacyLabel: &label.Value}
}

func migrateRefLabel(a *wire.Agent, label *store.LegacyLabel, evidence []wire.LineageLink) {
	if !refLabel(label.Value) {
		return
	}
	matches := make(map[wire.SessionRefKey]wire.SessionRefInput)
	if a.LegacyRefScope != nil {
		if input, ok := scopedLabelRef(*a.LegacyRefScope, label.Value); ok {
			matches[input.Key] = input
		}
	}
	for _, edge := range evidence {
		if input, ok := legacyRefEvidence(&edge, label.Value); ok {
			matches[input.Key] = input
		}
	}
	if len(matches) == 1 {
		for _, input := range matches {
			if i := slices.IndexFunc(a.WorksOn, func(ref wire.SessionWorkRef) bool { return workRefKey(&ref) == input.Key }); i >= 0 {
				if label.Owner == wire.SessionLabelOwnerPerson {
					a.WorksOn[i] = migratedLabel(label, &input)
				}
				return
			}
			if len(a.WorksOn) < maxSessionRefs {
				a.WorksOn = append(a.WorksOn, migratedLabel(label, &input))
				return
			}
		}
	}
	reason := "originalScopeUnknown"
	switch {
	case linearLabel.MatchString(label.Value):
		reason = "trackerUnknown"
	case len(matches) > 1:
		reason = "conflictingLinks"
	case len(matches) == 1:
		reason = "refLimit"
	}
	if len(a.UnresolvedRefs) < maxSessionRefs {
		a.UnresolvedRefs = append(a.UnresolvedRefs, wire.UnresolvedSessionRef{Label: label.Value, Reason: reason})
	}
}

// migrateRefLabels makes a's refs from the labels it had before labels were removed (#7935,
// #9848), once: a record with refs already keeps them.
func migrateRefLabels(a *wire.Agent, labels []store.LegacyLabel, evidence []wire.LineageLink) bool {
	if a.RefsRevision != nil {
		return false
	}
	a.WorksOn = slices.Clone(a.WorksOn)
	for i := range labels {
		migrateRefLabel(a, &labels[i], evidence)
	}
	revision := int64(1)
	a.RefsRevision = &revision
	return true
}

func hasRefLabel(labels []store.LegacyLabel) bool {
	return slices.ContainsFunc(labels, func(l store.LegacyLabel) bool { return refLabel(l.Value) })
}

func (d *Daemon) refEvidence(a *wire.Agent, labels []store.LegacyLabel) []wire.LineageLink {
	if a.RefsRevision != nil || !hasRefLabel(labels) {
		return nil
	}
	n := d.sessionNode(a.ID)
	st := d.lineage()
	if a.State == wire.AgentStateArchived {
		return slices.DeleteFunc(st.Links(n).Links, func(l wire.LineageLink) bool { return l.From != n })
	}
	return st.ActiveFrom(n, lineage.RelWorksOn)
}

// removeStoredLabels deletes the session labels the store found on disk (#9848): the refs of
// a record that has none yet are made from them first, as a read made them before.
func (d *Daemon) removeStoredLabels() {
	held := d.Store.TakeLegacyLabels()
	for id, labels := range held {
		current := d.Store.Agent(id)
		if current == nil {
			continue
		}
		evidence := d.refEvidence(current, labels)
		if _, err := d.editAgentRecord(id, false, false, func(a *wire.Agent) (bool, error) {
			migrateRefLabels(a, labels, evidence)
			return true, nil
		}); err != nil {
			log.Printf("agent %s: could not delete its labels: %v", id, err)
		}
	}
	if len(held) > 0 {
		log.Printf("made work refs from the labels of %d sessions, and deleted the labels (#9848)", len(held))
	}
}

func bumpRefsRevision(a *wire.Agent) {
	revision := *a.RefsRevision + 1
	a.RefsRevision = &revision
}

func applyRefChanges(a *wire.Agent, r wire.SetRefsRequest, actor wire.SessionLabelOwner, //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	add map[wire.SessionRefKey]wire.SessionRefInput, remove map[wire.SessionRefKey]bool) (bool, error) {
	refs := slices.Clone(a.WorksOn)
	for i := range a.WorksOn {
		ref := &a.WorksOn[i]
		if !remove[workRefKey(ref)] {
			delete(add, workRefKey(ref))
			continue
		}
		if actor == wire.SessionLabelOwnerAgent && ref.Owner == wire.SessionLabelOwnerPerson {
			return false, Invalid("An agent cannot remove a work ref that belongs to the person.")
		}
	}
	refs = slices.DeleteFunc(refs, func(ref wire.SessionWorkRef) bool { return remove[workRefKey(&ref)] })
	if len(refs)+len(add) > maxSessionRefs {
		return false, Invalid("A session can have at most %d work refs.", maxSessionRefs)
	}
	for _, input := range r.Add {
		key, _ := normalizedRefKey(input.Key)
		ref, ok := add[key]
		if !ok {
			continue
		}
		delete(add, key)
		refs = append(refs, wire.SessionWorkRef{Ref: ref, Owner: actor, AddedAt: now()})
	}
	// keepLabels dismisses an unresolved ref: before labels were removed (#9848), its label stayed.
	unresolved := slices.DeleteFunc(slices.Clone(a.UnresolvedRefs), func(ref wire.UnresolvedSessionRef) bool {
		return slices.Contains(r.KeepLabels, ref.Label)
	})
	if len(unresolved) != len(a.UnresolvedRefs) && actor == wire.SessionLabelOwnerAgent {
		return false, Invalid("Only the person can dismiss an unresolved work ref.")
	}
	if slices.EqualFunc(refs, a.WorksOn, func(left, right wire.SessionWorkRef) bool { return workRefKey(&left) == workRefKey(&right) }) &&
		len(unresolved) == len(a.UnresolvedRefs) {
		return false, nil
	}
	a.WorksOn, a.UnresolvedRefs = refs, unresolved
	return true, nil
}

func (d *Daemon) setRefs(r wire.SetRefsRequest, actor wire.SessionLabelOwner) (wire.Agent, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	add, remove, err := refChanges(&r)
	if err != nil {
		return wire.Agent{}, err
	}
	current := d.Store.Agent(r.AgentID)
	if current == nil || current.Purpose != nil {
		return wire.Agent{}, noSuchAgent()
	}
	node := d.sessionNode(r.AgentID)
	got, err := d.editAgentRecord(r.AgentID, false, false, func(a *wire.Agent) (bool, error) {
		if r.ExpectedRevision != nil && (a.RefsRevision == nil || *r.ExpectedRevision != *a.RefsRevision) {
			return false, &Error{Code: wire.FailureChangedElsewhere, Message: "Work refs changed elsewhere. Read them again."}
		}
		migrated := migrateRefLabels(a, nil, nil)
		before := slices.Clone(a.WorksOn)
		changed, err := applyRefChanges(a, r, actor, maps.Clone(add), remove)
		if changed {
			if err := d.recordRefRemovals(a, before, node); err != nil {
				return false, err
			}
			bumpRefsRevision(a)
		}
		return changed || migrated, err
	})
	if err != nil {
		return wire.Agent{}, err
	}
	return *got, nil
}

func (d *Daemon) recordRefRemovals(a *wire.Agent, before []wire.SessionWorkRef, node wire.LineageNode) error {
	a.RemovedWorkRefs = removedRefs(before, a.WorksOn, d.pendingRefRemovals(a, node))
	if len(a.RemovedWorkRefs) > maxSessionRefs {
		return Invalid("Work ref links are still being saved. Try again.")
	}
	return nil
}

func removedRefs(before, after, pending []wire.SessionWorkRef) []wire.SessionWorkRef {
	removed := slices.Clone(pending)
	for i := range before {
		ref := &before[i]
		if !slices.ContainsFunc(after, func(kept wire.SessionWorkRef) bool { return workRefKey(&kept) == workRefKey(ref) }) &&
			!slices.ContainsFunc(removed, func(ended wire.SessionWorkRef) bool { return workRefKey(&ended) == workRefKey(ref) }) {
			removed = append(removed, *ref)
		}
	}
	return removed
}

func (d *Daemon) setSessionRefs(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return "", Invalid("Invalid work ref edit.")
	}
	var r wire.SetRefsRequest
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", Invalid("Invalid work ref edit.")
	}
	r.AgentID = id
	a, err := d.setRefs(r, wire.SessionLabelOwnerAgent)
	if err != nil {
		return "", err
	}
	result, err := json.Marshal(struct {
		WorksOn  []wire.SessionWorkRef `json:"worksOn"`
		Revision *int64                `json:"refsRevision"`
	}{a.WorksOn, a.RefsRevision})
	return string(result), err
}
