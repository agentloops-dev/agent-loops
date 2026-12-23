package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// ec2Carrier answers a guided AWS provider's providers/carry calls (#9951) as a carrier
// would, from instances in memory, and records each call.
type ec2Carrier struct {
	mu        sync.Mutex
	instances []awsconnect.Instance
	untagged  map[string]bool
	calls     []string
	pageCode  string
	power     awsconnect.PowerResult
	// statusWait, when set, is waited on by each aws_status, so two links meet there.
	statusWait chan struct{}
}

func (e *ec2Carrier) asked(call string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, c := range e.calls {
		if strings.HasPrefix(c, call) {
			out = append(out, c)
		}
	}
	return out
}

func (e *ec2Carrier) answer(ask *wire.ProviderCarry) wire.ProviderCarried {
	e.mu.Lock()
	e.calls = append(e.calls, ask.Call+" "+string(ask.Options))
	wait := e.statusWait
	e.mu.Unlock()
	switch ask.Call {
	case "aws_instances":
		var page awsconnect.PageAsk
		_ = json.Unmarshal(ask.Options, &page)
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.pageCode != "" {
			return wire.ProviderCarried{Result: rawOf(awsconnect.Page{Instances: []awsconnect.Instance{}, Generation: 1, Code: e.pageCode,
				Problem: "AWS throttled ec2:DescribeInstances (RequestLimitExceeded)."})}
		}
		from := 0
		_, _ = fmt.Sscan(page.Token, &from)
		rest := e.instances[min(from, len(e.instances)):]
		out := awsconnect.Page{Generation: 1, Instances: rest[:min(page.Limit, len(rest))]}
		if len(rest) > page.Limit {
			out.Next = strconv.Itoa(from + page.Limit)
		}
		return wire.ProviderCarried{Result: rawOf(out)}
	case "aws_status":
		if wait != nil {
			<-wait
		}
		var status awsconnect.StatusAsk
		_ = json.Unmarshal(ask.Options, &status)
		e.mu.Lock()
		defer e.mu.Unlock()
		out := awsconnect.Status{Instances: []awsconnect.Instance{}, Generation: 1}
		for _, id := range status.IDs {
			i := slices.IndexFunc(e.instances, func(in awsconnect.Instance) bool { return in.ID == id })
			switch {
			case i < 0:
				out.Missing = append(out.Missing, id)
			case e.untagged[id]:
				out.Untagged = append(out.Untagged, id)
			default:
				out.Instances = append(out.Instances, e.instances[i])
			}
		}
		return wire.ProviderCarried{Result: rawOf(out)}
	case "aws_power":
		e.mu.Lock()
		defer e.mu.Unlock()
		return wire.ProviderCarried{Result: rawOf(e.power)}
	}
	return wire.ProviderCarried{Error: new("no such call")}
}

func ec2ID(i int) string { return fmt.Sprintf("i-%017x", i+1) }

// awsWithInstances is a harness with a guided AWS provider connected, whose carrier has n
// instances: running ones (even) and stopped ones (odd), with EBS roots.
func awsWithInstances(t *testing.T, n int) (*harness, string, *ec2Carrier) {
	t.Helper()
	h := newHarness(t)
	fakeAWSCarrier(t, h)
	a := h.awsStart(map[string]any{"account": "123456789012", "region": "us-east-1"})
	a, err := h.awsCheck(&a, map[string]any{"roleArn": roleARN})
	if err != nil || a.Provider == nil {
		t.Fatalf("%v %+v", err, a)
	}
	e := &ec2Carrier{untagged: map[string]bool{}, power: awsconnect.PowerResult{Outcome: awsconnect.OutcomeDone, Sent: true}}
	for i := range n {
		state := "stopped"
		if i%2 == 0 {
			state = "running"
		}
		e.instances = append(e.instances, awsconnect.Instance{ID: ec2ID(i), Name: fmt.Sprintf("box-%d", i), State: state,
			RootDevice: "ebs", PublicIP: "203.0.113.9", PrivateDNS: fmt.Sprintf("ip-10-0-0-%d.ec2.internal", i)})
	}
	h.router.mu.Lock()
	before := h.router.asking
	h.router.asking = func(host, method string, params json.RawMessage) json.RawMessage {
		if method == wire.CallProvidersCarry.Name {
			var ask wire.ProviderCarry
			must(t, json.Unmarshal(params, &ask))
			if strings.HasPrefix(ask.Call, "aws_") {
				return rawOf(e.answer(&ask))
			}
		}
		return before(host, method, params)
	}
	h.router.mu.Unlock()
	return h, string(a.Provider.ID), e
}

