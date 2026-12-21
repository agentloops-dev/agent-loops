package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		issues := &cobra.Command{Use: "issues", Short: "issues in this folder"}
		var state, label string
		list := &cobra.Command{Use: "list", Short: "list issues in this folder", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return a.issuesList(state, label, a.o.limit) }}
		list.Flags().StringVar(&state, "state", "open", "open, closed or all")
		list.Flags().StringVar(&label, "label", "", "only issues with this label")
		issues.AddCommand(list)
		issues.AddCommand(&cobra.Command{Use: "get <number|ref>", Short: "read one issue", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return a.issueGet(args[0]) }})
		issues.AddCommand(&cobra.Command{Use: "next", Short: "ready issues in the forge's order", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return a.issuesNext() }})
		root.AddCommand(issues)
	})
}

// issuePages leaves filtering and ordering to forge/issues. The server cursor, not a
// locally sorted copy, selects the next page.
func issuePages(ctx context.Context, c caller, p *place, req *wire.ForgeListRequest, all bool) ([]wire.ForgeItem, bool, error) {
	rows := make([]wire.ForgeItem, 0)
	for len(rows) < 10000 {
		r, err := c.Call(ctx, string(p.machine.ID), "forge/issues", req)
		if err != nil {
			return nil, false, unreachable(p.machineName(), err)
		}
		var page wire.ForgeList
		if err := json.Unmarshal(r, &page); err != nil {
			return nil, false, err
		}
		rows = append(rows, page.Items...)
		if page.Cursor == nil || *page.Cursor == "" {
			return rows, false, nil
		}
		if !all {
			return rows, true, nil
		}
		req.Cursor = page.Cursor
	}
	return rows, true, nil
}

func (a *app) issuesList(state, label string, limit int64) error {
	if limit < 1 || limit > 100 {
		return &exit{code: exitError, msg: "--limit must be between 1 and 100"}
	}
	s, p, err := connect(a.ctx, &a.o)
	if err != nil {
		return err
	}
	defer s.Close()
	if p.folder == "" {
		return notInFolder(&p)
	}
	filters, err := filterValues(a.o.filters, "state", "label", "assignee", "query", "feature")
	if err != nil {
		return err
	}
	if v := filters["state"]; v != "" {
		state = v
	}
	if v := filters["label"]; v != "" {
		label = v
	}
	if state != "open" && state != "closed" && state != "all" {
		return &exit{code: exitError, msg: "--state must be open, closed or all"}
	}
	req := wire.ForgeListRequest{Folder: new(string(p.folder)), State: &state, Limit: &limit}
	if v := filters["assignee"]; v != "" {
		req.Assignee = &v
	}
	if v := filters["query"]; v != "" {
		req.Query = &v
	}
	if v := filters["feature"]; v != "" {
		req.Feature = &v
	}
	if label != "" {
		req.Label = &label
	}
	rows, more, err := issuePages(a.ctx, s, &p, &req, a.o.all)
	if err != nil {
		return err
	}
	if a.o.output != "table" {
		ids := make([]string, len(rows))
		for i := range rows {
			ids[i] = rows[i].Node.Ref
		}
		if err := writeRecords(a.out, a.o.output, rows, ids); err != nil {
			return err
		}
		if more {
			fmt.Fprintf(a.err, "%d of more: --limit N or --all\n", len(rows))
		}
		return nil
	}
	printIssues(a.out, a.err, rows, more)
	return nil
}

func printIssues(out, errOut io.Writer, rows []wire.ForgeItem, more bool) {
	if len(rows) == 0 {
		fmt.Fprintln(errOut, "No issues in this folder.")
		return
	}
	fmt.Fprintln(out, "REF\tTITLE\tSTATE\tUPDATED")
	for i := range rows {
		row := &rows[i]
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", row.Node.Ref, strings.Join(strings.Fields(row.Title), " "), row.State, ago(time.Now(), row.UpdatedAt.Time()))
	}
	if more {
		fmt.Fprintf(errOut, "%d of more: --limit N or --all\n", len(rows))
	}
}

func (a *app) issueGet(id string) error {
	s, p, err := connect(a.ctx, &a.o)
	if err != nil {
		return err
	}
	defer s.Close()
	if p.folder == "" {
		return notInFolder(&p)
	}
	ref := id
	if !strings.Contains(id, ":") {
		// A number needs its forge and repository. Find the matching node through the
		// folder's scoped forge list, so no local remote grants extra access.
		state, limit := "all", int64(100)
		rows, _, err := issuePages(a.ctx, s, &p, &wire.ForgeListRequest{Folder: new(string(p.folder)), State: &state, Limit: &limit}, true)
		if err != nil {
			return err
		}
		var hits []string
		for i := range rows {
			row := &rows[i]
			if strings.HasSuffix(row.Node.Ref, "#"+strings.TrimPrefix(id, "#")) {
				hits = append(hits, row.Node.Ref)
			}
		}
		if len(hits) != 1 {
			return &exit{code: exitError, msg: fmt.Sprintf("Issue %s has %d matches in this folder; use its full forge ref from dragon issues list --json", id, len(hits))}
		}
		ref = hits[0]
	}
	r, err := s.Call(a.ctx, string(p.machine.ID), "forge/issue", wire.ForgeItemRequest{Node: wire.LineageNode{Kind: "issue", Ref: ref}})
	if err != nil {
		return unreachable(p.machineName(), err)
	}
	var detail wire.ForgeItemDetail
	if err := json.Unmarshal(r, &detail); err != nil {
		return err
	}
	if a.o.json {
		return json.NewEncoder(a.out).Encode(detail)
	}
	url := ""
	if detail.Item.URL != nil {
		url = *detail.Item.URL
	}
	_, err = fmt.Fprintf(a.out, "%s  %s\n%s  %s\n\n%s\n", detail.Item.Node.Ref, detail.Item.Title, detail.Item.State, url, detail.Body)
	return err
}

func (a *app) issuesNext() error {
	s, p, err := connect(a.ctx, &a.o)
	if err != nil {
		return err
	}
	defer s.Close()
	if p.folder == "" {
		return notInFolder(&p)
	}
	r, err := s.Call(a.ctx, string(p.machine.ID), "forge/next", wire.ForgeNextRequest{Folder: string(p.folder)})
	if err != nil {
		return unreachable(p.machineName(), err)
	}
	var next wire.ForgeNext
	if err := json.Unmarshal(r, &next); err != nil {
		return err
	}
	if a.o.json {
		return json.NewEncoder(a.out).Encode(next.Rows)
	}
	if len(next.Rows) == 0 {
		fmt.Fprintln(a.err, "No ready issues in this folder.")
		return nil
	}
	fmt.Fprintln(a.out, "PLACE\tREF\tTITLE\tREASON")
	for i := range next.Rows {
		row := &next.Rows[i]
		fmt.Fprintf(a.out, "%d\t%s\t%s\t%s\n", row.Place, row.Item.Node.Ref, strings.Join(strings.Fields(row.Item.Title), " "), strings.Join(row.Reasons, "; "))
	}
	return nil
}
