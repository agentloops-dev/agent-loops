package artifacts

import (
	"testing"
	"unicode/utf8"
)

func TestCutTextKeepsWholeRunes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text string
		n    int
		want string
	}{
		{"aé", 2, "a"}, {"abc", 5, "abc"}, {"abc", 3, "abc"}, {"abc", 0, ""},
		// A negative n panicked at text[:n] (#8913).
		{"abc", -1, ""},
	} {
		if got := CutText(c.text, c.n); got != c.want {
			t.Errorf("CutText(%q, %d) = %q, want %q", c.text, c.n, got, c.want)
		}
	}
}

// The model's rune start is utf8.RuneStart, for each byte.
func TestRuneStartIsUTF8s(t *testing.T) {
	t.Parallel()
	for b := range 256 {
		if got := byte(b) < 0x80 || byte(b) >= 0xC0; got != utf8.RuneStart(byte(b)) {
			t.Fatalf("%#x: %v", b, got)
		}
	}
}
