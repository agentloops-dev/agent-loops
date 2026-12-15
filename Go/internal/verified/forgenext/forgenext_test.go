package forgenext

import "testing"

func TestPriorityRank(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]int{
		"urgent": 0, "high": 1, "medium": 2, "": 3, "normal": 3, "High": 3, "low": 4, "lowest": 5,
	} {
		if got := PriorityRank(p); got != want {
			t.Errorf("PriorityRank(%q) = %d, want %d", p, got, want)
		}
	}
}

func TestSizeRank(t *testing.T) {
	t.Parallel()
	for i, want := range map[int]int{-1: 5, 0: 0, 1: 1, 4: 4, 5: 5, 9: 5} {
		if got := SizeRank(i); got != want {
			t.Errorf("SizeRank(%d) = %d, want %d", i, got, want)
		}
	}
}

// key is the arguments of Compare for one item.
type key struct {
	hold, prio, size int
	hasAge           bool
	age, num         int
}

func compare(a, b key) int {
	return Compare(a.hold, a.prio, a.size, a.hasAge, a.age, a.num, b.hold, b.prio, b.size, b.hasAge, b.age, b.num)
}

func TestCompare(t *testing.T) {
	t.Parallel()
	base := key{0, 3, 2, true, 100, 7}
	for _, tc := range []struct {
		name string
		a, b key
		want int
	}{
		{"equal keys", base, base, 0},
		{"on hold last", key{1, 0, 0, true, 0, 1}, key{0, 5, 5, false, 999, 9}, 1},
		{"priority before size", key{0, 1, 5, false, 0, 9}, key{0, 2, 0, true, 0, 1}, -1},
		{"urgent before high", key{0, 0, 2, true, 100, 7}, key{0, 1, 2, true, 100, 7}, -1},
		{"lowest after low", key{0, 5, 2, true, 100, 7}, key{0, 4, 2, true, 100, 7}, 1},
		{"size before age", key{0, 3, 1, false, 0, 9}, key{0, 3, 2, true, 0, 1}, -1},
		{"missing size last", key{0, 3, 5, true, 1, 1}, key{0, 3, 4, true, 100, 9}, 1},
		{"a date before none", key{0, 3, 2, true, 999, 9}, key{0, 3, 2, false, 0, 1}, -1},
		{"no date after a date", key{0, 3, 2, false, 0, 1}, key{0, 3, 2, true, 999, 9}, 1},
		{"earliest first", key{0, 3, 2, true, 99, 9}, key{0, 3, 2, true, 100, 1}, -1},
		{"age before number", key{0, 3, 2, true, 101, 1}, key{0, 3, 2, true, 100, 9}, 1},
		{"no dates tie on age", key{0, 3, 2, false, 5, 1}, key{0, 3, 2, false, 1, 2}, -1},
		{"lowest number first", key{0, 3, 2, true, 100, 8}, key{0, 3, 2, true, 100, 7}, 1},
		{"no dates, equal numbers", key{0, 3, 2, false, 5, 7}, key{0, 3, 2, false, 1, 7}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := compare(tc.a, tc.b); got != tc.want {
				t.Fatalf("Compare(%v, %v) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			if got := compare(tc.b, tc.a); got != -tc.want {
				t.Fatalf("Compare(%v, %v) = %d, want %d", tc.b, tc.a, got, -tc.want)
			}
		})
	}
}

func TestAdmit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		incoming           int
		outside, confirmed bool
		want               bool
	}{
		{"no blocker", 0, false, false, true},
		{"a candidate blocker", 1, false, false, false},
		{"two candidate blockers", 2, false, false, false},
		{"an open snapshot outside the candidates", 0, true, false, false},
		{"a blocker only the plan or epic tree knows", 0, false, true, false},
		{"every source", 3, true, true, false},
	} {
		if got := Admit(tc.incoming, tc.outside, tc.confirmed); got != tc.want {
			t.Errorf("%s: Admit(%d, %v, %v) = %v, want %v", tc.name, tc.incoming, tc.outside, tc.confirmed, got, tc.want)
		}
	}
}

func TestKeep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ admitted, forgeOpen, want bool }{
		{true, false, true}, {true, true, false}, {false, false, false}, {false, true, false},
	} {
		if got := Keep(tc.admitted, tc.forgeOpen); got != tc.want {
			t.Errorf("Keep(%v, %v) = %v, want %v", tc.admitted, tc.forgeOpen, got, tc.want)
		}
	}
}
