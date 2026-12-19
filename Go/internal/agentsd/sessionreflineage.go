package agentsd

import (
	"net/url"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func refNode(ref *wire.SessionRefInput) wire.LineageNode {
	k := ref.Key
	kind, typ := lineage.KindIssue, "issue"
	switch k.ItemKind {
	case "pullRequest":
		kind, typ = lineage.KindPR, wire.PullType(k.Provider)
	case "release":
		// The node a version tag's CI runs and merged PRs go on (forgeRepo.release), #9856.
		kind, typ = lineage.KindRelease, "release"
	}
	// Preserve the established coordinates where those coordinates imply the instance.
	// Else include instance and scope kind so different forges cannot share a node.
	topic, id := k.ScopeID, k.ItemID
	if !hasLegacyRefCoordinates(ref) {
		topic = url.QueryEscape(k.Instance) + "/" + k.ScopeKind
		id = url.QueryEscape(k.ScopeID) + "/" + url.QueryEscape(k.ItemID)
		typ += "-ref"
	}
	return lineage.NodeOf(kind, wire.Ref{Provider: k.Provider, Type: typ, Topic: strings.ToLower(topic), ID: id})
}

// These nodes match the existing forge cache without losing any part of the ref key.
func hasLegacyRefCoordinates(ref *wire.SessionRefInput) bool {
	k := ref.Key
	return k.ScopeKind == "repository" && k.Instance == publicRefInstance(k.Provider) &&
		(ref.ScopePath == nil || *ref.ScopePath == k.ScopeID) &&
		(ref.ItemKey == nil || *ref.ItemKey == k.ItemID)
}

func refRevision(a *wire.Agent) int64 {
	if a.RefsRevision == nil {
		return 0
	}
	return *a.RefsRevision
}

// reconcileRefLinks runs under the session's tell lock on edits and during recovery.
func (d *Daemon) reconcileRefLinks(a wire.Agent) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if a.RefsRevision == nil || len(a.WorksOn)+len(a.RemovedWorkRefs) == 0 {
		return
	}
	s := d.sessionNode(a.ID)
	st := d.lineage()
	wanted := make(map[wire.LineageNode]wire.SessionWorkRef)
	if a.State != wire.AgentStateArchived {
		for i := range a.WorksOn {
			ref := &a.WorksOn[i]
			wanted[st.Canon(refNode(&ref.Ref))] = *ref
		}
	}
	removed := make(map[wire.LineageNode]bool)
	for i := range a.RemovedWorkRefs {
		removed[st.Canon(refNode(&a.RemovedWorkRefs[i].Ref))] = true
	}
	for _, edge := range st.ActiveFrom(s, lineage.RelWorksOn) {
		if _, keep := wanted[edge.To]; keep {
			delete(wanted, edge.To)
			continue
		}
		if a.State == wire.AgentStateArchived || edge.Source == sessionRefSource || removed[edge.To] {
			d.unlink(s, edge.To, lineage.RelWorksOn)
		}
	}
	folder := folderPath(&a)
	for to := range wanted {
		d.link(s, to, lineage.RelWorksOn, sessionRefSource)
		d.lineageDo(func() {
			d.lineageReportsHealth(s, to)
			if repo, n, ok := issueOfNode(to); ok {
				d.noteIssueParent(folder, repo, n)
			}
		})
	}
}

func (d *Daemon) recoverSessionRefLinks() {
	list := d.Store.Agents()
	for i := range list {
		a := &list[i]
		if len(a.WorksOn)+len(a.RemovedWorkRefs) == 0 {
			continue
		}
		unlock := d.lockAgentTell(a.ID)
		if current := d.Store.Agent(a.ID); current != nil {
			d.reconcileRefLinks(*current)
		}
		unlock()
	}
}

// Drop removal receipts only after their edge has ended. Keep the whole edit bounded
// when Lineage could not write its projection.
func (d *Daemon) pendingRefRemovals(a *wire.Agent, node wire.LineageNode) []wire.SessionWorkRef {
	if len(a.RemovedWorkRefs) == 0 {
		return nil
	}
	st := d.lineage()
	active := st.ActiveFrom(node, lineage.RelWorksOn)
	return slices.DeleteFunc(slices.Clone(a.RemovedWorkRefs), func(ref wire.SessionWorkRef) bool {
		node := st.Canon(refNode(&ref.Ref))
		return !slices.ContainsFunc(active, func(edge wire.LineageLink) bool { return edge.To == node })
	})
}

func mappedRefLabel(a *wire.Agent, label string) bool {
	return slices.ContainsFunc(a.WorksOn, func(ref wire.SessionWorkRef) bool {
		return ref.LegacyLabel != nil && strings.EqualFold(*ref.LegacyLabel, label)
	})
}
