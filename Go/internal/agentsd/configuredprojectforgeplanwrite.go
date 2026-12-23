package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// planWriteAsk is a project plan write, read from its request: the issue, and either a child to
// add or the blockers to put on it and take off it.
type planWriteAsk struct {
	node        wire.LineageNode
	child       *forgeChild
	add, remove []wire.LineageNode
}

func parseProjectAddChild(raw json.RawMessage, repository string) (planWriteAsk, error) {
	var request wire.ForgeAddChildRequest
	if json.Unmarshal(raw, &request) != nil {
		return planWriteAsk{}, Invalid("Give a project forge add-child request.")
	}
	title, issue := strings.TrimSpace(deref(request.Title)), strings.TrimSpace(deref(request.Issue))
	level := strings.ToLower(strings.TrimSpace(deref(request.Level)))
	switch {
	case (title == "") == (issue == ""):
		return planWriteAsk{}, Invalid("Give a new child's title or an issue that is there, one of them.")
	case len(title) > forgeTitleMost:
		return planWriteAsk{}, Invalid("A title is at most %d bytes.", forgeTitleMost)
	case !slices.Contains(childLevels, level):
		return planWriteAsk{}, Invalid("A child's level is story, task, spike or bug, not %s.", level)
	case issue != "" && !projectIssueRef(issue, repository):
		return planWriteAsk{}, Invalid("Give a child as #12 or %s#12, in the project's repository.", repository)
	}
	child := &forgeChild{Title: title, Issue: issue, Level: level}
	if level != "" {
		child.Labels = []string{level}
	}
	return planWriteAsk{node: request.Node, child: child}, nil
}

func parseProjectBlockedBy(raw json.RawMessage) (planWriteAsk, error) {
	var request wire.ForgeBlockedByRequest
	if json.Unmarshal(raw, &request) != nil {
		return planWriteAsk{}, Invalid("Give a project forge blocked-by request.")
	}
	if n, most := len(request.Add)+len(request.Remove), forgeBlockersMost; n == 0 || len(request.Add) > most || len(request.Remove) > most {
		return planWriteAsk{}, Invalid("Name between 1 and %d issues to add or take off.", most)
	}
	return planWriteAsk{node: request.Node, add: request.Add, remove: request.Remove}, nil
}

// planBlocker is one blocker to link or unlink.
type planBlocker struct {
	ref     forgeRef
	blocked bool
}

// blockersInScope are the blockers of ask on forge, each another issue in the project's repository.
func blockersInScope(forge Forge, ask *planWriteAsk, repository string) ([]planBlocker, error) {
	var todo []planBlocker
	for i, b := range append(slices.Clone(ask.add), ask.remove...) {
		ref, ok := forge.Owns(b)
		if !ok || ref.pr() || b == ask.node || !wire.ProjectForgeNodeInScope(&b, forge.Name(), repository) {
			return nil, Invalid("Give blockers that are other issues in the project's repository.")
		}
		todo = append(todo, planBlocker{ref: ref, blocked: i < len(ask.add)})
	}
	return todo, nil
}

// configuredProjectForgePlanWrite adds a child to an issue's plan, or changes its blockers, after
// the grant check (#10314). The issue, every blocker and a named child must be in the project's
// repository; the item is read first, so a number from another repository cannot stand in for it.
// A forge with no plan writes (GitLab and Bitbucket) refuses, as on the machine's own path.
func (d *Daemon) configuredProjectForgePlanWrite(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var ask planWriteAsk
	var err error
	if call.Operation == wire.CallForgeAddChild.Name {
		ask, err = parseProjectAddChild(call.Request, call.Repository)
	} else {
		ask, err = parseProjectBlockedBy(call.Request)
	}
	if err != nil {
		return wire.ForgeDone{}, err
	}
	ref, ok := forge.Owns(ask.node)
	if !ok || !wire.ConfiguredProjectPlanFieldForge(forge.Name()) || ref.pr() || !wire.ProjectForgeNodeInScope(&ask.node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give an issue from the project's repository.")
	}
	todo, err := blockersInScope(forge, &ask, call.Repository)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != ask.node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the item")
	}
	if err := planWriteSupported(forge, call.Operation); err != nil {
		return wire.ForgeDone{}, err
	}
	if ask.child != nil && ask.child.Issue == "" {
		// A new child is in the epic's feature (#3265), by the epic's own feature label.
		ask.child.Labels = append(ask.child.Labels, epicFeatureLabels(item.Item.Labels)...)
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	err = writePlan(ctx, forge, ref, &ask, todo)
	// Some links may be written before one fails, and a new issue that did not become a child is
	// still made: forget the kept answers either way.
	d.forgeWrote()
	if err != nil {
		var refused *forgeCannot
		if errors.As(err, &refused) {
			return wire.ForgeDone{}, forgeCannotErr(call.Operation, forge, err)
		}
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it changed the plan")
	}
	return wire.ForgeDone{}, nil
}

// planWriteSupported says why forge has no operation (add-child or blocked-by), if it has none.
func planWriteSupported(forge Forge, operation string) error {
	caps := forge.Caps()
	switch {
	case !caps.Plan:
		return forgeCannotErr(operation, forge, cannot(actionPlan))
	case operation == wire.CallForgeAddChild.Name && !caps.AddChild:
		return forgeCannotErr(operation, forge, cannot(actionAddChild))
	case operation == wire.CallForgeBlockedBy.Name && !caps.BlockedBy:
		return forgeCannotErr(operation, forge, cannot(actionBlockedBy))
	}
	return nil
}

// epicFeatureLabels is the first feature: label among labels, as a list of at most one.
func epicFeatureLabels(labels []wire.ForgeLabel) []string {
	for _, l := range labels {
		if len(l.Name) > len(featurePrefix) && strings.EqualFold(l.Name[:len(featurePrefix)], featurePrefix) {
			return []string{l.Name}
		}
	}
	return nil
}

func writePlan(ctx context.Context, forge Forge, ref forgeRef, ask *planWriteAsk, todo []planBlocker) error {
	if ask.child != nil {
		_, err := forge.AddChild(ctx, ref, *ask.child)
		return err
	}
	for _, b := range todo {
		if err := forge.SetBlockedBy(ctx, ref, b.ref, b.blocked); err != nil {
			return err
		}
	}
	return nil
}

// projectIssueRef says ref is #12 or repository#12: an issue in the project's repository, never a
// URL or another repository.
func projectIssueRef(ref, repository string) bool {
	name, number, ok := strings.Cut(ref, "#")
	if !ok || number == "" || len(number) > 9 || strings.Trim(number, "0123456789") != "" {
		return false
	}
	return name == "" || strings.EqualFold(name, repository)
}
