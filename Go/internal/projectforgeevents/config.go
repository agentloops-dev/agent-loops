// Package projectforgeevents defines the scoped event settings shared by the daemon and control plane.
package projectforgeevents

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/bitbucketmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/forgejomcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitlabmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type Provider struct {
	Kind       string
	Argument   string
	AuthEnv    string // Environment variable name; the credential is supplied by the machine.
	SiteEnv    string
	PRKind     string
	RunKind    string
	EventNames func() []string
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
		return Provider{Kind: kind, Argument: "repo", AuthEnv: "BITBUCKET_TOKEN",
			PRKind: "pr", RunKind: "run", EventNames: bitbucketmcp.EventNames}, true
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

func (p *Provider) ValidScope(scope string) bool {
	if len(scope) > 240 {
		return false
	}
	parts := strings.Split(scope, "/")
	if len(parts) < 2 || p.Kind != "gitlab" && len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		if !scopePart.MatchString(part) {
			return false
		}
	}
	return true
}

func (p *Provider) ValidSite(site string) bool {
	if site == "" {
		return true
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
	case strings.HasPrefix(event, "pr."), strings.HasPrefix(event, "checks."):
		resource = p.PRKind
	case strings.HasPrefix(event, "run."):
		resource = p.RunKind
	case !strings.HasPrefix(event, "issue."):
		return false
	}
	return mcpevents.ReferenceInScope(p.Kind, resource, scope, event, occurrence)
}
