package controlplane

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	setupScriptMost = 512 << 10
	setupSendsMost  = 100
	setupSendAge    = 7 * 24 * time.Hour
	setupUsers      = "v1/users/"
)

type setupSendSlot struct {
	ID      string    `json:"id"`
	Root    []byte    `json:"root"`
	Seq     int64     `json:"seq"`
	Expires time.Time `json:"expires"`
}

type storedSetupScript struct {
	Delivery wire.SetupScriptDelivery `json:"delivery"`
	Expires  *time.Time               `json:"expires,omitempty"`
	Accepted bool                     `json:"accepted,omitempty"`
}

func setupScriptKey(person string) string   { return setupUsers + person + "/setup-script.json" }
func setupSendsPrefix(person string) string { return setupUsers + person + "/setup-sends/" }

func setupScriptID(r wire.LockRecord) string {
	return machinelock.ContentHash(machinelock.RecordData(r))
}

func (s *Service) setupScriptMember(state *machinelock.State, host string) bool {
	h := s.records.Host(host)
	if h == nil || (h.Forgotten != nil && *h.Forgotten) {
		return false
	}
	member, ok := state.Member(h.PublicKey)
	return ok && member.ID == host && member.Kind == wire.LockEntryKindAddMachine
}

func (s *Service) setupScriptLock(ctx context.Context, host string) (string, *machinelock.State, error) {
	h := s.records.Host(host)
	person := s.ownerOf(host)
	if h == nil || (h.Forgotten != nil && *h.Forgotten) || person == "" || s.suspended(person) {
		return "", nil, fail(notPermitted, "This machine cannot use Your set-up.")
	}
	chain, err := s.locks.Get(ctx, person)
	if err != nil {
		return "", nil, err
	}
	state, err := machinelock.Check(chain.Entries)
	if err != nil || !s.setupScriptMember(state, host) {
		return "", nil, fail(wire.FailureNotInLock, "Your set-up waits for this machine to join your lock.")
	}
	return person, state, nil
}

