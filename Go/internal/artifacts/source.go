package artifacts

import (
	"context"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

const (
	Owned          = "owned"
	Tracked        = "tracked"
	OwnedDirectory = ".agents/artifacts/"
	maxBranches    = 64
)

// Source identifies the local document within the joined project. Folder identifies
// the repository for tracked documents, and the project for owned documents.
type Source struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
	Mode   string `json:"mode"`
}

type BranchHeads struct {
	Head  blobstore.Digest   `json:"head"`
	Heads []blobstore.Digest `json:"heads,omitempty"`
}

var gitRevision = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func ValidSourcePath(name string) bool {
	return name != "" && len(name) <= 1024 && path.Clean(name) == name && name != "." &&
		!strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && name != ".." &&
		!strings.ContainsAny(name, "\\\x00\r\n")
}

func (p *Put) checkSource() error {
	if p.Source == nil {
		return nil
	}
	s := p.Source
	if !ValidSourcePath(s.Path) || s.Folder == "" || len(s.Folder) > 1024 ||
		len(p.Branch) > 256 || len(p.CaptureID) > 128 || len(p.Layers) != 1 {
		return fmt.Errorf("%w: invalid document source", ErrInvalid)
	}
	switch s.Mode {
	case Owned:
		if strings.HasPrefix(s.Path, OwnedDirectory) && p.Branch == "" && p.Revision == "" {
			return nil
		}
	case Tracked:
		if !strings.HasPrefix(s.Path, ".agents/") && p.Branch != "" &&
			(p.Revision == "" || gitRevision.MatchString(p.Revision)) {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid document mode or branch", ErrInvalid)
}

// DocumentHead returns the head and any conflicting heads for the named branch.
func (r Record) DocumentHead(branch string) BranchHeads { //nolint:gocritic // exported API: changing it changes callers in other packages (#9349)
	if branch != "" {
		return r.Branches[branch]
	}
	return BranchHeads{Head: r.Head, Heads: r.Heads}
}

func (r *Record) matchesHead(branch string, expected blobstore.Digest) bool {
	state := r.DocumentHead(branch)
	return state.Head == expected && len(state.Heads) <= 1
}

func (r *Record) updateHeads(previous *Record, p *Put, made blobstore.Digest) ([]blobstore.Digest, error) {
	if p.Branch == "" {
		return moveHeads(previous, p.Parents, made)
	}
	var old *Record
	if previous != nil {
		state := previous.DocumentHead(p.Branch)
		if state.Head != "" {
			old = &Record{ID: previous.ID, Head: state.Head, Heads: state.Heads}
		}
	}
	heads, err := moveHeads(old, p.Parents, made)
	if err != nil {
		return nil, err
	}
	r.Branches = maps.Clone(r.Branches)
	if r.Branches == nil {
		r.Branches = make(map[string]BranchHeads)
	}
	if len(r.Branches) >= maxBranches && old == nil {
		return nil, fmt.Errorf("%w: at most %d document branches", ErrLimit, maxBranches)
	}
	state := BranchHeads{Head: made}
	if len(heads) > 1 {
		state.Heads = heads
	}
	r.Branches[p.Branch] = state
	return heads, nil
}

// captured recognizes a replay after the machine lost a write's answer. A replay can
// arrive after other writers, so the last version alone is insufficient.
func (s *Store) captured(ctx context.Context, rec *Record, p *Put) (Version, bool, error) {
	if rec == nil || p.CaptureID == "" || rec.Topic != p.Topic || rec.Source == nil ||
		p.Source == nil || *rec.Source != *p.Source {
		return Version{}, false, nil
	}
	if rec.DocumentHead(p.Branch).Head == "" {
		return Version{}, false, nil
	}
	for n := rec.Versions; n > 0; n-- {
		e, err := s.entryAt(ctx, rec, n)
		if err != nil {
			return Version{}, false, err
		}
		if len(p.Parents) == 1 && e.Digest == p.Parents[0] {
			break
		}
		if e.CaptureID == p.CaptureID {
			manifest, err := s.manifest(ctx, e.Digest)
			if err != nil {
				return Version{}, false, err
			}
			return Version{Entry: e, Layers: visibleLayers(manifest.Layers)}, true, nil
		}
	}
	return Version{}, false, nil
}

// A person can resolve a tracked document through the usual put path, with all
// of one branch's conflicting heads as parents.
func sourceForResolution(rec *Record, in *Put) (Put, error) {
	p := *in
	if rec == nil || rec.Source == nil || rec.Source.Mode != Tracked || p.Source != nil || p.Tombstone {
		if p.ResolutionBranch != "" {
			return p, ErrInvalid
		}
		return p, nil
	}
	for branch, heads := range rec.Branches {
		if (p.ResolutionBranch == "" || branch == p.ResolutionBranch) && !rec.Deleted && len(heads.Heads) > 1 && len(heads.Heads) == len(p.Parents) &&
			!slices.ContainsFunc(heads.Heads, func(head blobstore.Digest) bool { return !slices.Contains(p.Parents, head) }) {
			p.Source, p.Branch = rec.Source, branch
			err := p.checkSource()
			return p, err
		}
	}
	if p.ResolutionBranch != "" {
		return p, &store.ConflictError{Key: p.ID}
	}
	return p, fmt.Errorf("%w: use all conflicting heads of one branch", ErrInvalid)
}

// unchangedDocument also covers a host that restarted after installing a checkout
// but before saving its receipt. Only an automatic capture can be coalesced.
func (s *Store) unchangedDocument(ctx context.Context, rec *Record, p *Put) (Version, bool, error) {
	if p.CaptureID == "" || rec == nil || rec.Source == nil || rec.Deleted {
		return Version{}, false, nil
	}
	head := rec.DocumentHead(p.Branch)
	if head.Head == "" || len(head.Heads) > 1 {
		return Version{}, false, nil
	}
	m, err := s.manifest(ctx, head.Head)
	if err != nil {
		return Version{}, false, err
	}
	layers := visibleLayers(m.Layers)
	if len(layers) != 1 || layers[0].Digest.String() != string(blobstore.Of(p.Layers[0].Data)) {
		return Version{}, false, nil
	}
	e, err := versionOf(head.Head, &m)
	return e, err == nil, err
}
