package agentsd

import (
	"fmt"
	"math/rand/v2"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Passages are runs of lines between blank lines, with a fence kept whole and its lines
// counted from one (PassageTests).
func TestPassagesSplitOnBlankLinesAndKeepFencesWhole(t *testing.T) {
	t.Parallel()

	got := splitPassages("\n# Title\n\nOne.\nTwo.\n\n\n```\na\n\nb\n```\n")
	want := []passage{{"\n# Title", 1, 2}, {"One.\nTwo.", 4, 5}, {"```\na\n\nb\n```", 8, 12}}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	if splitPassages("") != nil || splitPassages("\n\n") != nil {
		t.Fatal("an empty document has passages")
	}
}

// What changed is said in passages of the new text (PassageTests, "What changed").
func TestChangedPassagesAreThePassagesOfTheNewText(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		old, new string
		want     []int
	}{
		{"A\n\nB", "A\n\nB", nil},
		{"A\n\nB", "A\n\nB\n\nC", []int{2}},
		{"A\n\nB one\n\nC", "A\n\nB two\n\nC", []int{1}},
		{"A\n\nB\n\nC\n\nD", "A!\n\nB\n\nC\n\nD!", []int{0, 3}},
		{"A\n\nB\n\nC", "A\n\nC", []int{1}},
		{"A\n\nB\n\nC", "A\n\nB", []int{1}},
		{"A\n\nB", "X\n\nY\n\nZ", []int{0, 1, 2}},
		{"", "X\n\nY", []int{0, 1}},
		{"X\n\nY", "", nil},
	} {
		if got := changedPassages(tc.old, tc.new); !slices.Equal(got, tc.want) {
			t.Errorf("%q → %q: %v, want %v", tc.old, tc.new, got, tc.want)
		}
	}
}

// The note quotes each passage under its file, in line order, and says what to do
// (specs/022-live-artifacts/contracts/daemon-api.md).
func TestThePageEditNoteQuotesEachPassage(t *testing.T) {
	t.Parallel()

	if pageEditNote(nil, false) != "" {
		t.Fatal("a note for nothing")
	}
	note := pageEditNote([]pageEdit{{"/p/notes.md", 20, 21, "Later."}, {"/p/notes.md", 3, 3, "Earlier."}, {"/p/b.md", 1, 1, "B."}}, false)
	if !strings.HasPrefix(note, "Since your last turn I edited `/p/notes.md`. Lines 3–3 now read:\n\n```\nEarlier.\n```\n\nLines 20–21 now read:") ||
		strings.Count(note, "I edited `/p/notes.md`") != 1 || !strings.Contains(note, "I edited `/p/b.md`") ||
		!strings.HasSuffix(note, "Work from what is there now; do not restore what you wrote before.") {
		t.Fatal(note)
	}
}

// The person's edits are held until the agent's next turn and told once; past twenty the
// note says to read the file.
func TestPageEditsAreToldOnceAndBounded(t *testing.T) {
	t.Parallel()

	var p pageEdits
	agent := wire.UUID("A")
	p.remember(agent, "/p/n.md", "A\n\nB", "A\n\nB two")
	p.remember(agent, "/p/n.md", "A\n\nB two", "A\n\nB three")
	if note := p.take(agent); strings.Count(note, "now read:") != 1 || !strings.Contains(note, "B three") {
		t.Fatal(note)
	}
	if note := p.take(agent); note != "" {
		t.Fatal(note)
	}
	old, doc := make([]string, 0, 21), make([]string, 0, 21)
	for i := range 21 {
		old = append(old, strconv.Itoa(i))
		doc = append(doc, fmt.Sprintf("Line %d.", i))
	}
	p.remember(agent, "/p/n.md", strings.Join(old, "\n\n"), strings.Join(doc, "\n\n"))
	if note := p.take(agent); strings.Count(note, "now read:") != pageEditLimit || !strings.Contains(note, "…and more. Read the file before changing it.") {
		t.Fatal(note)
	}
}

// commonLineCount gives the length of a longest common subsequence for small
// test inputs.
func commonLineCount(a, b []string) int {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	return lcs[0][0]
}

// Repeated lines can have several equally short edit sequences.
func TestLineDiffKeepsALongestCommonSequence(t *testing.T) {
	t.Parallel()

	r := rand.New(rand.NewPCG(1, 2))
	lines := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = []string{"", "a", "b", "c", "d"}[r.IntN(5)]
		}
		return out
	}
	retained := func(lines []string, changed map[int]bool) []string {
		var out []string
		for i, line := range lines {
			if !changed[i] {
				out = append(out, line)
			}
		}
		return out
	}
	for range 500 {
		old, new := lines(r.IntN(40)), lines(r.IntN(40))
		inserted, removed := lineDiff(old, new)
		keptOld, keptNew := retained(old, removed), retained(new, inserted)
		want := commonLineCount(old, new)
		if len(keptOld) != want || !slices.Equal(keptOld, keptNew) ||
			len(removed) != len(old)-want || len(inserted) != len(new)-want {
			t.Fatalf("%q -> %q: inserted %v, removed %v, want %d matching lines", old, new, inserted, removed, want)
		}
	}
}

// pageEditedFarApart edits two passages beyond the old four-million-cell limit.
func pageEditedFarApart() (string, string) {
	var lines []string
	for i := range 1920 {
		lines = append(lines, fmt.Sprintf("Line %d of the page.", i))
		if i%5 == 4 {
			lines = append(lines, "")
		}
	}
	old := strings.Join(lines, "\n")
	lines[10], lines[len(lines)-12] = "Edited near the top.", "Edited near the end."
	return old, strings.Join(lines, "\n")
}

// A save of a long page edited far apart allocates under 2 MB and marks only
// the two edited passages.
func TestChangedPassagesIsBounded(t *testing.T) {
	old, new := pageEditedFarApart()
	if got := changedPassages(old, new); len(got) != 2 {
		t.Fatalf("changed %v", got)
	}
	var before, after goruntime.MemStats
	goruntime.GC()
	goruntime.ReadMemStats(&before)
	changedPassages(old, new)
	goruntime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 2<<20 {
		t.Fatalf("allocated %d bytes", n)
	}
}

func BenchmarkChangedPassagesFarApart(b *testing.B) {
	old, new := pageEditedFarApart()
	b.ReportAllocs()
	for b.Loop() {
		changedPassages(old, new)
	}
}
