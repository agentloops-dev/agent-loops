package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// pendingJoinWindow is the time the owner has to replace the original code.
const pendingJoinWindow = 24 * time.Hour

var pendingSetupID = regexp.MustCompile(`^[a-z0-9]{8}$`)

// pendingJoin is stored with the setup. Only the code's public ID is kept.
// Claim and rotation use the same conditional write across control-plane copies.
type pendingJoin struct {
	Owner      string    `json:"owner"`
	Deadline   time.Time `json:"deadline"`
	CodeID     string    `json:"codeId"`
	CodeExpiry time.Time `json:"codeExpiry"`
	Attempt    int64     `json:"attempt"`
	ClaimedKey []byte    `json:"claimedKey,omitempty"`
	Manual     bool      `json:"manual,omitempty"`
	Bootstrap  string    `json:"bootstrap,omitempty"`
	Marker     string    `json:"marker,omitempty"`
	GuestKey   []byte    `json:"guestKey,omitempty"`
	// DeliveryDeadline bounds carrier retries and the wait for metadata.
	DeliveryDeadline time.Time `json:"deliveryDeadline,omitempty"`
	Marked           bool      `json:"marked,omitempty"`
	RemoveAttempt    int64     `json:"removeAttempt,omitempty"`
}

type pendingJoinCodeKey struct{}

type pendingJoinCode struct {
	setup    string
	provider bool
}

