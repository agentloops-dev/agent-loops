package providers

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A guided Coder provider's New Machine (#9830, epic #7791, "Choose a machine", "One provider
// and one workspace per operation", "Cancel"). providers/options reads the person's
// workspaces first, then the templates they may use, through the carrier: Coder is the
// inventory, and nothing of it is kept here. providers/create with `coder` keeps an operation
// before anything reaches Coder, with a conditional write under the person and its ID; a
// repeated submit finds it. Its carrier makes at most one workspace for it: a lost answer is
// looked up by owner and name, never made again. providers/cancelCreate stops it and keeps
// the workspace. codersetup.go sets the workspace up (#9831).

const MethodProvidersCancelCreate = "providers/cancelCreate"

// CoderOperationsPrefix holds each person's guided Coder set-up operations, one record each.
// store-bounds: kind=document; count=100 a person; size=8KiB a record; age=90d; applied=on write
const CoderOperationsPrefix = "v1/coder-operations/"

// The bounds (#7791, "Storage and access").
const (
	coderOpsMost       = 100
	coderOpsOpenMost   = 20
	coderOpBytes       = 8 << 10
	coderOpsAge        = 90 * 24 * time.Hour
	coderOpsShownAfter = 24 * time.Hour
	coderReasonMost    = 512
)

// The states of an operation (wire CoderOperation.state).
const (
	opReserved   = "reserved"
	opDispatched = "dispatched"
	opUnknown    = "unknown"
	opCreated    = "created"
	opAdopted    = "adopted"
	opSelected   = "selected"
	opFailed     = "failed"
	opMismatch   = "mismatch"
	opCancelled  = "cancelled"
	opAbandoned  = "abandoned"
)

// open says the operation is not resolved: it holds its reservation, or its outcome is not
// known yet. A mismatch is open until a person resolves it.
func open(state string) bool {
	switch state {
	case opReserved, opDispatched, opUnknown, opMismatch:
		return true
	}
	return false
}

var operationID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func coderOpsPrefix(person string) string {
	if person == "" {
		person = noPerson
	}
	return CoderOperationsPrefix + url.PathEscape(person) + "/"
}

func coderOpKey(person, id string) string { return coderOpsPrefix(person) + id + ".json" }

// coderOp is an operation as the store keeps it: the wire's, and whose and where. Never a
// parameter's value or a token.
type coderOp struct {
	wire.CoderOperation
	Person string `json:"person"`
	// Machine is the carrier the provider had when it began: only it may send the create.
	Machine  string    `json:"machine"`
	IntentAt time.Time `json:"intentAt"`
	etag     string
}

func (o *coderOp) touch(state string) {
	o.State = state
	o.UpdatedAt = wire.DateOf(time.Now())
}

func (o *coderOp) say(code, reason string) {
	if len(reason) > coderReasonMost {
		reason = strings.ToValidUTF8(reason[:coderReasonMost], "")
	}
	o.Code, o.Reason = optional(code), optional(reason)
}

func (p *Providers) readCoderOp(ctx context.Context, person, id string) (*coderOp, error) {
	object, err := p.store.Get(ctx, coderOpKey(person, id))
	if err != nil || object == nil {
		return nil, err
	}
	var op coderOp
	if err := json.Unmarshal(object.Data, &op); err != nil {
		return nil, err
	}
	op.etag = object.ETag
	return &op, nil
}

// writeCoderOp writes op when the store still has what it read (absent for a new one): a
// conflict says another writer was first, and the caller reads again.
func (p *Providers) writeCoderOp(ctx context.Context, op *coderOp) error {
	data, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if len(data) > coderOpBytes {
		return invalid("That set-up is over 8 KiB.")
	}
	when := store.Absent
	if op.etag != "" {
		when = store.Matching(op.etag)
	}
	tag, err := p.store.Put(ctx, coderOpKey(op.Person, op.ID), data, when)
	if err != nil {
		return err
	}
	op.etag = tag
	return nil
}

// changeCoderOp applies change to the operation as the store has it, again on a conflict.
func (p *Providers) changeCoderOp(person, id string, change func(*coderOp) error) (*coderOp, error) {
	ctx := context.Background()
	for range 5 {
		op, err := p.readCoderOp(ctx, person, id)
		if err != nil {
			return nil, err
		}
		if op == nil {
			return nil, invalid("There is no such set-up.")
		}
		if err := change(op); err != nil {
			return op, err
		}
		if err := p.writeCoderOp(ctx, op); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return op, nil
	}
	return nil, errors.New("another copy kept changing the set-up")
}

