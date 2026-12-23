package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) configuredProjectForgeRunPullAction(ctx context.Context, forge Forge, call *wire.ForgeProjectExecute,
	check func(context.Context) error) (wire.ForgeDone, error) {
	var request wire.ForgeMergeRequest
	if json.Unmarshal(call.Request, &request) != nil || !wire.ConfiguredProjectForgeRunsPullAction(forge.Name(), call.Operation) {
		return wire.ForgeDone{}, Invalid("Give a supported project pull request action.")
	}
	ref, ok := forge.Owns(request.Node)
	if !ok || !ref.pr() || !wire.ProjectForgeNodeInScope(&request.Node, forge.Name(), call.Repository) {
		return wire.ForgeDone{}, Invalid("Give a pull request from the project's repository.")
	}
	item, err := forge.Item(ctx, ref, "")
	if err != nil || item.Item.Node.Ref != request.Node.Ref {
		return wire.ForgeDone{}, errors.New("the forge could not verify the pull request")
	}
	action, err := projectPullWriteAction(call.Operation, &request, &item)
	if err != nil {
		return wire.ForgeDone{}, err
	}
	if !slices.Contains(forge.Caps().itemActions(item), action) {
		return wire.ForgeDone{}, Invalid("This action is unavailable for the pull request.")
	}
	if err := check(ctx); err != nil {
		return wire.ForgeDone{}, err
	}
	var done wire.ForgeDone
	switch call.Operation {
	case wire.CallForgeMerge.Name:
		method := ""
		if request.Method != nil {
			method = string(*request.Method)
		}
		done, err = forge.Merge(ctx, ref, request.Sha, method, action == wire.ForgeActionAutoMerge)
	case wire.CallForgeRerun.Name:
		done, err = forge.Rerun(ctx, ref)
	case wire.CallForgeReady.Name:
		err = forge.Ready(ctx, ref)
	case wire.CallForgeCancelAutoMerge.Name:
		err = forge.CancelAutoMerge(ctx, ref)
	default:
		return wire.ForgeDone{}, Invalid("This action is unavailable for the pull request.")
	}
	if err != nil {
		return wire.ForgeDone{}, projectForgePullWriteError(call.Operation)
	}
	d.forgeWrote()
	return done, nil
}

func projectPullWriteAction(operation string, request *wire.ForgeMergeRequest, item *wire.ForgeItemDetail) (wire.ForgeAction, error) {
	switch operation {
	case wire.CallForgeMerge.Name:
		if item.Item.Draft != nil && *item.Item.Draft {
			return "", Invalid("Mark the pull request ready before merging.")
		}
		if request.Sha == "" || deref(item.Head) != request.Sha {
			return "", Invalid("The pull request head changed. Refresh it before merging.")
		}
		if request.Auto != nil && *request.Auto {
			return wire.ForgeActionAutoMerge, nil
		}
		return wire.ForgeActionMerge, nil
	case wire.CallForgeRerun.Name:
		if !slices.ContainsFunc(item.Checks, func(check wire.ForgeCheck) bool { return check.State == "failing" }) {
			return "", Invalid("The pull request has no failed checks to rerun.")
		}
		return wire.ForgeActionRerun, nil
	case wire.CallForgeReady.Name:
		return wire.ForgeActionReady, nil
	case wire.CallForgeCancelAutoMerge.Name:
		return wire.ForgeActionCancelAutoMerge, nil
	default:
		return "", Invalid("This action is unavailable for the pull request.")
	}
}

func projectForgePullWriteError(operation string) error {
	switch operation {
	case wire.CallForgeMerge.Name:
		return errors.New("the forge did not confirm whether it requested a merge")
	case wire.CallForgeRerun.Name:
		return errors.New("the forge did not confirm whether it reran the checks")
	case wire.CallForgeReady.Name:
		return errors.New("the forge did not confirm whether it marked the pull request ready")
	case wire.CallForgeCancelAutoMerge.Name:
		return errors.New("the forge did not confirm whether it cancelled auto-merge")
	default:
		return errors.New("the forge did not confirm whether it changed the pull request")
	}
}
