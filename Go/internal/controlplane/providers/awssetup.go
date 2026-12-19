package providers

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/awsconnect"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	awsSetupDispatch  = 6 * time.Minute
	awsSetupAttempt   = 35 * time.Minute
	awsSetupRetention = 90 * 24 * time.Hour
)

// AWSSetupUpdate changes the making row and its join intent in the same store write.
type AWSSetupUpdate struct {
	Setup                               *wire.MachineAWSSetup
	Step                                wire.MachineSetupStepID
	State                               wire.MachineSetupState
	Detail, Reason, Problem, NeedsTrust string
	Start, Cancel, JoinCode             bool
}

func (link *awsLink) setupRunning() bool {
	return link.Running && time.Since(link.At) < awsSetupAttempt
}

func (p *Providers) awsSetupRecord(ask *wire.MachineAWSSetupRequest, person string) (ProviderRecord, error) {
	r, err := p.guidedAWSRecord(string(ask.Provider))
	if err != nil {
		return r, err
	}
	if person == "" || p.hooks.OwnerOf == nil || p.hooks.OwnerOf(deref(r.Machine)) != person || !p.MayUse(person, &r) {
		return r, fail(CodeNotPermitted, "Only the carrier's owner can set up an instance.")
	}
	if !awsconnect.InstanceID(ask.InstanceId) || ask.Generation != int64(r.AWS.Generation) {
		return r, coded(awsconnect.Expired, "Refresh the provider and select an instance again.")
	}
	return r, nil
}

func (p *Providers) InstallAWS(request *wire.MachineInstall, person string) (wire.MachineSetupRetryResult, error) {
	return p.beginAWSSetup(request.Aws, person, "", deref(request.Trust))
}

func (p *Providers) RetryAWSSetup(request *wire.MachineSetupRetryRequest, person string) (wire.MachineSetupRetryResult, error) {
	if request.Host != nil || deref(request.SetupId) == "" {
		return wire.MachineSetupRetryResult{}, invalid("Name the pending EC2 set-up ID.")
	}
	return p.beginAWSSetup(request.Aws, person, *request.SetupId, deref(request.Trust))
}

func (p *Providers) awsSetupResult(host string) wire.MachineSetupRetryResult {
	return wire.MachineSetupRetryResult{Host: new(wire.MachineRef(host)), Setup: p.hooks.Setup(host)}
}

func readAWSLink(st store.Store, key string) (awsLink, store.Condition, error) {
	var link awsLink
	obj, err := st.Get(context.Background(), key)
	if err != nil || obj == nil {
		return link, store.Absent, err
	}
	err = json.Unmarshal(obj.Data, &link)
	return link, store.Matching(obj.ETag), err
}

func (p *Providers) putAWSSetup(key string, link *awsLink, when store.Condition) error {
	data, err := json.Marshal(link)
	if err != nil {
		return err
	}
	if len(data) > awsLinkBytes {
		return invalid("That link is over 1 KiB.")
	}
	_, err = p.store.Put(context.Background(), key, data, when)
	return err
}