// coderOps is the person's operations, the oldest first.
func (p *Providers) coderOps(ctx context.Context, person string) ([]*coderOp, error) {
	keys, err := p.store.List(ctx, coderOpsPrefix(person))
	if err != nil {
		return nil, err
	}
	out := make([]*coderOp, 0, len(keys))
	for _, k := range keys {
		id := strings.TrimSuffix(strings.TrimPrefix(k.Key, coderOpsPrefix(person)), ".json")
		op, err := p.readCoderOp(ctx, person, id)
		if err != nil || op == nil {
			continue
		}
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IntentAt.Before(out[j].IntentAt) })
	return out, nil
}

// roomForCoderOp makes room for one more of the person's operations: a resolved one past 90
// days goes, then the oldest resolved ones past 100. More than 20 open ones is refused.
func (p *Providers) roomForCoderOp(ctx context.Context, person string) error {
	ops, err := p.coderOps(ctx, person)
	if err != nil {
		return err
	}
	openOps, kept := 0, len(ops)
	for _, op := range ops {
		if open(op.State) {
			openOps++
		}
	}
	if openOps >= coderOpsOpenMost {
		return invalid("You have %d Coder set-ups that are not finished: finish or cancel one first.", openOps)
	}
	for _, op := range ops {
		if open(op.State) {
			continue
		}
		if kept < coderOpsMost && time.Since(op.UpdatedAt.Time()) < coderOpsAge {
			continue
		}
		if err := p.store.Delete(ctx, coderOpKey(person, op.ID)); err == nil {
			kept--
		}
	}
	return nil
}

// coderRecord is the guided Coder provider id names (the person's default with none).
func (p *Providers) coderRecord(person, id string) (ProviderRecord, error) {
	if id == "" {
		if id = p.defaultProvider(person); id == "" {
			return ProviderRecord{}, invalid("There is no machine provider you may make machines with. Add one in Settings ▸ Machine Providers.")
		}
	}
	r, ok := p.record(id)
	if !ok {
		return ProviderRecord{}, invalid("There is no such provider.")
	}
	return r, nil
}

// askCoder is one of a guided Coder provider's carry calls on its carrier.
func (p *Providers) askCoder(r *ProviderRecord, call string, options, into any) error {
	return p.askCarrier(r, wire.CapProvidersCarry9, "choose Coder workspaces", call, options, into, 2*time.Minute)
}

// askCarrier is one of a guided provider's carry calls on its carrier, which must say
// capability to be asked; what is what it can't do without it.
func (p *Providers) askCarrier(r *ProviderRecord, capability, what, call string, options, into any, patience time.Duration) error {
	machine := deref(r.Machine)
	if p.router.Online(machine) && !p.router.HostCan(machine, capability) {
		return providerFailure("%s can’t %s: update Dragon Rider on it first.", p.hostName(machine), what)
	}
	record, err := json.Marshal(r)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	result, err := Ask(p.router, machine, p.hostName(machine), wire.CallProvidersCarry.Name, wire.ProviderCarry{
		Provider: wire.ProviderID(r.ID), Record: record, Call: call, Options: raw}, patience)
	if into != nil && len(result) != 0 && json.Unmarshal(result, into) != nil {
		return providerFailure("%s answered with something this control plane can’t read.", p.hostName(machine))
	}
	return err
}

// pageFresh is how long a page read is shared before it is read again; a throttled read
// waits coderconnect.ThrottledFor (30 s, as awsconnect.ThrottledFor). At most pagesMost pages
// are held.
const (
	pageFresh = 15 * time.Second
	pagesMost = 200
)

// pageReads shares one carrier read of a page among the callers that ask for it at once,
// and backs off after the provider throttled it (#7791, #7792: "a shared in-flight read per
// page and backoff after throttling"): a guided Coder provider's workspaces and templates,
// a guided AWS provider's instances (#9951). Held in memory only: the provider is the
// inventory.
type pageReads[T any] struct {
	mu   sync.Mutex
	held map[string]*pageRead[T]
}