func (s *Service) beginPendingJoin(ctx context.Context, owner string, manual, prepared bool, lifetime time.Duration) (*wire.ControlCodeShown, string, error) {
	setup := records.NewHostID()
	shown, code, err := s.issueSetupCode(ctx, owner, setup, manual, lifetime)
	if err != nil {
		return nil, "", err
	}
	_, err = s.changeMachineSetup(ctx, setup, true, func(st *storedSetup) error {
		if st.PendingJoin != nil {
			return fail(invalidParams, "The setup ID is already in use.")
		}
		st.PendingJoin = &pendingJoin{Owner: owner, Manual: manual, CodeID: code, CodeExpiry: shown.Expires.Time(),
			Deadline: st.Started.Add(pendingJoinWindow), Attempt: 1}
		if prepared {
			seed, _ := controllink.MakeCodeSecret(nil)
			st.PendingJoin.Bootstrap, st.PendingJoin.Marker = code, seed
		}
		if manual {
			st.step(wire.MachineSetupStepIDCreate).transition(wire.MachineSetupStateDone, "Run a command", "", st.Started)
			st.step(wire.MachineSetupStepIDJoin).transition(wire.MachineSetupStateNeedsYou, "Run the install command on the machine.", "", st.Started)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return shown, setup, nil
}

func (s *Service) issueSetupCode(ctx context.Context, owner, setup string, manual bool, lifetime time.Duration) (*wire.ControlCodeShown, string, error) {
	ctx = context.WithValue(withCodeOwner(ctx, owner), pendingJoinCodeKey{}, pendingJoinCode{setup: setup, provider: !manual})
	return s.codes.issue(ctx, true, false, lifetime, s.codes.URL)
}

// claimPendingJoin reserves admission for one key. Once admitted, the same key can
// replay the current code to recover a lost response.
func (s *Service) claimPendingJoin(ctx context.Context, setup, code string, key []byte) error {
	if !controllink.ValidPublicKey(key) {
		return controllink.Refuse(controllink.BadProof)
	}
	st, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		pending := st.PendingJoin
		if pending == nil || pending.CodeID != code || st.AWS != nil && (deref(st.AWS.Cancelled) || len(pending.ClaimedKey) == 0 &&
			(s.providers == nil || !s.providers.AllowsAWSJoin(st.AWS, pending.Owner))) {
			return controllink.Refuse(controllink.Unknown)
		}
		if !pending.Deadline.After(time.Now()) || !pending.CodeExpiry.After(time.Now()) {
			return controllink.Refuse(controllink.Expired)
		}
		if len(pending.ClaimedKey) != 0 && !bytes.Equal(pending.ClaimedKey, key) {
			return controllink.Refuse(controllink.Spent)
		}
		if len(pending.GuestKey) != 0 && !bytes.Equal(pending.GuestKey, key) {
			return controllink.Refuse(controllink.BadProof)
		}
		pending.ClaimedKey = key
		return nil
	})
	if err == nil && st == nil {
		return controllink.Refuse(controllink.Unknown)
	}
	return err
}

func (s *Service) pendingJoinProof(id string, pub, private []byte) ([]byte, error) {
	setup, attempt, ok := controllink.ParsePendingJoinID(id)
	if !ok || attempt == 1 || (len(pub) != 0) != (attempt == 0) {
		return nil, controllink.Refuse(controllink.Unknown)
	}
	if phase := s.phase.now(); phase == phaseReceiving || phase == phaseFrozen || phase == phaseForwarding {
		return nil, notTheirs{controllink.Refuse(controllink.Unavailable)}
	}
	st, _, err := s.readMachineSetup(context.Background(), setup)
	if err != nil {
		return nil, notTheirs{controllink.Refuse(controllink.Unavailable)}
	}
	if st == nil || st.PendingJoin == nil || s.records.Host(setup) != nil {
		return nil, controllink.Refuse(controllink.Unknown)
	}
	p := st.PendingJoin
	if p.Bootstrap == "" || !p.Deadline.After(time.Now()) || s.suspended(p.Owner) {
		return nil, controllink.Refuse(controllink.Unknown)
	}
	var secret []byte
	if attempt == 0 {
		if len(p.GuestKey) != 0 && !bytes.Equal(p.GuestKey, pub) {
			return nil, controllink.Refuse(controllink.BadProof)
		}
		secret = controllink.CodeSecret(private, p.Bootstrap)
	} else {
		if attempt != p.Attempt || !p.Marked || !p.DeliveryDeadline.After(time.Now()) && !p.CodeExpiry.After(time.Now()) {
			return nil, controllink.Refuse(controllink.Unknown)
		}
		pub = p.GuestKey
	}
	key, err := controllink.PendingJoinKey(private, pub, secret, "j:"+id)
	if err != nil {
		return nil, controllink.Refuse(controllink.BadProof)
	}
	return key, nil
}

func (s *Service) exchangePendingJoin(conn *Conn, id string, pub []byte) {
	defer conn.Close()
	line, err := conn.ReadWithin(15 * time.Second)
	if err != nil {
		return
	}
	var workspace string
	if json.Unmarshal([]byte(line), &workspace) != nil {
		return
	}
	setup, attempt, _ := controllink.ParsePendingJoinID(id)
	shown, err := s.guestPendingJoin(context.Background(), setup, workspace, attempt, pub)
	if err != nil {
		// A guest polls while the carrier confirms its workspace or signals a retry.
		_ = conn.SendNow("null")
		return
	}
	reply, err := json.Marshal(shown)
	if err == nil {
		_ = conn.SendNow(string(reply))
	}
}

func (s *Service) guestPendingJoin(ctx context.Context, setup, workspace string, attempt int64, pub []byte) (*string, error) {
	st, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		p := st.PendingJoin
		if workspace == "" || workspace != st.Workspace || st.Provider == "" || p == nil ||
			p.Bootstrap == "" || !p.Deadline.After(time.Now()) || s.records.Host(setup) != nil || s.suspended(p.Owner) {
			return controllink.Refuse(controllink.Unknown)
		}
		if attempt == 0 {
			if !controllink.ValidPublicKey(pub) || len(p.GuestKey) != 0 && !bytes.Equal(p.GuestKey, pub) ||
				len(p.ClaimedKey) != 0 && !bytes.Equal(p.ClaimedKey, pub) {
				return controllink.Refuse(controllink.BadProof)
			}
			p.GuestKey = pub
		} else if attempt != p.Attempt || !p.Marked || len(p.GuestKey) == 0 ||
			!p.DeliveryDeadline.After(time.Now()) && !p.CodeExpiry.After(time.Now()) {
			return controllink.Refuse(controllink.Unknown)
		}
		return nil
	})
	if err != nil || st == nil {
		return nil, err
	}
	if attempt == 0 {
		return new("registered"), nil
	}
	return s.codeForPendingGuest(ctx, setup, st)
}

func (s *Service) codeForPendingGuest(ctx context.Context, setup string, st *storedSetup) (*string, error) {
	p := st.PendingJoin
	if p.CodeID != "" {
		if !p.CodeExpiry.After(time.Now()) {
			return nil, controllink.Refuse(controllink.Expired)
		}
		code := s.pendingCode(p.CodeID)
		return new(code.Text()), nil
	}
	lifetime := min(controllink.CodeLifetime, time.Until(p.Deadline))
	if lifetime <= 0 {
		return nil, controllink.Refuse(controllink.Expired)
	}
	shown, id, err := s.issueSetupCode(ctx, p.Owner, setup, false, lifetime)
	if err != nil {
		return nil, err
	}
	kept, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		current := st.PendingJoin
		if current == nil || current.Attempt != p.Attempt || !current.Marked || !current.Deadline.After(time.Now()) ||
			!current.DeliveryDeadline.After(time.Now()) || s.records.Host(setup) != nil {
			return controllink.Refuse(controllink.Unknown)
		}
		if current.CodeID == "" {
			current.CodeID, current.CodeExpiry = id, shown.Expires.Time()
		}
		return nil
	})
	if err != nil || kept == nil {
		return nil, err
	}
	return s.codeForPendingGuest(ctx, setup, kept)
}

