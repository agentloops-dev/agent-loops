package agentsd

import (
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// lockedMachine is a machine h-1 that holds sam's lock: the client phone, the machine
// itself, and the machine peer.
func lockedMachine(t *testing.T) (d *Daemon, phone, peer *ecdsa.PrivateKey, state *machinelock.State) {
	t.Helper()
	d, key, _ := joinedMachine(t)
	phone, peer, state = lockJoined(t, d, key)
	return d, phone, peer, state
}

// lockJoined gives the joined machine d (h-1, with key) a lock that also holds a phone and a peer h-2.
func lockJoined(t *testing.T, d *Daemon, key []byte) (phone, peer *ecdsa.PrivateKey, state *machinelock.State) {
	t.Helper()
	mac, phone, peer := newLockKey(t), newLockKey(t), newLockKey(t)
	c := []wire.LockEntry{lockEntry(t, mac, wire.LockEntryKindRoot, mac, nil)}
	add := func(body wire.LockBody) {
		h := machinelock.HashOf(c[len(c)-1])
		body.Person, body.Previous, body.At = "sam", h[:], wire.DateOf(time.Now())
		e, err := machinelock.Sign(mac, body)
		if err != nil {
			t.Fatal(err)
		}
		c = append(c, e)
	}
	add(wire.LockBody{Kind: wire.LockEntryKindAddClient, Key: machinelock.PublicKey(phone), ID: new(phoneClient), Name: new("Sam’s iPhone")})
	add(wire.LockBody{Kind: wire.LockEntryKindAddMachine, Key: key, SealingKey: key, ID: new("h-1")})
	add(wire.LockBody{Kind: wire.LockEntryKindAddMachine, Key: machinelock.PublicKey(peer), SealingKey: machinelock.PublicKey(peer), ID: new("h-2")})
	if !d.TakeLock(wire.Lock{Person: "sam", Entries: c}) {
		t.Fatal("the lock was not taken")
	}
	state, _ = d.heldLock()
	return phone, peer, state
}

// phoneClient is the phone's client id, as the signer put it on the lock (#3543).
const phoneClient = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

// channelTo is a channel the control plane opened for a client: what the machine says
// comes back as it came, MAC and all.
func channelTo(t testing.TB, d *Daemon) *conn {
	c := newConn()
	go d.Accept(c)
	t.Cleanup(func() { close(c.in) }) // Accept ends with it (#6130)
	return c
}

func (c *conn) send(line string) { c.in <- line }

// answer is the next line that answers id.
func (c *conn) answer(t *testing.T, id int) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line := <-c.out:
			var m message
			mustUnmarshal(t, []byte(line), &m)
			if string(m.ID) == string(mustJSON(id)) {
				return line
			}
		case <-deadline:
			t.Fatalf("no answer to %d", id)
		}
	}
}

func requestLine(id int, method string, params any) string {
	p, _ := json.Marshal(params)
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(p)})
	return string(b)
}

func notInLockAnswer(line string) bool { return strings.Contains(line, `"code":-32104`) }

