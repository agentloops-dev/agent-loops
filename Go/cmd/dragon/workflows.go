package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		workflows := &cobra.Command{
			Use:   "workflows",
			Short: "list and run this folder's workflows",
			Args:  cobra.ArbitraryArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return &exit{code: exitError, msg: "dragon workflows <list|run>"}
			},
		}
		workflows.AddCommand(&cobra.Command{
			Use:   "list",
			Short: "this folder's workflows and whether each can run",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, args []string) error { return a.workflowsList() },
		})
		workflows.AddCommand(&cobra.Command{
			Use:   "run <name>",
			Short: "run one workflow now, as Run now does; an unapproved one is refused",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return a.workflowsRun(args[0]) },
		})
		root.AddCommand(workflows)
	})
}

func (a *app) workflowsList() error {
	s, p, err := connect(a.ctx, &a.o)
	if err != nil {
		return err
	}
	defer s.Close()
	if p.folder == "" {
		return notInFolder(&p)
	}
	list, err := listWorkflows(a.ctx, s, &p, "")
	if err != nil {
		return err
	}
	if a.o.json {
		b, err := json.Marshal(append([]wire.WorkflowSummary{}, list...))
		if err != nil {
			return err
		}
		fmt.Fprintln(a.out, string(b))
		return nil
	}
	printWorkflows(a.out, a.err, styleOf(a.out), &p, list, time.Now())
	return nil
}

func (a *app) workflowsRun(name string) error {
	s, p, err := connect(a.ctx, &a.o)
	if err != nil {
		return err
	}
	defer s.Close()
	if p.folder == "" {
		return notInFolder(&p)
	}
	return runWorkflow(a.ctx, a.out, a.err, s, &p, name, a.o.json)
}

func listWorkflows(ctx context.Context, c caller, p *place, id string) ([]wire.WorkflowSummary, error) {
	req := wire.WorkflowsListRequest{Folder: &p.folder}
	if id != "" {
		req.WorkflowID = &id
	}
	r, err := c.Call(ctx, string(p.machine.ID), "workflows/list", req)
	if err != nil {
		return nil, unreachable(p.machineName(), err)
	}
	var list []wire.WorkflowSummary
	if err := json.Unmarshal(r, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// findWorkflow is the one workflow a name (or its id) says, with no other match.
func findWorkflow(list []wire.WorkflowSummary, name string) (*wire.WorkflowSummary, error) {
	var hits []*wire.WorkflowSummary
	for i := range list {
		w := &list[i].Workflow
		if w.WorkflowID == name {
			return &list[i], nil
		}
		if strings.EqualFold(w.Name, name) {
			hits = append(hits, &list[i])
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, &exit{code: exitError, msg: fmt.Sprintf("No workflow %q in this folder.\nSee them: dragon workflows list", name)}
	}
	return nil, &exit{code: exitError, msg: strconv.Itoa(len(hits)) + " workflows are named " + strconv.Quote(name) + " here.\nUse an id: dragon workflows list --json"}
}

func runWorkflow(ctx context.Context, out, errOut io.Writer, c caller, p *place, name string, asJSON bool) error {
	list, err := listWorkflows(ctx, c, p, "")
	if err != nil {
		return err
	}
	w, err := findWorkflow(list, name)
	if err != nil {
		return err
	}
	if w.AwaitingApproval != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("%s waits for approval, and runs nothing until it is approved in Dragon Rider.\nNothing changed.", w.Workflow.Name)}
	}
	before := outcomeKey(w.LastOutcome)
	r, err := c.Call(ctx, string(p.machine.ID), "workflows/run", wire.WorkflowRequest{Folder: p.folder, WorkflowID: w.Workflow.WorkflowID})
	if err != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("Cannot run %s: %v\nNothing changed.", w.Workflow.Name, reason(err)) + debugLine(err)}
	}
	var got wire.WorkflowSummary
	if err := json.Unmarshal(r, &got); err != nil {
		return err
	}
	if asJSON {
		b, err := json.Marshal(got)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
	}
	o := got.LastOutcome
	switch {
	case o == nil || outcomeKey(o) == before:
		fmt.Fprintf(errOut, "Asked %s to run %s; it recorded no new outcome.\n", p.machineName(), got.Workflow.Name)
	case o.Refused != nil:
		return &exit{code: exitError, msg: fmt.Sprintf("%s did not run: %s.\nNothing changed.", got.Workflow.Name, refusalWords(&o.Refused.Value))}
	default:
		if !asJSON {
			fmt.Fprintln(out, strings.ToLower(string(o.Ran.AgentID)))
		}
		fmt.Fprintf(errOut, "Ran %s on %s. Follow it: dragon sessions follow %s\n", got.Workflow.Name, p.machineName(), strings.ToLower(string(o.Ran.AgentID)))
	}
	return nil
}

func outcomeKey(o *wire.WorkflowOutcome) string {
	if o == nil {
		return ""
	}
	b, _ := json.Marshal(o)
	return string(b)
}

// refusalWords names the refusal's one set field in words, as "run in flight".
func refusalWords(r *wire.WorkflowRefusal) string {
	v := reflect.ValueOf(r).Elem()
	for i := 0; i < v.NumField(); i++ {
		if f := v.Field(i); f.Kind() == reflect.Pointer && !f.IsNil() {
			words := v.Type().Field(i).Name
			var out []rune
			for j, c := range words {
				if j > 0 && c >= 'A' && c <= 'Z' {
					out = append(out, ' ')
				}
				out = append(out, c)
			}
			return strings.ToLower(string(out))
		}
	}
	return "it was refused"
}

func workflowState(w *wire.WorkflowSummary) string {
	switch {
	case w.IsArchived:
		return "archived"
	case w.AwaitingApproval != nil:
		return "needs approval"
	case w.DeniedHere != nil:
		return "denied"
	case w.IsRunning:
		return "running"
	case !w.IsEnabled:
		return "off"
	}
	return "on"
}

// printWorkflows is a table on stdout; the count and hints go to stderr.
func printWorkflows(out, errOut io.Writer, st style, p *place, list []wire.WorkflowSummary, now time.Time) {
	if len(list) == 0 {
		fmt.Fprintf(errOut, "No workflows in %s.\n", p.folderName())
		return
	}
	headers := []string{"NAME", "ID", "STATE", "LAST RUN"}
	styled := make([]string, len(headers))
	for i, h := range headers {
		styled[i] = st.bold(h)
	}
	plain := make([][]string, len(list))
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = visibleWidth(h)
	}
	for i := range list {
		w := &list[i]
		last := "never"
		if w.LastFiredAt != nil {
			last = ago(now, w.LastFiredAt.Time())
		}
		plain[i] = []string{w.Workflow.Name, w.Workflow.WorkflowID, workflowState(w), last}
		for j, cell := range plain[i] {
			widths[j] = max(widths[j], visibleWidth(cell))
		}
	}
	fmt.Fprintln(out, tableLine(styled, headers, widths))
	for i := range plain {
		fmt.Fprintln(out, tableLine(plain[i], plain[i], widths))
	}
	n := fmt.Sprintf("%d workflows", len(list))
	if len(list) == 1 {
		n = "1 workflow"
	}
	fmt.Fprintf(errOut, "%s · dragon workflows run <name>\n", n)
}
