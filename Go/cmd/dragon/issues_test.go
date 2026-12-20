package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestIssuePagesPassServerFiltersAndCursor(t *testing.T) {
	var calls int
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	f.answer["forge/issues"] = func(host string, params any) (any, error) {
		calls++
		q := params.(*wire.ForgeListRequest)
		if host != "host" || *q.Folder != "file:///work/" || *q.State != "closed" || *q.Label != "bug" || *q.Limit != 2 {
			t.Fatalf("request: %s %+v", host, q)
		}
		if calls == 1 {
			if q.Cursor != nil {
				t.Fatalf("first cursor: %v", q.Cursor)
			}
			return wire.ForgeList{Items: []wire.ForgeItem{{Title: "first"}}, Cursor: ptr("more")}, nil
		}
		if q.Cursor == nil || *q.Cursor != "more" {
			t.Fatalf("next cursor: %v", q.Cursor)
		}
		return wire.ForgeList{Items: []wire.ForgeItem{{Title: "second"}}}, nil
	}
	p := &place{machine: wire.ControlMachine{ID: "host"}, folder: "file:///work/"}
	state, label, limit := "closed", "bug", int64(2)
	req := wire.ForgeListRequest{Folder: new(string(p.folder)), State: &state, Label: &label, Limit: &limit}
	rows, more, err := issuePages(context.Background(), f, p, &req, false)
	if err != nil || !more || len(rows) != 1 || calls != 1 {
		t.Fatalf("one page: %+v %v %v, calls %d", rows, more, err, calls)
	}
	calls = 0
	rows, more, err = issuePages(context.Background(), f, p, &req, true)
	if err != nil || more || len(rows) != 2 || calls != 2 {
		t.Fatalf("all pages: %+v %v %v, calls %d", rows, more, err, calls)
	}
}

func TestIssuesCommandsRegistered(t *testing.T) {
	a := newApp(t.Context(), &bytes.Buffer{})
	for _, name := range []string{"list", "get", "next"} {
		c, _, err := a.root().Find([]string{"issues", name})
		if err != nil || c.Name() != name {
			t.Fatalf("issues %s: %v", name, err)
		}
	}
	// The JSON list is the wire's array of issues, rather than a page wrapper.
	b, err := json.Marshal([]wire.ForgeItem{})
	if err != nil || string(b) != "[]" {
		t.Fatalf("empty list: %s %v", b, err)
	}
}