// hello opens a checked channel on c as the client with key signer.
func hello(t *testing.T, c *conn, state *machinelock.State, signer *ecdsa.PrivateKey) *machinelock.Channel {
	t.Helper()
	h, err := machinelock.NewHello(signer)
	if err != nil {
		t.Fatal(err)
	}
	c.send(requestLine(100, wire.CallLockHello.Name, h.Params))
	var m struct {
		Result *wire.LockHelloReply `json:"result"`
		Error  *Error               `json:"error"`
	}
	mustUnmarshal(t, []byte(c.answer(t, 100)), &m)
	if m.Result == nil {
		t.Fatalf("lock/hello: %+v", m.Error)
	}
	ch, err := h.Finish(state, "h-1", *m.Result)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// #3492, the epic's Done when: a control plane that forges a client, or forwards a request
// with a client's identity it did not sign, is refused by the machine.
func TestAMachineRefusesWhatTheControlPlaneForges(t *testing.T) {
	d, phone, _, state := lockedMachine(t)

	// The control plane's own request, with a client's identity on the channel: refused.
	cp := channelTo(t, d)
	cp.send(requestLine(1, "folders/list", map[string]any{}))
	if line := cp.answer(t, 1); !notInLockAnswer(line) {
		t.Fatalf("an unsigned request was taken: %s", line)
	}
	// It may ask what it asks for itself, which starts nothing.
	cp.send(requestLine(2, "daemon/ping", map[string]any{}))
	if line := cp.answer(t, 2); notInLockAnswer(line) {
		t.Fatalf("a ping was refused: %s", line)
	}
	// A client it makes up, with a key of its own: refused at the hello.
	forged, _ := machinelock.NewHello(newLockKey(t))
	cp.send(requestLine(3, wire.CallLockHello.Name, forged.Params))
	if line := cp.answer(t, 3); !notInLockAnswer(line) {
		t.Fatalf("a made-up client's hello was taken: %s", line)
	}
	// A MAC it makes up, with no channel.
	cp.send(`{"jsonrpc":"2.0","id":4,"method":"folders/list","params":{},"lock":{"n":1,"mac":"` + strings.Repeat("A", 43) + `="}}`)
	if line := cp.answer(t, 4); !notInLockAnswer(line) {
		t.Fatalf("a made-up MAC was taken: %s", line)
	}

	// The real client opens a channel; its requests are taken, and the answers carry a MAC.
	phoneChannel := channelTo(t, d)
	ch := hello(t, phoneChannel, state, phone)
	request := requestLine(5, "folders/list", map[string]any{})
	sealed := ch.Seal(request)
	phoneChannel.send(sealed)
	answer := phoneChannel.answer(t, 5)
	body, err := ch.Open(answer)
	if err != nil || notInLockAnswer(body) || !strings.Contains(body, `"result"`) {
		t.Fatalf("the client's request: %s, %v", answer, err)
	}
	// The control plane sends the client's request again: a replay.
	phoneChannel.send(sealed)
	if line := phoneChannel.answer(t, 5); !notInLockAnswer(line) {
		t.Fatalf("a replayed request was taken: %s", line)
	}
	// It changes a byte of the client's next one.
	changed := strings.Replace(ch.Seal(requestLine(6, "folders/list", map[string]any{})), `"folders/list"`, `"folders/lisu"`, 1)
	phoneChannel.send(changed)
	if line := phoneChannel.answer(t, 6); !notInLockAnswer(line) {
		t.Fatalf("a changed request was taken: %s", line)
	}
	// It forwards the client's request on another channel, as that client.
	cp.send(ch.Seal(requestLine(7, "folders/list", map[string]any{})))
	if line := cp.answer(t, 7); !notInLockAnswer(line) {
		t.Fatalf("a request forwarded on another channel was taken: %s", line)
	}
	// It sends the client's hello again on a channel of its own: the machine answers, but
	// the keys are the client's and the machine's alone, so its own MAC does not check.
	again, _ := machinelock.NewHello(phone)
	replay := channelTo(t, d)
	replay.send(requestLine(8, wire.CallLockHello.Name, again.Params))
	replay.answer(t, 8)
	replay.send(ch.Seal(requestLine(9, "folders/list", map[string]any{})))
	if line := replay.answer(t, 9); !notInLockAnswer(line) {
		t.Fatalf("a request on a replayed hello was taken: %s", line)
	}
}

func TestSignedRequestsFromAClientOrAMachineOfTheLock(t *testing.T) {
	t.Parallel()

	d, phone, peer, _ := lockedMachine(t)
	c := channelTo(t, d)
	signed := func(id int, key *ecdsa.PrivateKey, to, method string, params any) string {
		p, _ := json.Marshal(params)
		sig, err := machinelock.SignRequest(key, to, method, p, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		s, _ := json.Marshal(sig)
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(p), "lock": json.RawMessage(s)})
		return string(b)
	}
	prompt := map[string]any{"agentID": "11111111-1111-1111-1111-111111111111", "text": "go"}
	// A prompt kept for this machine while it was away, signed by the client: taken (the
	// agent is not here, which is the machine's own answer).
	line := signed(1, phone, "h-1", wire.CallAgentsPrompt.Name, prompt)
	c.send(line)
	if got := c.answer(t, 1); notInLockAnswer(got) {
		t.Fatalf("a client's kept prompt was refused: %s", got)
	}
	// Delivered twice: the second is refused.
	c.send(line)
	if got := c.answer(t, 1); !notInLockAnswer(got) {
		t.Fatalf("a kept prompt was taken twice: %s", got)
	}
	for name, l := range map[string]string{
		"for another machine":  signed(2, phone, "h-2", wire.CallAgentsPrompt.Name, prompt),
		"by a stranger":        signed(2, newLockKey(t), "h-1", wire.CallAgentsPrompt.Name, prompt),
		"a client's terminal":  signed(2, phone, "h-1", "mac/terminal", map[string]any{}),
		"a machine's terminal": signed(2, peer, "", "mac/terminal", map[string]any{}),
		"a machine's prompt":   signed(2, peer, "", wire.CallAgentsPrompt.Name, prompt),
	} {
		c.send(l)
		if got := c.answer(t, 2); !notInLockAnswer(got) {
			t.Fatalf("%s was taken: %s", name, got)
		}
	}
	// Another machine of the lock, for the session its agent started here (D7).
	c.send(signed(3, peer, "", "agents/fromStarter", map[string]any{"session": "11111111-1111-1111-1111-111111111111", "op": "status"}))
	if got := c.answer(t, 3); notInLockAnswer(got) {
		t.Fatalf("a machine's call was refused: %s", got)
	}
	// A send's seed (#7119): only from another machine of the lock.
	seed := map[string]any{"seed": "11111111-1111-1111-1111-111111111111", "folder": "/tmp/none", "origin": "/not/an/address"}
	for name, l := range map[string]string{
		"a client's seed":   signed(4, phone, "h-1", wire.CallFoldersReceiveSeed.Name, seed),
		"a stranger's seed": signed(4, newLockKey(t), "", wire.CallFoldersReceiveSeed.Name, seed),
		"an unsigned seed":  requestLine(4, wire.CallFoldersReceiveSeed.Name, seed),
	} {
		c.send(l)
		if got := c.answer(t, 4); !notInLockAnswer(got) {
			t.Fatalf("%s was taken: %s", name, got)
		}
	}
	c.send(signed(5, peer, "", wire.CallFoldersReceiveSeed.Name, seed))
	if got := c.answer(t, 5); notInLockAnswer(got) {
		t.Fatalf("a machine's seed was refused: %s", got)
	}
}