// editSetupScript retries conditional writes across control plane copies.
func editSetupScript[T any](ctx context.Context, st store.Store, key string, edit func(*T) (bool, error)) error {
	for range 5 {
		kept, when, err := readSetupScriptObject[T](ctx, st, key)
		if err != nil {
			return err
		}
		var value T
		if kept != nil {
			value = *kept
		}
		changed, err := edit(&value)
		if err != nil || !changed {
			return err
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if len(data) > setupScriptMost {
			return fail(invalidParams, "The setup.sh record is over 512 KiB.")
		}
		if _, err := st.Put(ctx, key, data, when); !store.IsConflict(err) {
			return err
		}
	}
	return fail(storeUnavailable, "Your set-up changed at the same time. Try again.")
}

func readSetupScriptObject[T any](ctx context.Context, st store.Store, key string) (*T, store.Condition, error) {
	obj, err := st.Get(ctx, key)
	if err != nil || obj == nil {
		return nil, store.Absent, err
	}
	when := store.Matching(obj.ETag)
	if len(obj.Data) > setupScriptMost {
		return nil, when, errors.New("the setup.sh record is over 512 KiB")
	}
	var value T
	return &value, when, json.Unmarshal(obj.Data, &value)
}

func checkStoredSetupScript(state *machinelock.State, delivery wire.SetupDeliver) error {
	r := delivery.Approval
	if delivery.Script != "setup" || r.Subject != "setup" || r.Kind != machinelock.KindSetupScript {
		return fail(invalidParams, "The approval must be for setup.sh.")
	}
	if _, err := machinelock.CheckRecord(state, r); err != nil {
		return fail(notPermitted, "This setup.sh is not one this machine can trust.")
	}
	if machinelock.Removed(r) && r.Scope == machinelock.ScopeMade && delivery.Text == "" {
		return nil
	}
	a, err := machinelock.SetupScriptOf(r.Content)
	if err != nil || delivery.Text == "" || len(delivery.Text) > 64<<10 ||
		a.Size != int64(len(delivery.Text)) || a.Hash != machinelock.ContentHash([]byte(delivery.Text)) {
		return fail(invalidParams, "The approval does not match setup.sh.")
	}
	return nil
}

// store-bounds: kind=document; count=1 approved script per person, 100 pending sends per person; size=512KiB each; age=approval until replaced or removed, sends 7 days; applied=on write, acknowledgement and hourly sweep
func (s *Service) storeSetupScript(ctx context.Context, host string, delivery wire.SetupScriptDelivery) error {
	person, state, err := s.setupScriptLock(ctx, host)
	if err != nil {
		return err
	}
	sender, err := machinelock.CheckSetupSender(state, delivery)
	if err != nil || sender.ID != host {
		return fail(notPermitted, "The machine that signed this setup.sh must store it.")
	}
	if err := checkStoredSetupScript(state, delivery.Setup); err != nil {
		return err
	}
	delivery.Setup.Made = nil // The scope in the signed approval decides this.
	next := storedSetupScript{Delivery: delivery}
	key := setupScriptKey(person)
	scope := delivery.Setup.Approval.Scope
	if scope != machinelock.ScopeMade {
		target, ok := strings.CutPrefix(scope, "m:")
		if !ok || target == host || s.records.Host(target) == nil || s.ownerOf(target) != person {
			return fail(notPermitted, "Send Set-up needs another of your machines.")
		}
		if !s.pullsSetupScript(target) {
			return fail(invalidParams, "This machine needs an update before it can take a stored setup.sh.")
		}
		key = setupSendsPrefix(person) + target + ".json"
		now := time.Now()
		r := delivery.Setup.Approval
		slot := setupSendSlot{ID: setupScriptID(r), Root: r.Root, Seq: r.Seq, Expires: now.Add(setupSendAge)}
		if old, _, err := readSetupScriptObject[storedSetupScript](ctx, s.cfg.Store, key); err != nil {
			return err
		} else if old != nil && setupScriptID(old.Delivery.Setup.Approval) == slot.ID {
			return nil
		}
		if err := reserveSetupSend(ctx, s.cfg.Store, person, target, slot, now); err != nil {
			return err
		}
		next.Expires = &slot.Expires
	}
	return editSetupScript(ctx, s.cfg.Store, key, func(had *storedSetupScript) (bool, error) {
		before, after := had.Delivery.Setup.Approval, next.Delivery.Setup.Approval
		if bytes.Equal(before.Root, after.Root) && before.Seq >= after.Seq {
			if setupScriptID(before) == setupScriptID(after) {
				return false, nil
			}
			return false, fail(changedElsewhere, "A newer approval of setup.sh was stored. Review it and approve it again.")
		}
		*had = next
		return true, nil
	})
}

// A conditional index gives all control plane copies the same 100 places. Only
// the per-machine document contains the script. A failed write leaves its place
// available for a retry to the same machine and gives it back after seven days.
func reserveSetupSend(ctx context.Context, st store.Store, person, host string, slot setupSendSlot, now time.Time) error {
	return editSetupScript(ctx, st, setupSendsPrefix(person)+"index", func(slots *map[string]setupSendSlot) (bool, error) {
		if *slots == nil {
			*slots = make(map[string]setupSendSlot)
		}
		for id, had := range *slots {
			if !now.Before(had.Expires) {
				delete(*slots, id)
			}
		}
		had, ok := (*slots)[host]
		if ok && bytes.Equal(had.Root, slot.Root) && had.Seq >= slot.Seq {
			if had.ID == slot.ID {
				return false, nil
			}
			return false, fail(changedElsewhere, "A newer approval of setup.sh was stored. Review it and approve it again.")
		}
		if !ok && len(*slots) >= setupSendsMost {
			return false, fail(invalidParams, "There are 100 pending Send Set-up requests. Wait for a machine to take one.")
		}
		(*slots)[host] = slot
		return true, nil
	})
}

func (s *Service) setupScript(ctx context.Context, host string, p wire.MachineSetupScriptRead) (wire.MachineSetupScriptResult, error) {
	var out wire.MachineSetupScriptResult
	person, state, err := s.setupScriptLock(ctx, host)
	if err != nil {
		return out, err
	}
	key := setupSendsPrefix(person) + host + ".json"
	if p.Accepted != nil {
		id := *p.Accepted
		if len(id) != 64 {
			return out, fail(invalidParams, "The setup.sh delivery id is invalid.")
		}
		if _, err := hex.DecodeString(id); err != nil {
			return out, fail(invalidParams, "The setup.sh delivery id is invalid.")
		}
		if err := acceptSetupSend(ctx, s.cfg.Store, key, id, time.Now()); err != nil {
			return out, err
		}
		return out, editSetupScript(ctx, s.cfg.Store, setupSendsPrefix(person)+"index", func(slots *map[string]setupSendSlot) (bool, error) {
			if (*slots)[host].ID != id {
				return false, nil
			}
			delete(*slots, host)
			return true, nil
		})
	}
	pending, _, err := readSetupScriptObject[storedSetupScript](ctx, s.cfg.Store, key)
	if err != nil {
		return out, err
	}
	if pending != nil && !pending.Accepted && pending.Expires != nil && time.Now().Before(*pending.Expires) {
		id := setupScriptID(pending.Delivery.Setup.Approval)
		slots, _, err := readSetupScriptObject[map[string]setupSendSlot](ctx, s.cfg.Store, setupSendsPrefix(person)+"index")
		if err != nil {
			return out, err
		}
		if slots != nil && (*slots)[host].ID == id && time.Now().Before((*slots)[host].Expires) {
			out.Delivery, out.ID = &pending.Delivery, &id
			return out, nil
		}
	}
	st, _, err := s.readMachineSetup(ctx, host)
	if err != nil || st == nil || !st.UserPull || st.userAfterProjects() {
		return out, err
	}
	step := st.step(wire.MachineSetupStepIDUser)
	if step == nil || step.Hash != "" || step.State == wire.MachineSetupStateFailed || step.State == wire.MachineSetupStateDone {
		return out, nil
	}
	made, err := s.approvedSetupScript(ctx, person)
	if err != nil {
		return out, err
	}
	if made != nil && bytes.Equal(made.Delivery.Setup.Approval.Root, state.Root[:]) {
		out.Delivery = &made.Delivery
		out.Delivery.Setup.Made = new(true)
	}
	return out, nil
}

func acceptSetupSend(ctx context.Context, st store.Store, key, id string, now time.Time) error {
	return editSetupScript(ctx, st, key, func(had *storedSetupScript) (bool, error) {
		if had.Accepted || had.Expires == nil || (id == "" && now.Before(*had.Expires)) ||
			(id != "" && setupScriptID(had.Delivery.Setup.Approval) != id) {
			return false, nil
		}
		had.Accepted = true
		had.Delivery.Setup.Text = ""
		return true, nil
	})
}

func (s *Service) approvedSetupScript(ctx context.Context, person string) (*storedSetupScript, error) {
	made, _, err := readSetupScriptObject[storedSetupScript](ctx, s.cfg.Store, setupScriptKey(person))
	if made != nil && machinelock.Removed(made.Delivery.Setup.Approval) {
		return nil, err
	}
	return made, err
}

func (s *Service) pullsSetupScript(host string) bool {
	h := s.records.Host(host)
	return h != nil && wire.Has(hostCapabilities(*h), wire.CapHostSetupScriptPull1)
}

// prepareSetupScript decides whether projects must wait, before returning pull
// work. A legacy sender may still have the only copy of an approval.
func (s *Service) prepareSetupScript(ctx context.Context, host string, st *storedSetup) (*storedSetup, error) {
	compare := st.step(wire.MachineSetupStepIDCompare)
	compared := st.Expect != "" && compare != nil && compare.State == wire.MachineSetupStateDone
	if st.UserAsked {
		return s.expireSetupScriptWait(ctx, host, st)
	}
	if !compared && !st.claimed() {
		return st, nil
	}
	made := s.madeWorkspace(ctx, host)
	if !st.claimed() && s.pools != nil {
		pool, err := s.pools.poolOf(ctx, s.records.Host(host), made)
		if err != nil || pool != nil {
			return st, err
		}
	}
	approved, err := s.approvedSetupScript(ctx, s.ownerOf(host))
	if err != nil {
		return st, err
	}
	legacyUnknown := false
	if approved == nil && made != nil && s.providers != nil {
		sender := s.providers.CarrierOf(made.Provider)
		h := s.records.Host(sender)
		legacyUnknown = h != nil && sender != host && wire.Has(hostCapabilities(*h), wire.CapHostMachineSetup2) && !s.pullsSetupScript(sender)
	}
	updated, err := s.changeMachineSetup(ctx, host, false, func(next *storedSetup) error {
		if next.UserAsked {
			return nil
		}
		next.UserAsked, next.UserPull, next.UserAskedAt = true, true, new(time.Now())
		if (approved != nil || legacyUnknown) && next.step(wire.MachineSetupStepIDUser) == nil {
			detail := "Waiting for this machine to be in your lock. A device that can sign must be online."
			if legacyUnknown {
				detail = "The approving machine has not stored setup.sh. Connect that machine to store it."
			}
			_, _, err := next.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser,
				State: wire.MachineSetupStateNeedsYou, Detail: &detail}, time.Now())
			return err
		}
		return nil
	})
	if err == nil {
		s.setupChanged(ctx, host)
	}
	return updated, err
}

