package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Start a machine by using it (#691 US3): a prompt or an agent start for a stopped host
// is kept, starts it, and goes once the host connects. Ports KeptRequestsTests.swift; the
// router's part (a client's line, a host's uplink) is the fake router's.

// keptHost is KeptHost: a host's end that answers each request, a start with a new agent's
// id, and remembers what it was sent.
type keptHost struct {
	mu     sync.Mutex
	heard  []delivered
	made   string
	refuse string
}

func (h *keptHost) answer(host, method string, params json.RawMessage) *Reply {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.heard = append(h.heard, delivered{host: host, method: method, params: params})
	switch {
	case method == MethodAgentsStart:
		return &Reply{Result: rawOf(h.made)}
	case h.refuse != "":
		return &Reply{Error: &Failure{Code: -32004, Message: h.refuse}}
	}
	return &Reply{Result: json.RawMessage(`{}`)}
}

func (h *keptHost) requests() []delivered {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]delivered{}, h.heard...)
}

func (h *harness) keeper() *Kept { return NewKeptFor(h.providers, nil) }

// connectHost is the host's uplink coming up: the router answers for it, and tells the
// keeper, as ControlRouter.attachHost does.
func (h *harness) connectHost(kept *Kept) *keptHost {
	host := &keptHost{made: records.NewUUID()}
	h.router.mu.Lock()
	h.router.answer = host.answer
	h.router.mu.Unlock()
	h.router.setOnline(devbox, true)
	go kept.Attached(devbox)
	return host
}

func promptParams(text string) json.RawMessage {
	return rawOf(map[string]string{"agentID": records.NewUUID(), "text": text})
}

func keptSummary(t *testing.T, f *Failure) KeptRequest {
	t.Helper()
	if f == nil || f.Code != CodeKept {
		t.Fatalf("not kept: %v", f)
	}
	var s KeptRequest
	if err := json.Unmarshal(f.Data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAPromptForAStoppedHostIsKeptStartsItAndGoesOnceItConnects(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	f := kept.Keep(devbox, MethodAgentsPrompt, promptParams("run the migration again"), h.caller, nil)
	if f == nil || f.Message != "devbox is starting. This is sent when it connects." {
		t.Fatalf("%v", f)
	}
	if keptSummary(t, f).Text != "run the migration again" {
		t.Error("text")
	}
	h.waitFor("starting", devbox, 5, nil)
	// The row says starting before the call reaches the provider, as in Swift.
	eventually(t, func() bool { starts, _ := h.provider.count(); return starts == 1 })
	if starts, _ := h.provider.count(); starts != 1 || len(kept.All()) != 1 {
		t.Errorf("starts %d, kept %d", starts, len(kept.All()))
	}
	host := h.connectHost(kept)
	eventually(t, func() bool { return len(kept.All()) == 0 })
	requests := host.requests()
	if len(requests) != 1 || requests[0].method != MethodAgentsPrompt {
		t.Fatalf("%+v", requests)
	}
	// An id the host dedupes by, as the client sent none.
	var params map[string]any
	must(t, json.Unmarshal(requests[0].params, &params))
	if !isUUID(strOr(params["sendID"])) {
		t.Errorf("%v", params)
	}
	if !eventually(t, func() bool { return h.router.heard(NoticeKeptDelivered) }) {
		t.Error("not said delivered")
	}
	// Sent as the client that asked.
	if d := h.router.deliveries()[0]; d.client != strings.ToUpper(h.caller.Client) || d.kind != "mac" { //nolint:gocritic // the client must be upper case, not any case
		t.Errorf("%+v", d)
	}
}

func TestAKeptStartSaysWhichAgentItMade(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	start := map[string]any{"runtimeID": "claude", "cwd": "file:///home/alex/app", "prompt": "fix the login", "draftID": records.NewUUID()}
	s := keptSummary(t, kept.Keep(devbox, MethodAgentsStart, rawOf(start), h.caller, nil))
	if s.Kind != "start" || deref(s.Folder) != "file:///home/alex/app" || deref(s.RuntimeID) != "claude" || s.Text != "fix the login" {
		t.Errorf("%+v", s)
	}
	host := h.connectHost(kept)
	if !eventually(t, func() bool { return h.router.heard(host.made) }) {
		t.Error("the agent it made was not said")
	}
	var sent map[string]any
	must(t, json.Unmarshal(host.requests()[0].params, &sent))
	if !isUUID(strOr(sent["requestID"])) {
		t.Error("no requestID")
	}
	// The draft was a runtime on the host before it stopped; there is none now.
	if _, ok := sent["draftID"]; ok {
		t.Error("draftID sent")
	}
}

func TestWhatIsKeptOutlivesARestartOfTheControlPlane(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("one"), h.caller, nil))
	time.Sleep(2 * time.Millisecond)
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("two"), h.caller, nil))
	again := h.keeper()
	texts := make([]string, 0, len(again.All()))
	for _, k := range again.All() {
		texts = append(texts, k.Text)
	}
	if !reflect.DeepEqual(texts, []string{"one", "two"}) {
		t.Fatalf("%v", texts)
	}
	host := h.connectHost(again)
	eventually(t, func() bool { return len(host.requests()) == 2 })
	sent := make([]string, 0, len(host.requests()))
	for _, r := range host.requests() {
		var p map[string]any
		must(t, json.Unmarshal(r.params, &p))
		sent = append(sent, strOr(p["text"]))
	}
	if !reflect.DeepEqual(sent, []string{"one", "two"}) {
		t.Errorf("%v", sent)
	}
}

