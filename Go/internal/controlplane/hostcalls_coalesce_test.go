package controlplane

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// blockedHandler holds each host call until the test ends, so calls wait in their lane.
type blockedHandler struct{ release chan struct{} }

func (blockedHandler) Handles(string) bool { return false }
func (blockedHandler) Handle(string, json.RawMessage, Caller) (any, error) {
	return nil, nil
}
func (h blockedHandler) HostSaid(string, string, json.RawMessage) (any, error) {
	<-h.release
	return nil, nil
}

func blockedCalls(t *testing.T) *hostCalls {
	t.Helper()
	h := blockedHandler{release: make(chan struct{})}
	c := (&Router{handler: h, hosts: map[string]*hostSession{}, log: func(string) {}}).startHostCalls("mac", 1)
	t.Cleanup(func() { c.stop(); close(h.release) })
	return c
}

// 20 builds/sync calls of 2 MB for one repository hold one call's bytes, not 40 MB (#8201).
// 40 MB is more than twice hostCallBytes, so without coalescing the lane refuses a call. It
// was 100 calls of 5 MB: take parses each call's params, and 500 MB of JSON under -race took
// minutes on a loaded CI runner and held its go:test shard near its time limit (#8801).
func TestBuildsSyncCallsOfOneRepositoryCoalesceInTheLane(t *testing.T) {
	c := blockedCalls(t)
	const calls, size = 20, 2 << 20
	if calls*size < 2*hostCallBytes {
		t.Fatalf("%d calls of %d bytes do not pass the %d-byte limit twice", calls, size, hostCallBytes)
	}
	params := json.RawMessage(`{"repo":"github.com/a/b","pad":"` + strings.Repeat("x", size) + `"}`)
	superseded := 0
	for i := range calls {
		ok, older := c.take(hostCall{id: json.RawMessage(strconv.Itoa(i)), method: "builds/sync", params: params})
		if !ok {
			t.Fatalf("call %d refused", i)
		}
		if older != nil {
			superseded++
		}
	}
	if superseded < calls-3 {
		t.Errorf("%d replaced, want at least %d (the first may already run)", superseded, calls-3)
	}
	if got := c.waiting.Load(); got > size+1<<20 {
		t.Errorf("%d bytes wait, want one call's", got)
	}
}

// Calls of other methods are bounded by bytes as well as by count.
func TestHostCallsRefusePastTheByteLimit(t *testing.T) {
	c := blockedCalls(t)
	pad := json.RawMessage(`"` + strings.Repeat("x", 5<<20) + `"`)
	taken := 0
	for range 10 {
		if ok, _ := c.take(hostCall{id: json.RawMessage("1"), method: "other/call", params: pad}); ok {
			taken++
		}
	}
	if taken < 3 || taken > 4 {
		t.Errorf("%d taken, want 3 or 4 under 16 MB", taken)
	}
}
