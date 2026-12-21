package main

// The cards noun (#6694): Needs you in the terminal. cards list reads attention/pending;
// cards answer sends permissions/answer or elicitations/answer, the calls the chat's own
// card answers use. What the terminal cannot answer in the chat (a secret, a step in the
// browser, a page to open) it cannot answer here: it says which client does.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		cards := &cobra.Command{Use: "cards", Short: "what waits for you (Needs you)"}
		cards.AddCommand(&cobra.Command{Use: "list", Short: "cards that wait, across all sessions", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				s, p, err := connect(a.ctx, &a.o)
				if err != nil {
					return err
				}
				defer s.Close()
				return cardsList(a.ctx, a.out, a.err, s, &p, a.o.json)
			}})
		cards.AddCommand(&cobra.Command{Use: "answer <id> allow|deny|<text>", Short: "answer a permission or a question", Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				s, p, err := connect(a.ctx, &a.o)
				if err != nil {
					return err
				}
				defer s.Close()
				return cardsAnswer(a.ctx, a.err, s, &p, args[0], args[1])
			}})
		root.AddCommand(cards)
	})
}

// needKey is the id a card is answered by: the permission's or the question's. Other kinds
// have their own key, shown for the table and the JSON.
func needKey(n *wire.NeedID) string {
	switch {
	case n.Permission != nil:
		return string(*n.Permission)
	case n.Elicitation != nil:
		return string(*n.Elicitation)
	case n.Request != nil:
		return string(*n.Request)
	case n.Notice != nil:
		return *n.Notice
	case n.Report != nil:
		return string(n.Report.AgentID)
	case n.GuardedChange != nil:
		return n.GuardedChange.Path
	}
	return ""
}

