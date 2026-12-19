package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// artifactsMethod answers artifact reads, writes and folder policy calls.
func (m *Methods) artifactsMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	person := m.callerPerson(from)
	if person == "" {
		return nil, fail(notPermitted, "Only a person's app reads and writes artifacts.")
	}
	if err := m.artifactInProject(method, params); err != nil {
		return nil, err
	}
	switch method {
	case "artifacts/put":
		return m.putArtifact(ctx, params, person)
	case "artifacts/list":
		return m.listArtifacts(ctx, params, person)
	case "artifacts/search":
		return m.searchArtifacts(ctx, params, person)
	case "artifacts/restore":
		return m.restoreArtifact(ctx, params, person)
	case "artifacts/get":
		return m.getArtifact(ctx, params, person)
	case "artifacts/versions":
		return m.artifactVersions(ctx, params, person)
	case "artifacts/getPolicy", "artifacts/setPolicy", "artifacts/verify":
		return m.artifactPolicyMethod(ctx, method, params, person)
	}
	return nil, notFound(method)
}

// artifactRecordMethods are the artifact methods that name one artifact by its ref (#8959).
var artifactRecordMethods = map[string]bool{"artifacts/get": true, "artifacts/restore": true, "artifacts/versions": true, "artifacts/verify": true}

// artifactInProject checks that the artifact a call names is in the project the call names
// (#8959): an artifact's topic is its project's ID, so a ref whose topic is another project is
// refused notInProject. A topic that is no project names no project's artifact, and a call
// that names no project (an old client) is not checked, as before. Params that do not read
// are left to the method, which says what is wrong with them.
func (m *Methods) artifactInProject(method string, params json.RawMessage) error {
	if !artifactRecordMethods[method] {
		return nil
	}
	var ask struct {
		Project *string `json:"project"`
		Ref     string  `json:"ref"`
	}
	if json.Unmarshal(params, &ask) != nil || ask.Project == nil || *ask.Project == "" {
		return nil
	}
	if !wire.ValidProjectID(*ask.Project) {
		return fail(invalidParams, "%q is not a project id.", *ask.Project)
	}
	ref, err := artifacts.ParseRef(ask.Ref)
	if err != nil || ref.Topic == *ask.Project || m.records.Project(ref.Topic) == nil {
		return nil
	}
	return fail(notInProject, "That artifact is not in this project.")
}

func (m *Methods) pinDeployArtifacts(ctx context.Context, host string, params json.RawMessage) (any, error) {
	request, err := require[wire.DeployArtifactPinsAsk](params, "DeployArtifactPinsAsk")
	if err != nil {
		return nil, err
	}
	if len(request.Refs) > artifacts.MaxDeployRefs {
		return nil, fail(invalidParams, "Send at most 10 deploy artifact refs.")
	}
	pins := wire.DeployArtifactPins{Pins: make(map[string]wire.DeployArtifact)}
	if m.records.Host(host) == nil {
		return nil, fail(noSuchHost, "No machine is called %s.", host)
	}
	person := m.s.ownerOf(host)
	if person == "" || m.s.suspended(person) {
		return pins, nil
	}
	for _, raw := range request.Refs {
		ref, err := artifacts.ParseRef(raw)
		if err != nil || !ref.Stored() || m.artifactPolicyAccess(ref.Topic, ref.ID, person) != nil {
			continue
		}
		rec, version, err := m.artifacts.Get(ctx, ref)
		if errors.Is(err, artifacts.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, artifactFailure(err)
		}
		if version.Tombstone {
			continue
		}
		pin := artifacts.VersionRef(rec.Topic, version.Digest)
		pins.Pins[raw] = wire.DeployArtifact{Kind: rec.Kind, System: pin.System, ID: pin.ID, Ref: new(pin.String())}
	}
	return pins, nil
}

