package workspacecommands

// A Compute Engine VM's set-up after the insert (#9934, specs/7796-gce-guided-setup §3.3, §4
// W-G4, §6, §8) against the fake Google of google_test.go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"
)

// timedOut is a connect that got no answer, as a firewall that drops it gives.
type timedOut struct{}

func (timedOut) Error() string   { return "i/o timeout" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

// portAnswers makes the port 22 check connect with err: nil is an open port.
func portAnswers(p *Provider, err error, dialed *[]string) {
	p.Config.google.dial = func(network, address string, _ time.Duration) (net.Conn, error) {
		if dialed != nil {
			*dialed = append(*dialed, network+" "+address)
		}
		if err != nil {
			return nil, err
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
}

func TestSetUpSaysAskedStartingAndAnOpenPort(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	var dialed []string
	portAnswers(p, nil, &dialed)
	if _, _, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "true"); err != nil {
		t.Fatal(err)
	}
	if e := p.Config.google.entry("us-west1-b", "agents-1"); e == nil || e.stage != gceAsked || e.operation != "op-1" {
		t.Fatalf("the make keeps its progress: %+v", e)
	}
	out, err := p.Config.google.setup(p, "agents-1", "")
	if err != nil || out["stage"] != gceStarting || out["status"] != "PROVISIONING" || out["rebuilt"] != false || out["port"] != nil {
		t.Fatalf("%v %+v", err, out)
	}
	f.states["agents-1"] = "RUNNING"
	out, err = p.Config.google.setup(p, "agents-1", "us-west1-b")
	if err != nil || out["stage"] != gceRunning || out["port"] != gcePortOpen || out["ip"] != "203.0.113.20" || out["network"] != "default" {
		t.Fatalf("%v %+v", err, out)
	}
	if len(dialed) != 1 || dialed[0] != "tcp 203.0.113.20:22" {
		t.Errorf("the check connects from this machine to the external address: %q", dialed)
	}
	if e := p.Config.google.entry("us-west1-b", "agents-1"); e.ended == nil {
		t.Error("a checked port ends the entry, so it ages out")
	}
}

func TestAClosedPortSaysTheFirewallCommandOnlyAfterTheBoot(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"agents-1": "RUNNING"}}
	p, _ := gcpProvider(t, f)
	portAnswers(p, &net.OpError{Op: "dial", Err: timedOut{}}, nil)
	out, err := p.Config.google.setup(p, "agents-1", "us-west1-b")
	if err != nil || out["port"] != gcePortChecking || out["rebuilt"] != true {
		t.Fatalf("a VM that just started is still booting: %v %+v", err, out)
	}
	// Past the patience after RUNNING, no answer is a firewall that drops it.
	p.Config.google.mu.Lock()
	p.Config.google.progress["us-west1-b/agents-1"].running = time.Now().Add(-2 * gcePortPatience)
	p.Config.google.mu.Unlock()
	out, err = p.Config.google.setup(p, "agents-1", "us-west1-b")
	if err != nil || out["port"] != gcePortClosed || out["reason"] != "Port 22 is closed on network ‘default’." ||
		out["command"] != "gcloud compute firewall-rules create agents-ssh --project p --network default --allow tcp:22 --target-tags agents-ssh" {
		t.Fatalf("%v %+v", err, out)
	}
	// A refused connect is a VM whose sshd is not up yet, also after the patience.
	portAnswers(p, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, nil)
	if out, _ := p.Config.google.setup(p, "agents-1", "us-west1-b"); out["port"] != gcePortChecking {
		t.Errorf("%+v", out)
	}
}

func TestSetUpWithNoExternalAddressOrNoVM(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"agents-1": "RUNNING"}, noAddress: map[string]bool{"agents-1": true},
		foreign: map[string]bool{"theirs": true}}
	p, _ := gcpProvider(t, f)
	portAnswers(p, errors.New("never dialled"), nil)
	if out, err := p.Config.google.setup(p, "agents-1", "us-west1-b"); err != nil || out["port"] != gcePortNone {
		t.Errorf("%v %+v", err, out)
	}
	if out, err := p.Config.google.setup(p, "agents-9", ""); err != nil || out["stage"] != gceGone {
		t.Errorf("a name the list does not have: %v %+v", err, out)
	}
	if out, err := p.Config.google.setup(p, "agents-9", "us-west1-b"); err != nil || out["stage"] != gceGone {
		t.Errorf("a 404: %v %+v", err, out)
	}
	if _, err := p.Config.google.setup(p, "theirs", "us-west1-b"); err == nil || !strings.Contains(err.Error(), "not this provider's") {
		t.Errorf("a VM without the label is never this provider's: %v", err)
	}
	if _, err := p.Config.google.setup(p, "../x", ""); err == nil {
		t.Error("a name that is not a VM's is refused")
	}
}

