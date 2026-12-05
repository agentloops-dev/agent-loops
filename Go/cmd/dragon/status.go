package main

import (
	"fmt"
	"io"
	"os"
	"sync"
)

// status is the one line `dragon` shows on stderr while it connects, before the first
// output (#7135). It is erased when the connection is up, and before anything else
// writes to the terminal (a join prompt).
var status struct {
	mu sync.Mutex
	on bool
	w  io.Writer
}

// showStatus writes the line at once, when stderr is a terminal.
func showStatus(w io.Writer, text string) {
	status.mu.Lock()
	defer status.mu.Unlock()
	if status.on || !terminalAvailable() {
		return
	}
	status.on, status.w = true, w
	fmt.Fprint(w, text)
}

// clearStatus erases the line; it does nothing when none shows.
func clearStatus() {
	status.mu.Lock()
	defer status.mu.Unlock()
	if !status.on {
		return
	}
	status.on = false
	fmt.Fprint(status.w, "\r\x1b[K")
}

func statusWriter() io.Writer { return os.Stderr }
