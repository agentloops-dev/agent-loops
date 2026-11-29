package artifacts

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

func folderStore(t *testing.T) (*Store, *store.Folder) {
	t.Helper()
	records := store.NewFolder(filepath.Join(t.TempDir(), "records"))
	return New(blobstore.NewKeyed(records, Prefix), records, Prefix), records
}

func TestFolderPolicyPreservesLocksAndAppliesTheStricterDefaults(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := folderStore(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	project, _, err := s.SetPolicy(ctx, PolicyUpdate{Topic: "project", Policy: Policy{RetainDays: 10}})
	if err != nil {
		t.Fatal(err)
	}
	p := Put{Topic: "project", ID: "notes", Kind: "document", Author: "person:alex", Layers: doc("notes")}
	_, first, _ := mustPut(t, s, p)
	if first.RetainUntil == nil || !first.RetainUntil.Equal(now.AddDate(0, 0, 10)) {
		t.Fatalf("first retention: %v", first.RetainUntil)
	}
	_, _, err = s.SetPolicy(ctx, PolicyUpdate{Topic: p.Topic, ID: p.ID, Policy: Policy{RetainDays: 2}})
	if err != nil {
		t.Fatal(err)
	}
	p.Parents = []blobstore.Digest{first.Digest}
	_, second, _ := mustPut(t, s, p)
	if second.RetainUntil == nil || !second.RetainUntil.Equal(*first.RetainUntil) {
		t.Fatalf("second retention: %v", second.RetainUntil)
	}

	_, _, err = s.SetPolicy(ctx, PolicyUpdate{Topic: p.Topic, Revision: project.Revision})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.SetPolicy(ctx, PolicyUpdate{Topic: p.Topic, Revision: project.Revision})
	if !store.IsConflict(err) {
		t.Fatalf("accepted a stale revision: %v", err)
	}
	lock := PolicyUpdate{Topic: p.Topic, ID: p.ID, Number: 1, Lock: VersionLock{RetainUntil: first.RetainUntil, Hold: true}}
	view, _, err := s.SetPolicy(ctx, lock)
	if err != nil {
		t.Fatal(err)
	}
	lock.Revision = view.Revision
	_, locked, err := s.Get(ctx, VersionRef(p.Topic, first.Digest))
	if err != nil || !locked.Hold {
		t.Fatalf("version hold: %+v, %v", locked, err)
	}

	p.Layers, p.Tombstone, p.Parents = nil, true, []blobstore.Digest{second.Digest}
	refusesDelete := func() {
		t.Helper()
		if _, _, _, err := s.Put(ctx, p); !errors.Is(err, ErrPolicy) {
			t.Fatalf("accepted tombstone: %v", err)
		}
	}
	refusesDelete()
	shorter := lock
	shorter.Lock = VersionLock{}
	if _, _, err := s.SetPolicy(ctx, shorter); !errors.Is(err, ErrPolicy) {
		t.Fatalf("shortened retention: %v", err)
	}
	now = now.AddDate(0, 0, 11)
	refusesDelete()
	lock.Lock.Hold = false
	if _, lifted, err := s.SetPolicy(ctx, lock); err != nil || !lifted {
		t.Fatalf("lift: %v, %v", lifted, err)
	}
	mustPut(t, s, p)
}

func TestImmutableProjectPreventsASecondVersionAcrossFolderCopies(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, records := folderStore(t)
	copyRecords := store.NewFolder(records.Root)
	other := New(blobstore.NewKeyed(copyRecords, Prefix), copyRecords, Prefix)
	_, _, err := s.SetPolicy(ctx, PolicyUpdate{Topic: "project", Policy: Policy{Mutability: Immutable}})
	if err != nil {
		t.Fatal(err)
	}
	p := Put{Topic: "project", ID: "notes", Kind: "document", Author: "person:alex", Layers: doc("notes")}
	results := make(chan error, 2)
	for _, copy := range []*Store{s, other} {
		go func() {
			_, _, _, err := copy.Put(ctx, p)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !((a == nil && errors.Is(b, ErrPolicy)) || (b == nil && errors.Is(a, ErrPolicy))) {
		t.Fatalf("puts: %v, %v", a, b)
	}
}

func TestFolderIntegrityChecksLegacyEntriesAndSurvivesKeyRotation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, records := folderStore(t)
	p := Put{Topic: "project", ID: "notes", Kind: "document", Author: "person:alex", Layers: doc("notes")}
	_, first, _ := mustPut(t, s, p)
	private := controllink.NewPrivateKey()
	public, err := controllink.PublicKey(private)
	if err != nil {
		t.Fatal(err)
	}
	s.WithControlKey(func() ([]byte, []byte) { return private, public })
	p.Parents = []blobstore.Digest{first.Digest}
	rec, _, _ := mustPut(t, s, p)
	if rec.Seal == nil || rec.Last.Previous == "" {
		t.Fatalf("unsigned history: %+v", rec)
	}
	next := controllink.NewPrivateKey()
	nextPublic, err := controllink.PublicKey(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.KeepPreviousSigner(ctx, public, next, nextPublic); err != nil {
		t.Fatal(err)
	}
	private, public = next, nextPublic
	if err := s.Verify(ctx, p.Topic, p.ID); err != nil {
		t.Fatal(err)
	}

	first.Author = "person:someone-else"
	data, err := json.Marshal(first.Entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.Put(ctx, s.entryKey(p.ID, 1), data, store.Always); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ctx, p.Topic, p.ID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("changed entry: %v", err)
	}
	rec.Name = "changed name"
	data, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.Put(ctx, s.recordKey(p.ID), data, store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record(ctx, p.Topic, p.ID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("changed signed head: %v", err)
	}
}
