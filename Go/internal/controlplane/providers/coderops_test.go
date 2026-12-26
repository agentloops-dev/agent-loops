package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/coderconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// coderCarrierFake answers a guided Coder provider's carry calls as its carrier would: it
// counts the creates sent, and answers each as its next answer says.
type coderCarrierFake struct {
	mu      sync.Mutex
	creates int
	lookups int
	asks    []coderconnect.CreateAsk
	// create is the answer to coder_create; lookup to coder_lookup.
	create, lookup coderconnect.CreateResult
	// silent: the carrier does not answer coder_create (its answer is lost).
	silent bool
	// hold, when set, holds coder_create until it is closed.
	hold chan struct{}
	// ready and install answer coder_ready and coder_install (#9831); holdReady holds
	// coder_ready until it is closed, and holdInstall coder_install.
	ready, install coderconnect.SetupResult
	// watch answers coder_install_watch (#9892); its zero value is an install still running.
	watch       coderconnect.SetupResult
	holdReady   chan struct{}
	holdInstall chan struct{}
	// built, when set, answers a coder_ready with UntilBuilt: a build that runs while no
	// agent is connected yet (#10560).
	built     *coderconnect.SetupResult
	setups    []string
	setupAsks []coderconnect.SetupAsk
}

// addGuidedCoder adds a guided Coder provider whose carrier is fake.
func addGuidedCoder(t *testing.T, h *harness) (string, *coderCarrierFake) {
	t.Helper()
	h.carry()
	user := "u1"
	var asked []wire.ProviderOAuthCarry
	fakeCoderCarrier(t, h, &user, &asked)
	staged := h.must(MethodProvidersStage, map[string]any{"preset": "coder-api", "deployment": "https://coder.example.com",
		"method": "token", "token": "key-secret"}).(wire.ProviderStaged)
	summary := h.must(MethodProvidersAdd, map[string]any{"name": "Coder", "kind": "commands", "staged": staged.Staged}).(ProviderSummary)
	oauth := h.router.asking
	f := &coderCarrierFake{}
	h.router.mu.Lock()
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		var carry wire.ProviderCarry
		if method != wire.CallProvidersCarry.Name || json.Unmarshal(params, &carry) != nil || !strings.HasPrefix(carry.Call, "coder_") {
			return oauth(host, method, params)
		}
		f.mu.Lock()
		switch carry.Call {
		case "coder_options":
			f.mu.Unlock()
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.CoderOptions{Workspaces: []wire.CoderWorkspace{{ID: "w1", Name: "one"}},
				Create: wire.CoderCreateAccess{Allowed: true}})})
		case "coder_create":
			var ask coderconnect.CreateAsk
			_ = json.Unmarshal(carry.Options, &ask)
			f.asks = append(f.asks, ask)
			f.creates++
			answer, silent, hold := f.create, f.silent, f.hold
			f.mu.Unlock()
			if hold != nil {
				<-hold
			}
			if silent {
				return nil
			}
			return rawOf(wire.ProviderCarried{Result: rawOf(answer)})
		case "coder_ready", "coder_install", "coder_install_watch":
			var ask coderconnect.SetupAsk
			_ = json.Unmarshal(carry.Options, &ask)
			f.setups = append(f.setups, carry.Call)
			f.setupAsks = append(f.setupAsks, ask)
			answer, hold := f.install, f.holdInstall
			switch carry.Call {
			case "coder_ready":
				answer, hold = f.ready, f.holdReady
				if f.built != nil && ask.UntilBuilt {
					answer = *f.built
				}
			case "coder_install_watch":
				answer, hold = f.watch, nil
			}
			f.mu.Unlock()
			if hold != nil {
				<-hold
			}
			return rawOf(wire.ProviderCarried{Result: rawOf(answer)})
		default:
			var ask coderconnect.CreateAsk
			_ = json.Unmarshal(carry.Options, &ask)
			f.asks = append(f.asks, ask)
			f.lookups++
			answer := f.lookup
			f.mu.Unlock()
			return rawOf(wire.ProviderCarried{Result: rawOf(answer)})
		}
	}
	h.router.mu.Unlock()
	return string(summary.ID), f
}

func (f *coderCarrierFake) counts() (creates, lookups int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates, f.lookups
}

func coderMade(id, name string) coderconnect.CreateResult {
	return coderconnect.CreateResult{Sent: true, Outcome: coderconnect.Created, Organization: "o1", Owner: "u1",
		Workspace: &wire.CoderWorkspace{ID: id, Name: name, OwnerId: "u1", OrganizationId: "o1"}, BuildID: "b1"}
}

