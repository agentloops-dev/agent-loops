package providers

import (
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// RetryCreate is the carrier's reason code for a transient provider failure.
const RetryCreate = "retry_create"

const createRetryWindow = controllink.JoinRetryWindow

func (p *Providers) makeWithRetry(id, name, host, asking string, options any, firstBoot *string) (CarriedCreate, error) {
	var created CarriedCreate
	var deadline time.Time
	delay := time.Second
	for attempt := int64(1); ; attempt++ {
		_, err := p.providerCall(id, func(c Provider) (any, error) {
			var err error
			switch {
			case created.Accepted || created.Made != nil && created.Made.ID != "":
				err = listCreated(c, name, &created)
			default:
				created, err = createWorkspace(c, name, options, firstBoot)
			}
			return nil, err
		})
		if FailureReason(err) != RetryCreate {
			return created, err
		}
		now := time.Now()
		if deadline.IsZero() {
			deadline = now.Add(createRetryWindow)
		}
		//nolint:gosec // G404: jitter spreads provider calls, it does not protect a secret.
		wait := min(delay+rand.N(delay/4+1), 30*time.Second)
		wait = min(wait, deadline.Sub(now))
		if wait <= 0 {
			return created, err
		}
		next := now.Add(wait)
		report := wire.MachineSetupReport{Step: wire.MachineSetupStepIDCreate,
			State: wire.MachineSetupStateWaiting, Attempt: new(attempt),
			Detail: new(fmt.Sprintf("Trying again in %.0f s: %s", wait.Seconds(), errorWords(err)))}
		if next.Before(deadline) {
			report.NextAttemptAt = new(wire.DateOf(next))
		}
		p.saySetupStep(host, &report)
		if !p.sleep(time.Until(next)) || !time.Now().Before(deadline) {
			return created, err
		}
		delay = min(2*delay, 30*time.Second)
		p.saySetupStep(host, &wire.MachineSetupReport{Step: wire.MachineSetupStepIDCreate,
			State: wire.MachineSetupStateRunning, Attempt: new(attempt + 1), Detail: &asking})
	}
}

func createWorkspace(c Provider, name string, options any, firstBoot *string) (out CarriedCreate, err error) {
	switch provider := c.(type) {
	case Rooted:
		return provider.CreateCarried(name, options, firstBoot)
	case *Connection:
		return provider.CreateRooted(name, options, firstBoot, "")
	case Saying:
		out.Made, out.Runs, out.Said, err = provider.CreateSaying(name, options, firstBoot)
	default:
		out.Made, out.Runs, err = c.Create(name, options, firstBoot)
	}
	return out, err
}

func listCreated(c Provider, name string, created *CarriedCreate) error {
	all, err := c.List()
	if err != nil {
		return err
	}
	for i := range all {
		workspace := &all[i]
		if created.Made != nil && created.Made.ID != "" {
			if workspace.ID != created.Made.ID {
				continue
			}
		} else if workspace.Name != name && workspace.ID != name {
			continue
		}
		created.Made = workspace
		return nil
	}
	return &ProviderFailure{Words: name + " was made, but the list doesn't show it yet.", Code: RetryCreate}
}