func TestADroppedPromptIsNotSentAndTheStartGoesOn(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	s := keptSummary(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("never"), h.caller, nil))
	h.must(MethodHostsDropKept, KeptRequestID{Host: devbox, ID: s.ID})
	if len(kept.All()) != 0 || h.row(devbox).State != "starting" {
		t.Errorf("%v %+v", kept.All(), h.row(devbox))
	}
	host := h.connectHost(kept)
	time.Sleep(200 * time.Millisecond)
	if len(host.requests()) != 0 {
		t.Error("sent")
	}
}

func TestTwentyArePlentyForOneHost(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	for range KeptLimit {
		if f := kept.Keep(devbox, MethodAgentsPrompt, promptParams("n"), h.caller, nil); f == nil || f.Code != CodeKept {
			t.Fatalf("%v", f)
		}
	}
	f := kept.Keep(devbox, MethodAgentsPrompt, promptParams("more"), h.caller, nil)
	if f == nil || f.Code != CodeHostOffline || f.Message != "devbox is starting; too many prompts are waiting." {
		t.Errorf("%v", f)
	}
}

func TestAReadIsNeverKept(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	if f := kept.Keep(devbox, "agents/transcript", rawOf(map[string]string{"agentID": records.NewUUID()}), h.caller, nil); f != nil {
		t.Errorf("%v", f)
	}
	// The router answers it with the offline refusal, which says it is stopped (FR-022).
	if OfflineRefusal(h.router.workspace(devbox)).Message != "That machine is stopped. Start it to reach it." {
		t.Error("refusal")
	}
	if starts, _ := h.provider.count(); starts != 0 {
		t.Error("started")
	}
}

func TestWithStartWhenUsedOffAPromptIsRefusedAsToday(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	off := false
	h.must(MethodHostsSetOptions, MachineOptions{Host: devbox, StartWhenUsed: &off})
	kept := h.keeper()
	if f := kept.Keep(devbox, MethodAgentsPrompt, promptParams("hello"), h.caller, nil); f != nil {
		t.Errorf("%v", f)
	}
	if starts, _ := h.provider.count(); starts != 0 {
		t.Error("started")
	}
}

