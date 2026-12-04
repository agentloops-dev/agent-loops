package s3store

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/flaky"
)

func TestRecordTimeoutAllowsTimeForTransfer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		hasKey bool
		size   int
		want   time.Duration
	}{
		{"kept record upload", http.MethodPut, true, providers.KeptRecordBytes, 50 * time.Second},
		{"largest upload", http.MethodPut, true, MaxRecord, 138 * time.Second},
		{"record download", http.MethodGet, true, 0, 138 * time.Second},
		{"listing", http.MethodGet, false, 0, 10 * time.Second},
		{"delete", http.MethodDelete, true, 0, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := recordTimeout(tc.method, tc.hasKey, tc.size); got != tc.want {
				t.Fatalf("timeout = %v, want %v", got, tc.want)
			}
		})
	}
}

// #8440: after a write's upload, the bucket checks the body before it answers, and that
// time grows with the size. Only the size-based deadline bounds the wait for a write's
// headers; a request with no body keeps the short wait.
func TestOnlyTheDeadlineBoundsTheWaitForAWritesHeaders(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		want time.Duration
	}{
		{"largest upload", MaxRecord, 0},
		{"small upload", 1, 0},
		{"no body", 0, requestTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := recordClient(tc.size).Transport.(*http.Transport)
			if got := transport.ResponseHeaderTimeout; got != tc.want {
				t.Fatalf("header timeout = %v, want %v", got, tc.want)
			}
		})
	}
}

// #6908: the largest record that a store of the control plane declares (a kept request,
// 40 MiB) is read from a bucket as it was written to it.
func TestTheLargestRecordIsReadBack(t *testing.T) {
	flaky.UnderLoad(t, "#8440")
	s := fake(t)
	for _, size := range []int{16 << 20, providers.KeptRecordBytes, MaxRecord} {
		if _, err := s.Put(ctx, "v1/large", make([]byte, size), store.Always); err != nil {
			t.Fatal(err)
		}
		if o, err := s.Get(ctx, "v1/large"); err != nil || len(o.Data) != size {
			t.Fatalf("%d bytes were written and not read: %v", size, err)
		}
	}
}

// A write over the largest is refused, with the earlier object as it was.
func TestAWriteOverTheLargestIsRefused(t *testing.T) {
	s := fake(t)
	if _, err := s.Put(ctx, "v1/large", []byte("kept"), store.Always); err != nil {
		t.Fatal(err)
	}
	var limit *store.LimitError
	if _, err := s.Put(ctx, "v1/large", make([]byte, MaxRecord+1), store.Always); !errors.As(err, &limit) {
		t.Fatalf("not refused: %v", err)
	}
	if o, err := s.Get(ctx, "v1/large"); err != nil || string(o.Data) != "kept" {
		t.Fatalf("the earlier object changed: %v", err)
	}
}
