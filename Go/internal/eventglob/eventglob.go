// Package eventglob matches the text filters of the forge, mail and chat event tools (#9116):
// a pattern of * (any run) and ? (any one character) over the whole text, case folded. Every
// other character, including [ ] { } and \, stands for itself.
package eventglob

import (
	"strings"

	"github.com/gobwas/glob"
)

// Pattern is a compiled filter.
type Pattern struct{ g *glob.Pattern }

// Compile returns nil for an empty pattern, which filters nothing.
func Compile(pattern string) *Pattern {
	if pattern == "" {
		return nil
	}
	var b strings.Builder
	for _, r := range strings.ToLower(pattern) {
		if r == '*' || r == '?' {
			b.WriteRune(r)
		} else {
			b.WriteString(glob.QuoteMeta(string(r)))
		}
	}
	// No separators, so * crosses / and . as well.
	return &Pattern{g: glob.MustCompile(b.String())}
}

// MatchString reports whether the whole text matches, ignoring case.
func (p *Pattern) MatchString(text string) bool {
	return p.g.Match(strings.ToLower(text))
}
