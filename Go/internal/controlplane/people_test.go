package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// person is one person's window on a plane, and the machines they joined.
type person struct {
	id       string
	member   *controllink.ClientMembership
	window   *controllink.Session
	machines []*fakeHost
	// The users each machine was told on the channels it opened.
	mu     sync.Mutex
	actors []string
}

// me is the one person (#10657) and their window.
func (p *plane) me(window *controllink.Session) *person {
	p.t.Helper()
	var status wire.ControlStatus
	must(p.t, json.Unmarshal(call(p.t, window, "", "control/status", nil), &status))
	if status.Person == nil {
		p.t.Fatal("control/status says no person")
	}
	return &person{id: status.Person.ID, window: window}
}

// machine joins a machine with a code the person's window made.
func (p *plane) machine(who *person, name string) *fakeHost {
	p.t.Helper()
	return p.machineSaying(who, fakeHello(name))
}

// machineSaying is machine, with its own hello.
func (p *plane) machineSaying(who *person, hello controllink.MachineHello) *fakeHost { //nolint:gocritic // hugeParam: its callers pass a call's result; a pointer would need a variable at each
	p.t.Helper()
	var shown wire.ControlCodeShown
	must(p.t, json.Unmarshal(call(p.t, who.window, "", "machines/startEnroll", nil), &shown))
	code, err := controllink.ParseCode(shown.Text)
	if err != nil {
		p.t.Fatal(err)
	}
	root, private := p.t.TempDir(), controllink.NewPrivateKey()
	member, err := controllink.Enroll(context.Background(), root, code, private, hello)
	if err != nil {
		p.t.Fatal(err)
	}
	h := p.serveHost(root, member, private, hello, func(c controllink.Conn) {
		if a, ok := c.(controllink.Actored); ok && a.Actor() != nil {
			who.mu.Lock()
			who.actors = append(who.actors, a.Actor().User)
			who.mu.Unlock()
		}
	})
	who.machines = append(who.machines, h)
	return h
}

func listedHosts(t *testing.T, s *controllink.Session) []string {
	t.Helper()
	var list []wire.ControlMachine
	must(t, json.Unmarshal(call(t, s, "", "machines/list", nil), &list))
	out := []string{}
	for i := range list {
		h := &list[i]
		// The control plane's own machine, with no agents (#6609), is no host of a person's.
		if slices.Equal(h.Roles, []string{records.RoleControl}) {
			continue
		}
		out = append(out, string(h.ID))
	}
	sort.Strings(out)
	return out
}

// US1 (T012): one person sees no change. A code-paired client and a code-enrolled host
// are the local owner's, the control plane's one person (#10657).
func TestOnePersonSeesNoChange(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-2")
	_, window := p.client("Test window")
	owner := p.s.localOwner()

	if got := listedHosts(t, window); len(got) != 1 || got[0] != box.member.Host {
		t.Fatal(got)
	}
	call(t, window, box.member.Host, "agents/list", nil)
	var status wire.ControlStatus
	must(t, json.Unmarshal(call(t, window, "", "control/status", nil), &status))
	if me := status.Person; me == nil || me.ID != owner || me.LocalOwner == nil || !*me.LocalOwner {
		t.Fatalf("%+v", status.Person)
	}
	if people := p.s.Records().People(); len(people) != 1 || len(people[0].SignIns) != 1 || people[0].SignIns[0].Provider != records.ProviderLocal {
		t.Fatalf("%+v", people)
	}
	if h := p.s.Records().Host(box.member.Host); h.Owner == nil || *h.Owner != owner {
		t.Fatalf("%+v", h.Owner)
	}
}

