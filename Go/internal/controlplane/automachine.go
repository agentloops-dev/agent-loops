package controlplane

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Auto picks a machine for a new session (#5374, epic #5372, specs/5373-auto-machine). The
// control plane holds each machine's capacity (pushed in machine/capacity), its folders
// (projects/joined) and the person's last start, so it decides; a client draws the answer.

// capacityTrusted is how old a pushed figure may be before Auto stops trusting it: the
// machine then counts as ok, last among the ok ones.
const capacityTrusted = 2 * time.Minute

// runtimePatience is how long Auto waits for a machine's runtimes/list.
const runtimePatience = 3 * time.Second

// pushPatience is how long Auto waits for a machine's machine/pushReady, which may ask the
// forge (gh auth status).
const pushPatience = 10 * time.Second

type capacityNote struct {
	level   wire.CapacityLevel
	load5   *float64
	reasons []wire.CapacityReason
	at      time.Time
}

// autoBook is what Auto keeps, in memory: each machine's last capacity push, and the
// machine each person last started each project on.
type autoBook struct {
	autoMu   sync.Mutex
	capacity map[string]capacityNote
	lastUsed map[string]string
	// runtimeReady is set by tests; nil asks the machine.
	runtimeReady func(host, runtime string) bool
	// pushReady is set by tests: what host lacks to push folder, "" for nothing; nil asks
	// the machine.
	pushReady func(host string, folder wire.URL) string
}

func lastUsedKey(person, project string) string { return person + "\x00" + project }

func (b *autoBook) noteCapacity(host string, r wire.CapacityReport, now time.Time) {
	b.autoMu.Lock()
	defer b.autoMu.Unlock()
	if b.capacity == nil {
		b.capacity = map[string]capacityNote{}
	}
	b.capacity[host] = capacityNote{level: r.Level, load5: r.LoadPerCore5, reasons: capacityReportReasons(r.Reasons), at: now}
}

func capacityReportReasons(values []wire.CapacityReason) []wire.CapacityReason {
	var out []wire.CapacityReason
	for _, reason := range values {
		switch reason {
		case wire.CapacityReasonCpu, wire.CapacityReasonMemory, wire.CapacityReasonDisk:
			if !slices.Contains(out, reason) {
				out = append(out, reason)
			}
		}
	}
	return out
}

func (b *autoBook) capacityOf(host string) (capacityNote, bool) {
	b.autoMu.Lock()
	defer b.autoMu.Unlock()
	n, ok := b.capacity[host]
	return n, ok
}

func (b *autoBook) forgetCapacity(host string) {
	b.autoMu.Lock()
	delete(b.capacity, host)
	b.autoMu.Unlock()
}

func (b *autoBook) noteStart(person, project, host string) {
	b.autoMu.Lock()
	defer b.autoMu.Unlock()
	if b.lastUsed == nil {
		b.lastUsed = map[string]string{}
	}
	b.lastUsed[lastUsedKey(person, project)] = host
}

func (b *autoBook) lastStart(person, project string) string {
	b.autoMu.Lock()
	defer b.autoMu.Unlock()
	return b.lastUsed[lastUsedKey(person, project)]
}

// autoMachine is one of the person's machines as Auto sees it.
type autoMachine struct {
	ID, Name string
	// OS is its os in wire.NormalOS form, "" when not known (#8196).
	OS           string
	HasFolder    bool
	Online       bool
	RuntimeReady bool
	// Push is its folder of the project and whether it can push there (#10662); nil when
	// it has no folder.
	Push *autoPush
	// Level and Load5 are the last push; Heard is when, zero for none.
	Level wire.CapacityLevel
	Load5 *float64
	Heard time.Time
}

// autoPush is a machine's folder of the project, for machine/pushReady, and what it lacks to
// push to the project's forge (#10662): "" when it can or did not say.
type autoPush struct {
	Folder wire.URL
	Cannot string
}

// cannotPush is what m lacks to push, "" when it can or did not say.
func (m *autoMachine) cannotPush() string {
	if m.Push == nil {
		return ""
	}
	return m.Push.Cannot
}

// known is whether the machine has a figure Auto trusts.
func (m *autoMachine) known(now time.Time) bool {
	return m.Level != "" && !m.Heard.IsZero() && now.Sub(m.Heard) <= capacityTrusted
}

func (m *autoMachine) tier(now time.Time) wire.CapacityLevel {
	if !m.known(now) {
		return wire.CapacityLevelOk
	}
	return m.Level
}

var tierOrder = map[wire.CapacityLevel]int{wire.CapacityLevelOk: 0, wire.CapacityLevelNear: 1, wire.CapacityLevelFull: 2}

// autoPick is the rule of specs/5373-auto-machine as a pure function: from the person's
// machines, the one the person last started this project on ("" for none), the runtime
// asked for and the os asked for (wire.NormalOS form, "" for any; #8196), the pick or why
// none fits.
func autoPick(machines []autoMachine, lastUsed, runtime, os string, now time.Time) wire.AutoMachinePick {
	var withFolder []autoMachine
	for _, m := range machines {
		if m.HasFolder {
			withFolder = append(withFolder, m)
		}
	}
	single := len(withFolder) == 1
	none := func(why wire.AutoMachineNone, text string, offline []string) wire.AutoMachinePick {
		out := wire.AutoMachinePick{None: &why, Text: &text, Single: &single}
		if offline != nil {
			out.Offline = offline
		}
		return out
	}
	if len(withFolder) == 0 {
		return none(wire.AutoMachineNoneNoFolder, "No machine has this project. Add a folder on one.", nil)
	}
	if os != "" {
		// Only machines of that os are candidates (#8196); one whose os is not known never is.
		var ofOS []autoMachine
		for _, m := range withFolder {
			if m.OS == os {
				ofOS = append(ofOS, m)
			}
		}
		if len(ofOS) == 0 {
			return none(wire.AutoMachineNoneNoOS, noOSText(os, withFolder), nil)
		}
		withFolder = ofOS
	}
	var online []autoMachine
	var offline []string
	for _, m := range withFolder {
		if m.Online {
			online = append(online, m)
		} else {
			offline = append(offline, m.Name)
		}
	}
	if len(online) == 0 {
		slices.Sort(offline)
		return none(wire.AutoMachineNoneOffline, "Every machine with this project is offline: "+strings.Join(offline, ", ")+".", offline)
	}
	var cands []autoMachine
	for _, m := range online {
		if m.RuntimeReady {
			cands = append(cands, m)
		}
	}
	if len(cands) == 0 {
		if runtime == "auto" {
			return none(wire.AutoMachineNoneNoRuntime, "No machine with this project has a runtime ready. Sign in to a runtime with available allowance.", nil)
		}
		return none(wire.AutoMachineNoneNoRuntime, "No machine with this project has "+runtime+" installed and signed in.", nil)
	}
	// A machine that cannot push to the project's forge cannot land a lane's work (#10662).
	cands, cannot := thosePushing(cands)
	if len(cands) == 0 {
		return none(wire.AutoMachineNoneNoPush, cannot, nil)
	}
	best := slices.MinFunc(cands, func(a, b autoMachine) int { return compareAutoMachines(&a, &b, lastUsed, now) })
	tier := best.tier(now)
	out := wire.AutoMachinePick{Machine: new(wire.MachineRef), MachineName: &best.Name, Tier: &tier, Single: &single}
	*out.Machine = wire.MachineRef(best.ID)
	if best.OS != "" {
		pickOS := wire.MachineOS(best.OS)
		out.Os = &pickOS
	}
	var load string
	if best.known(now) && best.Load5 != nil {
		out.LoadPerCore = best.Load5
		load = fmt.Sprintf("load %.1f per core", *best.Load5)
	}
	reason := wire.AutoMachineReasonLeastLoaded
	if best.ID == lastUsed {
		reason = wire.AutoMachineReasonLastUsed
	}
	out.Reason = &reason
	text := "Auto chose " + best.Name + ": " + autoPickWhy(tier, reason, load)
	out.Text = &text
	return out
}

// thosePushing is the machines that can push, or none and the sentence that names what each
// lacks (#10662).
func thosePushing(cands []autoMachine) ([]autoMachine, string) {
	var pushes []autoMachine
	var cannot []string
	for i := range cands {
		if why := cands[i].cannotPush(); why != "" {
			cannot = append(cannot, cands[i].Name+": "+strings.TrimSuffix(why, "."))
		} else {
			pushes = append(pushes, cands[i])
		}
	}
	if len(pushes) > 0 {
		return pushes, ""
	}
	slices.Sort(cannot)
	return nil, "No machine with this project can push to its forge. " + strings.Join(cannot, "; ") +
		". Sign in to the forge there (a connection, a git credential helper or gh auth login), or name another machine."
}

// osNames are the words a person reads for each os (#8194: macOS, Linux, Windows).
var osNames = map[string]string{wire.OSDarwin: "macOS", wire.OSLinux: "Linux", wire.OSWindows: "Windows"}

// noOSText is Auto's sentence when no machine with the project runs os (#8196): it names the
// ones that do, so the person or agent can ask again.
func noOSText(os string, withFolder []autoMachine) string {
	var have []string
	for _, m := range withFolder {
		if name, ok := osNames[m.OS]; ok && !slices.Contains(have, name) {
			have = append(have, name)
		}
	}
	text := "No " + osNames[os] + " machine has this project. The machines that have it "
	switch len(have) {
	case 0:
		return text + "have not said which OS they run."
	case 1:
		return text + "run " + have[0] + " only."
	}
	slices.Sort(have)
	return text + "run " + strings.Join(have[:len(have)-1], ", ") + " and " + have[len(have)-1] + "."
}

// compareAutoMachines orders two machines for Auto, the better first: the lower capacity
// tier, then the machine last used, then one with a trusted load, the lower load, the name.
func compareAutoMachines(a, b *autoMachine, lastUsed string, now time.Time) int {
	if c := cmp.Compare(tierOrder[a.tier(now)], tierOrder[b.tier(now)]); c != 0 {
		return c
	}
	if c := cmp.Compare(b2i(a.ID != lastUsed), b2i(b.ID != lastUsed)); c != 0 {
		return c
	}
	// A machine with no trusted figure is last among those in its tier.
	if c := cmp.Compare(b2i(!a.known(now) || a.Load5 == nil), b2i(!b.known(now) || b.Load5 == nil)); c != 0 {
		return c
	}
	if a.known(now) && b.known(now) && a.Load5 != nil && b.Load5 != nil {
		if c := cmp.Compare(*a.Load5, *b.Load5); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.Name, b.Name)
}

// autoPickWhy is the words after "Auto chose <name>: ", from the pick's tier, its reason and
// its load ("" when not known).
func autoPickWhy(tier wire.CapacityLevel, reason wire.AutoMachineReason, load string) string {
	switch {
	case tier == wire.CapacityLevelOk && reason == wire.AutoMachineReasonLastUsed:
		return "you last started here."
	case tier == wire.CapacityLevelOk && load != "":
		return "least busy, " + load + "."
	case tier == wire.CapacityLevelOk:
		return "least busy."
	}
	how := "near capacity"
	if tier == wire.CapacityLevelFull {
		how = "at capacity"
	}
	lead := "the least busy"
	if reason == wire.AutoMachineReasonLastUsed {
		lead = "you last started here"
	}
	text := lead + ", though " + how
	if load != "" {
		text += " (" + load + ")"
	}
	return text + "."
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// previewStart is sessions/previewStart: what Auto would pick for the caller now.
func (m *Methods) previewStart(ctx context.Context, request wire.AutoMachineRequest, from Caller) (wire.AutoMachinePick, error) {
	person := m.callerPerson(from)
	if !wire.ValidProjectID(request.Project) {
		return wire.AutoMachinePick{}, fail(invalidParams, "%q is not a project id.", request.Project)
	}
	os, err := autoOS(request.Os)
	if err != nil {
		return wire.AutoMachinePick{}, err
	}
	joined, err := m.s.joinedFolders(ctx)
	if err != nil {
		return wire.AutoMachinePick{}, err
	}
	now := time.Now()
	var machines []autoMachine
	hosts := m.records.Hosts()
	for i := range hosts {
		h := &hosts[i]
		if slices.Contains(request.ExcludeMachines, wire.MachineRef(h.ID)) {
			continue
		}
		am := autoMachine{ID: h.ID, Name: h.Name}
		am.OS, _ = h.OSArch()
		for _, f := range joined[h.ID] {
			if f.Project == request.Project {
				am.HasFolder, am.Push = true, &autoPush{Folder: f.Folder}
				break
			}
		}
		if am.HasFolder {
			state, _ := m.router.State(h.ID)
			am.Online = state.online()
			if n, ok := m.s.capacityOf(h.ID); ok {
				am.Level, am.Load5, am.Heard = n.level, n.load5, n.at
			}
		}
		machines = append(machines, am)
	}
	m.s.fillRuntimes(machines, request.RuntimeID, os)
	return autoPick(machines, m.s.lastStart(person, request.Project), request.RuntimeID, os, now), nil
}

// autoOS is the os an Auto request asks for, in wire.NormalOS form (macos is darwin), "" for
// any; an os that is not one of the three is refused, not read as any (#8196).
func autoOS(given *string) (string, error) {
	if given == nil || strings.TrimSpace(*given) == "" {
		return "", nil
	}
	if os := wire.NormalOS(*given); os != "" {
		return os, nil
	}
	return "", fail(invalidParams, "%q is not an OS Auto knows: say darwin, linux or windows.", *given)
}

// fillRuntimes asks each online machine with the folder whether the runtime is installed
// and signed in there, all at once, and each that has it whether it can push (#10662). With an os ("" for any), it asks only machines of that
// os: autoPick never picks another, so asking one is a wasted runtimes/list (#8385).
func (s *Service) fillRuntimes(machines []autoMachine, runtime, os string) {
	var wg sync.WaitGroup
	for i := range machines {
		if !machines[i].HasFolder || !machines[i].Online || (os != "" && machines[i].OS != os) {
			continue
		}
		wg.Add(1)
		go func(m *autoMachine) {
			defer wg.Done()
			m.RuntimeReady = s.runtimeReadyOn(m.ID, runtime)
			if m.RuntimeReady && m.Push != nil {
				m.Push.Cannot = s.cannotPushOn(m.ID, m.Push.Folder)
			}
		}(&machines[i])
	}
	wg.Wait()
}

func (s *Service) runtimeReadyOn(host, runtime string) bool {
	if s.autoBook.runtimeReady != nil {
		return s.autoBook.runtimeReady(host, runtime)
	}
	reply := s.router.Ask(host, "runtimes/list", map[string]any{}, runtimePatience)
	if reply == nil {
		return false
	}
	var list []wire.RuntimeStatus
	if json.Unmarshal(reply.Result, &list) != nil {
		return false
	}
	for i := range list {
		r := &list[i]
		if runtime == "auto" && hostsetup.RuntimeCanRun(r) {
			return true
		}
		if r.Runtime.ID == runtime && r.Availability.Available != nil {
			return true
		}
	}
	return false
}

// cannotPushOn is what host lacks to push folder to its forge (machine/pushReady, #10662),
// "" when it can. A machine that does not answer, or is older than the method, did not say:
// "" too, so Auto picks as it did before.
func (s *Service) cannotPushOn(host string, folder wire.URL) string {
	if s.pushReady != nil {
		return s.pushReady(host, folder)
	}
	if folder == "" {
		return ""
	}
	reply := s.router.Ask(host, wire.CallMachinePushReady.Name, wire.PushReadyRequest{Folder: folder}, pushPatience)
	if reply == nil || len(reply.Error) > 0 {
		return ""
	}
	var ready wire.PushReady
	if json.Unmarshal(reply.Result, &ready) != nil || ready.Ready {
		return ""
	}
	if ready.Missing != nil && strings.TrimSpace(*ready.Missing) != "" {
		return strings.TrimSpace(*ready.Missing)
	}
	return "it has no credential for its forge."
}

// noteStarted records, for Auto's rank 1, the machine a person started a session on: an
// agents/start on a host whose cwd is in one of its folders of a project.
func (s *Service) noteStarted(person, host string, params json.RawMessage) {
	var start struct {
		Cwd string `json:"cwd"`
	}
	if person == "" || json.Unmarshal(params, &start) != nil || start.Cwd == "" {
		return
	}
	joined, err := s.joinedFolders(context.Background())
	if err != nil {
		return
	}
	for _, f := range joined[host] {
		folder := strings.TrimSuffix(string(f.Folder), "/")
		if start.Cwd == string(f.Folder) || start.Cwd == folder || strings.HasPrefix(start.Cwd, folder+"/") {
			s.noteStart(person, f.Project, host)
			return
		}
	}
}