type pageRead[T any] struct {
	done      chan struct{}
	at        time.Time
	out       T
	err       error
	throttled time.Time
}

// throttledFailure says err is a provider's throttling: by its data's reason, or its code.
func throttledFailure(err error) bool {
	return FailureReason(err) == coderconnect.Throttled || failureCode(err) == coderconnect.Throttled
}

func (s *pageReads[T]) read(key string, force bool, fetch func() (T, error)) (T, error) {
	s.mu.Lock()
	if s.held == nil {
		s.held = map[string]*pageRead[T]{}
	}
	if e := s.held[key]; e != nil {
		select {
		case <-e.done:
			switch {
			case time.Now().Before(e.throttled):
				s.mu.Unlock()
				var none T
				return none, e.err
			case !force && e.err == nil && time.Since(e.at) < pageFresh:
				s.mu.Unlock()
				return e.out, nil
			}
		default:
			s.mu.Unlock()
			<-e.done
			return e.out, e.err
		}
	}
	e := &pageRead[T]{done: make(chan struct{})}
	s.held[key] = e
	s.evict()
	s.mu.Unlock()
	e.out, e.err = fetch()
	e.at = time.Now()
	if throttledFailure(e.err) {
		e.throttled = e.at.Add(coderconnect.ThrottledFor)
	}
	close(e.done)
	return e.out, e.err
}

// evict drops the oldest finished pages past pagesMost; with s.mu held.
func (s *pageReads[T]) evict() {
	for len(s.held) > pagesMost {
		oldest := ""
		for k, e := range s.held {
			select {
			case <-e.done:
				if oldest == "" || e.at.Before(s.held[oldest].at) {
					oldest = k
				}
			default:
			}
		}
		if oldest == "" {
			return
		}
		delete(s.held, oldest)
	}
}

func coderPageKey(provider string, ask *coderconnect.OptionsAsk) string {
	return strings.Join([]string{provider, ask.Cursor, ask.TemplateCursor, ask.Organization, ask.Template}, "|")
}

func optionsAsk(request *wire.ProviderRequest) coderconnect.OptionsAsk {
	return coderconnect.OptionsAsk{Cursor: deref(request.Cursor), TemplateCursor: deref(request.TemplateCursor),
		Organization: deref(request.Organization), Template: deref(request.Template)}
}

// options is providers/options: for a guided Coder provider, the New Machine form with its
// Coder choices, and the person's open and recent operations on it.
func (p *Providers) options(person string, request *wire.ProviderRequest) (any, error) {
	if deref(request.ID) == "" && deref(request.Preset) == awsconnect.Preset {
		// The region catalogue for Connect, before a provider is made (#9951).
		return awsOptions(nil), nil
	}
	r, err := p.coderRecord(person, string(deref(request.ID)))
	if err == nil && r.AWS != nil {
		return awsOptions(&r), nil
	}
	if err != nil || r.Coder == nil {
		return p.newMachineForm(person, string(deref(request.ID)))
	}
	ask := optionsAsk(request)
	coder, err := p.coderPages.read(coderPageKey(r.ID, &ask), false, func() (wire.CoderOptions, error) {
		var out wire.CoderOptions
		err := p.askCoder(&r, "coder_options", ask, &out)
		return out, err
	})
	if err != nil {
		return nil, err
	}
	p.reconcileCoderOps(person, r.ID)
	coder.Operations = p.shownCoderOps(person, r.ID)
	id := wire.ProviderID(r.ID)
	name := p.peekName(person, r.ID)
	return ProviderOptions{Schema: rawOf(map[string]any{"type": "object", "properties": map[string]any{}}), ID: &id,
		Name: &name, Coder: &coder}, nil
}

// refreshCoder is providers/refresh's page for a guided Coder provider: read again, in the
// background, shared with any read of it under way.
func (p *Providers) refreshCoder(request *wire.ProviderRequest) {
	id := string(deref(request.ID))
	r, ok := p.record(id)
	if !ok || r.Coder == nil {
		return
	}
	ask := optionsAsk(request)
	go func() {
		_, _ = p.coderPages.read(coderPageKey(r.ID, &ask), true, func() (wire.CoderOptions, error) {
			var out wire.CoderOptions
			err := p.askCoder(&r, "coder_options", ask, &out)
			return out, err
		})
	}()
}

