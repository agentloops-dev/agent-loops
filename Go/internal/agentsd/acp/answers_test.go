package acp

import (
	"testing"
)

// The line after a prompt's answer waits until the prompt's caller is done with it (#9091).
func TestALineAfterAPromptsAnswerWaitsForItsCaller(t *testing.T) {
	var g answerGate
	g.wrote([]byte(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"s"}}` + "\n"))
	// An update and another call's answer hold nothing.
	g.read([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{}}` + "\n"))
	g.read([]byte(`{"jsonrpc":"2.0","id":2,"result":{}}` + "\n"))
	g.wait()

	g.read([]byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n"))
	read := make(chan struct{})
	go func() {
		g.wait()
		close(read)
	}()
	select {
	case <-read:
		t.Fatal("read on before the caller had the answer")
	default:
	}
	g.answered()
	<-read
}

// A caller that gave up before the answer came holds nothing when it comes.
func TestAnAnswerAfterItsCallerGaveUpHoldsNothing(t *testing.T) {
	var g answerGate
	g.wrote([]byte(`{"jsonrpc":"2.0","id":4,"method":"session/prompt","params":{}}` + "\n"))
	g.answered()
	g.read([]byte(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"cancelled"}}` + "\n"))
	g.wait()
}
