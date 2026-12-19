package agentsd

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// forgeWorkRefs uses the forge item and its address to establish the scope at start.
func forgeWorkRefs(item *wire.ForgeItem) []wire.SessionRefInput {
	ref, ok := lineage.RefOf(item.Node)
	if !ok || (item.Node.Kind != lineage.KindIssue && item.Node.Kind != lineage.KindPR) {
		return nil
	}
	u, err := url.Parse(deref(item.URL))
	if err != nil {
		return nil
	}
	instance := u.Host
	if instance == "" {
		instance = publicRefInstance(ref.Provider)
	}
	key := wire.SessionRefKey{Provider: ref.Provider, Instance: instance, ScopeKind: "repository",
		ScopeID: ref.Topic, ItemKind: "issue", ItemID: ref.ID}
	if item.Node.Kind == lineage.KindPR {
		key.ItemKind = "pullRequest"
	}
	switch ref.Provider {
	case "jira":
		key.ScopeKind = "project"
	case "linear":
		// The workspace is part of Linear's issue URL. Team keys alone can repeat.
		workspace, tail, found := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/issue/")
		if !found || workspace == "" || strings.Contains(workspace, "/") ||
			strings.SplitN(tail, "/", 2)[0] != ref.ID {
			return nil
		}
		key.ScopeKind, key.ScopeID = "team", workspace+"/"+ref.Topic
	case "azureboards":
		key.ScopeKind = "project"
	}
	input, err := normalizedRef(wire.SessionRefInput{Key: key})
	if err != nil {
		return nil
	}
	return []wire.SessionRefInput{input}
}

func (d *Daemon) eventWorkRefs(e *wire.Event) []wire.SessionRefInput {
	if !strings.HasPrefix(e.Name, "issue.") {
		return d.eventPRRefs(*e)
	}
	if e.Name == "issue.closed" {
		return nil
	}
	var payload struct {
		Issue struct {
			URL string `json:"url"`
		} `json:"issue"`
	}
	if json.Unmarshal([]byte(e.Details["payload"]), &payload) != nil {
		return nil
	}
	raw := payload.Issue.URL
	repo, n, ok := issueOfURL(raw)
	if !ok && raw != "" {
		_, root := d.forgejoRoot()
		repo, n, ok = issueOfURLOn(raw, root)
	}
	if !ok {
		return nil
	}
	return forgeWorkRefs(&wire.ForgeItem{Node: repo.issue(n), URL: &raw})
}

// eventPRRefs uses the same verified PR coordinates as Lineage's event reader.
func (d *Daemon) eventPRRefs(e wire.Event) []wire.SessionRefInput { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	raw := eventPRURL(&e)
	if raw == "" {
		return nil
	}
	repo, n, ok := d.prOfURLHere(raw)
	if !ok {
		return nil
	}
	return forgeWorkRefs(&wire.ForgeItem{Node: repo.pr(n), URL: &raw})
}

// epicLeads uses Lineage's reverse lookup for candidates. A typed assignment is
// current only while it is on the session record, even if an old edge still exists.
func (d *Daemon) epicLeads(epic wire.ForgeItem, archived bool) []*wire.Agent { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	st := d.lineage()
	nodes := []wire.LineageNode{st.Canon(epic.Node)}
	for _, ref := range forgeWorkRefs(&epic) {
		node := st.Canon(refNode(&ref))
		if !slices.Contains(nodes, node) {
			nodes = append(nodes, node)
		}
	}
	seen := make(map[wire.UUID]bool)
	var out []*wire.Agent
	for _, node := range nodes {
		for _, edge := range st.Links(node).Links {
			if edge.To != node || edge.From.Kind != lineage.KindSession || edge.Rel != lineage.RelWorksOn {
				continue
			}
			id, ok := lineage.SessionID(edge.From.Ref)
			session := wire.UUID(id)
			if !ok || seen[session] {
				continue
			}
			a := d.Store.Agent(session)
			if a == nil || !hasSessionLabel(a, leadLabel) || !archived && a.State == wire.AgentStateArchived {
				continue
			}
			assigned := d.hasWorkRef(a, node)
			legacy := node == nodes[0] && edge.Source != sessionRefSource &&
				(edge.EndedAt == nil || archived && a.State == wire.AgentStateArchived)
			if !assigned && !legacy {
				continue
			}
			seen[session] = true
			out = append(out, a)
		}
	}
	return out
}

