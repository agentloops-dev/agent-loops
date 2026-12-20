package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ports ShowFileTests, SuggestPromptTests and AskFormTests: a file put in front of the
// person and kept as a card, one suggestion in the empty prompt, and a form the person
// answers in the agent's words.

func TestShowingAFile(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	a := seeded(t, d, dir, nil)
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	if text, _ := m.tool(2, "show_file", map[string]any{"path": filepath.Join(dir, "a.txt"), "line": 3}); text != "a.txt is open at line 3 in the files pane beside this conversation. Say what they are looking at; do not paste the file back." {
		t.Fatal(text)
	}
	if text, _ := m.tool(3, "show_file", map[string]any{"path": filepath.Join(dir, "notes.md")}); !strings.HasPrefix(text, "notes.md is open, empty, in the files pane") {
		t.Fatal(text)
	}
	for i, bad := range []map[string]any{{"path": "a.txt"}, {"path": "/etc/hosts"}, {"path": dir}, {"path": filepath.Join(dir, "gone.txt")}} {
		if _, isErr := m.tool(4+i, "show_file", bad); !isErr {
			t.Errorf("%v was shown", bad)
		}
	}
	var shown []wire.ShownFile
	for _, e := range kinds(d, a.ID) {
		if e == "fileShown" {
			shown = append(shown, wire.ShownFile{})
		}
	}
	if len(shown) != 2 {
		t.Fatalf("%v", kinds(d, a.ID))
	}
	if h := heard(t, c, 9)["agent/showFile"]; len(h) != 2 {
		t.Fatalf("%d", len(h))
	}
}

func TestSuggestingTheNextPrompt(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	if text, isErr := m.tool(2, "suggest_next_prompt", map[string]any{"label": "Run the tests", "prompt": ""}); !isErr || text != "Nothing was suggested: send a non-empty `label` and `prompt`." {
		t.Fatal(text)
	}
	if text, _ := m.tool(3, "suggest_next_prompt", map[string]any{"label": "Run the tests", "prompt": "Run them all"}); text != shownNote {
		t.Fatal(text)
	}
	if s := d.Store.Agent(a.ID).SuggestedPrompts; len(s) != 1 || s[0].Label != "Run the tests" || s[0].Prompt != "Run them all" {
		t.Fatalf("%+v", s)
	}
}

func TestHangingUpVoiceMode(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), nil)
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	if d.Store.Agent(a.ID).VoiceHungUpAt != nil {
		t.Fatal("hung up before hang_up")
	}
	if text, isErr := m.tool(2, "hang_up", map[string]any{}); isErr || !strings.HasPrefix(text, "Voice mode ends") {
		t.Fatal(text)
	}
	if d.Store.Agent(a.ID).VoiceHungUpAt == nil {
		t.Fatal("hang_up left no mark for the client")
	}
}

func TestAskingThePersonAForm(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	question := map[string]any{"questions": []any{map[string]any{"id": "colour", "prompt": "Which colour?",
		"options": []any{map[string]any{"id": "red", "label": "Red"}, map[string]any{"id": "blue"}}}}}
	if text, isErr := m.tool(2, "ask_question", question); !isErr || text != "A question can only be asked while this agent is working." {
		t.Fatal(text)
	}
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	answered := make(chan string, 1)
	go func() { text, _ := m.tool(3, "ask_question", question); answered <- text }()
	var pending []wire.ElicitationRequest
	waitFor(t, "the form", func() bool {
		mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
		return len(pending) == 1
	})
	f := pending[0].Mode.Form.Value
	if *pending[0].Message != "Which colour?" || f.Properties[0].Kind.String.Choices[1].Title != "blue" {
		t.Fatalf("%+v", pending[0])
	}
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "accept", "content": map[string]any{"colour": "red"}})
	if text := <-answered; text != "They answered:\n- Which colour?: Red" {
		t.Fatal(text)
	}
	if text, isErr := m.tool(4, "ask_question", map[string]any{"questions": []any{map[string]any{"id": "x"}}}); !isErr || text != "Nothing was asked: each question needs an `id` and a `prompt`." {
		t.Fatal(text)
	}
}

