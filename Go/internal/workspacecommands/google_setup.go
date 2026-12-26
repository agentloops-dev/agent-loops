package workspacecommands

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// A Compute Engine VM's set-up after the insert (#9934, specs/7796-gce-guided-setup §3.3, §4
// W-G4, §6, §8), on the carrier:
//
//   - Progress: one entry for each VM this carrier makes, at most 20, each kept 24 hours after
//     it ended. A lost entry (the carrier restarted) is made again from the labelled VM.
//   - gcp_setup: a VM's progress now, from Compute Engine: asked, starting, running, and the
//     port 22 check, a TCP connect from the carrier to the VM's external address. A port that
//     does not answer is closed, with the admin's firewall command to copy. The MVP makes no
//     firewall rule: each VM carries the network tag agents-ssh for that rule.
//   - Re-run on the same VM: a make of a name whose labelled VM exists, with a new first-boot
//     command, puts the new startup script on that VM and restarts it. No second VM is made.
//     The same first-boot command (a retry whose answer was lost) only adopts it.

const (
	// gceProgressMost and gceProgressKept bound the progress entries (spec §3.3).
	gceProgressMost = 20
	gceProgressKept = 24 * time.Hour
	// gcePortWait is the longest one port 22 check waits for the VM to answer.
	gcePortWait = 5 * time.Second
	// gcePortPatience is how long after RUNNING a port that does not answer is still the VM
	// booting, not a closed firewall.
	gcePortPatience = 90 * time.Second
	// gceFirstBootKey is the metadata item that says which first-boot command the startup
	// script runs: a hash, never the command, which holds a host code.
	gceFirstBootKey = "agents-first-boot-id"
)

// The stages of a VM's set-up, as gcp_setup says them.
const (
	gceAsked    = "asked"
	gceStarting = "starting"
	gceRunning  = "running"
	gceStopped  = "stopped"
	gceGone     = "gone"
)

// The port 22 check's results.
const (
	gcePortOpen     = "open"
	gcePortClosed   = "closed"
	gcePortChecking = "checking"
	gcePortNone     = "no_address"
)

// gceProgress is one VM's set-up as this carrier keeps it.
type gceProgress struct {
	name, zone, operation string
	stage, port           string
	running               time.Time // when it was first seen RUNNING
	changed               time.Time
	ended                 *time.Time
	rebuilt               bool
}

// firstBootID is the hash of a first-boot command that the VM's metadata keeps.
func firstBootID(firstBoot string) string {
	sum := sha256.Sum256([]byte(firstBoot))
	return hex.EncodeToString(sum[:8])
}

// FirewallCommand is the admin's command that opens port 22 to the VMs with the network tag
// (spec §4).
func FirewallCommand(project, network string) string {
	return "gcloud compute firewall-rules create agents-ssh --project " + project + " --network " + network +
		" --allow tcp:22 --target-tags " + gceNetworkTag
}

func progressKey(zone, name string) string { return zone + "/" + name }

// keep records a VM's progress, and drops the entries that ended 24 hours ago and, past 20,
// the oldest (an ended one first). g.mu is held.
func (g *gce) keep(entry *gceProgress) {
	now := time.Now()
	if g.progress == nil {
		g.progress = map[string]*gceProgress{}
	}
	for k, e := range g.progress {
		if e.ended != nil && now.Sub(*e.ended) >= gceProgressKept {
			delete(g.progress, k)
		}
	}
	key := progressKey(entry.zone, entry.name)
	entry.changed = now
	g.progress[key] = entry
	for len(g.progress) > gceProgressMost {
		keys := make([]string, 0, len(g.progress))
		for k := range g.progress {
			if k != key {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := g.progress[keys[i]], g.progress[keys[j]]
			if (a.ended != nil) != (b.ended != nil) {
				return a.ended != nil
			}
			return a.changed.Before(b.changed)
		})
		delete(g.progress, keys[0])
	}
}

// asked records a make Google accepted: its operation.
func (g *gce) asked(values map[string]string, operation string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.keep(&gceProgress{name: values["name"], zone: values["zone"], operation: operation, stage: gceAsked})
}

// deleted drops a deleted VM's progress.
func (g *gce) deleted(values map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.progress, progressKey(values["zone"], values["name"]))
}

// entry is a copy of the progress kept for name (in zone, when given), or nil.
func (g *gce) entry(zone, name string) *gceProgress {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range g.progress {
		if e.name == name && (zone == "" || e.zone == zone) {
			copied := *e
			return &copied
		}
	}
	return nil
}