func (s *Service) pendingCode(id string) controllink.Code {
	private, public := s.codes.keys()
	return controllink.Code{Host: true, ControlKey: public, Secret: controllink.CodeSecret(private, id),
		URL: s.codes.URL, Pin: s.codes.Pin, Name: s.codes.Name}
}

func (s *Service) retryManualJoin(ctx context.Context, setup string, pending pendingJoin) (*wire.ControlCodeShown, int64, error) { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	lifetime := min(controllink.CodeLifetime, time.Until(pending.Deadline))
	if lifetime <= 0 {
		return nil, 0, fail(invalidParams, "The time to retry this join has ended.")
	}
	shown, code, err := s.issueSetupCode(ctx, pending.Owner, setup, pending.Manual, lifetime)
	if err != nil {
		return nil, 0, err
	}
	st, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		current := st.PendingJoin
		if current == nil || current.Owner != pending.Owner || current.Attempt != pending.Attempt ||
			len(current.ClaimedKey) != 0 || s.records.Host(setup) != nil {
			return fail(invalidParams, "The join changed. Refresh the setup and try again.")
		}
		if current.CodeExpiry.After(time.Now()) {
			return fail(invalidParams, "The current join code still works.")
		}
		current.CodeID, current.CodeExpiry = code, shown.Expires.Time()
		current.Attempt++
		step := st.step(wire.MachineSetupStepIDJoin)
		step.Attempt = current.Attempt
		step.transition(wire.MachineSetupStateNeedsYou, "Run the new install command on the machine.", "", time.Now())
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if st == nil {
		return nil, 0, fail(noSuchHost, "There is no pending machine setup.")
	}
	shown.SetupId = &setup
	return shown, st.PendingJoin.Attempt, nil
}

func (s *Service) retryPendingJoin(ctx context.Context, setup, owner string) (*wire.MachineSetupRetryResult, error) {
	missing := fail(noSuchHost, "There is no pending machine setup.")
	if owner == "" || !pendingSetupID.MatchString(setup) {
		return nil, missing
	}
	st, _, err := s.readMachineSetup(ctx, setup)
	if err != nil {
		return nil, err
	}
	if st == nil || st.PendingJoin == nil || st.PendingJoin.Owner != owner || s.records.Host(setup) != nil {
		return nil, missing
	}
	pending := *st.PendingJoin
	if !pending.Manual {
		return s.retryProviderJoin(ctx, setup, st)
	}
	if len(pending.ClaimedKey) != 0 {
		return nil, fail(invalidParams, "The machine is finishing its join.")
	}
	if pending.CodeExpiry.After(time.Now()) {
		if pending.Attempt > 1 {
			code := s.pendingCode(pending.CodeID)
			text := code.Text()
			return &wire.MachineSetupRetryResult{State: new(wire.MachineSetupStateNeedsYou), Attempt: &pending.Attempt,
				Code: &wire.ControlCodeShown{Text: text, Expires: dateOf(pending.CodeExpiry), SetupId: &setup,
					Command: new(InstallCommand(code.URL, code.Pin, text))}}, nil
		}
		return nil, fail(invalidParams, "The current join has not expired.")
	}
	shown, attempt, err := s.retryManualJoin(ctx, setup, pending)
	if err != nil {
		return nil, err
	}
	return &wire.MachineSetupRetryResult{State: new(wire.MachineSetupStateNeedsYou), Attempt: &attempt, Code: shown}, nil
}