// A replay is refused after its ID ages out (#6723): the request is stale by then, also one
// signed as far ahead of this machine's clock as it takes.
func TestAReplayIsRefusedAfterItsIDAgesOut(t *testing.T) {
	clock := atTime(t, time.Now().Truncate(time.Second))
	d, phone, _, _ := lockedMachine(t)
	c := channelTo(t, d)
	p := []byte(`{"agentID":"11111111-1111-1111-1111-111111111111","text":"go"}`)
	sig, err := machinelock.SignRequest(phone, "h-1", wire.CallAgentsPrompt.Name, p, nowFunc().Add(machinelock.RequestSkew-time.Second))
	must(t, err)
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": wire.CallAgentsPrompt.Name, "params": json.RawMessage(p), "lock": sig})
	c.send(string(line))
	if got := c.answer(t, 1); notInLockAnswer(got) {
		t.Fatalf("refused: %s", got)
	}
	left := func() int {
		_, err := d.lockSeen.Sweep()
		must(t, err)
		seen, err := d.lockSeen.Read()
		must(t, err)
		return len(seen)
	}
	// The last moment that the request's age allows, the ID is still here; then it ages out.
	for _, step := range []struct {
		add  time.Duration
		want int
	}{{machinelock.RequestLifetime, 1}, {machinelock.RequestLifetime - time.Second, 1}, {time.Second, 0}, {90 * 24 * time.Hour, 0}} {
		clock.add(step.add)
		if n := left(); n != step.want {
			t.Fatalf("%d IDs, want %d", n, step.want)
		}
		c.send(string(line))
		if got := c.answer(t, 1); !notInLockAnswer(got) {
			t.Fatalf("a replay was taken: %s", got)
		}
	}
}