func cardsList(ctx context.Context, out, errOut io.Writer, c caller, p *place, asJSON bool) error {
	r, err := c.Call(ctx, sessHost(p), "attention/pending", wire.ProjectScope{})
	if err != nil {
		return unreachable(p.machineName(), err)
	}
	var pending wire.AttentionPending
	if err := json.Unmarshal(r, &pending); err != nil {
		return err
	}
	needs := pending.Needs
	if needs == nil {
		needs = []wire.Need{}
	}
	if asJSON {
		return json.NewEncoder(out).Encode(needs)
	}
	if len(needs) == 0 {
		fmt.Fprintln(errOut, "Nothing waits for you.")
		return nil
	}
	fmt.Fprintln(out, "ID\tKIND\tSESSION\tTITLE\tRAISED")
	for i := range needs {
		n := &needs[i]
		session := ""
		if n.AgentID != nil {
			session = string(*n.AgentID)
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", needKey(&n.ID), n.Kind, session, strings.Join(strings.Fields(n.Headline.H1), " "), ago(time.Now(), n.RaisedAt.Time()))
	}
	return nil
}

func cardsAnswer(ctx context.Context, errOut io.Writer, c caller, p *place, id, text string) error {
	fail := func(format string, args ...any) error {
		return &exit{code: exitError, msg: fmt.Sprintf(format, args...) + "\nNothing changed."}
	}
	if strings.TrimSpace(text) == "" {
		return fail("Nothing to answer with: the answer is empty.")
	}
	card, err := findCard(ctx, c, p, id)
	if err != nil {
		return err
	}
	var method string
	var params any
	if card.permission != nil {
		option, err := permissionOption(card.permission, text)
		if err != nil {
			return fail("%s", err)
		}
		method, params = "permissions/answer", wire.AnswerRequest{PermissionID: card.permission.ID, OptionID: option}
	} else {
		method, params, err = elicitationAnswer(card, text)
		if err != nil {
			return fail("%s", err)
		}
	}
	if _, err := c.Call(ctx, sessHost(p), method, params); err != nil {
		return fail("Cannot answer: %s.", reason(err)+debugLine(err))
	}
	fmt.Fprintf(errOut, "Answered %s.\n", id)
	return nil
}

// findCard reads the permissions and questions that wait and picks the one whose id is
// given, whole or by a prefix that only one has.
func findCard(ctx context.Context, c caller, p *place, id string) (*card, error) {
	var found []*card
	match := func(u wire.UUID) bool {
		return strings.HasPrefix(strings.ToUpper(string(u)), strings.ToUpper(id))
	}
	if len(strings.TrimSpace(id)) < 4 {
		return nil, &exit{code: exitError, msg: "Give the card's id from dragon cards list (at least 4 characters).\nNothing changed."}
	}
	r, err := c.Call(ctx, sessHost(p), "permissions/pending", wire.Empty{})
	if err != nil {
		return nil, unreachable(p.machineName(), err)
	}
	var perms []wire.PermissionRequest
	if err := json.Unmarshal(r, &perms); err != nil {
		return nil, err
	}
	for i := range perms {
		if match(perms[i].ID) {
			found = append(found, &card{permission: &perms[i]})
		}
	}
	r, err = c.Call(ctx, sessHost(p), "elicitations/pending", wire.Empty{})
	if err != nil {
		return nil, unreachable(p.machineName(), err)
	}
	var qs []wire.ElicitationRequest
	if err := json.Unmarshal(r, &qs); err != nil {
		return nil, err
	}
	for i := range qs {
		if match(qs[i].ID) {
			found = append(found, &card{elicitation: &qs[i]})
		}
	}
	switch len(found) {
	case 0:
		return nil, &exit{code: exitError, msg: fmt.Sprintf("No card waits with id %s (it may be answered already).\nNothing changed.", id)}
	case 1:
		return found[0], nil
	}
	return nil, &exit{code: exitError, msg: fmt.Sprintf("%d cards match %s; give more of the id.\nNothing changed.", len(found), id)}
}

// permissionOption: allow is the option that allows once, deny the one that rejects once;
// a number picks an option as the chat's card numbers them. Allowing always is never
// implied by a word here.
func permissionOption(p *wire.PermissionRequest, text string) (string, error) {
	want := wire.PermissionOptionKind("")
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "allow":
		want = wire.PermissionOptionKindAllowOnce
	case "deny":
		want = wire.PermissionOptionKindRejectOnce
	}
	if want != "" {
		for _, o := range p.Options {
			if o.Kind == want {
				return o.OptionID, nil
			}
		}
		return "", fmt.Errorf("this permission has no %q option; pick a number from 1 to %d", strings.ToLower(text), len(p.Options))
	}
	c := &card{permission: p}
	option, done, problem := c.answer(text)
	if !done {
		return "", fmt.Errorf("answer allow, deny or a number: %s", problem)
	}
	return option, nil
}

// elicitationAnswer answers a question the terminal can answer: deny declines it, allow
// accepts a form with nothing required, other text answers a form of one field. A secret,
// a step in the browser or a page to open is answered on a client, never here.
func elicitationAnswer(c *card, text string) (string, any, error) {
	e := c.elicitation
	if !c.answerable() {
		return "", nil, errors.New("this one is answered on a client (Needs you), not in the terminal")
	}
	word := strings.ToLower(strings.TrimSpace(text))
	if word == "deny" {
		return "elicitations/answer", wire.AnswerElicitationRequest{RequestID: e.ID, Action: wire.AnswerElicitationRequestActionDecline, Content: map[string]wire.JSONValue{}}, nil
	}
	props := e.Mode.Form.Value.Properties
	if word == "allow" {
		for i := range props {
			if props[i].IsRequired {
				return "", nil, fmt.Errorf("it asks for %q; answer with the text itself", props[i].Name)
			}
		}
		return "elicitations/answer", wire.AnswerElicitationRequest{RequestID: e.ID, Action: wire.AnswerElicitationRequestActionAccept, Content: map[string]wire.JSONValue{}}, nil
	}
	if len(props) != 1 {
		return "", nil, fmt.Errorf("it has %d questions; answer it in its session", len(props))
	}
	if _, done, problem := c.answer(text); !done {
		return "", nil, fmt.Errorf("%s", problem)
	}
	return "elicitations/answer", wire.AnswerElicitationRequest{RequestID: e.ID, Action: wire.AnswerElicitationRequestActionAccept, Content: c.content}, nil
}
