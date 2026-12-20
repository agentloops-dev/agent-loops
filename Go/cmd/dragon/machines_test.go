package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMachinesListAndGetUseEveryPage(t *testing.T) {
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	f.answer["machines/list"] = func(host string, params any) (any, error) {
		if host != "" {
			t.Fatalf("machines/list host = %q", host)
		}
		q := params.(wire.MachineListQuery)
		if q.Limit == nil || *q.Limit != 200 {
			t.Fatalf("limit: %+v", q)
		}
		if q.Cursor == nil {
			return wire.MachineList{Machines: []wire.ControlMachine{{ID: "one", Name: "One"}}, Next: ptr("next")}, nil
		}
		if *q.Cursor != "next" {
			t.Fatalf("cursor: %q", *q.Cursor)
		}
		return wire.MachineList{Machines: []wire.ControlMachine{{ID: "two", Name: "Two", State: "online"}}}, nil
	}
	rows, err := machinePages(t.Context(), f)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows: %+v, %v", rows, err)
	}
	var out bytes.Buffer
	if err := printMachine(&out, &rows[1]); err != nil || !strings.Contains(out.String(), "Name: Two\nID: two\nState: online") {
		t.Fatalf("get: %q, %v", out.String(), err)
	}
	b, err := json.Marshal(rows)
	if err != nil || !strings.Contains(string(b), `"name":"Two"`) {
		t.Fatalf("json: %s, %v", b, err)
	}
}

func TestMachinesCommandsRegistered(t *testing.T) {
	a := newApp(t.Context(), &bytes.Buffer{})
	c, _, err := a.root().Find([]string{"machines", "get"})
	if err != nil || c.Name() != "get" {
		t.Fatalf("machines get: %v, %v", c, err)
	}
}