// #10657: a client or machine of another person, which an older build's invite made, is
// not let in: it would have the one person's reach. An invite code an older build made, and
// nobody spent, pairs nobody.
func TestAnotherPersonIsNotLetIn(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	_, window := p.client("Alex's Mac")
	sam := records.NewPersonID()
	must(t, p.s.Records().SavePerson(ctx, records.Person{ID: sam, Name: "Sam", Kind: records.KindPerson}))

	shown, err := p.s.Codes().Issue(withCodeOwner(ctx, sam), false, testCodeLife)
	must(t, err)
	code, err := controllink.ParseCode(shown.Text)
	must(t, err)
	m, err := controllink.PairClient(ctx, code, "Sam's Mac")
	must(t, err)
	if s, err := controllink.DialClient(ctx, m); err == nil {
		t.Cleanup(s.Close)
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := s.Call(callCtx, "", "control/status", nil); err == nil {
			t.Fatal("another person's client was let in")
		}
	}

	// An older build's invite: its code pairs nobody, not as the owner either.
	invite, id, err := p.s.Codes().issue(ctx, false, testCodeLife, p.s.Codes().URL)
	must(t, err)
	object, err := p.s.cfg.Store.Get(ctx, codeKey(id))
	must(t, err)
	var stored map[string]any
	must(t, json.Unmarshal(object.Data, &stored))
	stored["invite"] = map[string]string{"name": "Kim", "role": "member", "by": p.s.localOwner()}
	data, _ := json.Marshal(stored)
	_, err = p.s.cfg.Store.Put(ctx, codeKey(id), data, store.Always)
	must(t, err)
	before := len(p.s.Records().Clients())
	code, err = controllink.ParseCode(invite.Text)
	must(t, err)
	if _, err := controllink.PairClient(ctx, code, "Kim's Mac"); err == nil || !strings.Contains(err.Error(), "Invites are gone") {
		t.Fatalf("an old invite: %v", err)
	}
	if got := len(p.s.Records().Clients()); got != before {
		t.Fatalf("%d clients were added", got-before)
	}
	call(t, window, "", "control/status", nil)
}

// people/forViews says the one person's forge logins (#2951), which they set with
// people/setForgeLogins; blank clears a login, left out keeps what was there.
func TestTheOnePersonsForgeLogins(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, alexWindow := p.client("Alex's Mac")
	owner := p.s.localOwner()

	call(t, alexWindow, "", "people/setForgeLogins",
		wire.ForgeLogins{Github: optional("alexec"), Gitlab: optional("alex"), Linear: optional("alex@example.com"),
			Jira: optional("Alex Collins"), Forgejo: optional("alex-fj"), Bitbucket: optional("alex-bb"),
			AzureDevOps: optional("alex@example.com")})

	var forAlex wire.PeopleForViews
	must(t, json.Unmarshal(call(t, alexWindow, "", "people/forViews", nil), &forAlex))
	if len(forAlex.People) != 1 {
		t.Fatalf("%+v", forAlex)
	}
	me := &forAlex.People[0]
	if me.ID != owner || me.You == nil || !*me.You || me.GithubLogin == nil || *me.GithubLogin != "alexec" ||
		me.GitlabLogin == nil || *me.GitlabLogin != "alex" || me.JiraLogin == nil || *me.JiraLogin != "Alex Collins" ||
		me.ForgejoLogin == nil || *me.ForgejoLogin != "alex-fj" || me.BitbucketLogin == nil || *me.BitbucketLogin != "alex-bb" ||
		me.AzureDevOpsLogin == nil || *me.AzureDevOpsLogin != "alex@example.com" {
		t.Fatalf("alex's own row: %+v", me)
	}

	// Blank clears github; gitlab, left out, stays. optional("") is nil (#1313), not a
	// pointer to "", so the blank is made by hand.
	blank := ""
	call(t, alexWindow, "", "people/setForgeLogins", wire.ForgeLogins{Github: &blank})
	// A fresh PeopleForViews: json.Unmarshal leaves a field its JSON omits as it found it.
	var cleared wire.PeopleForViews
	must(t, json.Unmarshal(call(t, alexWindow, "", "people/forViews", nil), &cleared))
	if len(cleared.People) != 1 || cleared.People[0].GithubLogin != nil {
		t.Errorf("blank cleared github: %+v", cleared.People)
	}
	if cleared.People[0].GitlabLogin == nil || *cleared.People[0].GitlabLogin != "alex" {
		t.Errorf("left out kept gitlab: %+v", cleared.People[0])
	}
}

