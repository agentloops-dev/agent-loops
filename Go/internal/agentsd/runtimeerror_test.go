package agentsd

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	sdk "github.com/coder/acp-go-sdk"
)

// A failed turn says what the runtime said, not "The runtime reported an error" (#8308).
func TestRuntimeErrorWords(t *testing.T) {
	auth := &sdk.RequestError{Code: authRequired, Message: "Authentication required"}
	for _, c := range []struct {
		name         string
		err          error
		said, detail string
	}{
		{"structured message", fmt.Errorf("prompt: %w", auth), "Authentication required", "Authentication required"},
		{"data stays out", &sdk.RequestError{Code: -32603, Message: "Internal error", Data: map[string]any{"details": "stack trace"}},
			"Internal error", "Internal error"},
		{"first line only", &sdk.RequestError{Code: -32603, Message: " Quota exceeded\nat line 4 "}, "Quota exceeded", "Quota exceeded"},
		{"no message", &sdk.RequestError{Code: -32603}, "", "The runtime gave no message (error -32603)."},
		{"not structured", errors.New("broken pipe"), "", "broken pipe"},
	} {
		said := runtimeErrorWords(c.err)
		if said != c.said {
			t.Errorf("%s: said %q, want %q", c.name, said, c.said)
		}
		if got := turnFailedDetail(c.err, said); got != c.detail {
			t.Errorf("%s: detail %q, want %q", c.name, got, c.detail)
		}
	}
	long := runtimeErrorWords(&sdk.RequestError{Code: 1, Message: strings.Repeat("x", 500)})
	if n := len([]rune(long)); n != runtimeErrorWordsMost || !strings.HasSuffix(long, "…") {
		t.Errorf("long message kept %d characters: %q", n, long)
	}
}

func TestEndingSummarySaysTheRuntimeError(t *testing.T) {
	runtimeError, signIn := wire.EndedReasonRuntimeError, wire.EndedReasonSignInRefused
	said, blank := "Authentication required", "  "
	for _, c := range []struct {
		name string
		a    *wire.Agent
		want string
	}{
		{"with a message", &wire.Agent{EndedReason: &runtimeError, EndedMessage: &said}, "Runtime error: Authentication required"},
		{"without one", &wire.Agent{EndedReason: &runtimeError}, "The runtime reported an error"},
		{"blank", &wire.Agent{EndedReason: &runtimeError, EndedMessage: &blank}, "The runtime reported an error"},
		{"sign-in keeps its words", &wire.Agent{EndedReason: &signIn, EndedMessage: &said}, "Its sign-in was refused"},
	} {
		if got, _ := agentEndingSummary(c.a); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if _, ok := agentEndingSummary(&wire.Agent{}); ok {
		t.Error("no reason has no summary")
	}
}
