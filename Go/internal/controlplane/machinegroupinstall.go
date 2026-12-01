package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine group installs (#7971): after the group's owner approves, the provider's carrying
// machine installs agentsd on each running member with no machine, over its own ssh, with a
// host code that works once and makes the member the owner's machine in the group. The
// control plane keeps no ssh key and no provider token.

const (
	// groupInstallsAtOnce is how many member installs one carrying machine runs at a time.
	groupInstallsAtOnce = 4
	// groupInstallTries is how many times a failed install is tried, one list apart, before
	// the member shows Install failed with Try Again.
	groupInstallTries = 3
	// groupInstallFailureLines is how much of a failed install the member keeps.
	groupInstallFailureLines = 20
)

// A member's install state.
const (
	memberInstallWaiting    = "waiting"
	memberInstallInstalling = "installing"
	memberInstallFailed     = "failed"
	memberInstallInstalled  = "installed"
)

// groupRun is one member's install on this copy: whether it runs, its tries since the
// approval or Try Again, and the host code of the try that runs.
type groupRun struct {
	running bool
	tries   int
	code    string
}

// groupRuns is the member installs this copy runs. A group's generation goes up when its
// approval stops or changes: a run of an older generation keeps nothing it finds.
type groupRuns struct {
	mu       sync.Mutex
	runs     map[string]*groupRun
	gen      map[string]int
	carriers map[string]chan struct{}
}

func groupRunKey(group, member string) string { return group + "\x00" + member }

func (r *groupRuns) run(group, member string) *groupRun {
	if r.runs == nil {
		r.runs = map[string]*groupRun{}
	}
	key := groupRunKey(group, member)
	if r.runs[key] == nil {
		r.runs[key] = &groupRun{}
	}
	return r.runs[key]
}

func (r *groupRuns) generation(group string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gen[group]
}

// carrier is the slots of one carrying machine.
func (r *groupRuns) carrier(machine string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.carriers == nil {
		r.carriers = map[string]chan struct{}{}
	}
	if r.carriers[machine] == nil {
		r.carriers[machine] = make(chan struct{}, groupInstallsAtOnce)
	}
	return r.carriers[machine]
}

// stop ends the group's runs: a later answer is not kept, and the host codes of the tries
// that run are given back for this copy to void.
func (r *groupRuns) stop(group string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gen == nil {
		r.gen = map[string]int{}
	}
	r.gen[group]++
	var codes []string
	prefix := group + "\x00"
	for key, run := range r.runs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if run.code != "" {
			codes = append(codes, run.code)
			run.code = ""
		}
		run.tries = 0
		if !run.running {
			delete(r.runs, key)
		}
	}
	return codes
}

// sshUser is a user name that ssh and a Linux machine both take.
var sshUser = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)

func validGroupSSH(ssh wire.MachineGroupSSH) error {
	if !sshUser.MatchString(ssh.User) {
		return fail(invalidParams, "Say the user that ssh signs in to each member as, such as root or ubuntu.")
	}
	if ssh.Port != nil && (*ssh.Port < 1 || *ssh.Port > 65535) {
		return fail(invalidParams, "Choose an ssh port from 1 to 65535.")
	}
	return nil
}

// memberDestination is how the carrying machine's ssh reaches a member.
func memberDestination(ssh wire.MachineGroupSSH, address string) string {
	if ssh.Port == nil || *ssh.Port == 22 {
		return ssh.User + "@" + address
	}
	return fmt.Sprintf("ssh://%s@%s", ssh.User, net.JoinHostPort(address, fmt.Sprint(*ssh.Port)))
}

// sameApproval says whether two approvals are the same one.
func sameApproval(a, b *wire.MachineGroupInstallApproval) bool {
	return a != nil && b != nil && a.ApprovedBy == b.ApprovedBy && a.ApprovedAt.Time().Equal(b.ApprovedAt.Time()) &&
		a.NewMembers == b.NewMembers && a.SSH.User == b.SSH.User && deref(a.SSH.Port) == deref(b.SSH.Port)
}