func TestAFailedStartLeavesWhatWasKeptNotSentWithWhyAndTryAgainStartsAgain(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "Error: droplet is locked", 0)
	kept := h.keeper()
	s := keptSummary(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("go"), h.caller, nil))
	eventually(t, func() bool { return deref(kept.All()[0].Failed) != "" })
	if deref(kept.All()[0].Failed) != "Couldn’t start devbox: Error: droplet is locked" {
		t.Errorf("%q", deref(kept.All()[0].Failed))
	}
	h.provider.set("", "", 0)
	h.must(MethodHostsRetryKept, KeptRequestID{Host: devbox, ID: s.ID})
	if deref(kept.All()[0].Failed) != "" {
		t.Error("still failed")
	}
	h.waitFor("starting", devbox, 5, func(r row) bool { return deref(r.Workspace.Phase) == "connecting" })
	if starts, _ := h.provider.count(); starts != 2 {
		t.Errorf("starts %d", starts)
	}
}

// What was not sent goes a week on, with its attachments (#3647); what waits stays.
func TestWhatWasNotSentGoesAWeekOn(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "Error: droplet is locked", 0)
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("go"), h.caller, nil))
	eventually(t, func() bool { return len(kept.All()) == 1 && deref(kept.All()[0].Failed) != "" })
	if n := kept.Expire(time.Now().Add(KeptFailedFor - time.Hour)); n != 0 || len(kept.All()) != 1 {
		t.Fatalf("dropped %d before its week", n)
	}
	if n := kept.Expire(time.Now().Add(KeptFailedFor + time.Hour)); n != 1 || len(kept.All()) != 0 {
		t.Fatalf("dropped %d, kept %v", n, kept.All())
	}
	if keys, _ := h.store.List(context.Background(), KeptPrefix); len(keys) != 0 {
		t.Fatalf("still stored: %v", keys)
	}
}

// A request that waits too long expires: its sender sees why it was not sent, with Try Again,
// for a week, and then it goes (#7406). All of it within the store's 90 days.
func TestAWaitingRequestExpiresShownNotSentThenGoesAtNinetyDays(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("wait"), h.caller, nil))
	keptAgo(t, h, kept, keptExpiresAfter+time.Hour)
	if n := kept.Expire(time.Now()); n != 0 || len(kept.All()) != 1 {
		t.Fatalf("dropped %d; kept %v", n, kept.All())
	}
	if got := deref(kept.All()[0].Failed); got != keptExpired || !strings.Contains(got, "expired") || !strings.Contains(got, "83 days") {
		t.Fatalf("why it was not sent: %q", got)
	}
	if !h.router.heard(NoticeKeptChanged) {
		t.Fatal("the person's kept-request list was not refreshed")
	}
	// The record says so too: a restart shows the same.
	if again := h.keeper(); deref(again.All()[0].Failed) != keptExpired {
		t.Fatalf("not stored: %v", again.All())
	}
	if n := kept.Expire(time.Now().Add(KeptFailedFor - 2*time.Hour)); n != 0 || len(kept.All()) != 1 {
		t.Fatalf("dropped %d before its week", n)
	}
	if n := kept.Expire(time.Now().Add(KeptFailedFor)); n != 1 || len(kept.All()) != 0 {
		t.Fatalf("dropped %d; kept %v", n, kept.All())
	}
	if keys, _ := h.store.List(context.Background(), KeptPrefix+devbox+"/"); len(keys) != 0 {
		t.Fatalf("expired payload remains stored: %v", keys)
	}
}

// Try Again on one that expired keeps it as a new one: it waits again, and the next sweep
// does not expire it at once, nor delete it by the time in its key.
func TestTryAgainOnAnExpiredRequestKeepsItWaiting(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("wait"), h.caller, nil))
	keptAgo(t, h, kept, keptExpiresAfter+time.Hour)
	kept.Expire(time.Now())
	one := kept.All()[0]
	h.must(MethodHostsRetryKept, KeptRequestID{Host: one.Host, ID: one.ID})
	if n := kept.Expire(time.Now().Add(KeptFailedFor + time.Hour)); n != 0 || len(kept.All()) != 1 || deref(kept.All()[0].Failed) == keptExpired {
		t.Fatalf("dropped %d; kept %v", n, kept.All())
	}
	if keys, _ := h.store.List(context.Background(), KeptPrefix+devbox+"/"); len(keys) != 1 {
		t.Fatalf("stored: %v", keys)
	}
}