func (m *Methods) putArtifact(ctx context.Context, params json.RawMessage, person string) (any, error) {
	request, err := require[wire.ArtifactPut](params, "ArtifactPut")
	if err != nil {
		return nil, err
	}
	put := artifactPut(&request)
	rec, err := m.artifacts.Record(ctx, put.Topic, put.ID)
	if err != nil && !errors.Is(err, artifacts.ErrNotFound) {
		return nil, artifactFailure(err)
	}
	if rec.Source != nil || request.ResolutionBranch != nil {
		if err := m.artifactBrowseAccess(ctx, put.Topic, person); err != nil {
			return nil, err
		}
	}
	if request.Subject != nil {
		if err := m.artifactPolicyAccess(put.Topic, put.ID, person); err != nil {
			return nil, err
		}
		put.Subject, err = artifacts.ParseRef(*request.Subject)
		if err != nil {
			return nil, artifactFailure(err)
		}
	}
	put.Author = "person:" + person
	rec, v, diverged, err := m.artifacts.Put(ctx, put)
	if err != nil {
		if errors.Is(err, artifacts.ErrPolicy) {
			m.s.auditTo(m.s.personActor(person), "artifacts/put", "Refused an artifact write", artifacts.NameRef(put.Topic, put.ID).String())
		}
		return nil, artifactFailure(err)
	}
	out := wire.ArtifactPutResult{Artifact: artifactWire(rec), Version: versionWire(rec.Topic, v.Entry, v.Layers, nil, m.artifactPolicyAccess(rec.Topic, rec.ID, person) == nil)}
	if diverged {
		out.Diverged = &diverged
	}
	return out, nil
}

func (m *Methods) getArtifact(ctx context.Context, params json.RawMessage, person string) (any, error) {
	request, err := require[wire.ArtifactGet](params, "ArtifactGet")
	if err != nil {
		return nil, err
	}
	ref, err := m.artifactReadRef(ctx, request.Ref, person, deref(request.ProjectScoped))
	if err != nil {
		return nil, err
	}
	rec, v, err := m.artifacts.Get(ctx, ref)
	if err != nil {
		return nil, artifactFailure(err)
	}
	var content [][]byte
	if deref(request.Content) {
		if content, err = m.artifacts.Content(ctx, v); err != nil {
			return nil, artifactFailure(err)
		}
	}
	policy := m.artifactPolicyAccess(rec.Topic, rec.ID, person) == nil
	return wire.ArtifactGot{Artifact: artifactWire(rec), Version: versionWire(rec.Topic, v.Entry, v.Layers, content, policy)}, nil
}

func (m *Methods) artifactVersions(ctx context.Context, params json.RawMessage, person string) (any, error) {
	request, err := require[wire.ArtifactVersionsAsk](params, "ArtifactVersionsAsk")
	if err != nil {
		return nil, err
	}
	ref, err := m.artifactReadRef(ctx, request.Ref, person, deref(request.ProjectScoped))
	if err != nil {
		return nil, err
	}
	if _, isDigest := ref.Digest(); isDigest || !ref.Stored() {
		return nil, fail(invalidParams, "Name an artifact by its name ref, agents:artifact:<topic>#<id>.")
	}
	entries, next, err := m.artifacts.BranchVersions(ctx, ref.Topic, ref.ID, deref(request.Branch), int(deref(request.Before)), int(deref(request.Limit)))
	if err != nil {
		return nil, artifactFailure(err)
	}
	out := wire.ArtifactVersionPage{Versions: make([]wire.ArtifactVersion, 0, len(entries))}
	policy := m.artifactPolicyAccess(ref.Topic, ref.ID, person) == nil
	for i := range entries {
		e := &entries[i]
		out.Versions = append(out.Versions, versionWire(ref.Topic, *e, nil, nil, policy))
	}
	if next > 0 {
		n := int64(next)
		out.Next = &n
	}
	return out, nil
}

func artifactPut(r *wire.ArtifactPut) artifacts.Put {
	p := artifacts.Put{Topic: r.Topic, ID: r.ID, Name: deref(r.Name), Kind: string(deref(r.Kind)), Labels: r.Labels,
		Capture: string(deref(r.Capture)), Tombstone: deref(r.Tombstone), ResolutionBranch: deref(r.ResolutionBranch)}
	for _, d := range r.Parents {
		p.Parents = append(p.Parents, blobstore.Digest(d))
	}
	for _, l := range r.Layers {
		p.Layers = append(p.Layers, artifacts.Layer{MediaType: l.MediaType, Title: l.Title, Data: l.Data})
	}
	return p
}