// shownCoderOps is the person's operations on provider that a client shows: the open ones
// and those resolved in the last day, at most 20, the newest first.
func (p *Providers) shownCoderOps(person, provider string) []wire.CoderOperation {
	ops, err := p.coderOps(context.Background(), person)
	if err != nil {
		return nil
	}
	out := []wire.CoderOperation{}
	for i := len(ops) - 1; i >= 0 && len(out) < coderOpsOpenMost; i-- {
		op := ops[i]
		if string(op.Provider) == provider && (open(op.State) || time.Since(op.UpdatedAt.Time()) < coderOpsShownAfter) {
			out = append(out, p.shownCoderOp(op))
		}
	}
	return out
}

// shownCoderOp is the operation as a client sees it: with its set-up's steps while no machine
// joined from it (#10584), so a set-up that failed or was cancelled keeps them, the failed one
// with its words. The join wait that put them on the workspace's row ends at the failure.
func (p *Providers) shownCoderOp(op *coderOp) wire.CoderOperation {
	out := op.CoderOperation
	out.Setup = nil
	if host := deref(op.SetupId); host != "" && p.records.Host(host) == nil {
		out.Setup = p.hooks.Setup(host)
	}
	return out
}

// reconcileCoderOps looks up each of the person's unknown operations on provider once: a
// workspace found is adopted, and the operation is resolved. A restart resumes here.
func (p *Providers) reconcileCoderOps(person, provider string) {
	ops, err := p.coderOps(context.Background(), person)
	if err != nil {
		return
	}
	for _, op := range ops {
		if string(op.Provider) == provider && (op.State == opUnknown || op.State == opDispatched && time.Since(op.UpdatedAt.Time()) > 3*time.Minute) {
			_, _ = p.lookupCoderOp(op)
		}
	}
}

func (o *coderOp) ask() coderconnect.CreateAsk {
	return coderconnect.CreateAsk{Operation: o.ID, Choice: o.Choice, Name: o.Name, Organization: deref(o.OrganizationId),
		Owner: deref(o.OwnerId), Template: deref(o.TemplateId), Version: deref(o.TemplateVersionId),
		Workspace: deref(o.WorkspaceId), IntentAt: o.IntentAt}
}

// lookupCoderOp is the exact lookup of an unknown operation's workspace.
func (p *Providers) lookupCoderOp(op *coderOp) (*coderOp, error) {
	r, ok := p.record(string(op.Provider))
	if !ok {
		return op, invalid("Its provider was removed.")
	}
	var found coderconnect.CreateResult
	if err := p.askCoder(&r, "coder_lookup", op.ask(), &found); err != nil {
		return op, err
	}
	return p.settleCoderOp(op.Person, op.ID, &found)
}

// settleCoderOp keeps what the carrier found. A cancel asked meanwhile is kept: the
// operation is then cancelled, with its workspace. A lookup that found nothing after a
// create was sent leaves it unknown.
func (p *Providers) settleCoderOp(person, id string, found *coderconnect.CreateResult) (*coderOp, error) {
	return p.changeCoderOp(person, id, func(op *coderOp) error {
		if !open(op.State) && op.State != opCancelled {
			return nil
		}
		if found.Organization != "" && op.OrganizationId == nil {
			op.OrganizationId = &found.Organization
		}
		if found.Owner != "" && op.OwnerId == nil {
			op.OwnerId = &found.Owner
		}
		if found.Workspace != nil {
			if op.Name == "" {
				op.Name = found.Workspace.Name
			}
			op.WorkspaceId = &found.Workspace.ID
			op.BuildId = optional(found.BuildID)
		}
		cancelled := deref(op.CancelRequested) || op.State == opCancelled
		switch found.Outcome {
		case coderconnect.Created, coderconnect.Adopted, coderconnect.Selected:
			op.say("", "")
			state := map[string]string{coderconnect.Created: opCreated, coderconnect.Adopted: opAdopted,
				coderconnect.Selected: opSelected}[found.Outcome]
			if cancelled {
				state = opCancelled
				op.say("", "Cancelled. The workspace "+found.Workspace.Name+" is kept in Coder.")
			}
			op.touch(state)
		case coderconnect.Mismatch:
			op.say("", found.Reason)
			op.touch(opMismatch)
		case coderconnect.Refused:
			if op.State == opDispatched && !found.Sent {
				op.say(found.Code, found.Reason)
				op.touch(opFailed)
			} else if op.State == opReserved {
				op.say(found.Code, found.Reason)
				op.touch(opFailed)
			}
		case coderconnect.Lost, coderconnect.Missing:
			if op.State == opDispatched || op.State == opUnknown {
				op.say(coderconnect.Unknown, found.Reason)
				op.touch(opUnknown)
			}
		}
		return nil
	})
}