func (h *harness) coderCreate(provider, operation string, choice map[string]any) (ProviderCreated, error) {
	out, err := h.call(MethodProvidersCreate, map[string]any{"id": provider, "name": "build box", "operation": operation, "coder": choice})
	created, _ := out.(ProviderCreated)
	return created, err
}

var coderTemplate = map[string]any{"choice": "template", "templateId": "t1", "parameters": []map[string]string{{"name": "region", "value": "eu"}}}

// A repeated submit of one operation sends one create, and gets the same workspace; the
// parameter values go to the carrier and are never kept (#9830).
func TestACoderCreateIsSentOncePerOperation(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	options := h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions)
	if options.Coder == nil || len(options.Coder.Workspaces) != 1 || !options.Coder.Create.Allowed {
		t.Fatalf("options: %+v", options.Coder)
	}

	f.create = coderMade("w-new", coderconnect.ReservedName("build box", "op-repeat-1"))
	created, err := h.coderCreate(id, "op-repeat-1", coderTemplate)
	must(t, err)
	op := created.Operation
	if op == nil || op.State != "created" || deref(op.WorkspaceId) != "w-new" || op.Name != coderconnect.ReservedName("build box", "op-repeat-1") ||
		deref(op.OrganizationId) != "o1" || deref(op.BuildId) != "b1" {
		t.Fatalf("created: %+v", op)
	}
	if f.asks[0].Parameters[0].Value != "eu" || f.asks[0].Name != op.Name || f.asks[0].Operation != "op-repeat-1" {
		t.Fatalf("asked %+v", f.asks[0])
	}
	again, err := h.coderCreate(id, "op-repeat-1", coderTemplate)
	must(t, err)
	if creates, _ := f.counts(); creates != 1 || deref(again.Operation.WorkspaceId) != "w-new" {
		t.Fatalf("%d creates, %+v", creates, again.Operation)
	}
	object, err := h.store.Get(context.Background(), coderOpKey("", "op-repeat-1"))
	must(t, err)
	if strings.Contains(string(object.Data), `"eu"`) || strings.Contains(string(object.Data), "key-secret") {
		t.Fatalf("kept %s", object.Data)
	}
	// The same ID with another choice is refused.
	if _, err := h.coderCreate(id, "op-repeat-1", map[string]any{"choice": "template", "templateId": "t2"}); err == nil {
		t.Fatal("another choice was taken")
	}
	// The options say it.
	options = h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions)
	if len(options.Coder.Operations) != 1 || options.Coder.Operations[0].ID != "op-repeat-1" {
		t.Fatalf("operations: %+v", options.Coder.Operations)
	}
}

// Two submits at once of one operation: the one that marks it dispatched sends the create;
// the other waits, and never sends a second.
func TestConcurrentSubmitsSendOneCreate(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	f.create = coderMade("w-new", "x")
	f.hold = make(chan struct{})
	var wg sync.WaitGroup
	results := make([]ProviderCreated, 3)
	for i := range results {
		wg.Go(func() { results[i], _ = h.coderCreate(id, "op-together", coderTemplate) })
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if creates, _ := f.counts(); creates == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(f.hold)
	wg.Wait()
	if creates, _ := f.counts(); creates != 1 {
		t.Fatalf("%d creates", creates)
	}
	op := h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions).Coder.Operations[0]
	if op.State != "created" {
		t.Fatalf("%+v", op)
	}
}

