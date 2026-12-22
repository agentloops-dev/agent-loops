package agentsd

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type projectForgeReleaseFixture struct {
	Forge
	releases []wire.ForgeRelease
	compares int
}

func (f *projectForgeReleaseFixture) Name() string { return "gitlab" }

func (f *projectForgeReleaseFixture) Releases(context.Context, forgeScope, int) ([]wire.ForgeRelease, error) {
	return f.releases, nil
}

func (f *projectForgeReleaseFixture) ReleaseCommits(_ context.Context, repo, base, head string) ([]compareCommit, string, error) {
	if repo != "group/repo" || base != "v1" || head != "v2" {
		return nil, "", errors.New("comparison went outside the registered release range")
	}
	f.compares++
	return []compareCommit{{Message: "Improve release work (!5)"}}, "", nil
}

func TestProjectForgeReleasesRejectForeignRowsAndRecheckBeforeComparing(t *testing.T) {
	t.Parallel()
	const repo = "group/repo"
	const method = "gitlab"
	newest := forgeReleaseOf(method, repo, "", "v2", "", "", false, false,
		"", "2026-12-22T10:00:00Z", "", "", 0, "")
	older := forgeReleaseOf(method, repo, "", "v1", "", "", false, false,
		"", "2026-12-21T10:00:00Z", "", "", 0, "")
	fixture := &projectForgeReleaseFixture{releases: []wire.ForgeRelease{newest, older}}
	ctx := t.Context()
	allow := func(context.Context) error { return nil }
	call := wire.ForgeProjectExecute{Repository: repo, Operation: wire.CallForgeReleases.Name, Request: mustRaw(wire.ForgeReleasesRequest{})}
	got, err := configuredProjectForgeReleases(ctx, fixture, nil, &call, allow)
	list, ok := got.(wire.ForgeReleases)
	if err != nil || !ok || len(list.Releases) != 2 || list.Releases[0].Tag != "v2" || !list.Releases[0].Latest {
		t.Fatalf("release list = %+v, %v", got, err)
	}
	fixture.releases[0].Repo = "group/other"
	if _, err := configuredProjectForgeReleases(ctx, fixture, nil, &call, allow); err == nil {
		t.Fatal("the project returned a release from another repository")
	}
	fixture.releases[0].Repo = repo
	call.Operation, call.Request = wire.CallForgeRelease.Name, mustRaw(wire.ForgeReleaseRequest{Node: newest.Node})
	refused := errors.New("grant revoked")
	_, err = configuredProjectForgeReleases(ctx, fixture, nil, &call, func(context.Context) error { return refused })
	if !errors.Is(err, refused) || fixture.compares != 0 {
		t.Fatalf("comparison after revocation: %d calls, %v", fixture.compares, err)
	}
	got, err = configuredProjectForgeReleases(ctx, fixture, nil, &call, allow)
	detail, ok := got.(wire.ForgeReleaseDetail)
	if err != nil || !ok || len(detail.Pulls) != 1 || detail.Pulls[0].Node.Ref != "gitlab:mr:group/repo#5" || fixture.compares != 1 {
		t.Fatalf("release detail = %+v, %v", got, err)
	}
}
