package providers

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// awsFake answers providers/aws as a carrier would, and records each ask.
type awsFake struct {
	mu      sync.Mutex
	asked   []wire.ProviderAWSCarry
	account string
	fail    string
	// during runs while a check is on the carrier.
	during func()
}

func (f *awsFake) asks(op string) []wire.ProviderAWSCarry {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []wire.ProviderAWSCarry
	for _, a := range f.asked {
		if string(a.Op) == op {
			out = append(out, a)
		}
	}
	return out
}

func fakeAWSCarrier(t *testing.T, h *harness) *awsFake {
	t.Helper()
	f := &awsFake{account: "123456789012"}
	h.carry()
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method != wire.CallProvidersAws.Name {
			return rawOf(wire.ProviderCarried{})
		}
		var ask wire.ProviderAWSCarry
		must(t, json.Unmarshal(params, &ask))
		f.mu.Lock()
		f.asked = append(f.asked, ask)
		account, fail, during := f.account, f.fail, f.during
		f.mu.Unlock()
		switch ask.Op {
		case "start":
			mode := wire.ProviderAWSSourceMode(awsconnect.SourceIAMUser)
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{SourceMode: &mode,
				ExternalId: new("ext-" + ask.Attempt)})})
		case "check":
			if during != nil {
				during()
			}
			if ask.SourceKey != nil && ask.RoleArn == nil {
				return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{
					SourcePrincipal: new("arn:aws:iam::" + account + ":user/agent-loops")})})
			}
			if fail != "" {
				return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{Passed: new(false), Reason: &fail,
					Problem: new("AWS refused it."), Checks: []wire.ProviderAWSCheck{{Name: "assume_role", State: "failed"}}})})
			}
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{Passed: new(true), Account: &account,
				RoleArn: ask.RoleArn, SourcePrincipal: new("arn:aws:iam::" + account + ":user/agent-loops"),
				Capabilities: []string{"list", "start", "stop"}})})
		case "keep":
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{SecretNames: []string{awsconnect.ConnectionSecret}})})
		case "cancel":
			return rawOf(wire.ProviderCarried{Result: rawOf(wire.ProviderAWSCarried{})})
		}
		return rawOf(wire.ProviderCarried{Error: new("no such step")})
	}
	return f
}

const roleARN = "arn:aws:iam::123456789012:role/AgentLoopsEC2-us-east-1"

func (h *harness) awsStart(params map[string]any) wire.ProviderAWSAttempt {
	h.t.Helper()
	return h.must(MethodProvidersAWSConnectStart, params).(wire.ProviderAWSAttempt)
}

func (h *harness) awsCheck(a *wire.ProviderAWSAttempt, params map[string]any) (wire.ProviderAWSAttempt, error) {
	if params == nil {
		params = map[string]any{}
	}
	params["attempt"], params["expectedRevision"] = a.Attempt, a.Revision
	out, err := h.call(MethodProvidersAWSConnectCheck, params)
	if err != nil {
		return wire.ProviderAWSAttempt{}, err
	}
	return out.(wire.ProviderAWSAttempt), nil
}

// An IAM-user carrier: the start reserves an attempt with instructions and no AWS call; the
// key goes to the carrier only and gives the trust policy's principal; the role ARN's check
// commits one provider with the connection, which keeps no key (#9950).
func TestAWSConnectWithAnIAMUser(t *testing.T) {
	awsIAMUserConnect(t)
}

