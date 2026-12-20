package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func wfSummary(id, name string) wire.WorkflowSummary {
	return wire.WorkflowSummary{Workflow: wire.Workflow{WorkflowID: id, Name: name}, IsEnabled: true}
}

func wfPlace() *place {
	return &place{machine: wire.ControlMachine{ID: "h1", Name: "Mac"}, folder: "file:///src/x"}
}

func TestWorkflowsListTable(t *testing.T) {
	var out, errOut bytes.Buffer
	a := wfSummary("a", "Inert")
	b := wfSummary("b", "Needs OK")
	b.AwaitingApproval = &wire.WorkflowApproval{}
	printWorkflows(&out, &errOut, style{}, wfPlace(), []wire.WorkflowSummary{a, b}, time.Now())
	for _, want := range []string{"NAME", "Inert", "on", "Needs OK", "needs approval", "never"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
	if !strings.Contains(errOut.String(), "2 workflows") || strings.Contains(out.String(), "2 workflows") {
		t.Errorf("count belongs on stderr: %q", errOut.String())
	}
}

func TestWorkflowsRun(t *testing.T) {
	ran := wfSummary("a", "Inert")
	ran.LastOutcome = &wire.WorkflowOutcome{Ran: &wire.WorkflowOutcomeRan{AgentID: "ABC"}}
	refused := wfSummary("a", "Inert")
	refused.LastOutcome = &wire.WorkflowOutcome{Refused: &wire.WorkflowOutcomeRefused{Value: wire.WorkflowRefusal{RunInFlight: &struct{}{}}}}
	for _, tc := range []struct {
		name, arg string
		listed    wire.WorkflowSummary
		result    wire.WorkflowSummary
		wantErr   string
		wantRun   bool
		wantOut   string
	}{
		{"ran", "inert", wfSummary("a", "Inert"), ran, "", true, "abc\n"},
		{"refused", "a", wfSummary("a", "Inert"), refused, "run in flight", true, ""},
		{"missing", "nope", wfSummary("a", "Inert"), ran, "No workflow", false, ""},
		{"unapproved", "Inert", func() wire.WorkflowSummary {
			w := wfSummary("a", "Inert")
			w.AwaitingApproval = &wire.WorkflowApproval{}
			return w
		}(), ran, "waits for approval", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{answer: map[string]func(string, any) (any, error){
				"workflows/list": func(string, any) (any, error) { return []wire.WorkflowSummary{tc.listed}, nil },
				"workflows/run":  func(string, any) (any, error) { return tc.result, nil },
			}}
			var out, errOut bytes.Buffer
			err := runWorkflow(context.Background(), &out, &errOut, f, wfPlace(), tc.arg, false)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			ranCalled := false
			for _, c := range f.calls {
				ranCalled = ranCalled || strings.HasSuffix(c, "workflows/run")
			}
			if ranCalled != tc.wantRun {
				t.Errorf("workflows/run called = %v, want %v", ranCalled, tc.wantRun)
			}
			if out.String() != tc.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tc.wantOut)
			}
		})
	}
}
