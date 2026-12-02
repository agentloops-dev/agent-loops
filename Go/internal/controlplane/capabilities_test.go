package controlplane

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// control.openrpc.json has every method the control plane answers for a client itself, so
// its list, made from that document, is true (#1748).
func TestControlPlaneAnswersItsDocument(t *testing.T) {
	t.Parallel()
	for method := range own {
		// daemon/ping is the home host's, and devices/* the older names of clients/*.
		if _, ok := wire.ControlCapabilities[method]; !ok && method != "daemon/ping" && !strings.HasPrefix(method, "devices/") {
			t.Errorf("%s is answered and not in control.openrpc.json", method)
		}
	}
	list := capabilities()
	for _, c := range []string{wire.CapMachine1, wire.CapMachines1, wire.CapControl1} {
		if !slices.Contains(list, c) {
			t.Errorf("%s is not in the control plane's list", c)
		}
	}
}

// control/status says the control plane's list and its required sets; machines/list says the
// list each host said.
func TestStatusAndHostsSayCapabilities(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.olderHost("MACHINE-2")
	_, window := p.client("Window")
	var status wire.ControlStatus
	must(t, json.Unmarshal(call(t, window, "", "control/status", map[string]any{}), &status))
	if !slices.Contains(status.Capabilities, wire.CapMachines1) || status.Required == nil ||
		!slices.Equal(status.Required.Host, []string{wire.CapHostWire1}) || !slices.Equal(status.Required.Client, []string{wire.CapClientWire1}) {
		t.Fatalf("control/status: %+v %+v", status.Capabilities, status.Required)
	}
	// Its levels (#6579): {} when every capability is GA, never none, which is an older one's.
	if status.Maturity == nil || !maps.Equal(status.Maturity, wire.MaturityOf(status.Capabilities)) {
		t.Fatalf("control/status maturity: %#v", status.Maturity)
	}
	// The fake host says no list, as a host older than #1748: none, and nothing missing.
	var hosts []wire.ControlMachine
	must(t, json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &hosts))
	for _, h := range hosts {
		if string(h.ID) == box.member.Host && (h.Capabilities != nil || h.Maturity != nil || h.Missing != nil || h.State != "online") {
			t.Fatalf("an older host: %+v", h)
		}
	}
}

// machine/hello is answered with the control plane's list (#4100), so a host asks
// machine/accounts only of one that has machine.accounts/1.
func TestHelloIsAnsweredWithTheControlPlanesCapabilities(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-3")
	params, _ := json.Marshal(wire.MachineHello{Version: "0.6.0", Platform: "linux aarch64", MachineID: "MACHINE-3"})
	result, err := p.s.methods.HostSaid(box.member.Host, "machine/hello", params)
	answer, ok := result.(wire.MachineHelloAnswer)
	if err != nil || !ok || !wire.Has(answer.Capabilities, wire.CapMachineAccounts1) || !wire.Has(answer.Capabilities, wire.CapUser5) {
		t.Fatalf("%#v, %v", result, err)
	}
}

// machine/hello's answer says the public address the host's uplink comes from (#7493), so an
// install of the control role behind NAT can say where it is reached; a private one, none.
func TestHelloIsAnsweredWithTheUplinksPublicAddress(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-5")
	params, _ := json.Marshal(wire.MachineHello{Version: "0.6.0", Platform: "linux aarch64", MachineID: "MACHINE-5"})
	for _, c := range []struct{ from, want string }{
		{"203.0.113.7", "203.0.113.7"},
		{"::ffff:203.0.113.7", "203.0.113.7"},
		{"10.128.0.5", ""},
		{"127.0.0.1", ""},
		{"", ""},
	} {
		p.s.router.mu.Lock()
		p.s.router.hosts[box.member.Host].conn.(*Conn).Remote = c.from
		p.s.router.mu.Unlock()
		result, err := p.s.methods.HostSaid(box.member.Host, "machine/hello", params)
		answer, ok := result.(wire.MachineHelloAnswer)
		if err != nil || !ok || deref(answer.Address) != c.want {
			t.Errorf("from %q: %#v, %v; want address %q", c.from, result, err, c.want)
		}
	}
}

