package wire

import (
	"encoding/json"
	"strconv"
)

// GitHubConnectorTarget uses the installation and repository IDs from GitHub.
// The repository name can change without changing either ID.
func GitHubConnectorTarget(installation, repository int64) ConnectorActionTarget {
	return ConnectorActionTarget{
		Provider: "github", Account: strconv.FormatInt(installation, 10),
		Container: strconv.FormatInt(repository, 10),
	}
}

// GitHubWorkAction resolves the authenticated person's Work action. The
// reference in the request supplies the item scope for item reads and comments.
func GitHubWorkAction(operation string, request json.RawMessage, person string) (ConnectorActionUse, bool) {
	action := ConnectorActionUse{Kind: "person", ID: person,
		Operation: ConnectorActionOperation{Name: operation, Writes: operation == CallForgeComment.Name}}
	switch operation {
	case CallForgeChecks.Name, CallForgeIssues.Name, CallForgePulls.Name:
		return action, true
	case CallForgeIssue.Name, CallForgePull.Name, CallForgeComment.Name:
		var item struct {
			Node LineageNode `json:"node"`
		}
		if json.Unmarshal(request, &item) != nil {
			return action, false
		}
		ref, err := ParseRef(item.Node.Ref)
		if err != nil || ref.Provider != "github" {
			return action, false
		}
		action.Item = new(ref.Type + ":" + ref.ID)
		return action, true
	default:
		return action, false
	}
}

// GitHubActionToolName identifies the MCP permission for the corresponding Work action.
func GitHubActionToolName(operation string) string {
	switch operation {
	case CallForgeComment.Name:
		return "add_issue_comment"
	case CallForgeIssue.Name:
		return "issue_read"
	case CallForgeIssues.Name:
		return "list_issues"
	case CallForgePulls.Name:
		return "list_pull_requests"
	default:
		return "pull_request_read"
	}
}