// A form nobody answers in time (#1641): the call comes back before the runtime's own
// limit, the form stays open past the turn and its stop, the agent can still wait, and the
// answer starts it again.
func TestAFormLeftOpenBringsItsAnswerLater(t *testing.T) {
	fakeRuntimes(t)
	_, left := formHolds(t)
	left() // the call must outlast its hold
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	question := map[string]any{"title": "Pick a colour", "questions": []any{map[string]any{"id": "colour", "prompt": "Which colour?",
		"options": []any{map[string]any{"id": "red", "label": "Red"}}}}}
	if text, isErr := m.tool(2, "ask_question", question); isErr || text != formStillOpen {
		t.Fatal(text)
	}
	if s := d.Store.Agent(a.ID).State; s != wire.AgentStateRunning {
		t.Fatalf("the turn is still held by the form: %s", s)
	}
	if l.asking() {
		t.Fatal("a form left open holds the turn, so the agent cannot wait")
	}
	l.closeForms(false) // the turn stops
	l.mu.Lock()
	l.inTurn = false
	l.mu.Unlock()
	var pending []wire.ElicitationRequest
	mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
	if len(pending) != 1 {
		t.Fatalf("the form was taken down: %+v", pending)
	}
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "accept", "content": map[string]any{"colour": "red"}})
	waitFor(t, "the answer in its chat", func() bool {
		return slices.Contains(userMessages(d, a.ID), "The person replied to your form \"Pick a colour\" (ask_question). They answered:\n- Which colour?: Red")
	})
	mustUnmarshal(t, c.call(t, 3, "elicitations/pending", nil), &pending)
	if len(pending) != 0 {
		t.Fatalf("%+v", pending)
	}
	// The prompt that brings the answer starts a turn, so the answer is the end of the
	// turn that asked, not drawn after the next turn's steps (#2934).
	var page wire.TurnsPage
	mustUnmarshal(t, c.call(t, 4, "agents/turns", map[string]any{"agentID": a.ID, "limit": 50}), &page)
	ends, err := d.Store.LineEnds(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	opening, _, err := d.Store.Entries(a.ID, ends, int(page.OpenStart), int(page.OpenStart)+1)
	if err != nil || len(opening) != 1 || opening[0].Kind.UserMessage == nil || *opening[0].Kind.UserMessage.From != wire.PromptOriginApp {
		t.Fatalf("the last turn starts with %+v", opening)
	}
	if n := len(page.Turns); n == 0 || page.Turns[n-1].Outcome[len(page.Turns[n-1].Outcome)-1].Kind.ElicitationAnswered == nil {
		b, _ := json.Marshal(page)
		t.Fatalf("the answer is not the end of the turn that asked: %s", b)
	}
}

// The person writes instead of answering: the question cards go, a held ask_question
// says so, and a form left open is named ahead of the message.
func TestAMessageDismissesTheQuestions(t *testing.T) {
	fakeRuntimes(t)
	held, left := formHolds(t)
	left() // the first call must outlast its hold
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	question := map[string]any{"title": "Pick a colour", "questions": []any{map[string]any{"id": "colour", "prompt": "Which colour?",
		"options": []any{map[string]any{"id": "red", "label": "Red"}}}}}
	if text, _ := m.tool(2, "ask_question", question); text != formStillOpen {
		t.Fatal(text)
	}
	held() // the second is answered while it is held
	answered := make(chan string, 1)
	go func() { text, _ := m.tool(3, "ask_question", question); answered <- text }()
	var pending []wire.ElicitationRequest
	waitFor(t, "both forms", func() bool {
		mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
		return len(pending) == 2
	})
	c.call(t, 2, "agents/prompt", map[string]any{"agentID": a.ID, "text": "Blue, please."})
	if text := <-answered; text != answeredByMessage {
		t.Fatal(text)
	}
	mustUnmarshal(t, c.call(t, 3, "elicitations/pending", nil), &pending)
	if len(pending) != 0 {
		t.Fatalf("the cards are still up: %+v", pending)
	}
	if s := d.Store.Agent(a.ID).State; s != wire.AgentStateRunning {
		t.Fatalf("%s", s)
	}
	q := d.Store.Agent(a.ID).QueuedPrompts
	if len(q) != 1 || q[0].Preface == nil || !strings.Contains(*q[0].Preface, "instead of answering your question \"Pick a colour\"") {
		t.Fatalf("%+v", q)
	}
}

// A decline can say why (#4039): the agent reads the reason, and the record keeps it in the
// person's bubble.
func TestDecliningAFormSaysWhy(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	question := map[string]any{"questions": []any{map[string]any{"id": "colour", "prompt": "Which colour?"}}}
	answered := make(chan string, 1)
	go func() { text, _ := m.tool(2, "ask_question", question); answered <- text }()
	var pending []wire.ElicitationRequest
	waitFor(t, "the form", func() bool {
		mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
		return len(pending) == 1
	})
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "decline",
		"content": map[string]any{}, "reason": "  The colour is set in the spec already. "})
	if text := <-answered; text != "They declined: The colour is set in the spec already." {
		t.Fatal(text)
	}
	got := entryOf(d, a.ID, func(k wire.TranscriptEntryKind) *wire.TranscriptEntryKindElicitationAnswered {
		return k.ElicitationAnswered
	})
	if got == nil || got.Summary != "You declined the agent's form" || len(got.Answers) != 1 ||
		got.Answers[0] != (wire.ElicitationAnswer{Question: "You declined the agent's form, because", Answer: "The colour is set in the spec already."}) {
		t.Fatalf("%+v", got)
	}
}