func (s *Service) retryProviderJoin(ctx context.Context, setup string, before *storedSetup) (*wire.MachineSetupRetryResult, error) {
	p := before.PendingJoin
	if !p.Deadline.After(time.Now()) {
		return nil, fail(invalidParams, "The time to retry this join has ended.")
	}
	if p.Bootstrap == "" || s.providers == nil || !s.providers.MayRetryJoin(p.Owner, before.Provider) || before.Workspace == "" {
		return nil, fail(invalidParams, "This provider cannot send a new join code to this machine. If you can sign in to the machine, run a new install command there.")
	}
	if len(p.ClaimedKey) != 0 || p.CodeExpiry.After(time.Now()) && before.step(wire.MachineSetupStepIDJoin).State != wire.MachineSetupStateFailed {
		return nil, fail(invalidParams, "The current join has not expired.")
	}
	if p.Attempt > 1 && p.CodeID == "" && p.DeliveryDeadline.After(time.Now()) &&
		before.step(wire.MachineSetupStepIDJoin).State != wire.MachineSetupStateFailed {
		return &wire.MachineSetupRetryResult{State: new(wire.MachineSetupStateWaiting), Attempt: &p.Attempt}, nil
	}
	st, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		current := st.PendingJoin
		if current == nil || current.Attempt != p.Attempt || current.Owner != p.Owner ||
			st.Provider != before.Provider || st.Workspace != before.Workspace ||
			len(current.ClaimedKey) != 0 || s.records.Host(setup) != nil {
			return fail(invalidParams, "The join changed. Refresh the setup and try again.")
		}
		if current.RemoveAttempt != 0 {
			return fail(invalidParams, "The provider still has the previous join marker. Try again when it clears.")
		}
		if current.Attempt > 1 {
			current.RemoveAttempt = current.Attempt
		}
		current.Attempt++
		current.CodeID, current.CodeExpiry, current.Marked = "", time.Time{}, false
		now := time.Now()
		current.DeliveryDeadline = minJoinTime(current.Deadline, now.Add(controllink.JoinRetryWindow))
		step := st.step(wire.MachineSetupStepIDJoin)
		step.Attempt = current.Attempt
		step.transition(wire.MachineSetupStateWaiting, "Asking the provider to send a new join code.", "", now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, fail(noSuchHost, "There is no pending machine setup.")
	}
	s.providers.Republish()
	s.inBackground(func() { s.deliverPendingJoin(setup, st.PendingJoin.Attempt) })
	return &wire.MachineSetupRetryResult{State: new(wire.MachineSetupStateWaiting), Attempt: &st.PendingJoin.Attempt}, nil
}

func minJoinTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Service) deliverPendingJoin(setup string, attempt int64) {
	ctx := context.Background()
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		st, _, err := s.readMachineSetup(ctx, setup)
		if err != nil || st == nil || st.PendingJoin == nil || st.PendingJoin.Attempt != attempt {
			return
		}
		p := st.PendingJoin
		if s.records.Host(setup) != nil || !p.DeliveryDeadline.After(time.Now()) && !p.CodeExpiry.After(time.Now()) {
			s.endJoinDelivery(ctx, setup, st)
			return
		}
		err = s.deliverJoinMarker(ctx, setup, st)
		if err != nil && providers.FailureReason(err) != providers.RetryCreate {
			s.noteJoinDelivery(ctx, setup, attempt, wire.MachineSetupStateFailed, err.Error())
			s.endJoinDelivery(ctx, setup, st)
			return
		}
		if err != nil {
			s.noteJoinDelivery(ctx, setup, attempt, wire.MachineSetupStateWaiting,
				fmt.Sprintf("Trying again in %.0f s: %s", delay.Seconds(), err.Error()))
		} else if !p.Marked {
			s.noteJoinDelivery(ctx, setup, attempt, wire.MachineSetupStateWaiting, "Waiting for the machine to take the new join code.")
		}
		select {
		case <-s.stop:
			return
		case <-time.After(delay):
		}
	}
}

func (s *Service) deliverJoinMarker(ctx context.Context, setup string, st *storedSetup) error {
	p := st.PendingJoin
	if !s.providers.MayRetryJoin(p.Owner, st.Provider) || s.suspended(p.Owner) {
		return fail(notPermitted, "The owner can no longer use this provider.")
	}
	if p.RemoveAttempt > 0 {
		err := s.providers.JoinMarker(st.Provider, st.Workspace, controllink.PendingJoinMarkerID(p.Marker, p.RemoveAttempt), true)
		if err != nil {
			return err
		}
	}
	if !p.Marked {
		err := s.providers.JoinMarker(st.Provider, st.Workspace, controllink.PendingJoinMarkerID(p.Marker, p.Attempt), false)
		if err != nil {
			return err
		}
	}
	if p.Marked && p.RemoveAttempt == 0 {
		return nil
	}
	_, err := s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		if st.PendingJoin == nil || st.PendingJoin.Attempt != p.Attempt {
			return controllink.Refuse(controllink.Unknown)
		}
		st.PendingJoin.Marked, st.PendingJoin.RemoveAttempt = true, 0
		return nil
	})
	return err
}

