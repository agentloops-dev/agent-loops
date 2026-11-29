package artifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

var ErrPolicy = errors.New("artifacts: policy refusal")

const (
	NewVersionOnly   = "new-version-only"
	Immutable        = "immutable"
	StoreEnforcement = "store"
	maxRetentionDays = 36500
)

// Policy sets the default locks for new versions. It cannot release an existing lock.
type Policy struct {
	Mutability string `json:"mutability"`
	RetainDays int    `json:"retainDays"`
}

// VersionLock is the protection on one committed version.
type VersionLock struct {
	RetainUntil *time.Time `json:"retainUntil,omitempty"`
	Hold        bool       `json:"hold,omitempty"`
}

type PolicyUpdate struct {
	Topic, ID, Revision string
	Policy              Policy
	Mode                string
	Number              int
	Lock                VersionLock
}

type PolicyView struct {
	Revision   string
	Configured Policy
	Effective  Policy
	Lock       VersionLock
}

func defaultPolicy(p Policy) Policy {
	if p.Mutability == "" {
		p.Mutability = NewVersionOnly
	}
	return p
}

func (s *Store) policyKey(topic, id string, number int) string {
	switch {
	case number > 0:
		// store-bounds: kind=document; count=one per version; size=4KiB; age=until-deleted; applied=on write (refused)
		return fmt.Sprintf("%sversion-locks/%s/%010d.json", s.prefix, id, number)
	case id != "":
		// store-bounds: kind=document; count=one per artifact; size=4KiB; age=until-deleted; applied=on write (refused)
		return s.prefix + "artifact-policies/" + id + ".json"
	default:
		// store-bounds: kind=document; count=one per project; size=4KiB; age=until-deleted; applied=on write (refused)
		return s.prefix + "project-policies/" + topic + ".json"
	}
}

// policyTransaction serializes policy edits and folder writes across control copies.
func (s *Store) policyTransaction(ctx context.Context) (func(), error) {
	if s.folderLock == nil {
		return func() {}, nil
	}
	return s.folderLock(ctx, s.prefix+"policy-transaction")
}

func readPolicyRecord[T any](ctx context.Context, s store.Store, key string, value *T) (string, error) {
	o, err := s.Get(ctx, key)
	if err != nil || o == nil {
		return "", err
	}
	if len(o.Data) > 4096 {
		return "", fmt.Errorf("artifacts: policy record %s exceeds its limit", key)
	}
	return o.ETag, json.Unmarshal(o.Data, value)
}

func (s *Store) policyView(ctx context.Context, topic, id string, entry Entry) (PolicyView, error) {
	var view PolicyView
	var project Policy
	revision, err := readPolicyRecord(ctx, s.records, s.policyKey(topic, "", 0), &project)
	if err != nil {
		return view, err
	}
	view = PolicyView{Revision: revision, Configured: defaultPolicy(project), Effective: defaultPolicy(project)}
	if id == "" {
		return view, nil
	}
	var artifact Policy
	view.Revision, err = readPolicyRecord(ctx, s.records, s.policyKey(topic, id, 0), &artifact)
	if err != nil {
		return view, err
	}
	view.Configured = defaultPolicy(artifact)
	view.Effective.RetainDays = max(project.RetainDays, artifact.RetainDays)
	if artifact.Mutability == Immutable {
		view.Effective.Mutability = Immutable
	}
	if entry.Number > 0 {
		view.Lock, view.Revision, err = s.versionLock(ctx, id, entry)
	}
	return view, err
}

func (s *Store) versionLock(ctx context.Context, id string, e Entry) (VersionLock, string, error) {
	lock := VersionLock{RetainUntil: e.RetainUntil}
	revision, err := readPolicyRecord(ctx, s.records, s.policyKey("", id, e.Number), &lock)
	return lock, revision, err
}

func (s *Store) Policy(ctx context.Context, topic, id string, number int) (PolicyView, error) {
	if s.folderLock == nil {
		return PolicyView{}, fmt.Errorf("%w: folder policy requires a folder store", ErrInvalid)
	}
	unlock, err := s.policyTransaction(ctx)
	if err != nil {
		return PolicyView{}, err
	}
	defer unlock()
	return s.policyAt(ctx, topic, id, number)
}