// An action on one that is not kept any more says it may have expired, and what to do.
func TestAnActionOnARequestThatIsGoneSaysItMayHaveExpired(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.keeper()
	_, err := h.call(MethodHostsRetryKept, KeptRequestID{Host: devbox, ID: "0B7C6F2E-6A57-4D0B-9F4A-3C3E1E2B8D11"})
	if err == nil || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), "send it again") {
		t.Fatalf("%v", err)
	}
}

// keptAgo makes the one request kept for devbox as if it was kept ago.
func keptAgo(t *testing.T, h *harness, kept *Kept, ago time.Duration) {
	t.Helper()
	kept.mu.Lock()
	defer kept.mu.Unlock()
	entry := &kept.kept[devbox][0]
	entry.record.At = records.Stamp{Time: time.Now().Add(-ago)}
	data, err := records.Encode(entry.record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Put(context.Background(), entry.key, data, store.Always); err != nil {
		t.Fatal(err)
	}
}

func TestKeptPayloadByteBounds(t *testing.T) {
	if KeptBytes != KeptLimit*KeptRecordBytes {
		t.Fatalf("kept bytes = %d", KeptBytes)
	}
	if KeptBytes != 800<<20 {
		t.Fatalf("expected 800 MiB, got %d", KeptBytes)
	}
	if KeptRecordBytes != 40<<20 {
		t.Fatalf("record bytes = %d", KeptRecordBytes)
	}
}

// Person-owned failed requests are not evicted when a host reaches KeptLimit.
func TestAHostRefusesAtKeptLimitWithoutEvictingFailedRequests(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	h.provider.set("", "Error: droplet is locked", 0)
	kept := h.keeper()
	allFailed := func() bool {
		for _, k := range kept.All() {
			if deref(k.Failed) == "" {
				return false
			}
		}
		return true
	}
	for i := range KeptLimit {
		mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams(fmt.Sprint("go ", i)), h.caller, nil))
		eventually(t, allFailed)
	}
	f := kept.Keep(devbox, MethodAgentsPrompt, promptParams("one more"), h.caller, nil)
	if f == nil || f.Code != CodeHostOffline {
		t.Fatalf("over-limit request was not refused: %v", f)
	}
	all := kept.All()
	if len(all) != KeptLimit || all[0].Text != "go 0" || all[len(all)-1].Text != fmt.Sprint("go ", KeptLimit-1) {
		t.Fatalf("kept %d: %v", len(all), all)
	}
	if keys, _ := h.store.List(context.Background(), KeptPrefix+devbox+"/"); len(keys) != KeptLimit {
		t.Fatalf("stored %d", len(keys))
	}
}

func TestAPromptTheHostRefusesIsShownNotSentInItsWords(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("go"), h.caller, nil))
	host := &keptHost{refuse: "Its folder has gone."}
	h.router.mu.Lock()
	h.router.answer = host.answer
	h.router.mu.Unlock()
	h.router.setOnline(devbox, true)
	go kept.Attached(devbox)
	eventually(t, func() bool { return deref(kept.All()[0].Failed) != "" })
	if deref(kept.All()[0].Failed) != "Its folder has gone." {
		t.Errorf("%q", deref(kept.All()[0].Failed))
	}
}

func TestARemovedHostTakesWhatWasKeptForIt(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("go"), h.caller, nil))
	kept.Forget(devbox)
	keys, _ := h.store.List(context.Background(), KeptPrefix)
	if len(kept.All()) != 0 || len(keys) != 0 {
		t.Errorf("%v %v", kept.All(), keys)
	}
}