func (h *harness) awsPage(provider string, params map[string]any) (wire.ProviderAWSInstances, error) {
	if params == nil {
		params = map[string]any{}
	}
	params["id"] = provider
	out, err := h.call(MethodProvidersAWSInstances, params)
	if err != nil {
		return wire.ProviderAWSInstances{}, err
	}
	return out.(wire.ProviderAWSInstances), nil
}

// Pages of 50 at most, one carrier read each, shared while fresh, with a cursor bound to the
// person and the provider; each row says what Set Up can do with it (#9951).
func TestAWSInstancePages(t *testing.T) {
	h, provider, e := awsWithInstances(t, 62)
	e.instances[2].State = "stopping"
	e.instances[4].RootDevice = "instance-store"
	h.enroll("host-box6", "box-6")
	page, err := h.awsPage(provider, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Instances) != 50 || page.NextCursor == nil || page.Generation != 1 || page.Reason != nil {
		t.Fatalf("%d %+v", len(page.Instances), page)
	}
	eligibility := map[string]string{}
	for _, in := range page.Instances {
		eligibility[in.InstanceId] = in.Eligibility
	}
	if eligibility[ec2ID(0)] != "eligible" || eligibility[ec2ID(1)] != "eligible" || eligibility[ec2ID(2)] != "transitional" ||
		eligibility[ec2ID(4)] != "instance_store" || eligibility[ec2ID(6)] != "enrolled" {
		t.Fatalf("%v", eligibility)
	}
	if enrolled := page.Instances[6]; deref(enrolled.MachineName) != "box-6" || string(deref(enrolled.Machine)) != "host-box6" {
		t.Fatalf("%+v", enrolled)
	}
	// The same page again at once is the same read.
	if _, err := h.awsPage(provider, nil); err != nil || len(e.asked("aws_instances")) != 1 {
		t.Fatalf("%v %v", err, e.asked("aws_instances"))
	}
	next, err := h.awsPage(provider, map[string]any{"cursor": *page.NextCursor, "limit": 50})
	if err != nil || len(next.Instances) != 12 || next.NextCursor != nil {
		t.Fatalf("%v %+v", err, next)
	}
	// A cursor that is not this person's, or not one at all, is refused.
	h.caller.Person = "someone-else"
	if _, err := h.awsPage(provider, map[string]any{"cursor": *page.NextCursor}); err == nil {
		t.Fatal("another person's cursor was taken")
	}
	h.caller.Person = ""
	if _, err := h.awsPage(provider, map[string]any{"cursor": "bm90LWEtY3Vyc29y"}); err == nil {
		t.Fatal("a made-up cursor was taken")
	}
	// A small limit is at least 5.
	small, err := h.awsPage(provider, map[string]any{"limit": 2})
	if err != nil || len(small.Instances) != 5 {
		t.Fatalf("%v %d", err, len(small.Instances))
	}
}

// Past 500 instances the pages stop and say so; a throttled read says when to try again and
// is not asked again meanwhile; an offline carrier is not asked (#9951).
func TestAWSInstancePageLimits(t *testing.T) {
	h, provider, e := awsWithInstances(t, 520)
	cursor := ""
	var page wire.ProviderAWSInstances
	for range 10 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var err error
		if page, err = h.awsPage(provider, params); err != nil {
			t.Fatal(err)
		}
		cursor = deref(page.NextCursor)
	}
	if !deref(page.Limited) || page.NextCursor != nil {
		t.Fatalf("%+v", page)
	}
	e.mu.Lock()
	e.pageCode = awsconnect.Throttled
	e.mu.Unlock()
	throttled, err := h.awsPage(provider, map[string]any{"limit": 7})
	if err != nil || deref(throttled.Reason) != "throttled" || deref(throttled.RetryAfterSeconds) != 30 || len(throttled.Instances) != 0 {
		t.Fatalf("%v %+v", err, throttled)
	}
	asked := len(e.asked("aws_instances"))
	if again, _ := h.awsPage(provider, map[string]any{"limit": 7}); deref(again.Reason) != "throttled" ||
		len(e.asked("aws_instances")) != asked {
		t.Fatal("a throttled page was read again at once")
	}
	h.router.setOnline(carrier, false)
	offline, err := h.awsPage(provider, map[string]any{"limit": 8})
	if err != nil || deref(offline.Reason) != "carrier_offline" || len(e.asked("aws_instances")) != asked {
		t.Fatalf("%v %+v", err, offline)
	}
	// providers/options gives the region catalogue, with and without a provider.
	options := h.must(MethodProvidersOptions, map[string]any{"preset": "aws-ec2-api"}).(ProviderOptions)
	if options.Aws == nil || len(options.Aws.Regions) < 30 || !slices.Contains(options.Aws.Regions, "us-east-1") {
		t.Fatalf("%+v", options)
	}
	options = h.must(MethodProvidersOptions, map[string]any{"id": provider}).(ProviderOptions)
	if options.Aws == nil || deref(options.Aws.Region) != "us-east-1" || deref(options.Aws.TagKey) != "agents" {
		t.Fatalf("%+v", options.Aws)
	}
}

