package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const sid = "0123456789ABCDEF0123456789ABCDEF"

func sessionFake(t *testing.T, mutated *[]string) *fake {
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	f.answer["agents/list"] = func(string, any) (any, error) {
		return []wire.Agent{{ID: sid, Title: ptr("Fix the login")}}, nil
	}
	for _, m := range []string{"agents/prompt", "agents/stop", "agents/archive", "agents/rename", "agents/delete"} {
		m := m
		f.answer[m] = func(string, any) (any, error) { *mutated = append(*mutated, m); return nil, nil }
	}
	f.answer["agents/transcript"] = func(_ string, params any) (any, error) {
		if params.(wire.TranscriptRequest).Limit != 50 {
			t.Fatalf("log page: %+v", params)
		}
		return wire.TranscriptPage{Total: 1, Entries: []wire.TranscriptEntry{{ID: "e1", Kind: wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: "hello"}}}}}, nil
	}
	f.answer["agents/branchFrom"] = func(_ string, params any) (any, error) {
		if params.(wire.BranchFromRequest).EntryID != "E1" {
			t.Fatalf("branch: %+v", params)
		}
		return wire.UUID("NEW"), nil
	}
	return f
}

func TestSessionVerbs(t *testing.T) {
	var done []string
	f := sessionFake(t, &done)
	p := &place{}
	var out, errOut bytes.Buffer
	ctx := t.Context()
	if err := sessionSend(ctx, &errOut, f, p, "login", "go on"); err != nil {
		t.Fatal(err)
	}
	if err := sessionAct(ctx, &errOut, f, p, sid, "agents/stop", "Stopped"); err != nil {
		t.Fatal(err)
	}
	if err := sessionAct(ctx, &errOut, f, p, sid, "agents/archive", "Archived"); err != nil {
		t.Fatal(err)
	}
	if err := sessionRename(ctx, &errOut, f, p, sid, "New"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(done, ","); got != "agents/prompt,agents/stop,agents/archive,agents/rename" {
		t.Fatalf("calls: %s", got)
	}
	if err := sessionGet(ctx, &out, f, p, sid, false); err != nil || !strings.Contains(out.String(), "Title: Fix the login") {
		t.Fatalf("get: %q %v", out.String(), err)
	}
	out.Reset()
	if err := sessionLog(ctx, &out, f, p, sid, false); err != nil || !strings.Contains(out.String(), "hello") {
		t.Fatalf("log: %q %v", out.String(), err)
	}
	out.Reset()
	if err := sessionBranch(ctx, &out, &errOut, f, p, sid, ""); err != nil || strings.TrimSpace(out.String()) != "NEW" {
		t.Fatalf("branch: %q %v", out.String(), err)
	}
}

func TestSessionDeleteNeedsYes(t *testing.T) {
	var done []string
	f := sessionFake(t, &done)
	var errOut bytes.Buffer
	err := sessionDelete(t.Context(), &errOut, f, &place{}, sid, false)
	if err == nil || !strings.Contains(err.Error(), "--yes") || len(done) != 0 {
		t.Fatalf("no yes: %v %v", err, done)
	}
	if err := sessionDelete(t.Context(), &errOut, f, &place{}, sid, true); err != nil || len(done) != 1 || done[0] != "agents/delete" {
		t.Fatalf("yes: %v %v", err, done)
	}
}

func TestSessionVerbsRegistered(t *testing.T) {
	a := newApp(t.Context(), &bytes.Buffer{})
	for _, v := range []string{"get", "send", "stop", "archive", "rename", "branch", "log", "delete"} {
		c, _, err := a.root().Find([]string{"sessions", v})
		if err != nil || c.Name() != v {
			t.Fatalf("sessions %s: %v %v", v, c, err)
		}
	}
}
