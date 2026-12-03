package agentsd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// read_session's history of a session whose record does not start with the person's
// request (#8256): the daemon writes runtime notes ("Auto chose …", "Starting Grok…")
// before it, and a long turn of many small chunks is larger than the bytes read from
// the end.

// historyEntry is one transcript entry of kind k.
func historyEntry(k wire.TranscriptEntryKind) wire.TranscriptEntry {
	return wire.TranscriptEntry{Kind: k}
}

func historyNote(s string) wire.TranscriptEntry {
	return historyEntry(wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: s}})
}

func historyRequest(s string) wire.TranscriptEntry {
	person := wire.PromptOriginPerson
	return historyEntry(wire.TranscriptEntryKind{UserMessage: &wire.TranscriptEntryKindUserMessage{Value: s, From: &person}})
}

func historyState(s wire.AgentState, reason *wire.EndedReason) wire.TranscriptEntry {
	return historyEntry(wire.TranscriptEntryKind{StateChanged: &wire.TranscriptEntryKindStateChanged{Value: s, Reason: reason}})
}

// historyChunkedWork is one stretch of agent work as Grok records it: many thought
// chunks, a reply in many chunks of one message, and a tool call with its update.
func historyChunkedWork(n int, words string) []wire.TranscriptEntry {
	var out []wire.TranscriptEntry
	thought := fmt.Sprintf("t%d", n)
	for i := 0; i < 10; i++ {
		out = append(out, historyEntry(wire.TranscriptEntryKind{AgentThought: &wire.TranscriptEntryKindAgentThought{
			MessageID: &thought, Text: strings.Repeat("thinking about the restart ", 80)}}))
	}
	msg := fmt.Sprintf("m%d", n)
	for _, w := range strings.Fields(words) {
		out = append(out, historyEntry(wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: &msg, Text: w + " "}}))
	}
	call := fmt.Sprintf("c%d", n)
	pending, done := "pending", "completed"
	out = append(out,
		historyEntry(wire.TranscriptEntryKind{ToolCall: &wire.TranscriptEntryKindToolCall{Value: wire.ToolCall{ToolCallID: &call, Title: fmt.Sprintf("Read file %d", n), Status: &pending}}}),
		historyEntry(wire.TranscriptEntryKind{ToolCallUpdate: &wire.TranscriptEntryKindToolCallUpdate{Value: wire.ToolCall{ToolCallID: &call, Status: &done}}}))
	return out
}

// historyBigTurn is a turn of work larger than historyBytes, whose last reply is last.
func historyBigTurn(last string) []wire.TranscriptEntry {
	var out []wire.TranscriptEntry
	for n := 0; n < 60; n++ {
		out = append(out, historyChunkedWork(n, fmt.Sprintf("Step %d of the work is done.", n))...)
	}
	return append(out, historyChunkedWork(60, last)...)
}

func historySize(entries []wire.TranscriptEntry) int {
	size := 0
	for _, e := range entries {
		b, _ := json.Marshal(e)
		size += len(b)
	}
	return size
}

func TestReadSessionOfALongArchivedTurnThatRanOutOfAllowance(t *testing.T) {
	t.Parallel()
	title, by, at := "Restart sessions", wire.AgentArchivedReasonByUser, now()
	a := &wire.Agent{ID: "S1", Title: &title, RuntimeID: "grok", State: wire.AgentStateArchived, ArchivedReason: &by, ArchivedAt: &at}
	spent := wire.EndedReasonAllowanceSpent
	entries := []wire.TranscriptEntry{
		historyNote("Auto chose this Mac: least busy."),
		historyNote("Starting Grok…"),
		historyRequest("Find why stopped sessions do not restart."),
		historyState(wire.AgentStateRunning, nil),
	}
	entries = append(entries, historyBigTurn("I ran out of allowance before the fix.")...)
	entries = append(entries, historyState(wire.AgentStateStopped, &spent))
	if s := historySize(entries); s <= historyBytes {
		t.Fatalf("the record is %d bytes, not more than %d", s, historyBytes)
	}

	text := history(a, entries, "# Header\n\n")
	if strings.Contains(text, "Nothing has been said") ||
		!strings.Contains(text, "**The person:** Find why stopped sessions do not restart.") ||
		!strings.Contains(text, "I ran out of allowance before the fix.") ||
		!strings.Contains(text, "- Read file 60") {
		t.Fatal(text)
	}
	if n := len([]rune(text)); n > historyBudget {
		t.Fatalf("%d runes, more than %d", n, historyBudget)
	}
}

// A session still in its first turn, with the notes before the request, shows the
// request and the work so far.
func TestReadSessionInItsFirstTurn(t *testing.T) {
	t.Parallel()
	a := &wire.Agent{ID: "S2", RuntimeID: "grok", State: wire.AgentStateRunning}
	entries := []wire.TranscriptEntry{historyNote("Starting Grok…"), historyRequest("Tidy the docs."), historyState(wire.AgentStateRunning, nil)}
	entries = append(entries, historyChunkedWork(0, "Tidying the first page.")...)

	text := history(a, entries, "")
	if !strings.Contains(text, "**The person:** Tidy the docs.\n**Grok:** Tidying the first page.") {
		t.Fatal(text)
	}
}

// A later turn larger than historyBytes is shown from its request and its latest work,
// not left out whole.
func TestReadSessionWithALatestTurnLargerThanTheBytesRead(t *testing.T) {
	t.Parallel()
	a := &wire.Agent{ID: "S3", RuntimeID: "grok", State: wire.AgentStateFinished}
	entries := []wire.TranscriptEntry{historyNote("Starting Grok…"), historyRequest("First, read the code.")}
	entries = append(entries, historyChunkedWork(0, "I read it.")...)
	entries = append(entries, historyRequest("Now fix the bug."))
	entries = append(entries, historyBigTurn("The bug is fixed.")...)

	text := history(a, entries, "")
	if !strings.Contains(text, "**The person:** First, read the code.\n**Grok:** I read it.") ||
		!strings.Contains(text, "**The person:** Now fix the bug.") ||
		!strings.Contains(text, "The bug is fixed.") ||
		strings.Contains(text, "turns in the middle were left out") {
		t.Fatal(text)
	}
	if n := len([]rune(text)); n > historyBudget {
		t.Fatalf("%d runes, more than %d", n, historyBudget)
	}
}

// A turn whose replies are longer than the budget keeps its request and its latest
// words, in budget.
func TestReadSessionWithATurnOfLongReplies(t *testing.T) {
	t.Parallel()
	a := &wire.Agent{ID: "S4", RuntimeID: "grok", State: wire.AgentStateFinished}
	entries := []wire.TranscriptEntry{historyNote("Starting Grok…"), historyRequest("Write it all down.")}
	msg := "m"
	for i := 0; i < 2_000; i++ {
		entries = append(entries, historyEntry(wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{
			MessageID: &msg, Text: strings.Repeat("words ", 20)}}))
	}
	entries = append(entries, historyEntry(wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: &msg, Text: "The end."}}))
	entries = append(entries, historyRequest("Thanks."))

	text := history(a, entries, "")
	if !strings.Contains(text, "**The person:** Write it all down.\n*Some of this turn's work was left out to fit.*\n…") ||
		!strings.Contains(text, "words The end.") || !strings.Contains(text, "**The person:** Thanks.") {
		t.Fatal(text)
	}
	if n := len([]rune(text)); n > historyBudget {
		t.Fatalf("%d runes, more than %d", n, historyBudget)
	}
}