func awsLinkOf(h *harness, provider, host, instance string) error {
	_, err := h.call(MethodHostsLink, MachineLink{Host: wire.MachineRef(host), Provider: wire.ProviderID(provider), Workspace: instance})
	return err
}

// One instance is one machine: a link reads the instance again and reserves it with a
// conditional write; a second submit is the same link; another machine is refused until an
// unlink; a lost tag is refused and reserves nothing (#9951).
func TestAWSLinkReservesTheInstance(t *testing.T) {
	h, provider, e := awsWithInstances(t, 4)
	if err := awsLinkOf(h, provider, devbox, ec2ID(0)); err != nil {
		t.Fatal(err)
	}
	if got := e.asked("aws_status"); len(got) < 1 || !strings.Contains(got[0], ec2ID(0)) {
		t.Fatalf("%v", got)
	}
	keys, _ := h.store.List(context.Background(), AWSLinksPrefix)
	if len(keys) != 1 {
		t.Fatalf("%v", keys)
	}
	// The link's own refresh reads it once more, in the background.
	eventually(t, func() bool { return len(e.asked("aws_status")) == 2 })
	if err := awsLinkOf(h, provider, devbox, ec2ID(0)); err != nil || len(e.asked("aws_status")) != 2 {
		t.Fatalf("a second submit: %v %v", err, e.asked("aws_status"))
	}
	if err := awsLinkOf(h, provider, other, ec2ID(0)); err == nil || !strings.Contains(err.Error(), "devbox") {
		t.Fatalf("a second machine linked it: %v", err)
	}
	h.must(MethodHostsUnlink, map[string]any{"host": devbox})
	if keys, _ := h.store.List(context.Background(), AWSLinksPrefix); len(keys) != 0 {
		t.Fatalf("the reservation stayed: %v", keys)
	}
	if err := awsLinkOf(h, provider, other, ec2ID(0)); err != nil {
		t.Fatal(err)
	}
	// Its tag removed, it is gone, or it is stopping: refused, nothing reserved.
	e.mu.Lock()
	e.untagged[ec2ID(1)] = true
	e.instances[2].State = "stopping"
	e.mu.Unlock()
	for id, words := range map[string]string{ec2ID(1): "tag", "i-0000000000000ffff": "does not show", ec2ID(2): "stopping"} {
		if err := awsLinkOf(h, provider, devbox, id); err == nil || !strings.Contains(err.Error(), words) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if keys, _ := h.store.List(context.Background(), AWSLinksPrefix); len(keys) != 1 {
		t.Fatalf("%v", keys)
	}
	if err := awsLinkOf(h, provider, devbox, "not-an-instance"); err == nil {
		t.Fatal("a made-up ID was linked")
	}
}

// Two machines link one instance at once: the conditional write lets one (#9951).
func TestAWSLinkAtOnceLinksOne(t *testing.T) {
	h, provider, e := awsWithInstances(t, 2)
	wait := make(chan struct{})
	e.mu.Lock()
	e.statusWait = wait
	e.mu.Unlock()
	errs := make(chan error, 2)
	for _, host := range []string{devbox, other} {
		go func() { errs <- awsLinkOf(h, provider, host, ec2ID(1)) }()
	}
	// Both have reserved, or been refused, before the carrier answers either.
	eventually(t, func() bool { return len(e.asked("aws_status")) >= 1 })
	close(wait)
	failed := 0
	for range 2 {
		if <-errs != nil {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("%d of 2 failed", failed)
	}
	linked := 0
	for _, host := range []string{devbox, other} {
		if l := LinkOf(h.records.Host(host)); l != nil && l.Workspace == ec2ID(1) {
			linked++
		}
	}
	if linked != 1 {
		t.Fatalf("%d machines link it", linked)
	}
}

// providers/refresh reads the linked instances by their IDs and none else; one without its
// tag stays, lost, with its link, and Start and Stop are off for it (#9951).
func TestAWSRefreshReadsTheLinkedInstances(t *testing.T) {
	h, provider, e := awsWithInstances(t, 4)
	h.providers.Refresh(provider)
	if len(e.asked("aws_status")) != 0 {
		t.Fatal("a provider that links nothing asked AWS")
	}
	must(t, awsLinkOf(h, provider, devbox, ec2ID(0)))
	must(t, awsLinkOf(h, provider, other, ec2ID(1)))
	h.providers.Refresh(provider)
	// Each link starts its own refresh in the background, which can read after this one and
	// see one link only, so look for the read of both in any place, not the last (#10184).
	asked := e.asked("aws_status")
	if !slices.ContainsFunc(asked, func(a string) bool {
		return strings.Contains(a, ec2ID(0)) && strings.Contains(a, ec2ID(1))
	}) {
		t.Fatalf("no read of both linked instances: %v", asked)
	}
	for _, a := range asked {
		if strings.Contains(a, ec2ID(2)) || strings.Contains(a, ec2ID(3)) {
			t.Fatalf("an unlinked instance was read: %v", asked)
		}
	}
	w := h.providers.workspace(LinkOf(h.records.Host(devbox)))
	if w == nil || w.State != "running" || deref(w.SSH) != "ec2-user@203.0.113.9" || w.Lost != nil {
		t.Fatalf("%+v", w)
	}
	e.mu.Lock()
	e.untagged[ec2ID(1)] = true
	e.mu.Unlock()
	h.providers.Refresh(provider)
	w = h.providers.workspace(LinkOf(h.records.Host(other)))
	if w == nil || deref(w.Lost) != "tag_removed" || w.Name != "box-1" {
		t.Fatalf("%+v", w)
	}
	if l := LinkOf(h.records.Host(other)); l == nil || l.Workspace != ec2ID(1) {
		t.Fatal("a lost instance's link was deleted")
	}
	if _, err := h.call(MethodHostsStart, map[string]any{"host": other}); err == nil || !strings.Contains(err.Error(), "refresh") {
		t.Fatalf("a lost instance was started: %v", err)
	}
	if len(e.asked("aws_power")) != 0 {
		t.Fatal("AWS was asked to start a lost instance")
	}
}

// machines/stop asks the carrier for the one guarded Stop; a refusal or an outcome AWS did not
// say ends it with why (#9951).
func TestAWSStopIsOneGuardedChange(t *testing.T) {
	h, provider, e := awsWithInstances(t, 2)
	must(t, awsLinkOf(h, provider, devbox, ec2ID(0)))
	h.router.setOnline(devbox, true)
	h.must(MethodHostsStop, MachineStop{Host: devbox})
	idle := func() bool {
		h.providers.mu.Lock()
		defer h.providers.mu.Unlock()
		return h.providers.activities[devbox] == nil
	}
	if !eventually(t, idle) {
		t.Fatal("the stop did not end")
	}
	asked := e.asked("aws_power")
	if len(asked) != 1 || !strings.Contains(asked[0], `"action":"stop"`) || !strings.Contains(asked[0], ec2ID(0)) {
		t.Fatalf("%v", asked)
	}
	for _, result := range []awsconnect.PowerResult{
		{Outcome: awsconnect.OutcomeRefused, Code: awsconnect.NeedsPermission, Reason: "AWS refused ec2:StopInstances on it."},
		{Outcome: awsconnect.OutcomeUnknown, Code: awsconnect.Unreachable, Sent: true, Reason: "AWS did not answer the stop."},
	} {
		e.mu.Lock()
		e.power = result
		e.mu.Unlock()
		h.router.setOnline(devbox, true)
		h.must(MethodHostsStop, MachineStop{Host: devbox})
		if !eventually(t, func() bool {
			h.providers.mu.Lock()
			defer h.providers.mu.Unlock()
			return strings.Contains(h.providers.problems[devbox], result.Reason)
		}) {
			t.Fatalf("%s: %q", result.Outcome, h.providers.problems[devbox])
		}
	}
}
