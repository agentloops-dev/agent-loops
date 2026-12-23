package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) configuredProjectForgeReview(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	// Both review requests name the head shown to the reviewer. Only a request for changes has a body.
	var request wire.ForgeRequestChangesRequest
	if json.Unmarshal(call.Request, &request) != nil || strings.TrimSpace(request.Sha) == "" {
		return wire.ForgeDone{}, Invalid("Give a pull request and the head commit it showed.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !ref.pr() || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give a pull request from the project's repository.")
	}
	changes := call.Operation == wire.CallForgeRequestChanges.Name
	body := strings.TrimSpace(request.Body)
	if changes && (body == "" || len(body) > forgeCommentMost) {
		return wire.ForgeDone{}, Invalid("Give a review of 1 to %d bytes.", forgeCommentMost)
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref || item.Item.State != "open" {
		return wire.ForgeDone{}, errors.New("the forge could not verify an open pull request")
	}
	if deref(item.Head) != request.Sha {
		return wire.ForgeDone{}, Invalid("The pull request head changed. Refresh it before reviewing.")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	var done wire.ForgeDone
	if changes {
		done, err = forge.RequestChanges(ctx, ref, request.Sha, body)
	} else {
		done, err = forge.Approve(ctx, ref, request.Sha)
	}
	if err != nil {
		return wire.ForgeDone{}, errors.New("the forge did not confirm whether it submitted the review")
	}
	d.forgeWrote()
	return done, nil
}