// artifactFailure is what a client is told: a bad request, a limit or a missing artifact in
// words; a store's own errors as asRPC says them.
func artifactFailure(err error) error {
	switch {
	case errors.Is(err, artifacts.ErrPolicy):
		return fail(notPermitted, "%s", strings.TrimPrefix(err.Error(), artifacts.ErrPolicy.Error()+": "))
	case errors.Is(err, artifacts.ErrIntegrity):
		return fail(storeUnavailable, "%s", err)
	case errors.Is(err, blobstore.ErrMismatch):
		return fail(storeUnavailable, "An artifact blob does not match its digest.")
	case errors.Is(err, artifacts.ErrNotFound):
		return fail(invalidParams, "There is no such artifact or version.")
	case errors.Is(err, artifacts.ErrInvalid), errors.Is(err, artifacts.ErrLimit):
		return fail(invalidParams, "%s", strings.TrimPrefix(strings.TrimPrefix(err.Error(), "artifacts: invalid: "), "artifacts: over a limit: "))
	}
	return err
}

func artifactWire(r artifacts.Record) wire.Artifact { //nolint:gocritic // hugeParam: its result points into its copy
	out := wire.Artifact{ID: r.ID, Topic: r.Topic, Ref: artifacts.NameRef(r.Topic, r.ID).String(), Name: r.Name,
		Kind: wire.ArtifactKind(r.Kind), Labels: r.Labels, Size: r.Size, Head: string(r.Head), Versions: int64(r.Versions),
		Created: r.Created.UTC().Format(time.RFC3339Nano), Updated: r.Updated.UTC().Format(time.RFC3339Nano)}
	for _, h := range r.Heads {
		out.Heads = append(out.Heads, string(h))
	}
	if len(r.Branches) > 0 {
		out.Branches = make(map[string]wire.ArtifactBranchHeads, len(r.Branches))
		for branch, state := range r.Branches {
			heads := wire.ArtifactBranchHeads{Head: string(state.Head)}
			for _, head := range state.Heads {
				heads.Heads = append(heads.Heads, string(head))
			}
			out.Branches[branch] = heads
			if state.Head == r.Head {
				out.LatestBranch = new(branch)
			}
		}
	}
	if r.Deleted {
		out.Deleted = &r.Deleted
	}
	return out
}

func versionWire(topic string, e artifacts.Entry, layers []ocispec.Descriptor, content [][]byte, policy bool) wire.ArtifactVersion { //nolint:gocritic // hugeParam: its result points into its copy
	out := wire.ArtifactVersion{Number: int64(e.Number), Digest: string(e.Digest), Ref: artifacts.VersionRef(topic, e.Digest).String(),
		Created: e.Created.UTC().Format(time.RFC3339Nano), Author: e.Author}
	if policy && (e.RetainUntil != nil || e.Hold) {
		if e.RetainUntil != nil {
			value := e.RetainUntil.UTC().Format(time.RFC3339Nano)
			out.RetainUntil = &value
		}
		out.Hold = &e.Hold
		enforcement := e.Enforcement
		if enforcement == "" {
			enforcement = artifacts.StoreEnforcement
		}
		out.Enforcement = &enforcement
		if enforcement == artifacts.BucketEnforcement && e.RetainUntil != nil {
			out.LockMode = artifactLockMode(e.LockMode)
		}
	}
	for _, p := range e.Parents {
		out.Parents = append(out.Parents, string(p))
	}
	if e.Branch != "" {
		out.Branch = &e.Branch
	}
	if e.Revision != "" {
		out.Revision = &e.Revision
	}
	if e.Capture != "" {
		out.Capture = &e.Capture
	}
	if e.Tombstone {
		out.Tombstone = &e.Tombstone
	}
	for i, l := range layers {
		layer := wire.ArtifactLayer{MediaType: l.MediaType, Digest: l.Digest.String(), Size: l.Size}
		if title := l.Annotations[ocispec.AnnotationTitle]; title != "" {
			layer.Title = &title
		}
		if i < len(content) {
			layer.Data = content[i]
		}
		out.Layers = append(out.Layers, layer)
	}
	return out
}