func (p *Providers) beginAWSSetup(ask *wire.MachineAWSSetupRequest, person, retry, trust string) (wire.MachineSetupRetryResult, error) {
	var empty wire.MachineSetupRetryResult
	r, err := p.awsSetupRecord(ask, person)
	if err != nil {
		return empty, err
	}
	if p.hooks.AWSSetup == nil {
		return empty, providerFailure("This control plane cannot set up EC2 instances.")
	}
	id := ask.InstanceId
	if enrolled, ok := p.awsLinkedInstances(r.AWS)[id]; ok {
		if p.hooks.OwnerOf(enrolled.ID) != person {
			return empty, invalid("There is no such instance.")
		}
		return p.awsSetupResult(enrolled.ID), nil
	}
	key := awsLinkKey(person, awsTuple(r.AWS, id))
	link, when, err := readAWSLink(p.store, key)
	if err != nil {
		return empty, err
	}
	switch {
	case link.Generation != 0 && p.awsLinkLive(&link):
		if retry != "" && (link.Host != retry || link.Provider != r.ID || link.Generation != r.AWS.Generation) {
			return empty, invalid("That set-up no longer belongs to this AWS connection.")
		}
		if link.Cancelled && retry == "" && !link.setupRunning() {
			link.Host, link.Cancelled = records.NewHostID(), false
			link.Provider, link.Generation = r.ID, r.AWS.Generation
		} else if retry == "" || link.Cancelled || link.setupRunning() {
			return p.awsSetupResult(link.Host), nil
		}
	case retry != "":
		return empty, invalid("There is no such pending EC2 set-up.")
	case link.Host != "" && p.awsLinkLive(&link):
		return empty, invalid("This instance already has a link reservation.")
	default:
		if link.Host == "" {
			if err := p.roomForAWSLink(context.Background(), person); err != nil {
				return empty, err
			}
		}
		link = awsLink{Person: person, Host: records.NewHostID(), Provider: r.ID, Instance: id,
			Partition: r.AWS.Partition, Account: r.AWS.Account, Region: r.AWS.Region, Generation: r.AWS.Generation}
	}
	if h := p.records.Host(link.Host); h != nil {
		if p.hooks.OwnerOf(h.ID) != person || LinkOf(h) != nil {
			return empty, invalid("This machine already has a link.")
		}
		p.LinkPreparedJoin(h.ID, link.Provider, link.Instance)
		return p.awsSetupResult(h.ID), nil
	}
	held, err := p.reserveAWSRun(key, &link, when)
	if err != nil {
		return empty, err
	}
	if held != "" {
		return p.awsSetupResult(held), nil
	}
	go p.runAWSSetup(key, &link, &r, deref(ask.Start), trust)
	return p.awsSetupResult(link.Host), nil
}

// reserveAWSRun gives one submit the worker. A concurrent submit gets its operation ID.
func (p *Providers) reserveAWSRun(key string, link *awsLink, when store.Condition) (string, error) {
	link.At, link.Running = time.Now().UTC(), true
	if err := p.putAWSSetup(key, link, when); err != nil {
		if store.IsConflict(err) {
			current, _, readErr := readAWSLink(p.store, key)
			if readErr == nil && current.Generation != 0 && current.Host != "" {
				return current.Host, nil
			}
		}
		return "", err
	}
	meta := &wire.MachineAWSSetup{OperationId: link.Host, Provider: wire.ProviderID(link.Provider), InstanceId: link.Instance,
		Partition: link.Partition, Account: link.Account, Region: link.Region, Generation: int64(link.Generation)}
	if _, err := p.hooks.AWSSetup(link.Host, link.Person, &AWSSetupUpdate{Setup: meta}); err != nil {
		p.finishAWSRun(key, link)
		return "", err
	}
	return "", nil
}

func (p *Providers) finishAWSRun(key string, run *awsLink) {
	for range 3 {
		link, when, err := readAWSLink(p.store, key)
		if err != nil || !link.At.Equal(run.At) || !link.Running {
			return
		}
		link.Running, link.LinkOnly = false, run.LinkOnly
		if err := p.putAWSSetup(key, &link, when); store.IsConflict(err) {
			continue
		} else if err != nil {
			p.log("AWS set-up: could not clear its running state: " + err.Error())
		} else {
			p.changed()
		}
		return
	}
}

func (p *Providers) CancelAWSSetup(request *wire.MachineCancelSetup, person string) (wire.MachineSetupRetryResult, error) {
	var empty wire.MachineSetupRetryResult
	r, err := p.awsSetupRecord(&request.Aws, person)
	if err != nil {
		return empty, err
	}
	key := awsLinkKey(person, awsTuple(r.AWS, request.Aws.InstanceId))
	for range 3 {
		link, when, err := readAWSLink(p.store, key)
		if err != nil {
			return empty, err
		}
		if link.Host != request.SetupId || link.Host == "" || link.Provider != r.ID || link.Generation == 0 || p.hooks.AWSSetup == nil {
			return empty, invalid("There is no such pending EC2 set-up.")
		}
		if link.Cancelled || p.records.Host(link.Host) != nil {
			return p.awsSetupResult(link.Host), nil
		}
		if _, err := p.hooks.AWSSetup(link.Host, person, &AWSSetupUpdate{Cancel: true}); err != nil {
			return empty, err
		}
		link.Cancelled = true
		if err := p.putAWSSetup(key, &link, when); store.IsConflict(err) {
			continue
		} else if err != nil {
			return empty, err
		}
		p.changed()
		return p.awsSetupResult(link.Host), nil
	}
	return empty, invalid("The set-up changed. Try again.")
}