// ownGroupFor is the group, for its owner only: only the owner approves its install.
func (m *Methods) ownGroupFor(ctx context.Context, id, person string) (*records.MachineGroupRecord, error) {
	group, err := m.machineGroupFor(ctx, id, person)
	if err != nil {
		return nil, err
	}
	if group.Owner != person {
		return nil, fail(notPermitted, "Only the group's owner can approve, stop or try its install.")
	}
	return group, nil
}

// lockOwnGroup is the group at rev, for its owner, with groupSync held; on an error the
// lock is not held.
func (m *Methods) lockOwnGroup(ctx context.Context, id string, rev int64, person string) (*records.MachineGroupRecord, error) {
	m.s.groupSync.Lock()
	group, err := m.ownGroupFor(ctx, id, person)
	if err == nil && (rev <= 0 || rev != group.Rev) {
		err = fail(invalidParams, "This group changed. Look at it again.")
	}
	if err != nil {
		m.s.groupSync.Unlock()
		return nil, err
	}
	return group, nil
}

// approveMachineGroupInstall is machineGroups/approveInstall: the owner's approval to install
// agentsd on each member that has no machine now, and with newMembers on each that joins
// later. A new approval replaces the last: the installs of the last one stop first.
func (m *Methods) approveMachineGroupInstall(ctx context.Context, request wire.MachineGroupApproveInstall, person string) (wire.MachineGroup, error) {
	if err := validGroupSSH(request.SSH); err != nil {
		return wire.MachineGroup{}, err
	}
	if m.s.groupInstaller == nil {
		return wire.MachineGroup{}, m.s.providersOff()
	}
	group, err := m.lockOwnGroup(ctx, request.ID, request.Rev, person)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	replaced := group.Install != nil
	group.Install = &wire.MachineGroupInstallApproval{ApprovedBy: person, ApprovedAt: wire.DateOf(m.s.now()),
		NewMembers: request.NewMembers, SSH: request.SSH}
	stamp := wire.DateOf(m.s.now())
	for i := range group.Members {
		member := &group.Members[i]
		if member.Machine == nil && member.MissingSince == nil && installState(*member) != memberInstallInstalled {
			member.Install = &wire.MachineGroupMemberInstall{State: memberInstallWaiting, At: stamp}
		}
	}
	saved, err := m.s.machineGroups.Put(ctx, *group, request.Rev)
	if err := groupWriteRefusal(err); err != nil {
		m.s.groupSync.Unlock()
		return wire.MachineGroup{}, err
	}
	m.s.groupSync.Unlock()
	if replaced {
		m.s.voidGroupRuns(ctx, saved.ID)
	}
	m.s.announce("machineGroupInstallApproved", saved.ID, person)
	m.s.machineGroupChanged(*saved)
	m.s.queueGroupInstalls(ctx, saved.ID)
	if now, err := m.s.machineGroups.Get(ctx, saved.ID); err == nil && now != nil {
		saved = now
	}
	return machineGroupPage(saved.MachineGroup, nil, nil)
}

// stopMachineGroupInstall is machineGroups/stopInstall: no install starts from now, and the
// tries that run are stopped, with their host codes voided. The installed members stay.
func (m *Methods) stopMachineGroupInstall(ctx context.Context, request wire.MachineGroupRevision, person string) (wire.MachineGroup, error) {
	group, err := m.lockOwnGroup(ctx, request.ID, request.Rev, person)
	if err != nil {
		return wire.MachineGroup{}, err
	}
	group.Install = nil
	for i := range group.Members {
		if state := installState(group.Members[i]); state != "" && state != memberInstallInstalled {
			group.Members[i].Install = nil
		}
	}
	saved, err := m.s.machineGroups.Put(ctx, *group, request.Rev)
	if err := groupWriteRefusal(err); err != nil {
		m.s.groupSync.Unlock()
		return wire.MachineGroup{}, err
	}
	m.s.groupSync.Unlock()
	m.s.voidGroupRuns(ctx, saved.ID)
	m.s.announce("machineGroupInstallStopped", saved.ID, person)
	m.s.machineGroupChanged(*saved)
	return machineGroupPage(saved.MachineGroup, nil, nil)
}

