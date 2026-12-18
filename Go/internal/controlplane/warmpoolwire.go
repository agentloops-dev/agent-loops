package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The warm pools' ties to the rest of the control plane (#5363): the providers that make and
// delete their machines, the set-up record that says when one is ready, and pool/*.

// poolsBackend is poolBackend over the providers and the machine set-up.
type poolsBackend struct{ s *Service }

func (b poolsBackend) Make(person, provider, name, size, region string, projects []string) (string, error) {
	return b.s.providers.PoolMake(person, provider, name, size, region, projects)
}

func (b poolsBackend) Delete(person, provider, workspace string) error {
	return b.s.providers.PoolDelete(person, provider, workspace)
}

func (b poolsBackend) HasProvider(provider string) bool { return b.s.providers.HasProvider(provider) }

// Stage: a pool machine is ready when its set-up has done every step that is not the claim's
// (create to projects, and root set-up when it has one, #7167); it fails when a step failed or
// it has not got so far in poolJoinGiveUp. Your set-up, sign-in and smoke are the claim's.
func (b poolsBackend) Stage(provider, workspace string, madeAt, now time.Time) poolStage {
	late := now.Sub(madeAt) > poolJoinGiveUp
	host := b.s.providers.PoolHost(provider, workspace)
	if host == nil {
		if late {
			return stageFailed
		}
		return stageSettingUp
	}
	stored, _, err := b.s.readMachineSetup(context.Background(), host.ID)
	if err != nil || stored == nil {
		if late {
			return stageFailed
		}
		return stageSettingUp
	}
	if stored.failed() {
		return stageFailed
	}
	for i := range stored.Steps {
		step := &stored.Steps[i]
		if step.ID == wire.MachineSetupStepIDUser || step.ID == wire.MachineSetupStepIDSignIn || step.ID == wire.MachineSetupStepIDSmoke {
			continue
		}
		if step.State != wire.MachineSetupStateDone {
			if late {
				return stageFailed
			}
			return stageSettingUp
		}
	}
	return stageReady
}

// Ping: the host answers and the provider still lists the machine (#5365).
func (b poolsBackend) Ping(provider, workspace string) bool {
	host := b.s.providers.PoolHost(provider, workspace)
	return host != nil && b.s.providers.PoolOnline(host.ID) && b.s.providers.PoolListed(provider, workspace)
}

