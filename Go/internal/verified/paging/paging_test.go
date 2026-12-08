package paging

import "testing"

func TestLimit(t *testing.T) {
	t.Parallel()
	for _, c := range [][2]int{{-1, 20}, {0, 20}, {1, 1}, {100, 100}, {101, 100}} {
		if got := Limit(c[0], 20, 100); got != c[1] {
			t.Errorf("Limit(%d) = %d, want %d", c[0], got, c[1])
		}
	}
}