// installMachineGroupMemberAgain is machineGroups/installAgain: Try Again on one member,
// with its tries counted from none. A member whose install runs is left to it.
func (m *Methods) installMachineGroupMemberAgain(ctx context.Context, request wire.MachineGroupInstallAgain, person string) (any, error) {
	m.s.groupSync.Lock()
	group, err := m.ownGroupFor(ctx, request.ID, person)
	if err != nil {
		m.s.groupSync.Unlock()
		return nil, err
	}
	if group.Install == nil {
		m.s.groupSync.Unlock()
		return nil, fail(invalidParams, "Approve the group's install first.")
	}
	index := -1
	for i, member := range group.Members {
		if member.ProviderId == request.Member {
			index = i
		}
	}
	if index < 0 || group.Members[index].MissingSince != nil {
		m.s.groupSync.Unlock()
		return nil, fail(invalidParams, "This group has no member with that ID.")
	}
	member := &group.Members[index]
	if member.Machine != nil {
		m.s.groupSync.Unlock()
		return nil, fail(invalidParams, "This member is a machine already.")
	}
	m.s.groupRuns.mu.Lock()
	run := m.s.groupRuns.run(group.ID, member.ProviderId)
	running := run.running
	if !running {
		run.tries = 0
	}
	m.s.groupRuns.mu.Unlock()
	if running {
		m.s.groupSync.Unlock()
		return map[string]any{}, nil
	}
	member.Install = &wire.MachineGroupMemberInstall{State: memberInstallWaiting, At: wire.DateOf(m.s.now())}
	saved, err := m.s.machineGroups.Put(ctx, *group, group.Rev)
	m.s.groupSync.Unlock()
	if err := groupWriteRefusal(err); err != nil {
		return nil, err
	}
	m.s.announce("machineGroupMemberInstallAgain", saved.ID, person)
	m.s.machineGroupChanged(*saved)
	m.s.queueGroupInstalls(ctx, saved.ID)
	return map[string]any{}, nil
}

func installState(member wire.MachineGroupMember) string {
	if member.Install == nil {
		return ""
	}
	return member.Install.State
}

// voidGroupRuns stops the group's runs and voids the host codes they hold, so a try that
// ends after the stop joins nothing.
func (s *Service) voidGroupRuns(ctx context.Context, group string) {
	for _, id := range s.groupRuns.stop(group) {
		if _, err := s.codes.Void(ctx, id); err != nil {
			s.log("machine groups: could not void a member's host code: " + err.Error())
		}
	}
}

// wantsInstall says whether the approval installs on the member now: a member with no
// machine that is not gone, which the approval named, or which joined later when it takes
// new members, and whose failed tries are not used up.
func wantsInstall(approval wire.MachineGroupInstallApproval, member wire.MachineGroupMember, run groupRun) bool {
	if member.Machine != nil || member.MissingSince != nil || run.running {
		return false
	}
	switch installState(member) {
	case memberInstallWaiting, memberInstallInstalling:
		return true
	case memberInstallFailed:
		return run.tries > 0 && run.tries < groupInstallTries
	case "":
		return approval.NewMembers
	}
	return false
}

// groupInstall is one member install that queueGroupInstalls starts.
type groupInstall struct {
	member      wire.MachineGroupMember
	approval    wire.MachineGroupInstallApproval
	generation  int
	destination string
}

