package agentsd

import (
	"bytes"
	"io"
	"log"
	"sync"
)

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func captureLog(b *bytes.Buffer, mu *sync.Mutex) func() {
	old := log.Writer()
	log.SetOutput(io.MultiWriter(old, lockedWriter{mu, b}))
	return func() { log.SetOutput(old) }
}