// A replay is refused after the count took its ID out, also after a restart (#6723).
func TestAReplayIsRefusedAfterTheCountTookItsIDOut(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	d, _ := start(t, root)
	now := nowFunc()
	// A file that a build from before #6723 wrote: times signed, with no time taken.
	old := map[string]int64{}
	for i := range mostSeen {
		old["id-"+strconv.Itoa(i)] = now.Add(-time.Hour).Unix() + int64(i/2)
	}
	b, _ := json.Marshal(old)
	writeFile(t, filepath.Join(d.Store.Loc.Root, lockSeenFile), string(b))
	refused := func(id string, at int64, want error) {
		t.Helper()
		if err := d.seeSigned(id, at, now); !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", id, err, want)
		}
	}
	first := old["id-0"]
	refused("id-0", first, machinelock.ErrReplayed)
	// Signed ahead of this machine's clock, as far as it takes.
	ahead := now.Add(machinelock.RequestSkew).Unix()
	must(t, d.seeSigned("ahead", ahead, now)) // takes id-0 or id-1 out
	for _, id := range []string{"id-0", "id-1"} {
		if d.seeSigned(id, first, now) == nil {
			t.Fatalf("%s was taken again", id)
		}
	}
	// One signed at the cutoff is refused, one after it is taken, and the file stays bounded.
	refused("at", first, machinelock.ErrStale)
	must(t, d.seeSigned("after", first+1, now))
	seen, err := d.lockSeen.Read()
	must(t, err)
	if len(seen) != mostSeen+1 || seen[lockCutoff].Signed < first {
		t.Fatalf("%d entries, the cutoff %v", len(seen), seen[lockCutoff])
	}
	// The sweep takes no ID out without its cutoff, and a new run reads both.
	n, err := d.lockSeen.Sweep()
	must(t, err)
	d.lockSeen, d.lockSeenRead = d.openLockSeen(), false
	if n != 0 || d.seeSigned("id-0", first, now) == nil {
		t.Fatalf("the sweep took %d out, or id-0 was taken again", n)
	}
	// The cutoff follows the time signed, not the time taken: "ahead" goes last.
	must(t, d.lockSeen.Update(func(m map[string]signedSeen) error {
		for k := range m {
			if k != "ahead" && k != lockCutoff {
				m[k] = signedSeen{At: wire.DateOf(now), Signed: ahead + 1}
			}
		}
		return nil
	}))
	for i := range 2 {
		must(t, d.seeSigned("later-"+strconv.Itoa(i), ahead+2, now))
	}
	refused("ahead", ahead, machinelock.ErrStale)
}

// With a file that cannot be read, nothing signed until now is taken (#6723).
func TestAnUnreadableListOfSignedRequestsRefusesWhatWasSigned(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	writeFile(t, filepath.Join(d.Store.Loc.Root, lockSeenFile), "{")
	now := nowFunc()
	ahead := now.Add(machinelock.RequestSkew).Unix()
	if err := d.seeSigned("a", ahead, now); !errors.Is(err, machinelock.ErrStale) {
		t.Fatal(err)
	}
	must(t, d.seeSigned("b", ahead+1, now.Add(time.Second)))
}

// A person's set-up keeps working until they have a lock: a machine with none takes what
// it took before, and says so at lock/hello.
func TestAMachineWithNoLockTakesWhatItDidBefore(t *testing.T) {
	t.Parallel()

	d, _, _ := joinedMachine(t)
	c := channelTo(t, d)
	c.send(requestLine(1, "folders/list", map[string]any{}))
	if line := c.answer(t, 1); notInLockAnswer(line) || !strings.Contains(line, `"result"`) {
		t.Fatalf("an unsigned request with no lock: %s", line)
	}
	h, _ := machinelock.NewHello(newLockKey(t))
	c.send(requestLine(2, wire.CallLockHello.Name, h.Params))
	if line := c.answer(t, 2); !strings.Contains(line, `"error"`) || notInLockAnswer(line) {
		t.Fatalf("lock/hello with no lock: %s", line)
	}
}