// queueGroupInstalls starts the installs that the group's approval wants now: after the
// approval, after each list, and after Try Again. A member that is not running or has no
// address waits for a later list.
func (s *Service) queueGroupInstalls(ctx context.Context, id string) {
	if s.groupInstaller == nil {
		return
	}
	s.groupSync.Lock()
	group, err := s.machineGroups.Get(ctx, id)
	if err != nil || group == nil || group.Install == nil || group.Forgotten != nil && *group.Forgotten {
		s.groupSync.Unlock()
		return
	}
	approval := *group.Install
	generation := s.groupRuns.generation(id)
	stamp := wire.DateOf(s.now())
	var starts []groupInstall
	changed := false
	s.groupRuns.mu.Lock()
	for i := range group.Members {
		member := &group.Members[i]
		run := s.groupRuns.run(group.ID, member.ProviderId)
		if !wantsInstall(approval, *member, *run) {
			continue
		}
		if installState(*member) != memberInstallWaiting {
			member.Install = &wire.MachineGroupMemberInstall{State: memberInstallWaiting, At: stamp}
			changed = true
		}
		if member.State != "running" || member.Address == nil || *member.Address == "" {
			continue
		}
		run.running = true
		starts = append(starts, groupInstall{member: *member, approval: approval, generation: generation,
			destination: memberDestination(approval.SSH, *member.Address)})
	}
	s.groupRuns.mu.Unlock()
	saved := group
	if changed {
		saved, err = s.machineGroups.Put(ctx, *group, group.Rev)
	}
	s.groupSync.Unlock()
	if err != nil {
		// The next list queues them again.
		s.groupRuns.mu.Lock()
		for _, start := range starts {
			s.groupRuns.run(id, start.member.ProviderId).running = false
		}
		s.groupRuns.mu.Unlock()
		s.log("machine groups: could not queue the installs of " + id + ": " + err.Error())
		return
	}
	if changed {
		s.machineGroupChanged(*saved)
	}
	carrier := s.groupRuns.carrier(s.groupInstaller.GroupCarrier(saved.Provider))
	for _, start := range starts {
		// A try outlives the call that queued it.
		go s.runGroupInstall(context.WithoutCancel(ctx), *saved, start, carrier)
	}
}

// runGroupInstall is one try of one member's install, in one of its carrying machine's
// slots, kept only while the approval it started under holds.
func (s *Service) runGroupInstall(ctx context.Context, group records.MachineGroupRecord, start groupInstall, carrier chan struct{}) {
	member := start.member.ProviderId
	defer func() {
		s.groupRuns.mu.Lock()
		run := s.groupRuns.run(group.ID, member)
		run.running, run.code = false, ""
		s.groupRuns.mu.Unlock()
	}()
	select {
	case carrier <- struct{}{}:
	case <-s.stop:
		return
	}
	defer func() { <-carrier }()
	if !s.keepGroupInstall(ctx, group.ID, start, memberInstallInstalling, "") {
		return
	}
	codeCtx := withGroupMember(withCodeOwner(ctx, group.Owner), group.ID, member)
	text, codeID, err := s.codes.HostCode(codeCtx, "")
	if err == nil {
		s.groupRuns.mu.Lock()
		current := s.groupRuns.gen[group.ID] == start.generation
		if current {
			s.groupRuns.run(group.ID, member).code = codeID
		}
		s.groupRuns.mu.Unlock()
		if !current {
			_, _ = s.codes.Void(ctx, codeID)
			return
		}
		name := start.member.Name
		if name == "" {
			name = member
		}
		err = s.groupInstaller.InstallGroupMember(ctx, group.Owner, group.Provider, start.destination, name, text,
			!s.sessionsRunIn(ctx, group.Environment))
	}
	s.groupRuns.mu.Lock()
	run := s.groupRuns.run(group.ID, member)
	if err != nil {
		run.tries++
	}
	s.groupRuns.mu.Unlock()
	if err != nil {
		s.keepGroupInstall(ctx, group.ID, start, memberInstallFailed, lastLines(failureWords(err), groupInstallFailureLines))
		return
	}
	s.keepGroupInstall(ctx, group.ID, start, memberInstallInstalled, "")
}

// sessionsRunIn says whether the organisation's sessionEnvironments lets sessions run in
// environment (#7968). It is the ceiling of every machine's own layers, so a member of an
// environment it leaves out gets the host only, with no runtime (#8086). A policy that
// cannot be read gives the whole install, as before.
func (s *Service) sessionsRunIn(ctx context.Context, environment wire.MachineEnvironment) bool {
	kept, err := s.readPolicy(ctx)
	if err != nil {
		s.log("machine groups: the policy could not be read, so the install has runtimes: " + err.Error())
		return true
	}
	var rules wire.PolicyRules
	if kept.policy != nil {
		rules.SessionEnvironments = kept.policy.SessionEnvironments
	}
	var allowed []wire.MachineEnvironment
	if err := json.Unmarshal(policylayers.SessionEnvironments([]policylayers.Layer{{Rules: rules}}).Value, &allowed); err != nil {
		return true
	}
	return slices.Contains(allowed, environment)
}

