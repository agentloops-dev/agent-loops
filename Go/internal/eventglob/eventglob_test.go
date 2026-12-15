package eventglob

import "testing"

func TestPattern(t *testing.T) {
	if Compile("") != nil {
		t.Fatal("empty pattern must be nil")
	}
	for _, c := range []struct {
		pattern, text string
		want          bool
	}{
		{"*@gitlab.com", "GitLab@GitLab.com", true},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"a*c", "a/b.c", true},
		{"a[b]{c}\\d", "A[B]{C}\\D", true},
		{"a[b]", "ab", false},
		{"abc", "abcd", false},
		{"h?llo", "hällo", true},
	} {
		if got := Compile(c.pattern).MatchString(c.text); got != c.want {
			t.Errorf("%q on %q = %v", c.pattern, c.text, got)
		}
	}
}
