package agentsd

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAFastCallIsAnsweredAsPlainJSON(t *testing.T) {
	d := &Daemon{}
	rec := httptest.NewRecorder()
	_, stop := d.startCallBeat(rec, json.RawMessage(`"tok"`))
	stop(map[string]any{"id": 1})
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content type = %q, want application/json", got)
	}
	if len(d.beats) != 0 {
		t.Fatalf("call left in the beat set")
	}
}

// A wake, which agentsd sees by afterSleep, sends progress at once to a call open over a
// sleep, before the call's answer (#10028).
func TestAWakeSendsProgressToAnOpenCall(t *testing.T) {
	old := callBeatAfter
	callBeatAfter = time.Hour
	defer func() { callBeatAfter = old }()
	d := &Daemon{}
	rec := httptest.NewRecorder()
	_, stop := d.startCallBeat(rec, json.RawMessage(`"tok"`))
	d.afterSleep()
	stop(map[string]any{"id": 1, "result": "done"})
	body := rec.Body.String()
	if rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
	}
	progress := strings.Index(body, `"method":"notifications/progress"`)
	answer := strings.Index(body, `"result":"done"`)
	if progress < 0 || answer < progress || !strings.Contains(body, `"progressToken":"tok"`) {
		t.Fatalf("want progress before the answer, got %q", body)
	}
}

func TestACallWithNoProgressTokenGetsAStreamComment(t *testing.T) {
	old := callBeatAfter
	callBeatAfter = 10 * time.Millisecond
	defer func() { callBeatAfter = old }()
	d := &Daemon{}
	rec := httptest.NewRecorder()
	_, stop := d.startCallBeat(rec, nil)
	time.Sleep(200 * time.Millisecond)
	stop(map[string]any{"id": 1})
	if body := rec.Body.String(); !strings.HasPrefix(body, ": still working") || strings.Contains(body, "progress") {
		t.Fatalf("got %q", body)
	}
}
