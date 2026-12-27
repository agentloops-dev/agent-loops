package controlplane

import (
	"encoding/json"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// required is the least the control plane needs of a peer to route for it (#1748,
// docs/explanation/versions.md). It moves only when an old capability number is removed.
var required = wire.RequiredCapabilities{
	Host:   []string{wire.CapHostWire1},
	Client: []string{wire.CapClientWire1},
}

// wrongProtocolVersion is DaemonAPI.Failure.wrongProtocolVersion.
const wrongProtocolVersion = wire.FailureWrongProtocolVersion

// capabilities is the control plane's own list: it answers the registered machine group methods and the rest of control.openrpc.json.
func capabilities() []string {
	return wire.Served(wire.ControlCapabilities, wire.ControlNotifications, func(method string) bool {
		return !strings.HasPrefix(method, "machineGroups/") || own[method]
	},
		wire.DeclaredCapabilities["control"]...)
}

// clientRefusal is what each call of a client without the required set is answered with:
// -32008, with what it is missing and the version to update to. Nil for a client that has
// the set, or that says no list at all, as one older than #1748 does. A team's refusal of a
// client from before the team tier (#1763) is gone with teams (#10657).
func clientRefusal(list []string, version string) *RPCError {
	if list != nil {
		if missing := wire.Missing(list, required.Client); missing != nil {
			data, _ := json.Marshal(map[string]any{"missing": missing, "update": version})
			return &RPCError{Code: wrongProtocolVersion, Message: "This app needs an update to work with this control plane.", Data: data}
		}
	}
	return nil
}

// refusedOld answers a request from a client too old for this control plane (#1748), and
// says so; control/status still goes, so the client can say what to do.
func (r *Router) refusedOld(sessionID, host, msg string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.clients[sessionID]
	if s == nil {
		return false
	}
	refusal := clientRefusal(s.capabilities, r.version)
	if refusal == nil {
		return false
	}
	m, ok := decode(msg)
	if !ok || !m.isRequest() || m.Method == "control/status" {
		return false
	}
	r.writeLocked(sessionID, wrap(host, replyError(m.ID, refusal)))
	return true
}

// SetNeedsUpdate says a connected host is too old for this control plane, from its version
// to this one's; with from and to empty, that it is not, any more.
func (r *Router) SetNeedsUpdate(host, from, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hosts[host] == nil {
		return
	}
	if from == "" && to == "" {
		if r.states[host].State == "needsUpdate" {
			r.setStateLocked(host, &hostState{State: "online"})
		}
		return
	}
	r.setStateLocked(host, &hostState{State: "needsUpdate", From: from, To: to})
}

// updateTo is the control plane's version when a host's is older (#8172), for Update…:
// a host with every capability can still be behind on a fix, and a development build does
// not update itself. Nil when the host is as new or newer, or when either version is not
// a semantic version. A pre-release is older than its release, and its numbered parts
// go by number (0.19.1-dev.1035 before 0.19.1-dev.1109); build metadata (+g…) is not compared.
func updateTo(host, plane string) *string {
	h, p := "v"+strings.TrimPrefix(host, "v"), "v"+strings.TrimPrefix(plane, "v")
	if !semver.IsValid(h) || !semver.IsValid(p) || semver.Compare(h, p) >= 0 {
		return nil
	}
	return &plane
}

// hostCapabilities is the list a host said in its last machine/hello, kept beside the record's
// own fields as its implementation is; nil for a host older than #1748.
func hostCapabilities(h *records.MachineRecord) []string {
	raw, ok := h.Extra["capabilities"]
	if !ok {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}

// hostMaturity is the levels of a host's capabilities that are not GA, as it said them in its
// last machine/hello (#6579); nil for a host older than that, so a client reads its own list.
func hostMaturity(h *records.MachineRecord) wire.Maturity {
	raw, ok := h.Extra["maturity"]
	if !ok {
		return nil
	}
	var levels wire.Maturity
	if json.Unmarshal(raw, &levels) != nil || levels == nil {
		return nil
	}
	return levels
}

// withCapabilities is the record with the list and the levels a host said, or without each
// one it said none of.
func withCapabilities(h records.MachineRecord, list []string, levels wire.Maturity) records.MachineRecord { //nolint:gocritic // hugeParam: it changes its own copy
	extra := records.Extra{}
	for k, v := range h.Extra {
		if k != "capabilities" && k != "maturity" {
			extra[k] = v
		}
	}
	if list != nil {
		extra["capabilities"], _ = json.Marshal(list)
	}
	if levels != nil {
		extra["maturity"], _ = json.Marshal(levels)
	}
	if len(extra) == 0 {
		extra = nil
	}
	h.Extra = extra
	return h
}

// noteCapabilities settles a host's state from the list it said: needsUpdate when it lacks
// a required capability, and online again when it no longer does.
func (m *Methods) noteCapabilities(host string, list []string, version string) {
	if list == nil {
		m.router.SetNeedsUpdate(host, "", "")
		return
	}
	if missing := wire.Missing(list, required.Host); missing != nil {
		m.router.SetNeedsUpdate(host, version, m.s.cfg.Version)
		m.s.log("control: host " + host + " needs an update: " + strings.Join(missing, ", "))
		return
	}
	m.router.SetNeedsUpdate(host, "", "")
}

// SetVersion is the version a client too old for this control plane is told to update to.
func (r *Router) SetVersion(version string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.version = version
}
