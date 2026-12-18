package artifacts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

var ErrIntegrity = errors.New("artifacts: integrity check failed")

// WithControlKey signs folder records with the control plane's active key.
func (s *Store) WithControlKey(key func() (private, public []byte)) *Store {
	s.controlKey = key
	return s
}

type recordSeal struct {
	KeyID     string `json:"keyId"`
	Signature []byte `json:"signature"`
}

func (s *Store) sealRecord(rec *Record) error {
	if s.controlKey == nil || s.folderLock == nil {
		return nil
	}
	raw, err := recordPayload(rec)
	if err != nil {
		return err
	}
	private, public := s.controlKey()
	sig, err := controllink.SignPolicy(private, raw)
	if err != nil {
		return err
	}
	rec.Seal = &recordSeal{KeyID: controllink.KeyID(public), Signature: sig}
	return nil
}

func recordPayload(rec *Record) ([]byte, error) {
	unsealed := *rec
	unsealed.Seal = nil
	return json.Marshal(&unsealed)
}

func (s *Store) checkSeal(ctx context.Context, rec *Record) error {
	if rec.Seal == nil {
		if rec.ChainStart > 0 || rec.Last.Previous != "" {
			return fmt.Errorf("%w: head signature is missing", ErrIntegrity)
		}
		return nil
	}
	if s.controlKey == nil {
		return fmt.Errorf("%w: control key is unavailable", ErrIntegrity)
	}
	raw, err := recordPayload(rec)
	if err != nil {
		return err
	}
	_, public := s.controlKey()
	for range 256 {
		keyID := controllink.KeyID(public)
		if rec.Seal.KeyID == keyID && controllink.VerifyPolicy(public, raw, rec.Seal.Signature) {
			return nil
		}
		var link signerLink
		tag, err := readPolicyRecord(ctx, s.records, s.signerKey(keyID), &link)
		if err != nil {
			return err
		}
		if tag == "" || !controllink.VerifyPolicy(public, link.Payload, link.Signature) {
			break
		}
		var previous []byte
		if err := json.Unmarshal(link.Payload, &previous); err != nil {
			return err
		}
		if bytes.Equal(previous, public) {
			break
		}
		public = previous
	}
	return fmt.Errorf("%w: head signature does not match", ErrIntegrity)
}

type signerLink struct {
	Payload   json.RawMessage `json:"previous"`
	Signature []byte          `json:"signature"`
}

func (s *Store) signerKey(id string) string { return s.prefix + "signers/" + id + ".json" }

// KeepPreviousSigner authorizes the old signer before the control plane activates a new key.
func (s *Store) KeepPreviousSigner(ctx context.Context, previous, nextPrivate, nextPublic []byte) error {
	if s.folderLock == nil {
		return nil
	}
	payload, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	signature, err := controllink.SignPolicy(nextPrivate, payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(signerLink{Payload: payload, Signature: signature})
	if err != nil {
		return err
	}
	// store-bounds: kind=document; count=one per control key rotation; size=4KiB; age=until-deleted; applied=on write (refused)
	_, err = s.records.Put(ctx, s.signerKey(controllink.KeyID(nextPublic)), data, store.Absent)
	return err
}

func entryDigest(e *Entry) blobstore.Digest {
	// Entry uses only JSON values with a defined encoding.
	data, _ := json.Marshal(e)
	return blobstore.Of(data)
}

func (s *Store) entryAt(ctx context.Context, rec *Record, n int) (Entry, error) {
	o, err := s.records.Get(ctx, s.entryKey(rec.ID, n))
	if err != nil {
		return Entry{}, err
	}
	if n == rec.Last.Number && o == nil {
		// A crash between the head and its log write leaves the authenticated copy in Last.
		return rec.Last, nil
	}
	var e Entry
	if o == nil || len(o.Data) > maxEntryBytes || json.Unmarshal(o.Data, &e) != nil || e.Number != n {
		return Entry{}, fmt.Errorf("%w: version log entry %d is missing or invalid", ErrIntegrity, n)
	}
	if n == rec.Last.Number && entryDigest(&e) != entryDigest(&rec.Last) {
		return Entry{}, fmt.Errorf("%w: version log entry %d differs from the head", ErrIntegrity, n)
	}
	return e, nil
}

func (s *Store) legacyDigest(ctx context.Context, rec *Record, end int) (blobstore.Digest, error) {
	var chain blobstore.Digest
	for n := 1; n <= end; n++ {
		e, err := s.entryAt(ctx, rec, n)
		if err != nil {
			return "", err
		}
		e.Previous = chain
		chain = entryDigest(&e)
	}
	return chain, nil
}

// walkLog checks the log from the signed head to the first entry.
func (s *Store) walkLog(ctx context.Context, rec *Record, visit func(Entry) error) error {
	expected := entryDigest(&rec.Last)
	for n := rec.Versions; n > 0; n-- {
		e, err := s.entryAt(ctx, rec, n)
		if err != nil {
			return err
		}
		if rec.ChainStart > 0 && n >= rec.ChainStart {
			if entryDigest(&e) != expected {
				return fmt.Errorf("%w: version log entry %d does not match its digest", ErrIntegrity, n)
			}
			expected = e.Previous
			if n == rec.ChainStart {
				prior, err := s.legacyDigest(ctx, rec, n-1)
				if err != nil {
					return err
				}
				if expected != prior {
					return fmt.Errorf("%w: earlier version log entries do not match", ErrIntegrity)
				}
			}
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return nil
}

// Verify checks the head, log links and committed manifests. Layer digests are
// checked when their content is read.
func (s *Store) Verify(ctx context.Context, topic, id string) (resultErr error) {
	if s.folderLock == nil {
		return fmt.Errorf("%w: integrity verification requires a folder store", ErrInvalid)
	}
	unlock, err := s.policyTransaction(ctx)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, unlock()) }()
	rec, err := s.Record(ctx, topic, id)
	if err != nil {
		return err
	}
	if rec.Seal != nil {
		latest, err := s.records.Get(ctx, s.entryKey(id, rec.Versions))
		if err != nil {
			return err
		}
		if latest == nil {
			return fmt.Errorf("%w: the latest log entry is missing; the signed head has a recovery copy", ErrIntegrity)
		}
	}
	return s.walkLog(ctx, &rec, func(e Entry) error {
		m, err := s.manifest(ctx, e.Digest)
		if err != nil {
			return fmt.Errorf("%w: version %d manifest: %v", ErrIntegrity, e.Number, err)
		}
		if m.Annotations[annotationArtifact] != id || m.Annotations[annotationNumber] != strconv.Itoa(e.Number) {
			return fmt.Errorf("%w: mismatched manifest for version %d", ErrIntegrity, e.Number)
		}
		return nil
	})
}

func (s *Store) repairEntry(ctx context.Context, id string, e *Entry, data []byte) error {
	o, err := s.records.Get(ctx, s.entryKey(id, e.Number))
	if err != nil {
		return err
	}
	if o == nil || !bytes.Equal(o.Data, data) {
		return fmt.Errorf("%w: version log entry %d differs from the committed entry", ErrIntegrity, e.Number)
	}
	return nil
}
