package azuredevopsmcp

import (
	"context"
	"fmt"
)

// timelineRecord is one record of a build's timeline: a stage, a job, a task or a checkpoint.
type timelineRecord struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Result   string `json:"result"`
	Log      *struct {
		ID int `json:"id"`
	} `json:"log"`
	Issues []struct {
		Type    string            `json:"type"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	} `json:"issues"`
}

// timeline is a build's records.
func (f *RealAzureDevOps) timeline(ctx context.Context, repo string, build int) ([]timelineRecord, error) {
	var t struct {
		Records []timelineRecord `json:"records"`
	}
	if err := f.get(ctx, api(fmt.Sprintf("%sbuild/builds/%d/timeline", projectPath(repo), build), nil), false, &t); err != nil {
		return nil, err
	}
	return t.Records, nil
}
