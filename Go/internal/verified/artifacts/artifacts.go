// Package artifacts is the pure logic of package artifacts that go2lean proves (#8913).
package artifacts

// CutText is at most n bytes of text, cut at a rune's start: the empty text for an n under 1,
// where text[:n] panicked (#8913), and for a text whose first rune is cut.
//
//lean:ensures len(result) <= len(text) && (n >= 0 ==> len(result) <= n) && (len(text) <= n ==> len(result) == len(text))
//lean:ensures forall i int :: (0 <= i && i < len(result)) ==> result[i] == text[i]
//lean:ensures (0 < len(result) && len(result) < len(text)) ==> (text[len(result)] < 128 || text[len(result)] >= 192)
func CutText(text string, n int) string {
	if len(text) <= n {
		return text
	}
	if n <= 0 {
		return ""
	}
	//lean:invariant 0 <= n && n <= entry(n) && n < len(text)
	//lean:decreases n
	for n > 0 && text[n] >= 0x80 && text[n] < 0xC0 { // !utf8.RuneStart(text[n]), which go2lean cannot call
		n--
	}
	return text[:n]
}
