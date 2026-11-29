package artifacts

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const (
	BucketEnforcement = "bucket-lock"
	complianceMode    = "compliance"
)

// bucketTransaction uses a conditional claim on one record per tenant. A claim
// has no timeout. A second writer must never change a hold while the first can
// still write to S3.
func (s *Store) bucketTransaction(ctx context.Context) (func() error, error) {
	// store-bounds: kind=document; count=one per tenant; size=32B; age=until-deleted; applied=on write (conditional put)
	key := s.prefix + "policy-transaction.json"
	current, err := s.records.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	when := store.Absent
	if current != nil {
		if string(current.Data) != "free" {
			return nil, &store.ConflictError{Key: key}
		}
		when = store.Matching(current.ETag)
	}
	tag, err := s.records.Put(ctx, key, []byte(rand.Text()), when)
	if err != nil {
		return nil, err
	}
	return func() error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, err := s.records.Put(cleanup, key, []byte("free"), store.Matching(tag))
		return err
	}, nil
}

func (s *Store) requireBucketLock(ctx context.Context) error {
	on, err := s.bucket.ObjectLockEnabled(ctx)
	if err != nil {
		return fmt.Errorf("artifacts: read bucket Object Lock: %w", err)
	}
	if !on {
		return fmt.Errorf("%w: turn on Object Lock on the artifact bucket", ErrPolicy)
	}
	return nil
}

func (s *Store) protectNewVersion(ctx context.Context, entry *Entry, policy Policy) error {
	if s.bucket == nil || (entry.RetainUntil == nil && policy.Mutability != Immutable) {
		return nil
	}
	if err := s.requireBucketLock(ctx); err != nil {
		return err
	}
	entry.InitialHold = policy.Mutability == Immutable && entry.RetainUntil == nil
	entry.LockMode = policy.Mode
	entry.Enforcement = BucketEnforcement
	lock := VersionLock{RetainUntil: entry.RetainUntil, Hold: entry.InitialHold, Mode: policy.Mode}
	return s.protectVersion(ctx, *entry, lock, lock.Hold)
}

func (s *Store) setBucketVersionLock(ctx context.Context, u PolicyUpdate, had VersionLock, mode string) (VersionLock, error) {
	next := u.Lock
	if had.Mode == complianceMode {
		if next.RetainUntil == nil || next.RetainUntil.Before(*had.RetainUntil) {
			return VersionLock{}, fmt.Errorf("%w: compliance retention cannot be shortened", ErrPolicy)
		}
		mode = complianceMode
	}
	next.Mode = mode
	next.Enforcement = BucketEnforcement
	physical := next
	if sameDate(had.RetainUntil, next.RetainUntil) && had.Mode == next.Mode {
		// An unchanged date needs no S3 request, even after it passes.
		physical.RetainUntil = nil
	}
	if physical.RetainUntil != nil && !physical.RetainUntil.After(s.now()) {
		return VersionLock{}, fmt.Errorf("%w: use a future retention date", ErrInvalid)
	}
	return next, s.updateBucketLock(ctx, u, had.Hold, physical)
}

func (s *Store) bucketPolicyEntry(ctx context.Context, u PolicyUpdate) (Entry, error) {
	rec, err := s.Record(ctx, u.Topic, u.ID)
	if err != nil {
		return Entry{}, err
	}
	return s.entryAt(ctx, rec, u.Number)
}

func (s *Store) restoreBucketHold(ctx context.Context, u PolicyUpdate) error {
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	entry, err := s.bucketPolicyEntry(recovery, u)
	if err != nil {
		return err
	}
	return s.protectVersion(recovery, entry, VersionLock{Hold: true}, true)
}

// updateBucketLock restores a held version if the bucket rejects part of a lift.
// Retention only extends, so retries never need to undo a retention write.
func (s *Store) updateBucketLock(ctx context.Context, u PolicyUpdate, held bool, next VersionLock) error {
	entry, err := s.bucketPolicyEntry(ctx, u)
	if err != nil {
		return err
	}
	err = s.protectVersion(ctx, entry, next, true)
	if err == nil || !held || next.Hold {
		return err
	}
	return errors.Join(err, s.restoreBucketHold(ctx, u))
}

// protectVersion applies a lock to the manifest and the objects it names.
// Each held version has a reference under each digest. A lift can then check
// this digest alone, including references from other projects in the tenant.
func (s *Store) protectVersion(ctx context.Context, e Entry, lock VersionLock, changeHold bool) error {
	manifest, err := s.manifest(ctx, e.Digest)
	if err != nil {
		return err
	}
	digests := []blobstore.Digest{e.Digest, blobstore.Digest(manifest.Config.Digest)}
	for _, layer := range manifest.Layers {
		digests = append(digests, blobstore.Digest(layer.Digest))
	}
	slices.Sort(digests)
	for _, d := range slices.Compact(digests) {
		if err := s.protectBlob(ctx, d, e.Digest, lock, changeHold); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) protectBlob(ctx context.Context, d, version blobstore.Digest, lock VersionLock, changeHold bool) error {
	protect := func(hold *bool) error {
		return s.bucket.Protect(ctx, d, lock.RetainUntil, lock.Mode == complianceMode, hold)
	}
	if !changeHold {
		return protect(nil)
	}
	prefix := s.prefix + "held-blobs/" + d.Hex() + "/"
	key := prefix + version.Hex()
	if lock.Hold {
		// store-bounds: kind=document; count=one per held version per digest; size=1B; age=until-deleted; applied=on write (one fixed key)
		if _, err := s.records.Put(ctx, key, []byte("1"), store.Absent); err != nil && !store.IsConflict(err) {
			return err
		}
		return protect(&lock.Hold)
	}

	refs, err := s.records.List(ctx, prefix)
	if err != nil {
		return err
	}
	hasOwnRef := slices.ContainsFunc(refs, func(ref store.Key) bool { return ref.Key == key })
	if !hasOwnRef {
		return protect(nil)
	}
	wanted := len(refs) > 1
	// Keep the reference until S3 has processed the change so a retry
	// can use it if S3 completes the request but the response is lost.
	if err := protect(&wanted); err != nil {
		return err
	}
	return s.records.Delete(ctx, key)
}