// After a restart the machine checks requests against the lock it kept, before the control
// plane sends it again.
func TestTheLockIsKeptAcrossARestart(t *testing.T) {
	t.Parallel()

	d, phone, _, _ := lockedMachine(t)
	d.lockMu.Lock()
	d.lockHeld, d.lockRead = nil, false
	d.lockMu.Unlock()
	state, pinned := d.heldLock()
	if !pinned || state == nil || state.Count() != 4 {
		t.Fatalf("the kept lock: %v, %v", state, pinned)
	}
	if m, ok := state.Member(machinelock.PublicKey(phone)); !ok || !m.Client() {
		t.Fatal("the client is not in the kept lock")
	}
}

// #3493 (D4): only agentsd lock reset, on daemon.sock, resets a machine's lock. The control
// plane cannot, nor can a client of the lock through it. After the reset the machine pins
// the next lock on first use: the new lock the person started.
func TestOnlyTheMachinesOwnAccountResetsItsLock(t *testing.T) {
	t.Parallel()

	d, phone, _, state := lockedMachine(t)
	pinned := d.LockPin()

	cp := channelTo(t, d)
	cp.send(requestLine(1, wire.CallDaemonLockReset.Name, map[string]any{}))
	if line := cp.answer(t, 1); !notInLockAnswer(line) {
		t.Fatalf("the control plane's reset was taken: %s", line)
	}
	phoneChannel := channelTo(t, d)
	ch := hello(t, phoneChannel, state, phone)
	phoneChannel.send(ch.Seal(requestLine(2, wire.CallDaemonLockReset.Name, map[string]any{})))
	body, err := ch.Open(phoneChannel.answer(t, 2))
	if err != nil || !strings.Contains(body, `"code":-32045`) {
		t.Fatalf("a client's reset through the control plane: %s, %v", body, err)
	}
	if pin := d.LockPin(); pin.Count != pinned.Count {
		t.Fatalf("the pin moved: %+v", pin)
	}

	d.ResetLock()
	if pin := d.LockPin(); pin.Count != 0 {
		t.Fatalf("the pin after the reset: %+v", pin)
	}
	if _, held := d.heldLock(); held {
		t.Fatal("the machine still holds the old lock")
	}
	if fileExists(d.lockFilePath()) {
		t.Fatal("the old lock is still kept")
	}
	laptop := newLockKey(t)
	fresh := lockEntry(t, laptop, wire.LockEntryKindRoot, laptop, nil)
	if !d.TakeLock(wire.Lock{Person: "sam", Entries: []wire.LockEntry{fresh}}) {
		t.Fatal("the new lock was not pinned on first use")
	}
	if pin := d.LockPin(); pin.Count != 1 {
		t.Fatalf("the pin of the new lock: %+v", pin)
	}
}