// keepGroupInstall writes a member's install state, while the approval the try started
// under is still the group's and the member still wants it; false when it is not.
func (s *Service) keepGroupInstall(ctx context.Context, id string, start groupInstall, state, failure string) bool {
	s.groupSync.Lock()
	defer s.groupSync.Unlock()
	if s.groupRuns.generation(id) != start.generation {
		return false
	}
	group, err := s.machineGroups.Get(ctx, id)
	if err != nil || group == nil || !sameApproval(group.Install, &start.approval) {
		return false
	}
	index := -1
	for i, member := range group.Members {
		if member.ProviderId == start.member.ProviderId {
			index = i
		}
	}
	if index < 0 {
		return false
	}
	member := &group.Members[index]
	switch {
	case member.MissingSince != nil:
		return false
	case member.Machine != nil:
		// The join came first: the member is installed.
		return false
	case state == memberInstallInstalling && installState(*member) != memberInstallWaiting:
		return false
	case state != memberInstallInstalling && installState(*member) != memberInstallInstalling:
		return false
	}
	member.Install = &wire.MachineGroupMemberInstall{State: state, At: wire.DateOf(s.now())}
	if failure != "" {
		member.Install.Failure = new(failure)
	}
	saved, err := s.machineGroups.Put(ctx, *group, group.Rev)
	if err != nil {
		s.log("machine groups: could not keep the install of " + start.member.ProviderId + " in " + id + ": " + err.Error())
		return false
	}
	s.machineGroupChanged(*saved)
	return true
}

// lastLines is at most the last n lines of words, at most 1 KiB.
func lastLines(words string, n int) string {
	lines := strings.Split(strings.TrimRight(words, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, "\n")
	for len(out) > 1024 {
		cut := strings.IndexByte(out, '\n')
		if cut < 0 {
			return shortWords(out, 1024)
		}
		out = out[cut+1:]
	}
	return out
}

// groupMemberJoined is the join of a host whose code an approved install made for a member
// (#7971): the host is that member's machine, in the group, with its environment. A host
// that joins after its group or member went stays the owner's, in no group.
func (s *Service) groupMemberJoined(ctx context.Context, host string, at codeGroupMember) {
	s.groupSync.Lock()
	defer s.groupSync.Unlock()
	group, err := s.machineGroups.Get(ctx, at.Group)
	if err != nil || group == nil || group.Forgotten != nil && *group.Forgotten {
		s.log("machine groups: " + host + " joined for a group that is gone")
		return
	}
	if s.ownerOf(host) != group.Owner {
		s.log("machine groups: " + host + " joined for " + group.ID + " but is not its owner's")
		return
	}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if group, err = s.machineGroups.Get(ctx, at.Group); err != nil || group == nil {
				return
			}
		}
		index := -1
		for i, member := range group.Members {
			if member.ProviderId == at.Member {
				index = i
			}
			if member.Machine != nil && string(*member.Machine) == host {
				return
			}
		}
		if index < 0 || group.Members[index].Machine != nil {
			s.log("machine groups: " + host + " joined for member " + at.Member + " of " + group.ID + ", which is gone or has a machine")
			return
		}
		group.Members[index].Machine = new(wire.MachineRef(host))
		group.Members[index].Install = &wire.MachineGroupMemberInstall{State: memberInstallInstalled, At: wire.DateOf(s.now())}
		saved, err := s.machineGroups.Put(ctx, *group, group.Rev)
		if errors.Is(err, records.ErrMachineGroupChanged) {
			continue
		}
		if err != nil {
			s.log("machine groups: could not link " + host + " to its member: " + err.Error())
			return
		}
		s.applyGroupPlan(ctx, *saved, groupPlan{link: []groupLink{{machine: host, member: at.Member}}})
		s.announce("machineGroupMemberJoined", saved.ID, group.Owner)
		s.machineGroupChanged(*saved)
		return
	}
}

// memberRunning says whether this copy runs the member's install now.
func (s *Service) memberRunning(group, member string) bool {
	s.groupRuns.mu.Lock()
	defer s.groupRuns.mu.Unlock()
	run := s.groupRuns.runs[groupRunKey(group, member)]
	return run != nil && run.running
}
