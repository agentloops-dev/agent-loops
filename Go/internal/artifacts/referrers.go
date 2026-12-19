package artifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const maxReferrers = 100

func (s *Store) pinSubject(ctx context.Context, p *Put) (*ocispec.Descriptor, error) {
	if p.Subject == (Ref{}) {
		return nil, nil
	}
	if !p.Subject.Stored() || p.Subject.Topic != p.Topic || p.Tombstone {
		return nil, fmt.Errorf("%w: a subject must be a stored artifact in the same topic, and a tombstone has no subject", ErrInvalid)
	}
	rec, version, err := s.Get(ctx, p.Subject)
	if err != nil {
		return nil, err
	}
	if version.Tombstone {
		return nil, fmt.Errorf("%w: a subject cannot be a tombstone", ErrInvalid)
	}
	info, err := s.blobs.Head(ctx, version.Digest)
	if err != nil {
		return nil, err
	}
	return &ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageManifest, Digest: digest.Digest(info.Digest),
		Size: info.Size, ArtifactType: KindType(rec.Kind),
	}, nil
}

// store-bounds: kind=document; count=100 referrers per subject version; size=8KiB a row; age=until-deleted; applied=on write (refused)
func (s *Store) referrerKey(topic string, subject blobstore.Digest) string {
	return s.prefix + "referrers/" + topic + "/" + string(subject)[len("sha256:"):] + ".json"
}

func (s *Store) readReferrers(ctx context.Context, key string) ([]blobstore.Digest, string, error) {
	object, err := s.records.Get(ctx, key)
	if err != nil || object == nil {
		return nil, "", err
	}
	var refs []blobstore.Digest
	if len(object.Data) > 8<<10 || json.Unmarshal(object.Data, &refs) != nil || len(refs) > maxReferrers {
		return nil, "", fmt.Errorf("%w: invalid referrers index", ErrIntegrity)
	}
	return refs, object.ETag, nil
}

// Index before moving the artifact record. A failed index write cannot publish an
// unindexed version. Reads check the committed version and skip failed writes.
func (s *Store) indexReferrer(ctx context.Context, topic string, subject *ocispec.Descriptor, referrer blobstore.Digest) error {
	if subject == nil {
		return nil
	}
	key := s.referrerKey(topic, blobstore.Digest(subject.Digest))
	for range writeTries {
		refs, tag, err := s.readReferrers(ctx, key)
		if err != nil {
			return err
		}
		if slices.Contains(refs, referrer) {
			return nil
		}
		if len(refs) >= maxReferrers {
			return fmt.Errorf("%w: a version can have at most %d referrers", ErrLimit, maxReferrers)
		}
		data, err := json.Marshal(append(refs, referrer))
		if err != nil {
			return err
		}
		when := store.Absent
		if tag != "" {
			when = store.Matching(tag)
		}
		if _, err := s.records.Put(ctx, key, data, when); !store.IsConflict(err) {
			return err
		}
	}
	return &store.ConflictError{Key: key}
}

// Referrers returns committed versions whose OCI subject is the selected version.
func (s *Store) Referrers(ctx context.Context, subject Ref) ([]Version, error) {
	d, pinned := subject.Digest()
	if !pinned || !subject.Stored() || checkTopic(subject.Topic) != nil {
		return nil, ErrInvalid
	}
	refs, _, err := s.readReferrers(ctx, s.referrerKey(subject.Topic, d))
	if err != nil {
		return nil, err
	}
	versions := make([]Version, 0, len(refs))
	for _, ref := range refs {
		if !ref.Valid() {
			return nil, fmt.Errorf("%w: invalid digest in referrers index", ErrIntegrity)
		}
		_, version, err := s.Get(ctx, VersionRef(subject.Topic, ref))
		switch {
		case errors.Is(err, ErrNotFound):
			continue
		case err != nil:
			return nil, err
		case version.Subject != nil && version.Subject.Digest.String() == string(d):
			versions = append(versions, version)
		}
	}
	return versions, nil
}
