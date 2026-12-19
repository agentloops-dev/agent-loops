package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Machine providers (#691), as ControlService.takeUp wires them: on a single copy, beside
// the tunnels. Each runs on the machine that carries it (#3398). They keep prompts and starts for a
// stopped workspace (US3).

// makeProviders makes the providers and their kept requests.
func (s *Service) makeProviders() *providers.Providers {
	timing := s.cfg.ProviderTiming
	if timing.ListEvery == 0 {
		timing = providers.StandardTiming
	}
	adapter := providerRouter{s.router, s.records}
	// Every provider runs on the machine that carries it, with the secrets it keeps there:
	// the control plane holds none (#3398).
	connect := func(record providers.ProviderRecord, secrets map[string]string) (providers.Provider, error) {
		return &providers.Carried{Record: record, Router: adapter, Secrets: secrets, Timing: timing.Calls,
			Name: func(host string) string {
				if h := s.records.Host(host); h != nil {
					return h.Name
				}
				return ""
			}}, nil
	}
	p := providers.NewProviders(providers.Config{
		Store: s.cfg.Store, Records: s.records, Router: adapter, Methods: providerMethods{s.methods},
		Timing: timing, Log: s.log,
		Hooks: providers.Hooks{
			SSHStart: s.sshStart,
			OpenTunnel: func(string) {
				if s.tunnels != nil {
					s.tunnels.Reconcile(context.Background())
				}
			},
			Stopped: s.router.CloseStopped,
			HostKey: s.hostKey,
			InstalledOver: func(host string) string {
				if s.tunnels == nil {
					return ""
				}
				over, _, _ := s.tunnels.Installed(host)
				return over
			},
			Connect:   connect,
			OwnerOf:   s.ownerOf,
			IsAdmin:   s.isAdmin,
			InGroup:   s.inGroup,
			GroupName: s.groupName,
			Suspended: s.suspended,
			// The project's folders and sessions, for an agent's tools (#3277).
			ProjectFolders: s.projectFolderPaths,
			ProjectSessions: func(request wire.ProjectSessionsRequest, caller providers.Caller) (wire.ProjectSessions, error) {
				return s.methods.projectSessions(context.Background(), request, caller.Person,
					Caller{Session: caller.Session, Client: caller.Client, Kind: caller.Kind, Person: caller.Person})
			},
			PreviewStart: func(request wire.AutoMachineRequest, caller providers.Caller) (wire.AutoMachinePick, error) {
				return s.methods.previewStart(context.Background(), request,
					Caller{Session: caller.Session, Client: caller.Client, Kind: caller.Kind, Person: caller.Person})
			},
			HostCommand: func(person string, prepare bool) (string, string, time.Time, error) {
				// The same code covers both create retries and the join. Choose the host id
				// now so all attempts use the same setup record.
				ctx := context.Background()
				prepare = prepare && strings.HasPrefix(s.codes.URL, "https://")
				shown, host, err := s.beginPendingJoin(ctx, person, false, prepare, 2*controllink.JoinRetryWindow)
				if err != nil {
					return "", "", time.Time{}, err
				}
				command := controllink.FirstBootCommand(s.codes.URL, s.codes.Pin, shown.Text)
				if prepare {
					st, _, err := s.readMachineSetup(ctx, host)
					if err != nil {
						return "", "", time.Time{}, err
					}
					info, err := json.Marshal(controllink.JoinRefresh{Setup: host, Original: st.PendingJoin.Bootstrap, Marker: st.PendingJoin.Marker})
					if err != nil {
						return "", "", time.Time{}, err
					}
					command = fmt.Sprintf(`umask 077; mkdir -p "$HOME/.agents-server/root" && printf '%%s\n' '%s' > "$HOME/.agents-server/root/%s" && `,
						info, controllink.JoinRefreshFile) + command
				}
				return command, host, shown.Expires.Time(), nil
			},
			SetupStep:        s.madeStep,
			AWSSetup:         s.changeAWSSetup,
			SetupNotSent:     s.setupNotSent,
			KeepJoin:         s.keepJoinWait,
			KeepPulls:        s.keepProjectPulls,
			ValidateProjects: s.validateMachineProjects,
			JoinWaits:        s.joinWaits,
			PendingJoin:      s.pendingJoinForOwner,
			CancelJoin:       s.cancelProviderJoin,
			TestedImage: func(person, provider, region, chosen string) (string, string, string) {
				if s.images == nil {
					return "", "", "not_supported"
				}
				return s.images.testedImage(person, provider, region, chosen)
			},
			Setup: func(host string) *wire.MachineSetup { return s.machineSetup(context.Background(), host) },
			RetrySetup: func(host string, step wire.MachineSetupStepID) error {
				if step == "" {
					return s.retrySetup(context.Background(), host)
				}
				return s.retrySetup(context.Background(), host, step)
			},
			BackUp: s.backUpBeforeDelete,
			Capacity: func(host string) (wire.CapacityLevel, *float64, time.Time, bool) {
				n, ok := s.capacityOf(host)
				return n.level, n.load5, n.at, ok
			},
		},
	})
	kept := providers.NewKeptFor(p, s.log)
	s.router.SetKeeper(kept)
	return p
}

// backupPatience is how long a delete waits for the host's backup (#1815): hundreds of MB
// in 8 MiB parts.
var backupPatience = 30 * time.Minute

// backUpBeforeDelete asks the host for a backup, on a channel bound to the client that
// asked for the delete, and waits for it to be made (#1815). False when the host can't:
// it is not here, or older than backups.
func (s *Service) backUpBeforeDelete(host string, caller providers.Caller) (bool, error) {
	record := s.records.Host(host)
	if record == nil || !wire.Has(hostCapabilities(record), wire.CapBackups1) {
		return false, nil
	}
	m := s.router.DeliverKept(wire.CallBackupsMake.Name, wire.BackupMakeRequest{Wait: new(true)}, caller.Client, caller.Kind, host, backupPatience)
	if m == nil {
		return false, errors.New("the host went, or did not finish the backup in time")
	}
	if len(m.Error) > 0 {
		var refusal providers.Failure
		// An error that does not read is still a refusal, with no words.
		_ = json.Unmarshal(m.Error, &refusal)
		return false, &refusal
	}
	return true, nil
}

// providerRouter is the router as the providers see it (their Router).
type providerRouter struct {
	r       *Router
	records *records.Records
}

func (a providerRouter) Online(host string) bool {
	state, ok := a.r.State(host)
	return ok && state.online()
}

func (a providerRouter) HostState(host string) string {
	state, _ := a.r.Described(host)["state"].(string)
	return state
}

func (a providerRouter) SetWorkspace(host string, ws *providers.MachineWorkspace) {
	a.r.SetWorkspace(host, ws)
}

func (a providerRouter) BroadcastControl(method string, params any) {
	a.r.BroadcastControl(method, params)
}

func (a providerRouter) BroadcastControlEach(method string, params func(person string) any) {
	a.r.BroadcastControlEach(method, params)
}

func (a providerRouter) TellPerson(person, method string, params any) {
	a.r.TellPerson(person, method, params)
}

func (a providerRouter) DeliverKept(method string, params json.RawMessage, client, kind, host string, patience time.Duration) *providers.Reply {
	return providerReply(a.r.DeliverKept(method, params, client, kind, host, patience))
}

func (a providerRouter) DeliverSigned(d wire.LockDelivery, client, kind, host string, patience time.Duration) *providers.Reply { //nolint:gocritic // hugeParam: the interface it fills fixes its signature
	return providerReply(a.r.DeliverSigned(d, client, kind, host, patience))
}

func providerReply(m *message) *providers.Reply {
	if m == nil {
		return nil
	}
	reply := &providers.Reply{Result: m.Result}
	if len(m.Error) > 0 {
		var refusal providers.Failure
		// An error that does not read is still a refusal, with no words.
		_ = json.Unmarshal(m.Error, &refusal)
		reply.Error = &refusal
	}
	return reply
}

func (a providerRouter) TellControl(session, method string, params any) bool {
	return a.r.TellControl(session, method, params)
}

func (a providerRouter) HasSession(session string) bool { return a.r.HasSession(session) }

func (a providerRouter) Holds(host string) bool { return a.r.Holds(host) }

func (a providerRouter) Ask(host, method string, params any, patience time.Duration) json.RawMessage {
	m := a.r.Ask(host, method, params, patience)
	if m == nil {
		return nil
	}
	return m.Result
}

func (a providerRouter) HostCan(host, capability string) bool {
	h := a.records.Host(host)
	return h != nil && wire.Has(hostCapabilities(h), capability)
}

// providerMethods is the methods as the providers see them (their Methods).
type providerMethods struct{ m *Methods }

func (a providerMethods) HostRow(h records.MachineRecord) any { return a.m.hostRow(&h) } //nolint:gocritic // hugeParam: the interface it fills fixes its signature

func (a providerMethods) RemoveHost(host string, from providers.Caller) error {
	_, err := a.m.Handle("machines/remove", rawOf(map[string]string{"host": host}),
		Caller{Session: from.Session, Client: from.Client, Kind: from.Kind, Person: from.Person})
	return err
}

func rawOf(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// providersCaller is a client as the providers see it.
func providersCaller(c Caller) providers.Caller {
	return providers.Caller{Session: c.Session, Client: c.Client, Kind: c.Kind, Person: c.Person}
}

// hostKey is the providers' HostKey hook (#3379): none for a host whose tunnel keeps the
// key trusted at its install; else the key to keep on its link.
func (s *Service) hostKey(host, destination, trust string) (string, string, error) {
	if s.tunnels != nil {
		if _, keys, ok := s.tunnels.Installed(host); ok && keys != "" {
			return "", "", nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return s.installer.HostKey(ctx, destination, trust)
}

// sshStart is the providers' SSHStart hook: a host's agentsd started over ssh. The key
// trusted at the install, whatever address the host has now (#1691); else the one trusted
// when it was linked (#3379); else the person's own known_hosts (#965). With renewKey, the
// key it is offered is taken and pinned again for its tunnel (#1701).
func (s *Service) sshStart(host records.MachineRecord, destination string, renewKey bool) error { //nolint:gocritic // hugeParam: used as a func value, whose type fixes the signature
	known := ""
	if s.tunnels != nil {
		if _, keys, ok := s.tunnels.Installed(host.ID); ok {
			known = keys
		} else {
			// No tunnel to pin a new key for: it is checked as before.
			renewKey = false
		}
	} else {
		renewKey = false
	}
	if link := providers.LinkOf(&host); known == "" && link != nil {
		known = link.KnownHosts
	}
	// A provider may give alex@127.0.0.1 -p 2222: ssh takes it as one word (#857).
	taken, err := s.installer.StartDaemon(context.Background(), providers.SSHDestination(destination), known, host.Name, renewKey)
	if err != nil || !renewKey {
		return err
	}
	if taken != known {
		s.log("workspace: ssh start " + host.Name + ": its host key is new, as its workspace's is at each start; kept")
	}
	_, err = s.tunnels.Repin(context.Background(), host.ID, taken)
	return err
}