func TestAClientWhoseHostLinkClosedKeepsThroughTheControlPlane(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	_, err := h.call(MethodHostsKeep, KeepRequest{Host: devbox, Method: MethodAgentsPrompt, Params: promptParams("hello")})
	if f := failureOf(err); f == nil || f.Code != CodeKept || len(kept.All()) != 1 || kept.All()[0].Text != "hello" {
		t.Fatalf("%v", err)
	}
	// Any other method is the host's own, and is refused.
	_, err = h.call(MethodHostsKeep, KeepRequest{Host: devbox, Method: "agents/transcript", Params: json.RawMessage(`{}`)})
	if f := failureOf(err); f == nil || f.Code != CodeHostOffline {
		t.Errorf("%v", err)
	}
}

func TestAKeptRecordIsStoredAsSwiftStoresIt(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("go"), h.caller, nil))
	keys, _ := h.store.List(context.Background(), KeptPrefix+devbox+"/")
	if len(keys) != 1 || !strings.HasSuffix(keys[0].Key, ".json") {
		t.Fatalf("%v", keys)
	}
	object, _ := h.store.Get(context.Background(), keys[0].Key)
	var stored map[string]any
	must(t, json.Unmarshal(object.Data, &stored))
	for _, key := range []string{"id", "host", "method", "params", "client", "clientKind", "at"} {
		if _, ok := stored[key]; !ok {
			t.Errorf("no %s in %s", key, object.Data)
		}
	}
	if at, _ := stored["at"].(string); !strings.HasSuffix(at, "Z") {
		t.Errorf("at %v", stored["at"])
	}
}

// personRouter is the fake router that tells each person their own: what each was told.
type personRouter struct {
	*fakeRouter
	toldTo map[string][]string
}

func (r *personRouter) BroadcastControlEach(method string, params func(person string) any) {
	for _, person := range []string{"ann", "bob"} {
		r.TellPerson(person, method, params(person))
	}
}

func (r *personRouter) TellPerson(person, method string, params any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toldTo[person] = append(r.toldTo[person], method+" "+string(rawOf(params)))
}

func (r *personRouter) told(person string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.toldTo[person], "\n")
}

// What is kept for a host is its owner's alone: no one else lists it, drops it, tries it
// again or is told of it (FR-018, FR-019).
func TestWhatIsKeptIsShownToTheHostsOwnerAlone(t *testing.T) {
	h := newHarness(t)
	for i, host := range []string{devbox, other} {
		record := keptRecord{ID: records.NewUUID(), Host: host, Method: MethodAgentsPrompt,
			Params: promptParams("secret of " + host), Client: records.NewUUID(), ClientKind: "mac",
			At: records.Stamp{Time: time.Now()}}
		data, err := records.Encode(record)
		if err != nil {
			t.Fatal(err)
		}
		key := KeptPrefix + host + "/" + sequence(time.Now().Add(time.Duration(i)*time.Millisecond)) + ".json"
		if _, err := h.store.Put(context.Background(), key, data, store.Always); err != nil {
			t.Fatal(err)
		}
	}
	owners := map[string]string{devbox: "ann", other: "bob"}
	router := &personRouter{fakeRouter: h.router, toldTo: map[string][]string{}}
	kept := NewKept(h.store, router, KeptHooks{Start: func(string, string) {}, OwnerOf: func(host string) string { return owners[host] }}, nil)

	list := func(person string) []KeptRequest {
		t.Helper()
		answer, err := kept.Answer(MethodHostsListKept, nil, person)
		if err != nil {
			t.Fatal(err)
		}
		return answer.(KeptList).Kept
	}
	ann := list("ann")
	if len(ann) != 1 || string(ann[0].Host) != devbox || ann[0].Text != "secret of "+devbox {
		t.Fatalf("ann sees %+v", ann)
	}
	if bob := list("bob"); len(bob) != 1 || string(bob[0].Host) != other {
		t.Fatalf("bob sees %+v", bob)
	}
	if eve := list("eve"); len(eve) != 0 {
		t.Fatalf("eve sees %+v", eve)
	}

	which := rawOf(KeptRequestID{Host: ann[0].Host, ID: ann[0].ID})
	for _, method := range []string{MethodHostsDropKept, MethodHostsRetryKept} {
		if _, err := kept.Answer(method, which, "bob"); err == nil {
			t.Errorf("bob's %s of ann's was not refused", method)
		}
	}
	if len(list("ann")) != 1 {
		t.Fatal("bob dropped ann's")
	}

	// Delivered: told to the owner alone, and so is what is left.
	h.router.mu.Lock()
	h.router.answer = (&keptHost{}).answer
	h.router.mu.Unlock()
	kept.Attached(devbox)
	if len(list("ann")) != 0 {
		t.Fatal("not delivered")
	}
	if !strings.Contains(router.told("ann"), NoticeKeptDelivered) || !strings.Contains(router.told("ann"), NoticeKeptChanged) {
		t.Errorf("ann was told %q", router.told("ann"))
	}
	if told := router.told("bob"); strings.Contains(told, devbox) || strings.Contains(told, NoticeKeptDelivered) {
		t.Errorf("bob was told %q", told)
	}
	if h.router.heard(NoticeKeptChanged) || h.router.heard(NoticeKeptDelivered) {
		t.Error("told to everyone")
	}
}

