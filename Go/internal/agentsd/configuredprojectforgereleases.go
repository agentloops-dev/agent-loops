package agentsd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func configuredProjectForgeReleases(ctx context.Context, forge Forge, scope forgeScope,
	call *wire.ForgeProjectExecute, check func(context.Context) error) (any, error) {
	var tag string
	limit := forgeReleasesDefault
	if call.Operation == wire.CallForgeRelease.Name {
		var request wire.ForgeReleaseRequest
		if json.Unmarshal(call.Request, &request) != nil {
			return nil, Invalid("Give a project release reference.")
		}
		provider, repo, named, ok := releaseOfNode(request.Node)
		if !ok || provider != forge.Name() || !strings.EqualFold(repo, call.Repository) {
			return nil, Invalid("Give a release from the project's repository.")
		}
		tag, limit = named, forgeReleasesMost
	} else {
		var request wire.ForgeReleasesRequest
		if json.Unmarshal(call.Request, &request) != nil || request.Folder != nil {
			return nil, Invalid("Give the registered project repository without a folder override.")
		}
		if request.Limit != nil {
			if *request.Limit < 1 || *request.Limit > forgeReleasesMost {
				return nil, Invalid("Give a release limit from 1 to %d.", forgeReleasesMost)
			}
			limit = int(*request.Limit)
		}
	}
	releases, err := forge.Releases(ctx, scope, limit)
	if err != nil {
		return nil, err
	}
	for i := range releases {
		if !wire.ProjectForgeReleaseInScope(&releases[i], forge.Name(), call.Repository) {
			return nil, errors.New("the forge returned a release outside the project's repository")
		}
	}
	markLatest(releases)
	slices.SortStableFunc(releases, func(a, b wire.ForgeRelease) int {
		return cmp.Or(cmp.Compare(releaseAt(&b), releaseAt(&a)), cmp.Compare(a.Node.Ref, b.Node.Ref))
	})
	list := wire.ForgeReleases{Releases: append([]wire.ForgeRelease{}, releases...)}
	if tag == "" {
		return list, nil
	}
	return forgeReleaseDetail(ctx, forge, call.Repository, tag, &list,
		func(ctx context.Context, repo, base, head string) ([]compareCommit, string, error) {
			if err := check(ctx); err != nil {
				return nil, "", err
			}
			return forge.ReleaseCommits(ctx, repo, base, head)
		})
}