// machines/list says the levels a host said in its last machine/hello (#6579), so a client
// older than the host shows the host's; none once it says none, as a host older than that.
func TestHostsSayTheLevelsTheirHostSaid(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-4")
	hello := func(levels wire.Maturity) {
		params, _ := json.Marshal(wire.MachineHello{Version: "0.6.0", Platform: "linux aarch64", MachineID: "MACHINE-4",
			Capabilities: []string{wire.CapHostWire1, wire.CapChatBranch1}, Maturity: levels})
		if _, err := p.s.methods.HostSaid(box.member.Host, "machine/hello", params); err != nil {
			t.Fatal(err)
		}
	}
	_, window := p.client("Window")
	row := func() wire.ControlMachine {
		var hosts []wire.ControlMachine
		must(t, json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &hosts))
		for _, h := range hosts {
			if string(h.ID) == box.member.Host {
				return h
			}
		}
		t.Fatal("no row for the host")
		return wire.ControlMachine{}
	}
	hello(wire.Maturity{wire.CapChatBranch1: wire.MaturityLevelBeta})
	if got := row().Maturity; !maps.Equal(got, wire.Maturity{wire.CapChatBranch1: wire.MaturityLevelBeta}) {
		t.Fatalf("a beta: %#v", got)
	}
	hello(wire.Maturity{})
	if got := row().Maturity; got == nil || len(got) != 0 {
		t.Fatalf("every capability GA: %#v", got)
	}
	hello(nil)
	if got := row().Maturity; got != nil {
		t.Fatalf("a host that says none: %#v", got)
	}
}

// A host whose list lacks a required capability needs an update, and is online again once
// it says one that has the set.
func TestAHostWithoutTheRequiredSetNeedsAnUpdate(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-2")
	hello := func(list []string) {
		params, _ := json.Marshal(wire.MachineHello{Version: "0.6.0", Platform: "linux aarch64", MachineID: "MACHINE-2",
			Capabilities: list})
		if _, err := p.s.methods.HostSaid(box.member.Host, "machine/hello", params); err != nil {
			t.Fatal(err)
		}
	}
	hello([]string{wire.CapAgents1})
	state, _ := p.s.Router().State(box.member.Host)
	if state.State != "needsUpdate" || state.From != "0.6.0" || state.To != p.s.cfg.Version {
		t.Fatalf("state: %+v", state)
	}
	_, window := p.client("Window")
	var hosts []wire.ControlMachine
	must(t, json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &hosts))
	found := false
	for _, h := range hosts {
		if string(h.ID) == box.member.Host {
			found = true
			if !slices.Equal(h.Capabilities, []string{wire.CapAgents1}) || !slices.Equal(h.Missing, []string{wire.CapHostWire1}) ||
				h.State != "needsUpdate" {
				t.Fatalf("machines/list: %+v", h)
			}
		}
	}
	if !found {
		t.Fatal("no row for the host")
	}
	hello([]string{wire.CapAgents1, wire.CapHostWire1})
	if state, _ := p.s.Router().State(box.member.Host); state.State != "online" {
		t.Fatalf("state after an update: %+v", state)
	}
}

// A host with every capability on an older build is offered Update… (#8172): its row says
// the control plane's version, and its state stays online, so sessions still start there.
func TestAnOlderHostIsOfferedTheControlPlanesBuild(t *testing.T) {
	t.Parallel()
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(c *Config) {
		c.Version = "0.19.1-dev.1109+g2fffd8737"
	})
	box := p.host("MACHINE-2")
	_, window := p.client("Window")
	row := func(version string) wire.ControlMachine {
		params, _ := json.Marshal(wire.MachineHello{Version: version, Platform: "linux x86_64", MachineID: "MACHINE-2",
			Capabilities: []string{wire.CapAgents1, wire.CapHostWire1}})
		if _, err := p.s.methods.HostSaid(box.member.Host, "machine/hello", params); err != nil {
			t.Fatal(err)
		}
		var hosts []wire.ControlMachine
		must(t, json.Unmarshal(call(t, window, "", "machines/list", map[string]any{}), &hosts))
		for _, h := range hosts {
			if string(h.ID) == box.member.Host {
				return h
			}
		}
		t.Fatal("no row for the host")
		return wire.ControlMachine{}
	}
	if h := row("0.19.1-dev.1035"); deref(h.UpdateTo) != "0.19.1-dev.1109+g2fffd8737" || h.State != "online" {
		t.Fatalf("an older host: updateTo %v, state %s", h.UpdateTo, h.State)
	}
	if h := row("0.19.1-dev.1109+g2fffd8737"); h.UpdateTo != nil {
		t.Fatalf("a host as new: updateTo %v", *h.UpdateTo)
	}
}