// Bind gives a pool machine to a person: its owner and Stop when idle, then the catch-up (#5365).
// The claim keeps the pool's root set-up and runtimes. It runs Your set-up, pulls the
// current list of projects, then signs in and runs the smoke session.
func (b poolsBackend) Bind(person, provider, workspace string, stopWhenIdle *int, projects []string) (string, error) {
	host := b.s.providers.PoolHost(provider, workspace)
	if host == nil {
		return "", errors.New("the machine has not joined")
	}
	// The set-up is marked not ready before the machine is the person's, so it takes none of
	// their schedules while its claim's steps run (#7109).
	_, err := b.s.changeMachineSetup(context.Background(), host.ID, true, func(st *storedSetup) error {
		for i := range st.Steps {
			if !claimSteps[st.Steps[i].ID] {
				st.Steps[i].FromPool = true
				continue
			}
			st.Steps[i] = storedSetupStep{ID: st.Steps[i].ID, State: wire.MachineSetupStateWaiting}
		}
		st.Ready, st.ProjectIDs = nil, projects
		st.UserAsked, st.UserLate, st.UserAskedAt = false, false, nil
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := b.s.providers.PoolBind(host.ID, person, stopWhenIdle); err != nil {
		return "", err
	}
	b.s.setupChanged(context.Background(), host.ID)
	if !b.s.pullsSetupScript(host.ID) {
		b.s.setupAsked(context.Background(), host.ID, b.s.setupWanted(context.Background(), host.ID))
	}
	return host.ID, nil
}

// Detail is the line of the step a pool machine's set-up is on: the running one, else the
// failed one (#5366).
func (b poolsBackend) Detail(provider, workspace string) string {
	host := b.s.providers.PoolHost(provider, workspace)
	if host == nil {
		return "being made"
	}
	stored, _, err := b.s.readMachineSetup(context.Background(), host.ID)
	if err != nil || stored == nil {
		return ""
	}
	for i := range stored.Steps {
		step := &stored.Steps[i]
		switch step.State {
		case wire.MachineSetupStateFailed:
			if step.Error != "" {
				return step.Error
			}
			return step.Detail
		case wire.MachineSetupStateRunning:
			return step.Detail
		case wire.MachineSetupStateWaiting, wire.MachineSetupStateNeedsYou, wire.MachineSetupStateDone:
		}
	}
	return ""
}

// ReadyAt is when a machine's set-up was ready, for a pool's median time to ready (#5366).
func (b poolsBackend) ReadyAt(host string) *time.Time {
	stored, _, err := b.s.readMachineSetup(context.Background(), host)
	if err != nil || stored == nil {
		return nil
	}
	return stored.Ready
}

// Version is the Agents release a new machine installs: the one this control plane is.
func (b poolsBackend) Version() string { return b.s.cfg.Version }

// Pins marks the runtime pins. Nothing pins a runtime yet, so a change cannot be seen.
func (b poolsBackend) Pins() string { return "" }

// Stopped says a pool stopped. It is in the log and in the pool's state, which clients read;
// the notice that carries it to a person's devices comes with the pool's page (#5365).
func (b poolsBackend) Stopped(person, pool, why string) {
	b.s.log(fmt.Sprintf("warm pool %s stopped: %s", pool, why))
}

// poolProjectIDs converts saved folder paths using joined records, including offline hosts.
func (b poolsBackend) PoolProjectIDs(ctx context.Context, person string, projects []string) ([]string, error) {
	ids := append([]string(nil), projects...)
	var joined map[string][]wire.JoinedFolder
	for i, value := range ids {
		if wire.ValidProjectID(value) {
			continue
		}
		if joined == nil {
			var err error
			joined, err = b.s.joinedFolders(ctx)
			if err != nil {
				return nil, fmt.Errorf("could not read the project's folders: %w", err)
			}
		}
		for host, folders := range joined {
			if b.s.ownerOf(host) != person {
				continue
			}
			for _, folder := range folders {
				if cleanFolder(string(folder.Folder)) == cleanFolder(value) && wire.ValidProjectID(folder.Project) {
					if ids[i] != value && ids[i] != folder.Project {
						return nil, fmt.Errorf("%s is in more than one project", value)
					}
					ids[i] = folder.Project
				}
			}
		}
	}
	return ids, nil
}

func (b poolsBackend) ProjectProblem(person string, ids []string) string {
	for _, id := range ids {
		if got := b.s.setupRepository(person, id); got.Problem != nil {
			return *got.Problem
		}
	}
	return ""
}

func (s *Service) setupRepository(person, id string) wire.MachineSetupRepository {
	p := s.records.Project(id)
	if p == nil || p.Owner != person || p.IsRemoved() {
		return wire.MachineSetupRepository{ID: id, Name: id, Problem: new(id + " is not a project")}
	}
	if p.Repository == nil || p.Repository.URL == "" {
		return wire.MachineSetupRepository{ID: id, Name: p.Name, Problem: new(p.Name + " has no clone address")}
	}
	return wire.MachineSetupRepository{ID: id, Name: p.Name, Repository: p.Repository}
}

func (s *Service) pullWork(work *wire.MachineSetupWork, person string, ids, clones []string) wire.MachineSetupWork {
	work.ProjectIds, work.Clones = ids, clones
	for _, id := range ids {
		work.Repositories = append(work.Repositories, s.setupRepository(person, id))
	}
	return *work
}

// cleanFolder is a folder's path, of a path or a file URL.
func cleanFolder(folder string) string {
	if u, err := url.Parse(folder); err == nil && u.Scheme == "file" {
		folder = u.Path
	}
	if len(folder) > 1 {
		folder = strings.TrimRight(folder, "/")
	}
	return folder
}

// setupWork is machine/setupWork: what the set-up of host has left (#6890, #6896).
func (s *Service) setupWork(ctx context.Context, host string) (wire.MachineSetupWork, error) {
	work, err := s.nextSetupWork(ctx, host)
	if err == nil {
		var problem string
		work.Runtimes, problem = s.setupRuntimes(host)
		if problem != "" {
			work.RuntimesProblem = &problem
		}
	}
	return work, err
}

func (s *Service) nextSetupWork(ctx context.Context, host string) (workResult wire.MachineSetupWork, workErr error) {
	none := wire.MachineSetupWork{Done: true}
	stored, _, err := s.readMachineSetup(ctx, host)
	if err == nil && stored != nil && s.pullsSetupScript(host) {
		stored, err = s.prepareSetupScript(ctx, host, stored)
	}
	if err == nil && stored != nil && stored.userNeverBegan(time.Now()) {
		// Its sender said nothing more (#7544): it fails, with words, and the wait ends.
		s.endUserNeverBegan(ctx, host)
		stored, _, err = s.readMachineSetup(ctx, host)
	}
	if err != nil {
		return none, fail(storeUnavailable, "The machine's set-up could not be read: %v", err)
	}
	retry := stored.retryNext()
	if retry != nil {
		step := stored.step(*retry)
		if step.RetryNow && step.NextAttemptAt != nil {
			defer func() {
				if workErr == nil && workResult.Retry != nil {
					workResult.RetryAt = new(wire.DateOf(*step.NextAttemptAt))
				}
			}()
		}
	}
	if stored != nil && stored.waitUser(time.Now()) {
		// Your set-up first (#7416): the host asks again.
		return wire.MachineSetupWork{Retry: retry, WaitUser: new(true)}, nil
	}
	if stored != nil && stored.userFailed() && retry == nil {
		// It failed (#7546): the projects do not start, and the host asks again when it runs again.
		return wire.MachineSetupWork{UserFailed: new(true)}, nil
	}
	if s.pools == nil {
		return s.madeWork(stored, &none, s.ownerOf(host)), nil
	}
	if stored != nil && stored.claimed() {
		work := wire.MachineSetupWork{Pool: true, Claimed: true, Done: stored.Ready != nil && !stored.failed(), From: stored.next(), Retry: retry}
		if retry != nil && work.From != nil && *retry != *work.From {
			work.From = nil
		}
		return s.pullWork(&work, s.ownerOf(host), stored.ProjectIDs, stored.Clones), nil
	}
	p, err := s.pools.poolOf(ctx, s.records.Host(host), s.madeWorkspace(ctx, host))
	if err != nil {
		return none, fail(storeUnavailable, "The warm pools could not be read: %v", err)
	}
	if p == nil {
		return s.madeWork(stored, &none, s.ownerOf(host)), nil
	}
	work := wire.MachineSetupWork{Pool: true, Retry: retry}
	if stored != nil && stored.ProjectIDs != nil {
		return s.pullWork(&work, p.Owner, stored.ProjectIDs, stored.Clones), nil
	}
	ids, err := (poolsBackend{s}).PoolProjectIDs(ctx, p.Owner, p.Projects)
	if err != nil {
		return none, err
	}
	return s.pullWork(&work, p.Owner, ids, nil), nil
}

// madeWork is machine/setupWork for a machine that no pool made: none, or the step its host runs
// when no installer asks for its projects (#7559).
func (s *Service) madeWork(stored *storedSetup, none *wire.MachineSetupWork, person string) wire.MachineSetupWork {
	if stored == nil {
		return *none
	}
	none.Done = stored.Ready != nil && !stored.failed()
	none.Retry = stored.retryNext()
	if none.Retry == nil {
		none.From = stored.madeNext()
	}
	return s.pullWork(none, person, stored.ProjectIDs, stored.Clones)
}

// startPools starts the reconcile loop, on a control plane that has providers.
func (s *Service) startPools() {
	if s.providers == nil {
		return
	}
	s.pools = &warmPools{s: s, backend: poolsBackend{s}}
	go s.pools.every(poolEvery)
}

// poolMethod is pool/list, pool/set, pool/delete and pool/claim: a person's own pools.
func (m *Methods) poolMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	if m.s.pools == nil {
		return nil, m.s.providersOff()
	}
	switch method {
	case "pool/claim":
		request, err := require[wire.WarmPoolClaim](params, "WarmPoolClaim")
		if err != nil {
			return nil, err
		}
		var stop *int
		if request.StopWhenIdle != nil {
			minutes := int(*request.StopWhenIdle)
			stop = &minutes
		}
		got, err := m.s.pools.claim(ctx, from.Person, claim{Provider: request.Provider, Size: deref(request.Size),
			Region: deref(request.Region), StopWhenIdle: stop, Pool: deref(request.Pool)})
		if err != nil {
			return nil, err
		}
		return wire.WarmPoolClaimed{Host: optional(got.Host), Workspace: got.Workspace, Name: got.Name,
			Pool: optional(got.Pool), FromPool: got.FromPool, Note: optional(got.Note)}, nil
	case "pool/list":
		return m.s.pools.list(ctx, from.Person)
	case "pool/set":
		set, err := require[wire.WarmPoolSet](params, "WarmPoolSet")
		if err != nil {
			return nil, err
		}
		return m.s.pools.set(ctx, from.Person, &set)
	default:
		request, err := require[wire.WarmPoolRequest](params, "WarmPoolRequest")
		if err != nil {
			return nil, err
		}
		if err := m.s.pools.delete(ctx, from.Person, request.ID); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	}
}