// coderCreate is providers/create for a guided Coder provider.
func (p *Providers) coderCreate(request *ProviderCreate, person, who string) (any, error) {
	record, err := p.coderRecord(person, string(deref(request.ID)))
	if err != nil {
		return nil, err
	}
	if record.Coder == nil {
		return nil, invalid("%s isn’t a guided Coder provider.", record.Name)
	}
	r := &record
	choice := request.Coder
	switch choice.Choice {
	case "existing":
		if deref(choice.WorkspaceId) == "" {
			return nil, invalid("Choose a workspace.")
		}
	case "template":
		if deref(choice.TemplateId) == "" {
			return nil, invalid("Choose a template.")
		}
	default:
		return nil, invalid("Choose a workspace or a template.")
	}
	id := deref(request.Operation)
	if id == "" {
		id = strings.ReplaceAll(records.NewUUID(), "-", "")
	}
	if !operationID.MatchString(id) {
		return nil, invalid("A set-up's ID is 8 to 64 letters, digits, - and _.")
	}
	op, err := p.reserveCoderOp(request, r, person, id)
	if err != nil {
		return nil, err
	}
	op, err = p.runCoderOp(op, r, choice.Parameters, who)
	if op == nil {
		return nil, err
	}
	if err == nil {
		// Its workspace is known: set it up over coder ssh (#9831), once; Re-run after a failure.
		var began *coderOp
		if began, err = p.beginCoderSetup(op, r, who); began != nil {
			op = began
		}
	}
	shown := p.shownCoderOp(op)
	created := ProviderCreated{Operation: &shown, Workspace: MachineInfo{ID: deref(op.WorkspaceId), Name: op.Name,
		State: "unknown", SetupId: op.SetupId}, Joining: op.SetupId != nil}
	if err != nil {
		return created, err
	}
	return created, nil
}

// reserveCoderOp keeps the operation before anything reaches Coder: written only when the
// store has no record with its ID. A repeated submit, or a retry at once, finds the one
// kept, for the same provider and choice, and goes on with it.
func (p *Providers) reserveCoderOp(request *ProviderCreate, r *ProviderRecord, person, id string) (*coderOp, error) {
	ctx := context.Background()
	choice := request.Coder
	now := time.Now()
	op := &coderOp{CoderOperation: wire.CoderOperation{ID: id, Provider: wire.ProviderID(r.ID), Choice: choice.Choice,
		State: opReserved, StartedAt: wire.DateOf(now), UpdatedAt: wire.DateOf(now), OwnerId: optional(r.Coder.UserID),
		OrganizationId: choice.OrganizationId, TemplateId: choice.TemplateId, TemplateVersionId: choice.TemplateVersionId,
		WorkspaceId: choice.WorkspaceId}, Person: person, Machine: deref(r.Machine), IntentAt: now}
	op.Name = coderconnect.ReservedName(deref(request.Name), id)
	if choice.Choice == "existing" {
		op.Name = ""
	}
	for range 3 {
		had, err := p.readCoderOp(ctx, person, id)
		if err != nil {
			return nil, err
		}
		if had != nil {
			if string(had.Provider) != r.ID || had.Choice != choice.Choice ||
				deref(had.TemplateId) != deref(choice.TemplateId) ||
				choice.Choice == "existing" && deref(had.WorkspaceId) != deref(choice.WorkspaceId) {
				return nil, invalid("That set-up was begun with another choice: start a new one.")
			}
			return had, nil
		}
		if err := p.roomForCoderOp(ctx, person); err != nil {
			return nil, err
		}
		if err := p.writeCoderOp(ctx, op); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return op, nil
	}
	return nil, errors.New("another copy kept changing the set-up")
}