func (s *Store) policyAt(ctx context.Context, topic, id string, number int) (PolicyView, error) {
	if err := checkTopic(topic); err != nil {
		return PolicyView{}, err
	}
	var entry Entry
	if number < 0 || (number != 0 && id == "") {
		return PolicyView{}, ErrInvalid
	}
	if id != "" {
		rec, err := s.Record(ctx, topic, id)
		if err != nil {
			return PolicyView{}, err
		}
		if number > 0 {
			if number > rec.Versions {
				return PolicyView{}, ErrNotFound
			}
			entry, err = s.entryAt(ctx, rec, number)
			if err != nil {
				return PolicyView{}, err
			}
		}
	}
	return s.policyView(ctx, topic, id, entry)
}

// SetPolicy applies an admin-authorized change. The caller verifies the admin role.
func (s *Store) SetPolicy(ctx context.Context, u PolicyUpdate) (PolicyView, bool, error) {
	if s.folderLock == nil {
		return PolicyView{}, false, fmt.Errorf("%w: folder policy requires a folder store", ErrInvalid)
	}
	unlock, err := s.policyTransaction(ctx)
	if err != nil {
		return PolicyView{}, false, err
	}
	defer unlock()

	had, err := s.policyAt(ctx, u.Topic, u.ID, u.Number)
	if err != nil {
		return PolicyView{}, false, err
	}
	key := s.policyKey(u.Topic, u.ID, u.Number)
	if had.Revision != u.Revision {
		return PolicyView{}, false, &store.ConflictError{Key: key}
	}
	rules := defaultPolicy(u.Policy)
	var value any = rules
	switch {
	case u.Mode != "" && u.Mode != "retention" && u.Mode != "compliance":
		return PolicyView{}, false, ErrInvalid
	case u.Number > 0:
		if had.Lock.RetainUntil != nil && s.now().Before(*had.Lock.RetainUntil) &&
			(u.Lock.RetainUntil == nil || u.Lock.RetainUntil.Before(*had.Lock.RetainUntil)) {
			return PolicyView{}, false, fmt.Errorf("%w: retention cannot end before %s", ErrPolicy, had.Lock.RetainUntil.Format(time.RFC3339))
		}
		if had.Lock.Hold && !sameDate(had.Lock.RetainUntil, u.Lock.RetainUntil) {
			return PolicyView{}, false, fmt.Errorf("%w: lift the legal hold in a separate request", ErrPolicy)
		}
		value = u.Lock
	case u.Policy.RetainDays < 0 || u.Policy.RetainDays > maxRetentionDays:
		return PolicyView{}, false, fmt.Errorf("%w: retention days must be from 0 to %d", ErrInvalid, maxRetentionDays)
	case rules.Mutability != Immutable && rules.Mutability != NewVersionOnly:
		return PolicyView{}, false, fmt.Errorf("%w: unknown mutability", ErrInvalid)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return PolicyView{}, false, err
	}
	when := store.Absent
	if u.Revision != "" {
		when = store.Matching(u.Revision)
	}
	if _, err := s.records.Put(ctx, key, data, when); err != nil {
		return PolicyView{}, false, err
	}
	view, err := s.policyAt(ctx, u.Topic, u.ID, u.Number)
	return view, u.Number > 0 && had.Lock.Hold && !u.Lock.Hold, err
}

func sameDate(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func (s *Store) checkPolicy(ctx context.Context, rec *Record, p Put) (Policy, error) {
	if s.folderLock == nil {
		return Policy{}, nil
	}
	view, err := s.policyView(ctx, p.Topic, p.ID, Entry{})
	if err != nil || rec == nil {
		return view.Effective, err
	}
	if view.Effective.Mutability == Immutable {
		return Policy{}, fmt.Errorf("%w: this artifact is immutable", ErrPolicy)
	}
	if p.Tombstone {
		if err := s.walkLog(ctx, *rec, func(e Entry) error {
			lock, _, err := s.versionLock(ctx, rec.ID, e)
			if err != nil {
				return err
			}
			switch {
			case lock.Hold:
				return fmt.Errorf("%w: version %d is on legal hold", ErrPolicy, e.Number)
			case lock.RetainUntil != nil && s.now().Before(*lock.RetainUntil):
				return fmt.Errorf("%w: version %d is kept until %s", ErrPolicy, e.Number, lock.RetainUntil.Format(time.RFC3339))
			}
			return nil
		}); err != nil {
			return Policy{}, err
		}
	}
	return view.Effective, nil
}

func (s *Store) applyLock(ctx context.Context, id string, e *Entry) error {
	if s.folderLock == nil {
		return nil
	}
	lock, _, err := s.versionLock(ctx, id, *e)
	e.RetainUntil, e.Hold = lock.RetainUntil, lock.Hold
	return err
}