func TestUpdateToComparesVersions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		host, plane string
		older       bool
	}{
		{"0.19.1-dev.1035", "0.19.1-dev.1109+g2fffd8737", true},
		{"0.19.1-dev.1109+gabc", "0.19.1-dev.1109+g2fffd8737", false},
		{"0.19.1-dev.1200", "0.19.1-dev.1109", false},
		{"0.19.0", "0.19.1-dev.3", true},
		{"0.19.1-dev.3", "0.19.1", true},
		{"0.19.1", "0.19.1-dev.3", false},
		{"0.9.0", "0.10.0", true},
		{"v0.18.0", "0.19.0", true},
		{"", "0.19.0", false},
		{"0.18.0", "dev", false},
	} {
		if got := updateTo(c.host, c.plane) != nil; got != c.older {
			t.Errorf("updateTo(%q, %q): older %v, want %v", c.host, c.plane, got, c.older)
		}
	}
}

// A client whose list lacks a required capability is answered -32008 with what it is
// missing, on each call but control/status; one that says no list is not.
func TestAClientWithoutTheRequiredSetIsToldToUpdate(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	m, err := controllink.PairClient(context.Background(), p.code(false), "Old window")
	if err != nil {
		t.Fatal(err)
	}
	m.Capabilities = []string{"something.else/1"}
	old, err := controllink.DialClient(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Close)
	e := callError(t, old, "", "machines/list", map[string]any{})
	if !strings.Contains(e, "-32008") || !strings.Contains(e, wire.CapClientWire1) {
		t.Fatalf("machines/list: %s", e)
	}
	call(t, old, "", "control/status", map[string]any{})
	if clientRefusal(nil, "0.7.0", false) != nil {
		t.Fatal("a client that says no list is refused")
	}
	if clientRefusal([]string{wire.CapClientWire1}, "0.7.0", false) != nil {
		t.Fatal("a client with the required set is refused")
	}
}

// On a control plane with more than one person, a client or host from before the team
// tier is refused with -32074, and is let in again once only one person is left (#1763,
// R14). This build's client and host are not.
func TestOlderBuildsAreRefusedOnATeam(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, owner := p.client("Owner's Mac")
	older := p.olderHost("OLD-BOX")
	current := p.host("NEW-BOX")
	m, err := controllink.PairClient(context.Background(), p.code(false), "Older window")
	if err != nil {
		t.Fatal(err)
	}
	m.Capabilities = []string{wire.CapClientWire1}
	window, err := controllink.DialClient(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(window.Close)
	// One person: nothing is refused.
	call(t, window, "", "machines/list", map[string]any{})
	call(t, owner, older.member.Host, "daemon/ping", map[string]any{})

	sam := p.invite(owner, "Sam", wire.UserRoleMember)
	if e := callError(t, window, "", "machines/list", map[string]any{}); !strings.Contains(e, "-32074") ||
		!strings.Contains(e, "Update Dragon Rider to join this team") || !strings.Contains(e, wire.CapClientTeam1) {
		t.Fatalf("an older client on a team: %s", e)
	}
	call(t, window, "", "control/status", map[string]any{})
	if e := callError(t, owner, older.member.Host, "daemon/ping", map[string]any{}); !strings.Contains(e, "-32074") {
		t.Fatalf("an older host on a team: %s", e)
	}
	call(t, owner, current.member.Host, "daemon/ping", map[string]any{})
	if state, _ := p.s.Router().State(older.member.Host); state.State != "needsUpdate" {
		t.Fatalf("an older host's state: %+v", state)
	}
	var status wire.ControlStatus
	must(t, json.Unmarshal(call(t, owner, "", "control/status", map[string]any{}), &status))
	if !slices.Contains(status.Required.Client, wire.CapClientTeam1) || !slices.Contains(status.Required.Host, wire.CapHostTeam1) {
		t.Fatalf("required on a team: %+v", status.Required)
	}
	var hosts []wire.ControlMachine
	must(t, json.Unmarshal(call(t, owner, "", "machines/list", map[string]any{}), &hosts))
	for _, h := range hosts {
		if string(h.ID) == older.member.Host && !slices.Equal(h.Missing, []string{wire.CapHostTeam1}) {
			t.Fatalf("an older host's row: %+v", h)
		}
		if string(h.ID) == current.member.Host && (h.Missing != nil || h.State != "online") {
			t.Fatalf("this build's host's row: %+v", h)
		}
	}

	call(t, owner, "", "people/remove", wire.PersonRequest{User: sam.id})
	call(t, window, "", "machines/list", map[string]any{})
	call(t, owner, older.member.Host, "daemon/ping", map[string]any{})
	if state, _ := p.s.Router().State(older.member.Host); state.State != "online" {
		t.Fatalf("an older host once one person is left: %+v", state)
	}
}