func TestLockResetOnDaemonSockAsksForTheLockAgain(t *testing.T) {
	t.Parallel()

	d, path := serveWith(t, fixedPolicy{role: RoleStranger, ok: true})
	var mu sync.Mutex
	var said []string
	d.SetControl(func(method string, _ any) { mu.Lock(); said = append(said, method); mu.Unlock() })
	must(t, os.WriteFile(d.lockPinPath(), []byte(`{"person":"sam","count":1,"head":"AA=="}`), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	if m := socketCall(t, path, wire.CallDaemonLockReset.Name); m == nil || m.Error != nil {
		t.Fatalf("this account's reset: %+v", m)
	}
	if d.LockPin().Count != 0 {
		t.Fatal("the pin is still there")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(said, func(m string) bool { return m == wire.CallMachineLockAgain.Name }) {
		t.Fatalf("the machine did not ask for its lock again: %v", said)
	}
	if RoleAgent.Allows(wire.CallDaemonLockReset.Name) {
		t.Fatal("an agent's helper may reset the lock")
	}
}

// What a machine says unasked carries the channel's MAC too (#3541): a client with a channel
// takes a notification only when it checks, in order with the answers.
func TestWhatAMachineSaysUnaskedCarriesItsMAC(t *testing.T) {
	t.Parallel()

	d, phone, _, state := lockedMachine(t)
	cp := channelTo(t, d)
	phoneChannel := channelTo(t, d)
	ch := hello(t, phoneChannel, state, phone)
	// Every client is reached: the control plane's own channel unsealed, the phone's with its MAC.
	cp.send(requestLine(1, "daemon/ping", map[string]any{}))
	cp.answer(t, 1)
	Broadcast(d, wire.NotifyWorkflowRemoved, wire.WorkflowRemovedNotification{})
	note := func(c *conn) string {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case line := <-c.out:
				if strings.Contains(line, wire.NotifyWorkflowRemoved.Name) {
					return line
				}
			case <-deadline:
				t.Fatal("no notification")
			}
		}
	}
	if line := note(cp); machinelock.Sealed(line) {
		t.Fatalf("a channel with no lock/hello got a MAC: %s", line)
	}
	line := note(phoneChannel)
	body, err := ch.Open(line)
	if err != nil || !strings.Contains(body, wire.NotifyWorkflowRemoved.Name) {
		t.Fatalf("the notification %s: %v", line, err)
	}
	// An answer after it has the next count.
	phoneChannel.send(ch.Seal(requestLine(2, "daemon/ping", map[string]any{})))
	if _, err := ch.Open(phoneChannel.answer(t, 2)); err != nil {
		t.Fatalf("the answer after: %v", err)
	}
}

// The control plane stops no agent unsigned, not even one started for a provider draft
// (#3542), whose writer was removed (#6623).
func TestTheControlPlaneStopsNoAgentUnsigned(t *testing.T) {
	t.Parallel()

	d, _, _, _ := lockedMachine(t)
	cwd := t.TempDir()
	writer := seeded(t, d, cwd, func(a *wire.Agent) {
		a.Purpose = &wire.AgentPurpose{ProviderDraft: &wire.AgentPurposeProviderDraft{ID: wire.UUID(store.NewUUID())}}
	})
	work := seeded(t, d, cwd, nil)
	cp := channelTo(t, d)
	for i, id := range []wire.UUID{work.ID, writer.ID} {
		cp.send(requestLine(i+1, wire.CallAgentsStop.Name, wire.AgentStopRequest{AgentID: id}))
		if line := cp.answer(t, i+1); !notInLockAnswer(line) {
			t.Fatalf("the control plane stopped an agent unsigned: %s", line)
		}
	}
}

// #3543: who did it names the device from the lock. The machine refuses a channel that the
// control plane opened for another client than the lock's key, and writes the lock member's
// client and name into the event; the person stays the control plane's word.
func TestTheAuditNamesTheDeviceFromTheLock(t *testing.T) {
	t.Parallel()

	d, phone, _, state := lockedMachine(t)
	d.RaiseByHand = true
	said := func(client string) actorConn {
		name, id := "Not the phone", wire.UUID(client)
		c := actorConn{newConn(), &wire.AuditActor{User: "sam", Client: &id, ClientName: &name}}
		go d.Accept(c)
		t.Cleanup(func() { close(c.in) })
		return c
	}

	// The control plane opens the channel for another of sam's clients: the hello is refused.
	other := said("11111111-2222-3333-4444-555555555555")
	h, _ := machinelock.NewHello(phone)
	other.send(requestLine(1, wire.CallLockHello.Name, h.Params))
	if line := other.answer(t, 1); !notInLockAnswer(line) {
		t.Fatalf("a channel for another client was taken: %s", line)
	}

	// For the phone, in another case: taken, and the event names the phone as the lock does.
	c := said(strings.ToUpper(phoneClient))
	ch := hello(t, c.conn, state, phone)
	draft := map[string]any{"name": "branch.moved", "at": now(), "scope": map[string]any{"mac": map[string]any{}},
		"sentence": "moved.", "details": map[string]any{}, "chainDepth": 0}
	c.send(ch.Seal(requestLine(2, "events/raise", map[string]any{"draft": draft})))
	body, err := ch.Open(c.answer(t, 2))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Result wire.Event }
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	a := m.Result.Actor
	if a == nil || a.User != "sam" || a.Client == nil || !strings.EqualFold(string(*a.Client), phoneClient) ||
		a.ClientName == nil || *a.ClientName != "Sam’s iPhone" {
		t.Fatalf("the event's actor: %+v (%s)", a, body)
	}
}