func (p *Providers) awsSetupActive(key string, run *awsLink, r *ProviderRecord) bool {
	link, _, err := readAWSLink(p.store, key)
	if err != nil || link.Cancelled || !link.Running || !link.At.Equal(run.At) || p.records.Host(run.Host) != nil {
		return false
	}
	current, ok := p.record(r.ID)
	return ok && current.AWS != nil && p.MayUse(run.Person, &current) && current.AWS.Generation == run.Generation &&
		deref(current.Machine) == deref(r.Machine) && p.hooks.OwnerOf(deref(current.Machine)) == run.Person
}

func (p *Providers) runAWSSetup(key string, run *awsLink, r *ProviderRecord, start bool, trust string) {
	defer p.finishAWSRun(key, run)
	active := func() bool { return p.awsSetupActive(key, run, r) }
	update := func(report *AWSSetupUpdate) bool {
		_, err := p.hooks.AWSSetup(run.Host, run.Person, report)
		if err != nil {
			p.log("AWS set-up: " + err.Error())
			return false
		}
		p.changed()
		return true
	}
	install := wire.MachineSetupStepIDInstall
	join := wire.MachineSetupStepIDJoin
	failStep := func(step wire.MachineSetupStepID, isStart bool, err error) {
		reason := "carrier_unreachable"
		var typed *ProviderFailure
		if errors.As(err, &typed) && typed.Code != "" {
			reason = typed.Code
		}
		update(&AWSSetupUpdate{Step: step, Start: isStart, State: wire.MachineSetupStateFailed, Reason: reason, Problem: errorWords(err)})
	}
	if !active() {
		return
	}
	if err := p.readyAWSSetup(r, run, start, active, update); err != nil {
		failStep(install, true, err)
		return
	}
	if !active() || !update(&AWSSetupUpdate{Step: install, State: wire.MachineSetupStateRunning,
		Detail: "Checking SSH from " + p.hostName(deref(r.Machine))}) {
		return
	}
	ask := awsconnect.SetupAsk{Instance: run.Instance, Generation: run.Generation, Trust: trust}
	checked, err := p.askAWSSetup(r, "aws_ssh", &ask)
	switch {
	case err != nil:
		failStep(install, false, err)
		return
	case checked.NeedsTrust != "":
		update(&AWSSetupUpdate{Step: install, State: wire.MachineSetupStateNeedsYou,
			Reason: "ssh_trust", NeedsTrust: checked.NeedsTrust, Detail: "Verify the SSH host key."})
		return
	case checked.KnownHosts == "" || checked.Destination == "":
		failStep(install, false, coded("ssh_failed", "The carrier did not confirm the SSH host key."))
		return
	}
	if !active() || !update(&AWSSetupUpdate{Step: install, State: wire.MachineSetupStateRunning, Detail: "Installing Dragon Rider"}) {
		return
	}
	code, err := p.hooks.AWSSetup(run.Host, run.Person, &AWSSetupUpdate{JoinCode: true})
	if err != nil {
		failStep(install, false, err)
		return
	}
	if !active() || code == "" {
		return
	}
	ask.Destination, ask.KnownHosts, ask.HostCode = checked.Destination, checked.KnownHosts, code
	if _, err := p.askAWSSetup(r, "aws_install", &ask); err != nil {
		failStep(install, false, err)
		return
	}
	if !update(&AWSSetupUpdate{Step: install, State: wire.MachineSetupStateDone, Detail: "Installed over SSH"}) ||
		!active() || !update(&AWSSetupUpdate{Step: join, State: wire.MachineSetupStateRunning, Detail: "Waiting for the instance to join"}) {
		return
	}
	deadline := time.Now().Add(awsSetupDispatch)
	for active() && time.Now().Before(deadline) {
		if !p.sleep(max(p.timing.LookEvery, time.Second)) {
			return
		}
	}
	if active() {
		failStep(join, false, coded("join_timeout", "The instance did not join in time. Try again."))
	}
}

