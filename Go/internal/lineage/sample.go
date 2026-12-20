package lineage

import (
	"hash/fnv"
	"math/rand/v2"
	"slices"
)

// sampleSeed fixes a simulation, so the same history gives the same answer. It is the seed the
// Timeline's forecast had (#4172), kept when the Timeline was removed (#10003) so a milestone's
// forecast does not move.
const sampleSeed = 4172

// median is the middle of v, or the mean of its two middle values.
func median(v []float64) float64 {
	s := slices.Sorted(slices.Values(v))
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// Rng is a simulation's source for key (an epic's or a milestone's ref), the same for the same
// key, so a forecast does not move when nothing changed.
func Rng(key string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return rand.New(rand.NewPCG(sampleSeed, h.Sum64()))
}
