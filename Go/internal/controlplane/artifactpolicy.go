package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (m *Methods) artifactPolicyMethod(ctx context.Context, method string, params json.RawMessage, person string) (any, error) {
	switch method {
	case "artifacts/getPolicy":
		request, err := require[wire.ArtifactPolicyAsk](params, "ArtifactPolicyAsk")
		if err != nil {
			return nil, err
		}
		if err := m.artifactPolicyAccess(request.Topic, deref(request.ID), person); err != nil {
			return nil, err
		}
		view, err := m.artifacts.Policy(ctx, request.Topic, deref(request.ID), int(deref(request.Number)))
		return artifactPolicyWire(view, ""), artifactFailure(err)
	case "artifacts/setPolicy":
		if !m.s.isAdmin(person) {
			m.s.auditTo(m.s.personActor(person), method, "Refused an artifact policy change", "artifacts")
			return nil, fail(notPermitted, "Only an admin can change artifact policy.")
		}
		request, err := require[wire.ArtifactPolicySet](params, "ArtifactPolicySet")
		if err != nil {
			return nil, err
		}
		return m.setArtifactPolicy(ctx, &request, person)
	case "artifacts/verify":
		request, err := require[wire.ArtifactVersionsAsk](params, "ArtifactVersionsAsk")
		if err != nil {
			return nil, err
		}
		ref, err := artifacts.ParseRef(request.Ref)
		if err != nil {
			return nil, artifactFailure(err)
		}
		if _, digest := ref.Digest(); digest || !ref.Stored() {
			return nil, fail(invalidParams, "Use the artifact's name ref.")
		}
		if err := m.artifactPolicyAccess(ref.Topic, ref.ID, person); err != nil {
			return nil, err
		}
		return wire.Empty{}, artifactFailure(m.artifacts.Verify(ctx, ref.Topic, ref.ID))
	}
	return nil, notFound(method)
}

func (m *Methods) artifactPolicyAccess(topic, id, person string) error {
	project := m.records.Project(topic)
	if m.s.isAdmin(person) {
		if id != "" || project != nil {
			return nil
		}
	} else if project != nil && project.Owner == person {
		return nil
	}
	return fail(notPermitted, "Artifact policy is available to the project owner and admins.")
}

func (m *Methods) setArtifactPolicy(ctx context.Context, request *wire.ArtifactPolicySet, person string) (any, error) {
	id, n := deref(request.ID), deref(request.Number)
	if err := m.artifactPolicyAccess(request.Topic, id, person); err != nil {
		return nil, err
	}
	update := artifacts.PolicyUpdate{Topic: request.Topic, ID: id, Number: int(n), Revision: request.Revision, Mode: string(deref(request.Mode))}
	if n == 0 && (request.Policy == nil || request.Hold != nil || request.RetainUntil != nil) ||
		n != 0 && (request.Policy != nil || request.Hold == nil) {
		return nil, fail(invalidParams, "Set policy rules for a project or artifact, or set a lock for a version.")
	}
	if request.Policy != nil {
		update.Policy = artifacts.Policy{Mutability: request.Policy.Mutability, RetainDays: int(request.Policy.RetainDays)}
		if request.Mode == nil {
			update.Mode = deref(request.Policy.Mode)
		}
	}
	if request.RetainUntil != nil {
		until, err := time.Parse(time.RFC3339Nano, *request.RetainUntil)
		if err != nil {
			return nil, fail(invalidParams, "Use a date and time with a time zone for retainUntil.")
		}
		utc := until.UTC()
		update.Lock.RetainUntil = &utc
	}
	update.Lock.Hold = deref(request.Hold)
	target := request.Topic
	if id != "" {
		target = artifacts.NameRef(request.Topic, id).String()
	}
	if n > 0 {
		target += " version " + strconv.FormatInt(n, 10)
	}
	view, lifted, err := m.artifacts.SetPolicy(ctx, update)
	actor := m.s.personActor(person)
	if err != nil {
		if errors.Is(err, artifacts.ErrPolicy) {
			m.s.auditTo(actor, "artifacts/setPolicy", "Refused an artifact policy change", target)
		}
		return nil, artifactFailure(err)
	}
	action := "Changed artifact policy"
	if lifted {
		action = "Lifted an artifact legal hold"
	}
	m.s.auditTo(actor, "artifacts/setPolicy", action, target)
	notice := ""
	if update.Mode == "compliance" && view.Enforcement == artifacts.StoreEnforcement {
		notice = "Saved as retention. Dragon Rider enforces it. The folder account can delete the files."
	}
	return artifactPolicyWire(view, notice), nil
}

func artifactPolicyWire(v artifacts.PolicyView, notice string) wire.ArtifactPolicyResult { //nolint:gocritic // hugeParam: its result points into its copy
	out := wire.ArtifactPolicyResult{
		Revision:    v.Revision,
		Configured:  artifactPolicyRules(v.Configured),
		Effective:   artifactPolicyRules(v.Effective),
		Enforcement: v.Enforcement,
		RetainUntil: artifactPolicyDate(v.Lock.RetainUntil),
		Hold:        &v.Lock.Hold,
	}
	if v.Enforcement == artifacts.BucketEnforcement && v.Lock.RetainUntil != nil {
		out.LockMode = artifactLockMode(v.Lock.Mode)
	}
	if notice != "" {
		out.Notice = &notice
	}
	return out
}

func artifactPolicyRules(p artifacts.Policy) wire.ArtifactPolicyRules {
	out := wire.ArtifactPolicyRules{Mutability: p.Mutability, RetainDays: int64(p.RetainDays)}
	if p.Mode != "" {
		out.Mode = artifactLockMode(p.Mode)
	}
	return out
}

func artifactPolicyDate(t *time.Time) *string {
	if t == nil {
		return nil
	}
	value := t.UTC().Format(time.RFC3339Nano)
	return &value
}

func artifactLockMode(mode string) *string {
	if mode == "" {
		mode = "retention"
	}
	return &mode
}
