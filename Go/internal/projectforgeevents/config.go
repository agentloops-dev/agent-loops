// Package projectforgeevents defines the scoped event settings shared by the daemon and control plane.
package projectforgeevents

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/azureboardsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/azuredevopsmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/bitbucketmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/jiramcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/linearmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type Provider struct {
	Kind        string
	Argument    string
	AuthEnv     string // Environment variable name; the credential is supplied by the machine.
	SiteEnv     string
	IdentityEnv string
	PRKind      string
	RunKind     string
	EventNames  func() []string
}

func For(kind string) (Provider, bool) {
	switch kind {
	case "gitlab":
		return Provider{Kind: kind, Argument: "project", AuthEnv: "GITLAB_TOKEN", SiteEnv: "GITLAB_URL",
			PRKind: "mr", RunKind: "pipeline", EventNames: gitlabmcp.EventNames}, true
	case "forgejo":
		return Provider{Kind: kind, Argument: "repo", AuthEnv: "FORGEJO_TOKEN", SiteEnv: "FORGEJO_URL",
			PRKind: "pr", RunKind: "run", EventNames: forgejomcp.EventNames}, true
	case "bitbucket":
		return Provider{Kind: kind, Argument: "repo", AuthEnv: "BITBUCKET_TOKEN", IdentityEnv: "BITBUCKET_EMAIL",
			PRKind: "pr", RunKind: "run", EventNames: bitbucketmcp.EventNames}, true
	case "azuredevops":
		return Provider{Kind: kind, Argument: "repo", AuthEnv: "AZURE_DEVOPS_TOKEN", SiteEnv: "AZURE_DEVOPS_URL",
			PRKind: "pr", RunKind: "run", EventNames: azuredevopsmcp.EventNames}, true
	case "azureboards":
		return Provider{Kind: kind, AuthEnv: "AZURE_DEVOPS_TOKEN", SiteEnv: "AZURE_DEVOPS_URL",
			EventNames: azureboardsmcp.EventNames}, true
	case "linear":
		return Provider{Kind: kind, Argument: "team", AuthEnv: "LINEAR_API_KEY", EventNames: linearmcp.EventNames}, true
	case "jira":
		return Provider{Kind: kind, Argument: "project", AuthEnv: "JIRA_API_TOKEN", SiteEnv: "JIRA_URL", IdentityEnv: "JIRA_EMAIL",
			EventNames: jiramcp.EventNames}, true
	default:
		return Provider{}, false
	}
}

func ForConnection(connection string) (Provider, bool) {
	polling, ok := strings.CutPrefix(connection, "project-")
	kind, _, hasSeparator := strings.Cut(polling, ":")
	if !ok || !hasSeparator {
		return Provider{}, false
	}
	return For(kind)
}

var scopePart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)
var azureScopePart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,99}$`)

func (p *Provider) ValidScope(scope string) bool {
	if len(scope) > 240 {
		return false
	}
	parts := strings.Split(scope, "/")
	if !p.validScopeLength(len(parts)) {
		return false
	}
	check := scopePart
	if p.Kind == "azuredevops" || p.Kind == "azureboards" {
		check = azureScopePart
	}
	for _, part := range parts {
		if !check.MatchString(part) || part != strings.TrimSpace(part) {
			return false
		}
	}
	return true
}

func (p *Provider) validScopeLength(length int) bool {
	switch p.Kind {
	case "gitlab":
		return length >= 2
	case "azuredevops":
		return length == 3
	case "jira":
		return length == 1
	default:
		return length == 2
	}
}

func (p *Provider) PollValue(scope string) string {
	if p.Kind == "linear" {
		_, team, _ := strings.Cut(scope, "/")
		return team
	}
	return scope
}

func (p *Provider) ValidSite(site string) bool {
	if site == "" {
		return p.Kind != "jira"
	}
	if p.SiteEnv == "" || len(site) > 240 {
		return false
	}
	address, err := url.Parse(site)
	return err == nil && address.Scheme == "https" && address.Hostname() != "" && address.User == nil &&
		!address.ForceQuery && address.RawQuery == "" && address.Fragment == ""
}

func (p *Provider) OccurrenceInScope(scope, event string, occurrence *wire.MCPOccurrence) bool {
	resource := "issue"
	switch {
	case strings.HasPrefix(event, "checks.") && p.Kind == "gitlab", strings.HasPrefix(event, "deploy."):
		resource = p.RunKind
	case strings.HasPrefix(event, "pr."), strings.HasPrefix(event, "checks."), strings.HasPrefix(event, "review."):
		resource = p.PRKind
	case strings.HasPrefix(event, "run."):
		resource = p.RunKind
	case !strings.HasPrefix(event, "issue."):
		return false
	}
	return mcpevents.ReferenceInScope(p.Kind, resource, scope, event, occurrence)
}
