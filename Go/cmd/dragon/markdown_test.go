package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var mdNoColour = style{md: true}
var mdColour = style{on: true, md: true, full: true, dark: true}

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// reply streams chunks of one agent message through a transcript, then ends it.
func reply(st style, width int, chunks ...string) []string {
	tr := newTranscript(st)
	tr.width = width
	var out []string
	for i, c := range chunks {
		out = append(out, tr.entry(&wire.TranscriptEntry{ID: wire.UUID(string(rune('a' + i))), Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: ptr("m"), Text: c}}})...)
	}
	return append(out, tr.end()...)
}

func strip(lines []string) string { return escapes.ReplaceAllString(strings.Join(lines, "\n"), "") }

func TestMarkdownElementsReadWithNoColour(t *testing.T) {
	got := strip(reply(mdNoColour, 0, "## Plan\n\nThis is **bold**, *soft*, `code` and [a link](https://x.dev/a).\n- one\n- two\n1. first\n> quoted\n```go\nx := 1\n```\n| a | b |\n|---|---|\n| 1 | 2 |\ndone\n"))
	for _, want := range []string{
		"  agent  ## Plan",
		"This is bold, soft, `code` and a link (https://x.dev/a).",
		"- one", "- two", "1. first", "> quoted", "  x := 1",
		"a | b", "--+--", "1 | 2", "done",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, bad := range []string{"**", "```", "|---|"} {
		if strings.Contains(got, bad) {
			t.Errorf("raw mark %q left in\n%s", bad, got)
		}
	}
}

func TestMarkdownIsDrawnWithColourAndStaysSplitSafe(t *testing.T) {
	out := reply(mdColour, 0, "**bo", "ld** and `co", "de`\n")
	j := strings.Join(out, "\n")
	if !strings.Contains(j, "\x1b[1m") || !strings.Contains(j, "bold") {
		t.Fatalf("bold split across chunks is drawn: %q", j)
	}
	if strip(out) != "  agent  bold and code\n         " {
		t.Fatalf("got %q", strip(out))
	}
}

func TestMarkdownFenceAndTableSplitAcrossChunks(t *testing.T) {
	chunks := []string{"```", "sh\nls -l\n", "echo hi\n``", "`\nafter\n| na", "me | n |\n|--", "-|---|\n| a | 1 |\n| bb | 22 ", "|\nend"}
	got := strip(reply(mdNoColour, 0, chunks...))
	for _, want := range []string{"  ls -l", "  echo hi", "name | n", "a    | 1", "bb   | 22", "end"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "|--") || strings.Contains(got, "```") {
		t.Errorf("marks left:\n%s", got)
	}
}

func TestMarkdownTableHeldUntilItEnds(t *testing.T) {
	tr := newTranscript(mdNoColour)
	send := func(s string) []string {
		return tr.entry(&wire.TranscriptEntry{Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: ptr("m"), Text: s}}})
	}
	if l := send("| a | b |\n|---|---|\n| 1 | 2 |\n"); len(l) != 0 {
		t.Fatalf("a table is held while it may grow: %q", l)
	}
	if l := send("after\n"); len(l) < 4 {
		t.Fatalf("the table goes up when a line is not a row: %q", l)
	}
}

func TestMarkdownNotATable(t *testing.T) {
	got := strip(reply(mdNoColour, 0, "a | b is a pipe\nplain\n"))
	if !strings.Contains(got, "a | b is a pipe") || !strings.Contains(got, "plain") {
		t.Fatalf("a line with a pipe and no divider is text: %q", got)
	}
}

func TestMarkdownWrapsToTheWidthUnderTheIndent(t *testing.T) {
	long := "**alpha beta gamma** delta `epsilon zeta` eta theta iota kappa lambda mu nu xi omicron pi rho sigma tau upsilon\n- item that goes on and on and on until it must wrap onto another row\n"
	for _, st := range []style{mdNoColour, mdColour} {
		for _, l := range reply(st, 40, long) {
			if visibleWidth(l) > 40 {
				t.Fatalf("%d cells > 40: %q", visibleWidth(l), l)
			}
		}
	}
	got := reply(mdNoColour, 40, long)
	if len(got) < 5 || !strings.HasPrefix(got[1], indent) {
		t.Fatalf("rows are indented: %q", got)
	}
	tbl := reply(mdNoColour, 30, "| name | description |\n|---|---|\n| x | a very long description that must wrap in its cell |\n")
	for _, l := range tbl {
		if visibleWidth(l) > 30 {
			t.Fatalf("table row too wide: %q", l)
		}
	}
	if !strings.Contains(strip(tbl), "wrap") {
		t.Fatalf("the table keeps its words: %q", tbl)
	}
}

func TestMarkdownPartialShowsTheLineNotEnded(t *testing.T) {
	tr := newTranscript(mdNoColour)
	tr.entry(&wire.TranscriptEntry{Kind: wire.TranscriptEntryKind{AgentMessage: &wire.TranscriptEntryKindAgentMessage{MessageID: ptr("m"), Text: "so **far"}}})
	if p := tr.partial(); !strings.HasSuffix(p, "so **far") && !strings.Contains(p, "so") {
		t.Fatalf("partial: %q", p)
	}
}

func TestMarkdownKeepsControlSequencesOutOfTheTerminal(t *testing.T) {
	evil := "\x1b]0;title\x07 hi \x1b[2J [x](https://a.dev/\x1b[31m) \u202e rtl \x9b31m\n```\n\x1b[H code\n```\n| a\x1b[2J | b |\n|--|--|\n| 1 | 2\x1b[1A |\n"
	for _, st := range []style{mdNoColour, mdColour} {
		for _, l := range reply(st, 50, evil) {
			for _, r := range escapes.ReplaceAllString(l, "") {
				if r < 0x20 || (r >= 0x7f && r < 0xa0) || (r >= 0x202a && r <= 0x202e) {
					t.Fatalf("control %U left in %q", r, l)
				}
			}
		}
	}
	if !strings.Contains(strip(reply(mdNoColour, 50, evil)), "hi") {
		t.Fatal("the words stay")
	}
}

func TestAgentTextIsRawWhenNotATerminal(t *testing.T) {
	got := strings.Join(reply(plain, 0, "**b** `c`\n| a | b |\n"), "\n")
	if !strings.Contains(got, "**b** `c`") || !strings.Contains(got, "| a | b |") {
		t.Fatalf("a pipe keeps the marks: %q", got)
	}
	if detectStyle(false, func(string) string { return "" }) != plain {
		t.Fatal("not a tty is plain")
	}
	if s := detectStyle(true, func(k string) string {
		if k == "NO_COLOR" {
			return "1"
		}
		return ""
	}); s.on || !s.md {
		t.Fatalf("NO_COLOR on a terminal draws Markdown without colour: %+v", s)
	}
}
