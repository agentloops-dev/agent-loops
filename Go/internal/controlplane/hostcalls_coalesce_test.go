package controlplane

import (
	"encoding/json"
	"fmt"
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

// 100 builds/sync calls of 5 MB for one repository hold one call's bytes, not 500 MB (#8201).
func TestBuildsSyncCallsOfOneRepositoryCoalesceInTheLane(t *testing.T) {
	c := blockedCalls(t)
	pad := strings.Repeat("x", 5<<20)
	superseded := 0
	for i := range 100 {
		params := json.RawMessage(fmt.Sprintf(`{"repo":"github.com/a/b","pad":%q}`, pad))
		ok, older := c.take(hostCall{id: json.RawMessage(fmt.Sprint(i)), method: "builds/sync", params: params})
		if !ok {
			t.Fatalf("call %d refused", i)
		}
		if older != nil {
			superseded++
		}
	}
	if superseded < 97 {
		t.Errorf("%d replaced, want at least 97 (the first may already run)", superseded)
	}
	if got := c.waiting.Load(); got > 6<<20 {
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
