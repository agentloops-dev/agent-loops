package gitlabmcp

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
)

// Pipelines of any trigger on GitLab (#4217), in the github server's shape (#3810): run.completed
// is a pipeline of the project that finished, whatever started it (a push, a tag, a schedule, a
// person) and whatever its status, from the finished pipelines updated since; one event per
// pipeline and update time, so a pipeline retried is a new one.

// finished is a pipeline status that is done: GitLab's scope=finished, and skipped.
func finished(status string) bool {
	return status == "success" || status == "failed" || status == "canceled" || status == "skipped"
}

// CompletedPipeline is a pipeline that finished, as run.completed sees it: one of main, a tag,
// a schedule or a person, which no merge request owns, or a merge request's. Name is its name
// (workflow:name, or "Pipeline #<id>"), Number its iid, Source what started it (push, web,
// schedule, merge_request_event…), Branch its ref (a branch or a tag). Trusted says whether a
// member with Reporter access or more started it, never a bot (#728).
type CompletedPipeline struct {
	ID, Number                   int
	Name, Source, Branch, SHA    string
	URL, Status, Actor, At, Path string
	Created                      string
	Trusted                      bool
}

func (c *CompletedPipeline) run() map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "number": c.Number, "event": c.Source, "branch": c.Branch,
		"headSha": c.SHA, "url": c.URL, "actor": c.Actor}
}

func (c *CompletedPipeline) data() map[string]any {
	run := c.run()
	run["conclusion"] = c.Status
	return map[string]any{"run": run, "completedAt": c.At}
}

// FinishedPipelines are the finished pipelines updated at or after since, on branch (a branch
// or a tag) when it is set, or the one pipeline run, in any order. The listing is shared by
// every wait (#932).
func (g *RealGitLab) FinishedPipelines(ctx context.Context, project, branch string, run int, since string) ([]Pipeline, Listed, error) {
	var list []pipelineJSON
	var listed Listed
	if run != 0 {
		var p pipelineJSON
		if err := g.get(ctx, fmt.Sprintf("projects/%s/pipelines/%d", pid(project), run), true, &p); err != nil {
			return nil, Listed{}, err
		}
		list = []pipelineJSON{p}
	} else {
		path := fmt.Sprintf("projects/%s/pipelines?scope=finished&order_by=updated_at&sort=desc&updated_after=%s",
			pid(project), url.QueryEscape(since))
		var err error
		if list, listed, err = newest(ctx, g, path, since, func(p pipelineJSON) string { return p.UpdatedAt }); err != nil {
			return nil, Listed{}, err
		}
	}
	var out []Pipeline
	for i := range list {
		p := &list[i]
		if finished(p.Status) && !mcpevents.Before(p.UpdatedAt, since) && (branch == "" || p.Ref == branch) {
			out = append(out, p.pipeline())
		}
	}
	return out, listed, nil
}

// CompletedPipeline is a pipeline as run.completed raises it: who started it, and when it finished.
func (g *RealGitLab) CompletedPipeline(ctx context.Context, project string, id int) (*CompletedPipeline, error) {
	var p pipelineJSON
	if err := g.get(ctx, fmt.Sprintf("projects/%s/pipelines/%d", pid(project), id), true, &p); err != nil {
		return nil, err
	}
	trusted, err := g.trusted(ctx, project, p.User)
	if err != nil {
		return nil, err
	}
	at := p.FinishedAt
	if at == "" {
		at = p.UpdatedAt
	}
	c := CompletedPipeline{ID: p.ID, Number: p.IID, Name: p.pipeline().Name, Source: p.Source, Branch: p.Ref, SHA: p.SHA,
		URL: p.WebURL, Status: p.Status, At: mcpevents.Normalized(at), Created: p.CreatedAt, Path: pathOf(p.WebURL, project),
		Trusted: trusted}
	if p.User != nil {
		c.Actor = p.User.Username
	}
	return &c, nil
}

// pathOf is a project's path from one of its pages' web address (group/app/-/pipelines/12),
// or project as asked for when it has none.
func pathOf(web, project string) string {
	u, err := url.Parse(web)
	if err != nil {
		return project
	}
	if p, _, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/-/"); ok && p != "" {
		return p
	}
	return project
}