func sweepSetupSends(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
	people, err := store.Folders(ctx, st, setupUsers)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, person := range people {
		keys, err := st.List(ctx, setupSendsPrefix(person))
		if err != nil {
			return count, err
		}
		for _, key := range keys {
			if !strings.HasSuffix(key.Key, ".json") {
				continue
			}
			pending, _, err := readSetupScriptObject[storedSetupScript](ctx, st, key.Key)
			if err != nil {
				return count, err
			}
			if pending == nil || pending.Accepted || pending.Expires == nil || now.Before(*pending.Expires) {
				continue
			}
			if err := acceptSetupSend(ctx, st, key.Key, "", now); err != nil {
				return count, err
			}
			count++
			if count >= most {
				return count, nil
			}
		}
	}
	return count, nil
}

func (s *Service) expireSetupScriptWait(ctx context.Context, host string, st *storedSetup) (*storedSetup, error) {
	due := func(st *storedSetup) bool {
		step := st.step(wire.MachineSetupStepIDUser)
		return st.UserPull && st.UserAskedAt != nil && time.Since(*st.UserAskedAt) >= 24*time.Hour &&
			step != nil && step.Hash == "" && (step.State == wire.MachineSetupStateWaiting || step.State == wire.MachineSetupStateNeedsYou)
	}
	if !due(st) {
		return st, nil
	}
	next, err := s.changeMachineSetup(ctx, host, false, func(current *storedSetup) error {
		if !due(current) {
			return nil
		}
		words := current.step(wire.MachineSetupStepIDUser).Detail
		if words == "" {
			words = "setup.sh did not reach this machine in 24 hours."
		}
		_, _, err := current.report(wire.MachineSetupReport{Step: wire.MachineSetupStepIDUser,
			State: wire.MachineSetupStateFailed, Error: &words}, time.Now())
		return err
	})
	if err == nil {
		s.setupChanged(ctx, host)
	}
	return next, err
}
