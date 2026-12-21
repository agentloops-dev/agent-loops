package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const permID = "AAAAAAAA000000000000000000000001"
const askID = "BBBBBBBB000000000000000000000002"
const secretID = "CCCCCCCC000000000000000000000003"

func cardsFake(answered *[]any) *fake {
	f := &fake{answer: map[string]func(string, any) (any, error){}}
	f.answer["attention/pending"] = func(string, any) (any, error) {
		id := wire.UUID(permID)
		return wire.AttentionPending{Needs: []wire.Need{{ID: wire.NeedID{Permission: &id}, Kind: wire.NeedKindPermission, Headline: wire.Headline{H1: "Run ls?"}}}}, nil
	}
	f.answer["permissions/pending"] = func(string, any) (any, error) {
		return []wire.PermissionRequest{{ID: permID, Options: []wire.PermissionOption{
			{OptionID: "a", Name: "Always", Kind: wire.PermissionOptionKindAllowAlways},
			{OptionID: "y", Name: "Yes", Kind: wire.PermissionOptionKindAllowOnce},
			{OptionID: "n", Name: "No", Kind: wire.PermissionOptionKindRejectOnce}}}}, nil
	}
	f.answer["elicitations/pending"] = func(string, any) (any, error) {
		return []wire.ElicitationRequest{
			{ID: askID, Mode: wire.ElicitationRequestMode{Form: &wire.ElicitationRequestModeForm{Value: wire.ElicitationSchema{Properties: []wire.ElicitationSchemaProperty{{Name: "q", IsRequired: true, Kind: wire.ElicitationSchemaPropertyKind{String: &wire.ElicitationSchemaPropertyKindString{}}}}}}}},
			{ID: secretID, Secret: &wire.ElicitationSecret{Name: "TOKEN"}, Mode: wire.ElicitationRequestMode{Form: &wire.ElicitationRequestModeForm{}}},
		}, nil
	}
	for _, m := range []string{"permissions/answer", "elicitations/answer"} {
		f.answer[m] = func(_ string, params any) (any, error) { *answered = append(*answered, params); return nil, nil }
	}
	return f
}

func TestCardsListAndAnswer(t *testing.T) {
	var got []any
	f := cardsFake(&got)
	p := &place{}
	var out, errOut bytes.Buffer
	ctx := t.Context()
	if err := cardsList(ctx, &out, &errOut, f, p, false); err != nil || !strings.Contains(out.String(), permID) || !strings.Contains(out.String(), "Run ls?") {
		t.Fatalf("list: %q %v", out.String(), err)
	}
	if err := cardsAnswer(ctx, &errOut, f, p, permID, "allow"); err != nil {
		t.Fatal(err)
	}
	if err := cardsAnswer(ctx, &errOut, f, p, "AAAAAAAA", "deny"); err != nil {
		t.Fatal(err)
	}
	if a := got[0].(wire.AnswerRequest); a.OptionID != "y" {
		t.Fatalf("allow picks allow once, never always: %+v", a)
	}
	if a := got[1].(wire.AnswerRequest); a.OptionID != "n" {
		t.Fatalf("deny: %+v", a)
	}
	if err := cardsAnswer(ctx, &errOut, f, p, askID, "blue"); err != nil {
		t.Fatal(err)
	}
	if a := got[2].(wire.AnswerElicitationRequest); a.Action != wire.AnswerElicitationRequestActionAccept || string(a.Content["q"]) != `"blue"` {
		t.Fatalf("text: %+v", a)
	}
	n := len(got)
	for _, tc := range [][2]string{{secretID, "hunter2"}, {"DDDDDDDD", "allow"}, {askID, "allow"}, {permID, "maybe"}, {permID, ""}, {"AA", "allow"}} {
		if err := cardsAnswer(ctx, &errOut, f, p, tc[0], tc[1]); err == nil {
			t.Fatalf("%v should fail", tc)
		}
	}
	if len(got) != n {
		t.Fatalf("a refused answer changed something: %v", got[n:])
	}
}
