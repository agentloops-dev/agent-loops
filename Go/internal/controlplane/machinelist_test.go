package controlplane

import (
	"slices"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	t.Parallel()

	want := []string{
		"unknown", "build-2", "build-10",
		"1.9", "v1.10.0-dev.2+gabc", "1.10.0-dev.10+gdef", "1.10.0",
		"",
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, compareVersions)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := compareVersions("1.10.0+gabc", "v1.10.0+gdef"); got != 0 {
		t.Errorf("build metadata changed precedence: got %d, want 0", got)
	}
}