// runCoderOp takes an operation as far as it can go now. Reserved: it is marked dispatched
// before its one create (or, for an existing workspace, its lookup) is sent, so a crash
// in between leaves it unknown, never sent twice. Dispatched or unknown: looked up. Known,
// failed or cancelled: as it is.
func (p *Providers) runCoderOp(op *coderOp, r *ProviderRecord, params []wire.CoderParameterValue, who string) (*coderOp, error) {
	switch op.State {
	case opDispatched:
		if time.Since(op.UpdatedAt.Time()) < 3*time.Minute {
			// Its create is on its way now: this submit waits for that one's answer.
			return op, nil
		}
		return p.lookupCoderOp(op)
	case opUnknown:
		return p.lookupCoderOp(op)
	case opReserved:
	default:
		return op, nil
	}
	if op.Machine != deref(r.Machine) {
		return p.changeCoderOp(op.Person, op.ID, func(o *coderOp) error {
			o.say("", "The provider moved to another machine before this set-up began: start a new one.")
			o.touch(opFailed)
			return nil
		})
	}
	var dispatched bool
	op, err := p.changeCoderOp(op.Person, op.ID, func(o *coderOp) error {
		// Set on the attempt that wrote: an attempt that met another's write tries again.
		dispatched = o.State == opReserved
		if !dispatched {
			return nil
		}
		o.touch(opDispatched)
		return nil
	})
	if err != nil || !dispatched {
		// Another submit sent it first: its answer settles the operation.
		return op, err
	}
	ask := op.ask()
	ask.Parameters = params
	name := op.Name
	if name == "" {
		name = deref(op.WorkspaceId)
	}
	p.addMaking(r.ID, name, "")
	defer p.dropMaking(r.ID, name)
	began := time.Now()
	var found coderconnect.CreateResult
	err = p.askCoder(r, "coder_create", ask, &found)
	if err != nil && found.Outcome == "" {
		// The carrier did not answer: Coder may have made it. Looked up, never sent again.
		found = coderconnect.CreateResult{Sent: true, Outcome: coderconnect.Lost, Reason: errorWords(err)}
	}
	p.log("workspace: coder " + op.Choice + " " + op.ID + " at " + r.Name + " by " + who + ": " + found.Outcome +
		" in " + secondsSince(began))
	settled, serr := p.settleCoderOp(op.Person, op.ID, &found)
	if serr != nil {
		return settled, serr
	}
	if found.Outcome == coderconnect.Created || found.Outcome == coderconnect.Adopted {
		p.Refresh(r.ID)
	}
	if settled.State == opFailed {
		return settled, coded(deref(settled.Code), deref(settled.Reason))
	}
	return settled, nil
}

// answerCancelCoder is providers/cancelCreate's params, read.
func (p *Providers) answerCancelCoder(params json.RawMessage, person string) (any, error) {
	var request wire.CoderCancel
	if err := requireParams(params, &request, "CoderCancel", "operation"); err != nil {
		return nil, err
	}
	return p.cancelCoder(&request, person)
}

// cancelCoder is providers/cancelCreate. Before its create was sent, the reservation is
// released. After, the cancel is kept, and the operation is looked up: a workspace found is
// kept, never deleted; an unknown outcome stays until it is known, or a person abandons it.
func (p *Providers) cancelCoder(request *wire.CoderCancel, person string) (wire.CoderOperation, error) {
	op, err := p.changeCoderOp(person, request.Operation, func(o *coderOp) error {
		switch o.State {
		case opReserved:
			o.say("", "Cancelled before anything was asked of Coder.")
			o.touch(opCancelled)
		case opCreated, opAdopted, opSelected:
			o.say("", "Cancelled. The workspace "+o.Name+" is kept in Coder.")
			o.touch(opCancelled)
		case opDispatched, opUnknown, opMismatch:
			o.CancelRequested = new(true)
			if deref(request.Abandon) || o.State == opMismatch {
				o.say("", "Given up. Look in Coder for a workspace called "+o.Name+".")
				o.touch(opAbandoned)
			} else {
				o.UpdatedAt = wire.DateOf(time.Now())
			}
		}
		return nil
	})
	if err != nil {
		return wire.CoderOperation{}, err
	}
	if op.State == opCancelled {
		p.stopCancelledSetup(deref(op.SetupId), op.Name)
	}
	if op.State == opDispatched || op.State == opUnknown {
		if looked, err := p.lookupCoderOp(op); err == nil {
			op = looked
		}
	}
	return p.shownCoderOp(op), nil
}
