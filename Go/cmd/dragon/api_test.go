package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

)

func TestAPIParams(t *testing.T) {
	for _, c := range []struct {
		args  []string
		stdin string
		want  string
		bad   bool
	}{
		{args: []string{"m"}},
		{args: []string{"m", `{"a":1}`}, want: `{"a":1}`},
		{args: []string{"m", "-"}, stdin: " {\"a\":[1]}\n", want: `{"a":[1]}`},
		{args: []string{"m", "-"}, stdin: "\n"},
		{args: []string{"m", "{nope"}, bad: true},
		{args: []string{"m", "-"}, stdin: "not json", bad: true},
		{args: []string{"m", "-"}, stdin: strings.Repeat(" ", stdinLimit+1), bad: true},
	} {
		got, err := apiParams(c.args, strings.NewReader(c.stdin))
		if c.bad {
			if codeOf(err) != exitError || err == nil {
				t.Errorf("%v: want an error, got %q %v", c.args, got, err)
			}
			continue
		}
		if err != nil || string(got) != c.want {
			t.Errorf("%v: got %q %v, want %q", c.args, got, err, c.want)
		}
	}
}

func TestAPICallsTheControlPlaneOrAMachineWithTheParamsAsTheyAre(t *testing.T) {
	t.Setenv("AGENTS_MACHINE_ID", "uuid-one")
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	machinesFake(f)
	var got any
	f.answer["daemon/ping"] = func(host string, params any) (any, error) {
		got = params
		return map[string]any{"ok": true}, nil
	}
	var out bytes.Buffer
	if err := api(context.Background(), &out, f, &options{}, "machines/list", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"Alex's MacBook Pro"`) || f.calls[0] != " machines/list" {
		t.Fatalf("control plane: %v %s", f.calls, out.String())
	}
	out.Reset()
	f.calls = nil
	params := json.RawMessage(`{"x":1}`)
	if err := api(context.Background(), &out, f, &options{machine: "alex's macbook pro"}, "daemon/ping", params); err != nil {
		t.Fatal(err)
	}
	if f.calls[len(f.calls)-1] != "h1 daemon/ping" || string(got.(json.RawMessage)) != `{"x":1}` || out.String() != "{\n  \"ok\": true\n}\n" {
		t.Fatalf("machine: %v %v %q", f.calls, got, out.String())
	}
}

func TestAPISaysTheMethodsRefusalAndExitsOne(t *testing.T) {
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	f.answer["agents/stop"] = func(string, any) (any, error) { return nil, errors.New("not allowed for this client") }
	err := api(context.Background(), &bytes.Buffer{}, f, &options{}, "agents/stop", nil)
	if codeOf(err) != exitError || err.Error() != "agents/stop: not allowed for this client" {
		t.Fatalf("got %v", err)
	}
	machinesFake(f)
	f.answer["none"] = func(string, any) (any, error) { return nil, nil }
	var out bytes.Buffer
	if err := api(context.Background(), &out, f, &options{}, "none", nil); err != nil || out.String() != "null\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
	if err := api(context.Background(), &out, f, &options{machine: "gone"}, "none", nil); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatal("an unknown machine is an error")
	}
}
