package githubmcp

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/google/go-github/v92/github"
)

// ProjectPullRequestOpened projects supported GitHub App deliveries to stable
// references. The caller verifies the signature and installation first.
func ProjectPullRequestOpened(event *github.PullRequestEvent) (wire.MCPOccurrence, bool) {
	action := event.GetAction()
	if action != "opened" && action != "ready_for_review" {
		return wire.MCPOccurrence{}, false
	}
	pr := event.GetPullRequest()
	repo := event.GetRepo().GetID()
	if pr.GetDraft() || repo <= 0 || pr.GetID() <= 0 || pr.GetNumber() <= 0 {
		return wire.MCPOccurrence{}, false
	}
	author := pr.GetUser()
	if pr.GetHead().GetRepo().GetID() != repo || !isOwnAuthor(pr.GetAuthorAssociation(), author.GetLogin(), author.GetType()) {
		return wire.MCPOccurrence{}, false
	}
	return pullRequestOpened(repo, pr.GetID(), pr.GetNumber(), pr.GetCreatedAt().Time)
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