// Dismiss (#5295): the client's cancel closes the card with no answer, the agent reads that
// the person replies in a message, and the record says they dismissed it.
func TestDismissingAFormLeavesTheReplyToTheNextMessage(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	question := map[string]any{"questions": []any{map[string]any{"id": "colour", "prompt": "Which colour?"}}}
	answered := make(chan string, 1)
	go func() { text, _ := m.tool(2, "ask_question", question); answered <- text }()
	var pending []wire.ElicitationRequest
	waitFor(t, "the form", func() bool {
		mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
		return len(pending) == 1
	})
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "cancel", "content": map[string]any{}})
	if text := <-answered; text != dismissedWords {
		t.Fatal(text)
	}
	got := entryOf(d, a.ID, func(k wire.TranscriptEntryKind) *wire.TranscriptEntryKindElicitationAnswered {
		return k.ElicitationAnswered
	})
	if got == nil || got.Summary != "You dismissed the question" || len(got.Answers) != 0 {
		t.Fatalf("%+v", got)
	}
}

// need_user_help (#8009): a blocked agent's one Needs you card, with the blocker and the
// help needed, kept past the turn; the same call again makes no second card, and the reply
// comes to the same session.
func TestABlockedAgentAsksForHelp(t *testing.T) {
	fakeRuntimes(t)
	_, left := formHolds(t)
	left() // the call must outlast its hold
	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	a := seeded(t, d, t.TempDir(), func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	if text, isErr := m.tool(2, "need_user_help", map[string]any{"blocker": "  "}); !isErr ||
		text != "Nobody was asked: send a non-empty `blocker` and `help_needed`." {
		t.Fatal(text)
	}
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	help := map[string]any{"blocker": "The build fails\nwith a signing error I cannot read.",
		"help_needed": "Look at the Keychain prompt on the Mac and say what it asks."}
	if text, isErr := m.tool(3, "need_user_help", help); isErr || text != formStillOpen {
		t.Fatal(text)
	}
	if text, isErr := m.tool(4, "need_user_help", help); isErr || text != helpStillOpen {
		t.Fatal(text)
	}
	l.closeForms(false) // the turn stops
	l.mu.Lock()
	l.inTurn = false
	l.mu.Unlock()
	var open []wire.Request
	for _, r := range d.listRequests(wire.RequestsListStateOpen, "") {
		if r.AskedBy != nil && *r.AskedBy == a.ID {
			open = append(open, r)
		}
	}
	if len(open) != 1 || open[0].Title != "Needs help: The build fails with a signing error I cannot read." ||
		*open[0].Detail.Elicitation.Mode.Form.Value.Properties[0].Title != "Help needed: Look at the Keychain prompt on the Mac and say what it asks." {
		t.Fatalf("%+v", open)
	}
	var pending []wire.ElicitationRequest
	mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
	if len(pending) != 1 {
		t.Fatalf("%+v", pending)
	}
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "accept",
		"content": map[string]any{"reply": "It asks for the login password; I typed it."}})
	waitFor(t, "the reply in its chat", func() bool {
		for _, m := range userMessages(d, a.ID) {
			if strings.Contains(m, "It asks for the login password; I typed it.") {
				return true
			}
		}
		return false
	})
	if rs := d.listRequests(wire.RequestsListStateOpen, ""); len(rs) != 0 {
		t.Fatalf("the request is still open: %+v", rs)
	}
}

// A screenshot on a question (#9653): the card carries the path of one image inside the agent's
// folders, and an image outside them, a missing one or a text file refuses the call.
func TestAskingAQuestionWithAnImage(t *testing.T) {
	t.Parallel()

	d, c := start(t, t.TempDir())
	defer d.Shutdown()
	dir := t.TempDir()
	a := seeded(t, d, dir, func(a *wire.Agent) { a.State, a.EndedReason = wire.AgentStateRunning, nil })
	l := d.live(a.ID)
	l.mu.Lock()
	l.inTurn = true
	l.mu.Unlock()
	m := appClient(t, d, a.ID)
	m.post("initialize", map[string]any{}, 1)
	shot := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(shot, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "other.png")
	if err := os.WriteFile(outside, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(image string) map[string]any {
		return map[string]any{"image": image, "questions": []any{map[string]any{"id": "ok", "prompt": "Is this right?"}}}
	}
	for i, bad := range []string{"shot.png", notes, outside, filepath.Join(dir, "none.png")} {
		if text, isErr := m.tool(10+i, "ask_question", ask(bad)); !isErr || !strings.HasPrefix(text, "Nobody was asked") && !strings.HasPrefix(text, "Outside") && !strings.HasPrefix(text, "There is no image") {
			t.Fatalf("%s: %q", bad, text)
		}
	}
	answered := make(chan string, 1)
	go func() { text, _ := m.tool(3, "ask_question", ask(shot)); answered <- text }()
	var pending []wire.ElicitationRequest
	waitFor(t, "the form", func() bool {
		mustUnmarshal(t, c.call(t, 1, "elicitations/pending", nil), &pending)
		return len(pending) == 1
	})
	if pending[0].ImagePath == nil || *pending[0].ImagePath != filepath.Clean(shot) {
		t.Fatalf("%+v", pending[0].ImagePath)
	}
	c.call(t, 2, "elicitations/answer", map[string]any{"requestID": pending[0].ID, "action": "accept", "content": map[string]any{"ok": "yes"}})
	<-answered
}