// #7251: a request at its largest is kept, and marked as not sent within 40 MiB; one over it is
// refused; and one that cannot be read goes at 90 days.
func TestAKeptRequestIsWithinItsLargest(t *testing.T) {
	h := newHarness(t)
	h.link(h.add(), devbox, "agents-devbox")
	kept := h.keeper()
	const most = 64 << 10
	kept.most = most
	ctx := context.Background()
	key := func() string {
		keys, err := h.store.List(ctx, KeptPrefix+devbox+"/")
		if err != nil || len(keys) != 1 {
			t.Fatal(keys, err)
		}
		return keys[0].Key
	}
	size := func() int {
		o, err := h.store.Get(ctx, key())
		if err != nil {
			t.Fatal(err)
		}
		return len(o.Data)
	}
	// What a record of no text is, to make one of a known size.
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("x"), h.caller, nil))
	kept.Forget(devbox)
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams("x"), h.caller, nil))
	least := size()
	kept.Forget(devbox)
	// Its time is of a varying length.
	text := most - keptFailedRoom - least - 16
	if f := kept.Keep(devbox, MethodAgentsPrompt, promptParams(strings.Repeat("x", text+64)), h.caller, nil); f == nil || f.Code != CodeHostOffline {
		t.Fatalf("one over its largest: %v", f)
	}
	mustKeep(t, kept.Keep(devbox, MethodAgentsPrompt, promptParams(strings.Repeat("x", text)), h.caller, nil))
	kept.fail(devbox, "", strings.Repeat("\x01", 1<<20))
	if n := size(); n > most || n < most-keptFailedRoom {
		t.Fatalf("a failed one is %d bytes", n)
	}
	if all := kept.All(); len(all) != 1 || !strings.HasSuffix(deref(all[0].Failed), "…") || len(*all[0].Failed) > keptFailedText {
		t.Fatal("the reason was not cut")
	}
	kept.Forget(devbox)

	now := time.Now()
	for _, at := range []time.Time{now.Add(-KeptWaitingFor - time.Minute), now.Add(-KeptWaitingFor + time.Minute)} {
		if _, err := h.store.Put(ctx, KeptPrefix+devbox+"/"+sequence(at)+"-X.json", []byte("{"), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	kept.Expire(now)
	if at, ok := keptAt(key()); !ok || at.Before(now.Add(-KeptWaitingFor)) {
		t.Fatal("the wrong one went")
	}
}