func (s *Service) endJoinDelivery(ctx context.Context, setup string, st *storedSetup) {
	p := st.PendingJoin
	if st.step(wire.MachineSetupStepIDJoin).State != wire.MachineSetupStateFailed && s.records.Host(setup) == nil {
		detail := "The new join code expired before the machine joined."
		if len(p.GuestKey) == 0 {
			detail = "The machine did not register for automatic Retry. An older installer cannot receive a new code."
		} else if p.CodeID == "" {
			detail = "The machine did not take the new join code in time."
		}
		s.noteJoinDelivery(ctx, setup, p.Attempt, wire.MachineSetupStateFailed, detail)
	}
	for _, attempt := range []int64{p.RemoveAttempt, p.Attempt} {
		if attempt == 0 {
			continue
		}
		if err := s.providers.JoinMarker(st.Provider, st.Workspace, controllink.PendingJoinMarkerID(p.Marker, attempt), true); err != nil {
			s.log("machine " + setup + ": could not clear the join marker: " + err.Error())
			return
		}
	}
	_, _ = s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		if st.PendingJoin != nil && st.PendingJoin.Attempt == p.Attempt {
			st.PendingJoin.Marked, st.PendingJoin.RemoveAttempt = false, 0
			st.PendingJoin.DeliveryDeadline = time.Time{}
		}
		return nil
	})
}

func (s *Service) noteJoinDelivery(ctx context.Context, setup string, attempt int64, state wire.MachineSetupState, detail string) {
	_, _ = s.changeMachineSetup(ctx, setup, false, func(st *storedSetup) error {
		if st.PendingJoin != nil && st.PendingJoin.Attempt == attempt && s.records.Host(setup) == nil &&
			len(st.PendingJoin.ClaimedKey) == 0 {
			step := st.step(wire.MachineSetupStepIDJoin)
			problem := ""
			if state == wire.MachineSetupStateFailed {
				detail, problem = "", detail
			}
			step.transition(state, detail, problem, time.Now())
		}
		return nil
	})
	s.providers.Republish()
}

func (s *Service) pendingJoinForOwner(setup, owner string) (*wire.MachineSetup, bool) {
	ctx := context.Background()
	st, _, err := s.readMachineSetup(ctx, setup)
	if err != nil {
		// A store failure cannot expose another person's setup.
		return nil, true
	}
	if st == nil || st.PendingJoin == nil {
		return nil, false
	}
	if st.PendingJoin.Owner != owner {
		return nil, true
	}
	if step := st.step(wire.MachineSetupStepIDJoin); step != nil && step.State == wire.MachineSetupStateFailed && st.PendingJoin.Bootstrap == "" {
		step.Error += " This machine cannot receive a code automatically. Run a new install command on the machine."
	}
	return st.wire(time.Now(), s.readSetupTimes(ctx, st)), true
}

func (s *Service) isReplacementJoin(ctx context.Context, setup string) bool {
	st, _, err := s.readMachineSetup(ctx, setup)
	return err == nil && st != nil && st.PendingJoin != nil && !st.PendingJoin.Manual && st.PendingJoin.Attempt > 1
}

func (s *Service) resumePendingJoinDelivery() {
	ctx := context.Background()
	keys, err := s.cfg.Store.List(ctx, machineSetupPrefix)
	if err != nil {
		return
	}
	for _, key := range keys {
		setup := strings.TrimSuffix(strings.TrimPrefix(key.Key, machineSetupPrefix), ".json")
		st, _, err := s.readMachineSetup(ctx, setup)
		if err == nil && st != nil && st.PendingJoin != nil && st.PendingJoin.Attempt > 1 &&
			!st.PendingJoin.DeliveryDeadline.IsZero() {
			s.inBackground(func() { s.deliverPendingJoin(setup, st.PendingJoin.Attempt) })
		}
	}
}

func (s *Service) cancelProviderJoin(provider, workspace, person string) error {
	for _, wait := range s.joinWaits() {
		if wait.Provider != provider || wait.Workspace != workspace {
			continue
		}
		_, err := s.changeMachineSetup(context.Background(), wait.Host, false, func(st *storedSetup) error {
			pending := st.PendingJoin
			if pending == nil {
				return nil
			}
			if person != "" && pending.Owner != person {
				return fail(notPermitted, "Only the setup's owner can delete the pending workspace.")
			}
			if len(pending.ClaimedKey) != 0 {
				return fail(invalidParams, "The machine joined. Delete the machine instead.")
			}
			pending.Deadline, pending.DeliveryDeadline, pending.CodeExpiry = time.Now(), time.Now(), time.Now()
			return nil
		})
		return err
	}
	return nil
}