func workRefsLine(a *wire.Agent) string {
	if len(a.WorksOn) == 0 {
		return ""
	}
	refs := make([]string, 0, len(a.WorksOn))
	for i := range a.WorksOn {
		ref := &a.WorksOn[i]
		key := ref.Ref.Key
		refs = append(refs, key.Provider+" "+key.Instance+" "+key.ScopeKind+" "+key.ScopeID+" "+
			key.ItemKind+" "+key.ItemID+" ("+string(ref.Owner)+")")
	}
	return " Work refs: " + strings.Join(refs, ", ") + "."
}

// workRefForgeNode maps supported typed issue coordinates to the existing forge
// adapter. The caller must verify the returned item's full identity.
func workRefForgeNode(node wire.LineageNode) (wire.LineageNode, bool) {
	ref, ok := lineage.RefOf(node)
	if !ok || ref.Type != "issue-ref" || node.Kind != lineage.KindIssue {
		return node, false
	}
	_, scopeKind, _ := strings.Cut(ref.Topic, "/")
	encodedScope, encodedItem, found := strings.Cut(ref.ID, "/")
	scope, scopeErr := url.QueryUnescape(encodedScope)
	item, itemErr := url.QueryUnescape(encodedItem)
	if !found || scopeErr != nil || itemErr != nil {
		return node, false
	}
	switch scopeKind {
	case "team", "project":
		if ref.Provider == "azureboards" {
			if n, err := strconv.Atoi(item); err == nil && n > 0 {
				return boardsNode(scope, n), true
			}
		}
		if ref.Provider == "linear" || ref.Provider == "jira" {
			return keyedIssue(ref.Provider, item), true
		}
	case "repository":
		if n, err := strconv.Atoi(item); err == nil && n > 0 {
			return forgeRepo{ref.Provider, scope}.issue(n), true
		}
	}
	return node, false
}

func forgeItemMatchesRef(item *wire.ForgeItem, node wire.LineageNode) bool {
	return slices.ContainsFunc(forgeWorkRefs(item), func(ref wire.SessionRefInput) bool { return refNode(&ref) == node })
}

func (d *Daemon) hasWorkRef(a *wire.Agent, node wire.LineageNode) bool {
	st := d.lineage()
	return slices.ContainsFunc(a.WorksOn, func(ref wire.SessionWorkRef) bool {
		return st.Canon(refNode(&ref.Ref)) == node
	})
}

func personWorkRefs(a *wire.Agent) []wire.SessionRefInput {
	var out []wire.SessionRefInput
	for i := range a.WorksOn {
		work := &a.WorksOn[i]
		if work.Owner == wire.SessionLabelOwnerPerson {
			out = append(out, work.Ref)
		}
	}
	return out
}

// A short label from a forge form may name the explicit ref on a different
// repository. It must not assign the same number in the target folder as well.
func removeConflictingStartLabels(a *wire.Agent, add map[wire.SessionRefKey]wire.SessionRefInput) {
	if a.LegacyRefScope == nil || len(add) == 0 {
		return
	}
	a.Labels = slices.DeleteFunc(a.Labels, func(label wire.SessionLabel) bool {
		local, ok := scopedLabelRef(*a.LegacyRefScope, label.Value)
		if !ok {
			return false
		}
		if _, assigned := add[local.Key]; assigned {
			return false
		}
		for key, ref := range add {
			if key.ItemKind == local.Key.ItemKind &&
				(key.ItemID == local.Key.ItemID || refCoordinate(ref.ItemKey) == local.Key.ItemID) {
				return true
			}
		}
		return false
	})
}
