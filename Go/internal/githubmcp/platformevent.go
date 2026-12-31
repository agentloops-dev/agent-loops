package githubmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/google/go-github/v92/github"
)

// ProjectPullRequestOpened projects supported GitHub App deliveries to stable
// references. The caller verifies the signature and installation first.
//
// The webhook's author_association is what the App can see: a member whose organisation
// membership is private is CONTRIBUTOR or NONE there (#10701). For an author the payload
// does not trust, canWrite asks GitHub whether they can push to the repository. An error
// from it refuses the delivery and is returned, so the caller can log why.
func ProjectPullRequestOpened(ctx context.Context, event *github.PullRequestEvent, canWrite CanWrite) (wire.MCPOccurrence, bool, error) {
	action := event.GetAction()
	if action != "opened" && action != "ready_for_review" {
		return wire.MCPOccurrence{}, false, nil
	}
	pr := event.GetPullRequest()
	repo := event.GetRepo().GetID()
	if pr.GetDraft() || repo <= 0 || pr.GetID() <= 0 || pr.GetNumber() <= 0 || pr.GetHead().GetRepo().GetID() != repo {
		return wire.MCPOccurrence{}, false, nil
	}
	author := pr.GetUser()
	login, typ := author.GetLogin(), author.GetType()
	if !isOwnAuthor(pr.GetAuthorAssociation(), login, typ) {
		if canWrite == nil || typ == "Bot" || strings.HasSuffix(login, "[bot]") || login == "" {
			return wire.MCPOccurrence{}, false, nil
		}
		write, err := canWrite(ctx, repo, login)
		if err != nil || !write {
			return wire.MCPOccurrence{}, false, err
		}
	}
	occurrence, ok := pullRequestOpened(repo, pr.GetID(), pr.GetNumber(), pr.GetCreatedAt().Time)
	return occurrence, ok, nil
}

func pullRequestOpened(repo, id int64, number int, at time.Time) (wire.MCPOccurrence, bool) {
	if repo <= 0 || id <= 0 || number <= 0 || at.IsZero() {
		return wire.MCPOccurrence{}, false
	}
	return wire.MCPOccurrence{
		EventId: fmt.Sprintf("github.com:pr.opened:%d:%d", repo, id),
		Name:    "pr.opened", Timestamp: at.UTC().Format(time.RFC3339Nano),
		Data: map[string]wire.JSONValue{
			"repositoryId":  json.RawMessage(strconv.FormatInt(repo, 10)),
			"pullRequestId": json.RawMessage(strconv.FormatInt(id, 10)),
			"number":        json.RawMessage(strconv.Itoa(number)),
		},
	}, true
}