func (p *Providers) askAWSSetup(r *ProviderRecord, call string, ask *awsconnect.SetupAsk) (awsconnect.SetupResult, error) {
	var result awsconnect.SetupResult
	err := p.askCarrier(r, wire.CapProvidersCarry13, "set up EC2 instances", call, ask, &result, awsSetupDispatch)
	if err == nil && result.Code != "" {
		err = coded(result.Code, result.Problem)
	}
	return result, err
}

func (p *Providers) readyAWSSetup(r *ProviderRecord, run *awsLink, start bool, active func() bool, update func(*AWSSetupUpdate) bool) error {
	id := run.Instance
	deadline := time.Now().Add(4 * time.Minute)
	started := false
	for active() {
		var status awsconnect.Status
		if err := p.askAWS(r, "aws_status", awsconnect.StatusAsk{IDs: []string{id}}, &status); err != nil {
			return err
		}
		in, problem := status.SetupInstance(id, r.AWS.Generation)
		if problem.Code != "" {
			return coded(problem.Code, problem.Problem)
		}
		if enrolledAs(&in, p.unlinkedHostsOf(run.Person)) != nil {
			run.LinkOnly = true
			return coded("link_required", "The instance matches an enrolled machine. Refresh and choose Link.")
		}
		if in.State == "running" {
			update(&AWSSetupUpdate{Start: true, State: wire.MachineSetupStateDone})
			return nil
		}
		if !active() {
			break
		}
		switch {
		case in.State == "stopped" && !started:
			if !start {
				return coded("start_required", "Start the instance before set-up. AWS can charge for a running instance.")
			}
			if !update(&AWSSetupUpdate{Start: true, State: wire.MachineSetupStateRunning}) || !active() {
				return nil
			}
			if err := p.awsPower(r, id, starting); err != nil {
				return err
			}
			started = true
		case in.State != "pending" && (!started || in.State != "stopped"):
			return coded(awsconnect.WrongState, "Wait for the instance to be running or stopped, then refresh.")
		}
		if time.Now().After(deadline) {
			return coded("start_timeout", "AWS has not shown the instance running. Refresh before retrying Start.")
		}
		if !p.sleep(max(p.timing.LookEvery, 2*time.Second)) {
			break
		}
	}
	return nil
}

// awsSetupRows presents pending EC2 setups only to their owner.
func (p *Providers) awsSetupRows(person string) map[string][]MachineInfo {
	if person == "" {
		return nil
	}
	keys, err := p.store.List(context.Background(), awsLinksPrefix(person))
	if err != nil {
		return nil
	}
	rows := map[string][]MachineInfo{}
	for _, key := range keys {
		link, _, err := readAWSLink(p.store, key.Key)
		if err != nil || link.Generation == 0 || link.Person != person || time.Since(link.At) >= awsSetupRetention ||
			p.records.Host(link.Host) != nil {
			continue
		}
		setup := p.hooks.Setup(link.Host)
		if setup == nil || setup.Aws == nil {
			continue
		}
		row := MachineInfo{ID: link.Instance, Name: link.Instance, State: "unknown", Setup: setup, SetupId: &link.Host}
		row.Joining = optional(link.setupRunning() && !link.Cancelled)
		if row.Joining == nil && !link.Cancelled {
			for i := range setup.Steps {
				step := &setup.Steps[i]
				if step.State == wire.MachineSetupStateFailed {
					row.NotJoined = step.Error
					break
				}
			}
			if setup.Aws.Start != nil && setup.Aws.Start.Error != nil {
				row.NotJoined = setup.Aws.Start.Error
			}
		}
		rows[link.Provider] = append(rows[link.Provider], row)
	}
	return rows
}

// AllowsAWSJoin fences an unspent code when the provider changes or its reservation is gone.
func (p *Providers) AllowsAWSJoin(setup *wire.MachineAWSSetup, person string) bool {
	r, ok := p.record(string(setup.Provider))
	if !ok || r.AWS == nil || int64(r.AWS.Generation) != setup.Generation || p.hooks.OwnerOf(deref(r.Machine)) != person || !p.MayUse(person, &r) {
		return false
	}
	link, _, err := readAWSLink(p.store, awsLinkKey(person, awsTuple(r.AWS, setup.InstanceId)))
	return err == nil && link.Host == setup.OperationId && !link.Cancelled
}
