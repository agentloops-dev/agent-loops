package agentsd

import (
	"net/url"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// nodeOfURL is the issue or pull request at a web address, and the address's scheme and host
// (for the links to its pull requests on a GitLab of its own): github.com/o/r/issues/5,
// <gitlab>/group/project/-/issues/5, codeberg.org/o/r/issues/5, bitbucket.org/w/r/issues/5, linear.app/<team>/issue/ENG-4/..., <jira>/browse/PROJ-12,
// dev.azure.com/org/project/_workitems/edit/12 (#3815), or a pull request's.
func nodeOfURL(raw string) (wire.LineageNode, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return wire.LineageNode{}, "", false
	}
	base := u.Scheme + "://" + u.Host
	if repo, n, ok := prOfURL(raw); ok {
		return repo.pr(n), base, true
	}
	path := strings.Trim(u.Path, "/")
	if strings.EqualFold(u.Host, "linear.app") {
		parts := strings.Split(path, "/")
		if len(parts) >= 3 && parts[1] == "issue" && linearLabel.MatchString(strings.ToUpper(parts[2])) {
			return linearNode(strings.ToUpper(parts[2])), base, true
		}
		return wire.LineageNode{}, "", false
	}
	if project, id, ok := boardsOfURL(path); ok {
		return boardsNode(project, id), "", true
	}
	if key, ok := strings.CutPrefix(path, "browse/"); ok && !strings.EqualFold(u.Host, "github.com") && linearLabel.MatchString(strings.ToUpper(key)) {
		return jiraNode(strings.ToUpper(key)), "", true
	}
	if r, n, ok := ofURL(u.Host, path, false); ok {
		return r.issue(n), base, true
	}
	return wire.LineageNode{}, "", false
}

// nodeOfURLHere is nodeOfURL, or an issue or a pull request on the connected Forgejo (#3850),
// whose host's name need not say Forgejo, with the Forgejo's root as the base: it may be
// under a path of its host. An address on the connected Azure DevOps Server (#4107) has the
// Server's root as the base, as it may be under a path of its host too (tfs/).
func (d *Daemon) nodeOfURLHere(raw string) (wire.LineageNode, string, bool) {
	if root := d.azureDevOpsServerRoot(); onAzureDevOpsRoot(raw, root) {
		base := strings.TrimSuffix(root, "/")
		if repo, n, ok := azureDevOpsOfURLOn(raw, root); ok {
			return repo.pr(n), base, true
		}
		if node, _, ok := nodeOfURL(raw); ok {
			return node, base, true
		}
	}
	if _, root := d.forgejoRoot(); root != "" {
		base := strings.TrimSuffix(root, "/")
		if repo, n, ok := forgejoOfURLOn(raw, root, "/pulls/"); ok {
			return repo.pr(n), base, true
		}
		if repo, n, ok := forgejoOfURLOn(raw, root, "/issues/"); ok {
			return repo.issue(n), base, true
		}
	}
	return nodeOfURL(raw)
}