// gceInstance is a VM as instances.get gives it.
type gceInstance struct {
	Name               string            `json:"name"`
	Status             string            `json:"status"`
	Labels             map[string]string `json:"labels"`
	LastStartTimestamp string            `json:"lastStartTimestamp"`
	NetworkInterfaces  []struct {
		Network       string `json:"network"`
		AccessConfigs []struct {
			NatIP string `json:"natIP"`
		} `json:"accessConfigs"`
	} `json:"networkInterfaces"`
	Metadata struct {
		Fingerprint string `json:"fingerprint"`
		Items       []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"items"`
	} `json:"metadata"`
}

func (vm *gceInstance) address() (ip, network string) {
	network = "default"
	if len(vm.NetworkInterfaces) == 0 {
		return "", network
	}
	nic := vm.NetworkInterfaces[0]
	if nic.Network != "" {
		network = lastSegment(nic.Network)
	}
	if len(nic.AccessConfigs) > 0 {
		ip = nic.AccessConfigs[0].NatIP
	}
	return ip, network
}

func (vm *gceInstance) item(key string) string {
	for _, item := range vm.Metadata.Items {
		if item.Key == key {
			return item.Value
		}
	}
	return ""
}

// instance reads one VM of this provider: a VM without its label is refused, and one Google
// does not have is nil.
func (g *gce) instance(p *Provider, zone, name string) (*gceInstance, error) {
	var vm gceInstance
	address := g.compute + "/zones/" + url.PathEscape(zone) + "/instances/" + url.PathEscape(name)
	if err := g.get(p, address, g.auth, "reading "+name, &vm); err != nil {
		var f Failure
		if errors.As(err, &f) && f.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	if _, ours := vm.Labels[g.label]; !ours {
		return nil, Failure{Reason: "The VM " + name + " in " + zone + " has no label " + g.label + ", so it is not this provider's."}
	}
	return &vm, nil
}

// zoneOf is the zone of this provider's VM called name: from its progress, else from the
// labelled list (a carrier that restarted), else "".
func (g *gce) zoneOf(p *Provider, name string) (string, error) {
	if e := g.entry("", name); e != nil {
		return e.zone, nil
	}
	all, err := p.List()
	if err != nil {
		return "", err
	}
	for i := range all {
		if all[i].Name == name {
			return all[i].Values["zone"], nil
		}
	}
	return "", nil
}

// setup is gcp_setup: the set-up of this provider's VM called name now (spec §4 W-G4): its
// stage from Compute Engine, and, once it runs, the port 22 check. Progress lost with a
// restart is made again from the labelled VM, and says rebuilt.
func (g *gce) setup(p *Provider, name, zone string) (map[string]any, error) {
	if !gceNameOK.MatchString(name) {
		return nil, Failure{Reason: "Give the VM's name, such as agents-1."}
	}
	if zone == "" {
		var err error
		if zone, err = g.zoneOf(p, name); err != nil {
			return nil, err
		}
		if zone == "" {
			return map[string]any{"name": name, "stage": gceGone,
				"reason": "Google has no VM called " + name + " of this provider."}, nil
		}
	}
	if !gceNameOK.MatchString(zone) {
		return nil, Failure{Reason: "Give the VM's zone, such as " + g.zone + "."}
	}
	vm, err := g.instance(p, zone, name)
	if err != nil {
		return nil, err
	}
	entry := g.entry(zone, name)
	if entry == nil {
		entry = &gceProgress{name: name, zone: zone, rebuilt: true}
	}
	out := map[string]any{"name": name, "zone": zone, "rebuilt": entry.rebuilt}
	if entry.operation != "" {
		out["operation"] = entry.operation
	}
	now := time.Now()
	if vm == nil {
		entry.stage, entry.ended = gceGone, &now
		g.mu.Lock()
		g.keep(entry)
		g.mu.Unlock()
		out["stage"], out["reason"] = gceGone, "Google has no VM called "+name+" in "+zone+" now: it was deleted."
		return out, nil
	}
	out["status"] = vm.Status
	ip, network := vm.address()
	out["network"] = network
	if ip != "" {
		out["ip"] = ip
	}
	switch vm.Status {
	case "PROVISIONING", "STAGING":
		entry.stage = gceStarting
		out["reason"] = "Starting " + name + "."
	case "RUNNING":
		entry.stage = gceRunning
		if entry.running.IsZero() {
			entry.running = now
			if at, err := time.Parse(time.RFC3339, vm.LastStartTimestamp); err == nil && at.Before(now) {
				entry.running = at
			}
		}
		g.portCheck(entry, ip, network, out, now)
	default:
		entry.stage = gceStopped
		out["reason"] = name + " is " + strings.ToLower(vm.Status) + ": start it to go on setting it up."
	}
	out["stage"] = entry.stage
	g.mu.Lock()
	g.keep(entry)
	g.mu.Unlock()
	return out, nil
}

// portCheck is the port 22 check from this carrier (spec §4): a TCP connect to the VM's
// external address. A connect that is refused is the VM still booting (nothing listens yet);
// one that gets no answer after gcePortPatience is a firewall that drops it.
func (g *gce) portCheck(entry *gceProgress, ip, network string, out map[string]any, now time.Time) {
	if ip == "" {
		entry.port, entry.ended = gcePortNone, &now
		out["port"] = gcePortNone
		out["reason"] = entry.name + " has no external address, so port 22 can't be reached from this machine."
		out["action"] = "Give " + entry.name + " an external address, or reach it another way."
		return
	}
	dial := g.dial
	if dial == nil {
		dial = net.DialTimeout
	}
	conn, err := dial("tcp", net.JoinHostPort(ip, "22"), gcePortWait)
	if err == nil {
		_ = conn.Close()
		entry.port, entry.ended = gcePortOpen, &now
		out["port"], out["reason"] = gcePortOpen, "Port 22 is open on "+entry.name+" ("+ip+")."
		return
	}
	var timeout net.Error
	refusedOnly := !errors.As(err, &timeout) || !timeout.Timeout()
	if refusedOnly || now.Sub(entry.running) < gcePortPatience {
		entry.port = gcePortChecking
		out["port"], out["reason"] = gcePortChecking, "Checking that port 22 is open on "+entry.name+"."
		return
	}
	entry.port, entry.ended = gcePortClosed, &now
	out["port"] = gcePortClosed
	out["reason"] = "Port 22 is closed on network ‘" + network + "’."
	out["action"] = "An admin opens port 22 to the VMs with the network tag " + gceNetworkTag + ", then Check Again."
	out["command"] = FirewallCommand(g.project, network)
}

// reuse is a make of a name whose labelled VM exists (Making.Reuse): with the same first-boot
// command, the VM is the one an earlier try made; with a new one (Re-run, spec §6), the VM gets
// the new startup script and restarts, so it sets up again with the new join code.
func (g *gce) reuse(p *Provider, w *Workspace, values map[string]string) ([]string, error) {
	name := w.Name
	found := "Found " + name + ", which an earlier try made: it is used, and no second one is made."
	zone := w.Values["zone"]
	if zone == "" {
		zone = g.zone
	}
	vm, err := g.instance(p, zone, name)
	if err != nil {
		return nil, err
	}
	if vm == nil {
		return nil, Failure{Reason: name + " was listed, but Google has no VM of that name in " + zone + " now. Refresh, then make it again."}
	}
	firstBoot := values["firstBoot"]
	id := firstBootID(firstBoot)
	if firstBoot == "" || vm.item(gceFirstBootKey) == id {
		return []string{found}, nil
	}
	values["zone"], values["firstBootId"] = zone, id
	items := g.metadataWith(vm, values)
	instance := g.compute + "/zones/" + url.PathEscape(zone) + "/instances/" + url.PathEscape(name)
	answer, err := p.call(&Request{Method: http.MethodPost, URL: instance + "/setMetadata", Google: g.auth,
		Body: map[string]any{"fingerprint": vm.Metadata.Fingerprint, "items": items}}, nil, p.Timing.Quick,
		"giving "+name+" its new set-up")
	if err != nil {
		return nil, err
	}
	if err := g.settled(p, answer, values, "Google didn't give "+name+" its new set-up"); err != nil {
		return nil, err
	}
	said := []string{"Found " + name + ", which an earlier make made: it is set up again on the same VM, with a new join code. No second VM is made."}
	restart := ""
	switch vm.Status {
	case "RUNNING":
		restart, said[0] = "reset", said[0]+" Restarted it."
	case "TERMINATED", "STOPPED":
		restart, said[0] = "start", said[0]+" Started it."
	case "SUSPENDED":
		restart, said[0] = "resume", said[0]+" Resumed it."
	}
	operation := ""
	if restart != "" {
		answer, err := p.call(&Request{Method: http.MethodPost, URL: instance + "/" + restart, Google: g.auth}, nil, p.Timing.Quick,
			"restarting "+name)
		if err != nil {
			return nil, err
		}
		var op gceOperation
		_ = json.Unmarshal(answer, &op) // an answer that is not an operation names none
		operation = op.Name
	}
	g.mu.Lock()
	g.keep(&gceProgress{name: name, zone: zone, operation: operation, stage: gceStarting})
	g.mu.Unlock()
	return said, nil
}

// metadataWith is the VM's metadata with the make's items (the startup script, the keys and
// the first-boot hash) filled in with values, in place of the ones it had; the VM's other
// items stay.
func (g *gce) metadataWith(vm *gceInstance, values map[string]string) []any {
	filled, _ := fillBody(g.metadata, values).([]any)
	ours := map[string]bool{}
	for _, item := range filled {
		if key, _ := item.(map[string]any)["key"].(string); key != "" {
			ours[key] = true
		}
	}
	items := []any{}
	for _, item := range vm.Metadata.Items {
		if !ours[item.Key] {
			items = append(items, map[string]any{"key": item.Key, "value": item.Value})
		}
	}
	return append(items, filled...)
}

// settled waits a short time for an operation, and says its error, when it has one.
func (g *gce) settled(p *Provider, answer []byte, values map[string]string, doing string) error {
	var op gceOperation
	_ = json.Unmarshal(answer, &op) // an answer that is not an operation is taken as accepted
	if op.Status != "DONE" && gceNameOK.MatchString(op.Name) {
		if waited, ok := g.wait(p, op.Name, values); ok {
			op = waited
		}
	}
	if op.Error == nil || len(op.Error.Errors) == 0 {
		return nil
	}
	first := op.Error.Errors[0]
	return Failure{Reason: doing + ": " + first.Message + " (" + first.Code + ").", Status: http.StatusBadRequest}
}
