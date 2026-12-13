package controllink

import (
	"errors"
	"testing"
)

// The link's other lines go before a send's parts (#7120).
func TestTheOtherLinesGoBeforeBulk(t *testing.T) {
	s := &sender{out: make(chan queuedLine, 4), bulk: make(chan queuedLine, 4), done: make(chan struct{})}
	for _, line := range []string{"part 1", "part 2"} {
		if err := s.queue(s.bulk, queuedLine{text: line}); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range []string{"a", "b"} {
		if err := s.send(line); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"a", "b", "part 1", "part 2"} {
		if got, ok := s.next(); !ok || got.text != want {
			t.Fatal(got, want)
		}
	}
	close(s.done)
	if _, ok := s.next(); ok {
		t.Fatal("a line after the link ended")
	}
}

func TestCurrentAskDoesNotSendOnReplacement(t *testing.T) {
	t.Parallel()
	old := &sender{out: make(chan queuedLine, 1), done: make(chan struct{})}
	current := &sender{out: make(chan queuedLine, 1), done: make(chan struct{})}
	u := &Uplink{out: old}
	ask := u.CurrentAsk()
	close(old.done)
	u.out = current
	if _, err := ask(t.Context(), "machine/mapReport", nil); !errors.Is(err, errOffline) {
		t.Fatalf("expected the old connection to be offline, got %v", err)
	}
	if len(current.out) != 0 {
		t.Fatal("queued a report on the replacement connection")
	}
}