// hostNamingMethods are the control-plane methods that name a machine by host.
var hostNamingMethods = map[string]bool{
	"machines/update": true, "machines/checkAgain": true, "machines/remove": true,
	"machines/lastHeard": true,
	"machines/link":      true, "machines/unlink": true, "machines/start": true, "machines/stop": true, "machines/keep": true,
	"machines/deleteMachine": true, "machines/setMachineOptions": true, "machines/deletePreview": true,
}

// FR-017: a machine with no code asks to join, and joins once the person approves it, as
// theirs. A denied one ends, and the machine hears so.
func TestAMachineJoinsByApproval(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, alexWindow := p.client("Alex's Mac")
	// A call first: a window hears notices once it has said how it reads them.
	owner := p.me(alexWindow).id

	root, private := t.TempDir(), controllink.NewPrivateKey()
	codes := make(chan string, 1)
	joined := make(chan *controllink.Membership, 1)
	failed := make(chan error, 1)
	go func() {
		m, err := controllink.AskToJoin(context.Background(), root, controllink.JoinAsk{URL: p.url, Pin: "-"},
			private, fakeHello("alex-build"), func(code string) { codes <- code })
		if err != nil {
			failed <- err
			return
		}
		joined <- m
	}()
	code := <-codes
	note := waitNote(t, alexWindow, "control/joinRequested")
	var asked wire.JoinRequest
	must(t, json.Unmarshal(note.Params, &asked))
	if asked.Code != code || asked.Name != "box alex-build" {
		t.Fatalf("%+v", asked)
	}
	var waiting []wire.JoinRequest
	must(t, json.Unmarshal(call(t, alexWindow, "", "machines/joinRequests", nil), &waiting))
	if len(waiting) != 1 || waiting[0].Request != asked.Request {
		t.Fatalf("%+v", waiting)
	}
	var approved wire.JoinApproved
	must(t, json.Unmarshal(call(t, alexWindow, "", "machines/approveJoin", wire.JoinRequestDecide{Request: asked.Request}), &approved))
	var member *controllink.Membership
	select {
	case member = <-joined:
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("the machine did not hear it was approved")
	}
	if member.Host != string(approved.Host) {
		t.Fatalf("%s %s", member.Host, approved.Host)
	}
	if h := p.s.Records().Host(member.Host); h == nil || h.Owner == nil || *h.Owner != owner {
		t.Fatalf("%+v", h)
	}
	p.serveHost(root, member, private, fakeHello("alex-build"), nil)
	if got := listedHosts(t, alexWindow); len(got) != 1 || got[0] != member.Host {
		t.Fatal(got)
	}
	call(t, alexWindow, member.Host, "agents/list", nil)
	if e := callError(t, alexWindow, "", "machines/approveJoin", wire.JoinRequestDecide{Request: asked.Request}); !strings.Contains(e, "ended") {
		t.Fatal(e)
	}

	// Denied, the machine hears so.
	body, _ := json.Marshal(wire.MachineJoinAsk{Name: "stray", Platform: "Linux", PublicKey: mustPublic(t)})
	resp, err := http.Post(p.url+"/v1/join", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var ticket wire.MachineJoinTicket
	must(t, json.NewDecoder(resp.Body).Decode(&ticket))
	resp.Body.Close()
	must(t, json.Unmarshal(call(t, alexWindow, "", "machines/joinRequests", nil), &waiting))
	if len(waiting) != 1 || waiting[0].Request != ticket.Request {
		t.Fatalf("%+v", waiting)
	}
	call(t, alexWindow, "", "machines/denyJoin", wire.JoinRequestDecide{Request: ticket.Request})
	resp, err = http.Get(p.url + "/v1/join/" + ticket.Request)
	if err != nil {
		t.Fatal(err)
	}
	var decision wire.MachineJoinDecision
	must(t, json.NewDecoder(resp.Body).Decode(&decision))
	resp.Body.Close()
	if decision.Result != "denied" || decision.Host != nil {
		t.Fatalf("%+v", decision)
	}
}

func mustPublic(t *testing.T) []byte {
	pub, err := controllink.PublicKey(controllink.NewPrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func waitNote(t *testing.T, s *controllink.Session, method string) controllink.Note {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case n := <-s.Notes:
			if n.Method == method {
				return n
			}
		case <-deadline:
			t.Fatalf("no %s", method)
		}
	}
}

// A workspace's machine is the person's who started it (FR-028): the host code its first
// boot uses names them.
func TestACodeMadeForAPersonMakesTheirMachine(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	shown, err := p.s.Codes().Issue(withCodeOwner(context.Background(), "someone"), true, testCodeLife)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := controllink.ParseCode(shown.Text)
	member, err := controllink.Enroll(context.Background(), t.TempDir(), code, controllink.NewPrivateKey(), fakeHello("ws"))
	if err != nil {
		t.Fatal(err)
	}
	if h := p.s.Records().Host(member.Host); h == nil || h.Owner == nil || *h.Owner != "someone" {
		t.Fatalf("%+v", h)
	}
}

// Add as Machine…'s host code names the workspace it is for (#3871), so the host that
// joins with it is linked to that workspace, whatever name it joins with. A code for no
// workspace names none.
func TestAnInstallsHostCodeNamesItsWorkspace(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	ctx := context.Background()
	provider, workspace, trust := wire.ProviderID("codespaces"), "machine-1", "SHA256:abc"
	install := wire.MachineInstall{Destination: "machine-1", Provider: &provider, Workspace: &workspace, Trust: &trust}
	_, id, err := p.s.Codes().HostCode(withInstallWorkspace(ctx, install), "")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := p.s.Codes().Stored(ctx, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if w := stored.Workspace; w == nil || *w != (codeWorkspace{Provider: "codespaces", Workspace: "machine-1", Trust: trust}) {
		t.Fatalf("%+v", w)
	}
	_, id, _ = p.s.Codes().HostCode(withInstallWorkspace(ctx, wire.MachineInstall{Destination: "devbox"}), "")
	if stored, _ := p.s.Codes().Stored(ctx, id, false); stored == nil || stored.Workspace != nil {
		t.Fatalf("%+v", stored)
	}
}

// Delete on a machine's row (#3979) first asks the machine which worktrees have work not
// pushed.
func TestDeleteFirstSaysWhichWorktreesAreNotPushed(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, alexWindow := p.client("Alex's Mac")
	box := p.machine(p.me(alexWindow), "ALEX-WS").member.Host

	var preview wire.StartedMachinePreview
	must(t, json.Unmarshal(call(t, alexWindow, "", "machines/deletePreview", wire.MachineRequest{Host: wire.MachineRef(box)}), &preview))
	if string(preview.Host) != box || preview.Unknown != nil || len(preview.Unpushed) != 3 || deref(preview.Unpushed[0].Ahead) != 2 {
		t.Fatalf("%+v", preview)
	}
	if e := callError(t, alexWindow, "", "machines/deletePreview", wire.MachineRequest{Host: "nobody"}); e == "" {
		t.Fatal("a machine that is not there was asked")
	}
}

// machines/remove takes a machine's name as well as its id (#3426); two with one name are
// refused, to be named by id.
func TestRemoveAMachineByItsName(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, window := p.client("Alex's Mac")
	alex := p.me(window)
	alexBox := p.machine(alex, "Alex").member.Host
	p.machine(alex, "Bea")
	p.machine(alex, "bea")

	if e := callError(t, window, "", "machines/remove", map[string]string{"host": "nobody"}); !strings.Contains(e, "No machine is called nobody.") {
		t.Fatal(e)
	}
	if e := callError(t, window, "", "machines/remove", map[string]string{"host": "box bea"}); !strings.Contains(e, "Name it by its id") {
		t.Fatal(e)
	}
	// By its name in any case.
	call(t, window, "", "machines/remove", map[string]string{"host": " BOX alex "})
	if got := listedHosts(t, window); slices.Contains(got, alexBox) {
		t.Fatalf("%v", got)
	}
}