func awsIAMUserConnect(t *testing.T) wire.ProviderAWSAttempt {
	t.Helper()
	h := newHarness(t)
	fake := fakeAWSCarrier(t, h)
	a := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1"})
	if a.State != "awaiting_admin" || string(a.Machine) != carrier || a.TagKey != "agents" || a.ExternalId != "ext-"+a.Attempt ||
		a.SourceMode != awsconnect.SourceIAMUser || a.Instructions.TrustPolicy != nil ||
		a.Instructions.ConsoleUrl != awsconnect.ConsoleURL || !strings.Contains(a.Instructions.PermissionsPolicy, "ec2:DescribeInstances") {
		t.Fatalf("%+v", a)
	}
	if strings.Contains(a.Instructions.ConsoleUrl, "?") || strings.Contains(a.Instructions.ConsoleUrl, a.Attempt) {
		t.Fatalf("state in the Console link: %s", a.Instructions.ConsoleUrl)
	}
	// The same person and scope get the same attempt back.
	if again := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1"}); again.Attempt != a.Attempt ||
		len(fake.asks("start")) != 1 {
		t.Fatalf("%+v", again)
	}
	// The key: relayed to the carrier, which gives the user's ARN for the trust policy.
	a, err := h.awsCheck(&a, map[string]any{"sourceKey": map[string]any{"accessKeyId": "AKIAEXAMPLEKEY12345",
		"secretAccessKey": "the-secret-access-key"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.State != "awaiting_admin" || deref(a.SourcePrincipal) != "arn:aws:iam::123456789012:user/agent-loops" ||
		!deref(a.SourceKeyGiven) || a.Instructions.TrustPolicy == nil || !strings.Contains(*a.Instructions.TrustPolicy, a.ExternalId) {
		t.Fatalf("%+v", a)
	}
	a, err = h.awsCheck(&a, map[string]any{"roleArn": roleARN})
	if err != nil {
		t.Fatal(err)
	}
	if a.State != "validated" || a.Provider == nil || a.Provider.Aws == nil {
		t.Fatalf("%+v", a)
	}
	s := a.Provider
	if s.Aws.Account != "123456789012" || s.Aws.RoleArn != roleARN || s.Aws.Generation != 1 || s.Aws.State != "connected" ||
		deref(s.Preset) != "aws-ec2-api" || !s.Secrets[awsconnect.ConnectionSecret] || s.Secrets["AWS_ACCESS_KEY_ID"] {
		t.Fatalf("%+v %+v", s, s.Aws)
	}
	keep := fake.asks("keep")
	if len(keep) != 1 || deref(keep[0].Generation) != 1 || string(deref(keep[0].Provider)) != string(s.ID) {
		t.Fatalf("%+v", keep)
	}
	// The key went only to the carrier's providers/aws, and nothing kept here has it.
	for _, d := range h.router.asks() {
		if strings.Contains(string(d.params), "the-secret-access-key") && d.method != wire.CallProvidersAws.Name {
			t.Fatalf("the key went on in %s", d.method)
		}
	}
	keys, _ := h.store.List(context.Background(), "")
	for _, k := range keys {
		o, _ := h.store.Get(context.Background(), k.Key)
		if o != nil && strings.Contains(string(o.Data), "the-secret-access-key") {
			t.Fatalf("%s keeps the key", k.Key)
		}
	}
	return a
}

// A start of a connected scope connects the provider again, as its next generation; its
// carrier offline is the connection's state (#9950).
func TestAWSConnectAgain(t *testing.T) {
	h := newHarness(t)
	fakeAWSCarrier(t, h)
	a := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1"})
	a, err := h.awsCheck(&a, map[string]any{"roleArn": roleARN})
	if err != nil || a.Provider == nil {
		t.Fatalf("%v %+v", err, a)
	}
	s := a.Provider
	b := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1"})
	if b.Attempt == a.Attempt {
		t.Fatal("a validated attempt was given again")
	}
	b, err = h.awsCheck(&b, map[string]any{"roleArn": roleARN})
	if err != nil || b.Provider == nil || b.Provider.ID != s.ID || b.Provider.Aws.Generation != 2 || len(h.providers.Summaries()) != 1 {
		t.Fatalf("%v %+v", err, b.Provider)
	}
	// The carrier offline is the connection's state.
	h.router.setOnline(carrier, false)
	for _, sum := range h.providers.Summaries() {
		if sum.Aws == nil || sum.Aws.State != "carrier_offline" {
			t.Fatalf("%+v", sum.Aws)
		}
	}
}

// A failed check keeps the attempt for Check Again, with the reason; a stale revision is
// refused; a cancel fences it, and the carrier drops what it staged (#9950).
func TestAWSConnectFailsCancelsAndFences(t *testing.T) {
	h := newHarness(t)
	fake := fakeAWSCarrier(t, h)
	fake.fail = awsconnect.TrustDenied
	a := h.awsStart(map[string]any{"account": "123456789012", "region": "eu-west-1", "tagKey": "team", "tagValue": "ops"})
	first := a
	a, err := h.awsCheck(&a, map[string]any{"roleArn": "arn:aws:iam::123456789012:role/r"})
	if err != nil || a.State != "awaiting_admin" || deref(a.Reason) != "trust_denied" || len(a.Checks) != 1 || deref(a.RoleArn) == "" {
		t.Fatalf("%v %+v", err, a)
	}
	if _, err := h.awsCheck(&first, nil); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a stale revision: %v", err)
	}
	// Check Again uses the role ARN it has.
	fake.fail = ""
	fake.during = func() {
		// A cancel while the carrier checks: the result is dropped.
		fake.during = nil
		if _, err := h.call(MethodProvidersAWSConnectCancel, map[string]any{"attempt": a.Attempt,
			"expectedRevision": a.Revision + 1}); err != nil {
			t.Errorf("cancel: %v", err)
		}
	}
	if _, err := h.awsCheck(&a, nil); reason(err) != "cancelled" {
		t.Fatalf("%v", err)
	}
	if len(h.providers.Summaries()) != 0 || len(fake.asks("keep")) != 0 {
		t.Fatal("a cancelled attempt was committed")
	}
	waitFor(t, func() bool { return len(fake.asks("cancel")) > 0 })
	got, _ := h.providers.readAWSAttempt(context.Background(), h.caller.Person, a.Attempt)
	if got == nil || got.State != awsCancelled {
		t.Fatalf("%+v", got)
	}
}

// A manual aws-ec2-api provider with the same region and tag is converted in place: its ID
// stays, its keys go, and it is the guided provider of the scope (#9950).
func TestAWSConnectConvertsAManualProvider(t *testing.T) {
	h := newHarness(t)
	fake := fakeAWSCarrier(t, h)
	manual := h.must(MethodProvidersAdd, map[string]any{"name": "EC2", "kind": "commands",
		"commands": map[string]any{"preset": "aws-ec2-api", "region": "us-west-2", "tag": "agents"},
		"secrets":  map[string]string{"AWS_ACCESS_KEY_ID": "AKIAOLD", "AWS_SECRET_ACCESS_KEY": "old"}}).(ProviderSummary)
	if _, err := h.call(MethodProvidersAWSConnectStart, map[string]any{"account": "123456789012", "region": "us-east-1",
		"id": string(manual.ID)}); err == nil {
		t.Fatal("another region converted it")
	}
	a := h.awsStart(map[string]any{"account": "123456789012", "region": "us-west-2", "id": string(manual.ID)})
	if string(deref(a.Converts)) != string(manual.ID) {
		t.Fatalf("%+v", a)
	}
	a, err := h.awsCheck(&a, map[string]any{"roleArn": "arn:aws:iam::123456789012:role/AgentLoopsEC2-us-west-2"})
	if err != nil || a.Provider == nil || a.Provider.ID != manual.ID || a.Provider.Aws == nil {
		t.Fatalf("%v %+v", err, a)
	}
	if a.Provider.Secrets["AWS_ACCESS_KEY_ID"] || a.Provider.Secrets["AWS_SECRET_ACCESS_KEY"] || !a.Provider.Secrets[awsconnect.ConnectionSecret] {
		t.Fatalf("%+v", a.Provider.Secrets)
	}
	// Another account for the scope is a session in the wrong account: refused, not kept.
	fake.account = "210987654321"
	b := h.awsStart(map[string]any{"account": "123456789012", "region": "us-west-2"})
	b, err = h.awsCheck(&b, map[string]any{"roleArn": "arn:aws:iam::123456789012:role/AgentLoopsEC2-us-west-2"})
	if err != nil || b.State != "awaiting_admin" || deref(b.Reason) != awsconnect.AccountMismatch {
		t.Fatalf("%v %+v", err, b)
	}
}

// At most 20 pending attempts a person; one past 30 minutes is expired and fenced (#9950).
func TestAWSConnectBounds(t *testing.T) {
	h := newHarness(t)
	fake := fakeAWSCarrier(t, h)
	var first wire.ProviderAWSAttempt
	for i := range awsPendingMost {
		a := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1", "tagKey": "t" + string(rune('a'+i))})
		if i == 0 {
			first = a
		}
	}
	if _, err := h.call(MethodProvidersAWSConnectStart, map[string]any{"account": "123456789012", "region": "us-east-1",
		"tagKey": "one-more"}); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Fatalf("%v", err)
	}
	// The first one's 30 minutes are over.
	_, err := h.providers.changeAWSAttempt(h.caller.Person, first.Attempt, func(b *awsAttempt) error {
		b.ExpiresAt = time.Now().Add(-time.Minute)
		return nil
	})
	must(t, err)
	if _, err := h.call(MethodProvidersAWSConnectCheck, map[string]any{"attempt": first.Attempt,
		"expectedRevision": first.Revision + 1, "roleArn": roleARN}); reason(err) != "expired" {
		t.Fatalf("%v", err)
	}
	waitFor(t, func() bool { return len(fake.asks("cancel")) > 0 })
	h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1", "tagKey": "one-more"})
	if _, err := h.call(MethodProvidersAWSConnectStart, map[string]any{"account": "12345", "region": "us-east-1"}); err == nil {
		t.Fatal("a short account was taken")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("it did not happen")
}