// A lost answer leaves the operation unknown: a retry looks it up by name, never creates
// again, and adopts the workspace once Coder shows it. Cancel then keeps the workspace.
func TestALostCreateIsLookedUpAndNeverSentAgain(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	f.silent = true
	created, err := h.coderCreate(id, "op-lost-001", coderTemplate)
	must(t, err)
	if created.Operation.State != "unknown" || deref(created.Operation.Code) != "unknown" {
		t.Fatalf("lost: %+v", created.Operation)
	}
	f.lookup = coderconnect.CreateResult{Outcome: coderconnect.Missing, Code: coderconnect.Unknown, Reason: "not yet"}
	again, err := h.coderCreate(id, "op-lost-001", coderTemplate)
	must(t, err)
	if creates, lookups := f.counts(); creates != 1 || lookups != 1 || again.Operation.State != "unknown" {
		t.Fatalf("%d creates %d lookups %+v", creates, lookups, again.Operation)
	}
	// Cancel before the outcome is known records the intent and keeps reconciling.
	cancelled := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-lost-001"}).(wire.CoderOperation)
	if cancelled.State != "unknown" || !deref(cancelled.CancelRequested) {
		t.Fatalf("cancel: %+v", cancelled)
	}
	// Coder shows it now: adopted, and, as cancel was asked, cancelled with the workspace kept.
	adopted := coderMade("w-late", "x")
	adopted.Outcome = coderconnect.Adopted
	f.lookup = adopted
	options := h.must(MethodProvidersOptions, map[string]any{"id": id}).(ProviderOptions)
	op := options.Coder.Operations[0]
	if op.State != "cancelled" || deref(op.WorkspaceId) != "w-late" || !strings.Contains(deref(op.Reason), "kept") {
		t.Fatalf("reconciled: %+v", op)
	}
	if creates, _ := f.counts(); creates != 1 {
		t.Fatalf("%d creates", creates)
	}
}

// Cancel before the create was sent releases the reservation; abandon gives up an unknown
// one; a refusal before a send fails the operation, and a new operation may begin.
func TestCancelAndRefusal(t *testing.T) {
	h := newHarness(t)
	id, f := addGuidedCoder(t, h)
	r, _ := h.providers.record(id)
	op, err := h.providers.reserveCoderOp(&ProviderCreate{Name: new("box"), Coder: &wire.CoderChoice{Choice: "template",
		TemplateId: new("t1")}}, &r, "", "op-reserved")
	must(t, err)
	if op.State != "reserved" {
		t.Fatalf("%+v", op)
	}
	cancelled := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-reserved"}).(wire.CoderOperation)
	if cancelled.State != "cancelled" {
		t.Fatalf("%+v", cancelled)
	}
	// A submit of a cancelled operation sends nothing.
	if out, err := h.coderCreate(id, "op-reserved", coderTemplate); err != nil || out.Operation.State != "cancelled" {
		t.Fatalf("%+v %v", out.Operation, err)
	}

	f.create = coderconnect.CreateResult{Outcome: coderconnect.Refused, Code: coderconnect.Quota, Reason: "quota spent"}
	if _, err := h.coderCreate(id, "op-refused", coderTemplate); reason(err) != "quota" {
		t.Fatalf("refused: %v", err)
	}
	f.silent = true
	_, _ = h.coderCreate(id, "op-unknown", coderTemplate)
	f.lookup = coderconnect.CreateResult{Outcome: coderconnect.Missing}
	gone := h.must(MethodProvidersCancelCreate, map[string]any{"operation": "op-unknown", "abandon": true}).(wire.CoderOperation)
	if gone.State != "abandoned" {
		t.Fatalf("%+v", gone)
	}
	if creates, _ := f.counts(); creates != 2 {
		t.Fatalf("%d creates", creates)
	}
}

// At most 20 open operations a person; resolved ones past 100 go, the oldest first.
func TestCoderOperationBounds(t *testing.T) {
	h := newHarness(t)
	id, _ := addGuidedCoder(t, h)
	r, _ := h.providers.record(id)
	reserve := func(n int) error {
		_, err := h.providers.reserveCoderOp(&ProviderCreate{Coder: &wire.CoderChoice{Choice: "template", TemplateId: new("t1")}},
			&r, "", fmt.Sprintf("op-bound-%04d", n))
		return err
	}
	for i := range coderOpsOpenMost {
		must(t, reserve(i))
	}
	if err := reserve(coderOpsOpenMost); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Fatalf("21st open: %v", err)
	}
	ctx := context.Background()
	ops, err := h.providers.coderOps(ctx, "")
	must(t, err)
	for _, op := range ops {
		op.touch(opCancelled)
		must(t, h.providers.writeCoderOp(ctx, op))
	}
	for i := coderOpsOpenMost; i < coderOpsMost+10; i++ {
		must(t, reserve(i))
		ops, _ := h.providers.coderOps(ctx, "")
		for _, op := range ops {
			if op.State == opReserved {
				op.touch(opCancelled)
				must(t, h.providers.writeCoderOp(ctx, op))
			}
		}
	}
	ops, err = h.providers.coderOps(ctx, "")
	must(t, err)
	if len(ops) > coderOpsMost {
		t.Fatalf("%d kept", len(ops))
	}
}