func TestTheSetUpToolIsOfferedAndAnswers(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"agents-1": "PROVISIONING"}}
	p, _ := gcpProvider(t, f)
	s := &Server{Provider: p, tools: NewServer(p.Config, p.Timing, p.Run, "test").tools}
	answer, err := s.Handle("tools/call", map[string]any{"name": "gcp_setup", "arguments": map[string]any{"name": "agents-1"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(answer)
	if !strings.Contains(string(raw), `"stage":"starting"`) {
		t.Errorf("%s", raw)
	}
}

func TestReRunGivesTheSameVMANewFirstBootAndRestartsIt(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	if _, _, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "install CODE-1"); err != nil {
		t.Fatal(err)
	}
	made, _ := json.Marshal(f.made)
	if !strings.Contains(string(made), `"key":"agents-first-boot-id","value":"`+firstBootID("install CODE-1")+`"`) {
		t.Errorf("the insert says its first boot's hash, never the command: %s", made)
	}
	// The startup script runs that first boot once: the marker holds its hash.
	if !strings.Contains(string(made), firstBootID("install CODE-1")+"' \\u003e /var/lib/agents-first-boot-done") {
		t.Errorf("%s", made)
	}
	var body struct{ Metadata struct{ Items []any } }
	_ = json.Unmarshal(made, &body)
	f.metadataOf = map[string][]any{"agents-1": append(body.Metadata.Items, map[string]any{"key": "theirs", "value": "kept"})}
	f.states["agents-1"] = "RUNNING"

	// The join failed: Re-run is a make of the same name with a new first boot.
	w, said, err := p.Create("agents-1", map[string]any{"machineType": "e2-small"}, "install CODE-2")
	if err != nil || w.Name != "agents-1" || len(said) != 1 || !strings.Contains(said[0], "set up again on the same VM") ||
		!strings.Contains(said[0], "Restarted it.") {
		t.Fatalf("%v %+v %q", err, w, said)
	}
	if len(f.inserts) != 1 {
		t.Errorf("no second VM: %v", f.inserts)
	}
	items, _ := json.Marshal(f.metadataOf["agents-1"])
	if !strings.Contains(string(items), "install CODE-2") || strings.Contains(string(items), "install CODE-1") ||
		!strings.Contains(string(items), firstBootID("install CODE-2")) || !strings.Contains(string(items), `"value":"kept"`) {
		t.Errorf("the new startup script, and the VM's other items stay: %s", items)
	}
	if fmt.Sprint(f.restarts) != "[agents-1/reset]" {
		t.Errorf("%q", f.restarts)
	}
	if e := p.Config.google.entry("us-west1-b", "agents-1"); e == nil || e.stage != gceStarting || e.operation != "op-3" {
		t.Errorf("%+v", e)
	}

	// A stopped VM is started; the same first boot again only adopts it.
	f.states["agents-1"] = "TERMINATED"
	if _, said, err := p.Create("agents-1", nil, "install CODE-2"); err != nil || !strings.Contains(said[0], "an earlier try made") {
		t.Errorf("%v %q", err, said)
	}
	if _, said, err := p.Create("agents-1", nil, "install CODE-3"); err != nil || !strings.Contains(said[0], "Started it.") {
		t.Errorf("%v %q", err, said)
	}
	if fmt.Sprint(f.restarts) != "[agents-1/reset agents-1/start]" {
		t.Errorf("%q", f.restarts)
	}
	// Deleted, the VM's progress goes.
	if err := p.Delete("agents-1"); err != nil || p.Config.google.entry("", "agents-1") != nil {
		t.Errorf("%v", err)
	}
}

func TestTheProgressKeptIsBounded(t *testing.T) {
	g := &gce{}
	old := time.Now().Add(-2 * gceProgressKept)
	g.mu.Lock()
	g.keep(&gceProgress{name: "aged", zone: "z", ended: &old})
	for i := range gceProgressMost {
		g.keep(&gceProgress{name: fmt.Sprintf("agents-%d", i), zone: "z"})
	}
	ended := time.Now()
	g.progress["z/agents-5"].ended = &ended
	g.keep(&gceProgress{name: "agents-new", zone: "z"})
	g.mu.Unlock()
	if len(g.progress) != gceProgressMost || g.progress["z/aged"] != nil || g.progress["z/agents-5"] != nil || g.progress["z/agents-new"] == nil {
		t.Errorf("an aged entry goes, then an ended one: %d", len(g.progress))
	}
}
