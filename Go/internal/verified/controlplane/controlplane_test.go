package controlplane

import "testing"

func TestOverKeep(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		sizes []int64
		keep  int
		quota int64
		want  int
	}{
		{nil, 3, 100, 0},
		{[]int64{10, 10, 10}, 3, 100, 0},
		{[]int64{10, 10, 10, 10}, 3, 100, 1},
		// Past the quota from the newest: 30+30 > 50, so the two oldest go.
		{[]int64{30, 30, 30}, 5, 50, 2},
		// The newest stays, over the quota or not.
		{[]int64{10, 200}, 5, 50, 1},
		{[]int64{200}, 5, 50, 0},
	} {
		if got := OverKeep(c.sizes, c.keep, c.quota); got != c.want {
			t.Errorf("OverKeep(%v, %d, %d) = %d, want %d", c.sizes, c.keep, c.quota, got, c.want)
		}
	}
}

func TestFanTook(t *testing.T) {
	t.Parallel()
	// A negative count from a client's cursor is the page's start (#8913).
	for _, c := range [][3]int{{-3, 2, 0}, {0, 2, 0}, {1, 2, 1}, {5, 2, 2}} {
		if got := FanTook(c[0], c[1]); got != c[2] {
			t.Errorf("FanTook(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}
