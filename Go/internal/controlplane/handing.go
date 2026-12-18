package controlplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Two copies never serve after a move (#8167, the StoreHandover model in
// specs/058-control-plane/model). The frozen phase was in memory only, and the old copy did
// not ask the new one how the take went: a lost answer to handover/take, or a restart of the
// old copy before its forwarding mark was on disk, made it serve beside the new copy.
//
// The old copy now writes a handing-over mark in its own store before handover/take. With
// that mark, a failed take and a restart keep it frozen, and it asks the new copy
// (handover/status) whether it took over. It serves again only when the new copy has not,
// and only after the new copy has said that it will refuse a later take (handover/refuse).
// The forwarding mark ends the handing-over mark; with the same address nothing ends it, so
// the old copy stays frozen across restarts.
//
// The receiving copy keeps its own marks: receiving (written when it starts empty), took
// (written as it takes over, before it serves) and refused. Started again with records that
// it did not take, it receives again and does not serve.

// handingMark is the old copy's note that it hands over to the copy at URL.
type handingMark struct {
	Move  string        `json:"move"`
	URL   string        `json:"url"`
	Pin   *string       `json:"pin,omitempty"`
	Until records.Stamp `json:"until"`
	// Took is true once the new copy said that it took over.
	Took bool `json:"took,omitempty"`
}

func (m handingMark) endpoint() records.Endpoint { return records.Endpoint{URL: m.URL, Pin: m.Pin} }

// The receiving copy's marks, in its own store: never copied (a copy takes only v1/).
const (
	receivingMarkKey = "handover/receiving"
	tookMarkKey      = "handover/took"
	refusedMarkKey   = "handover/refused"
)

// handingKey is where this copy notes a handover under way: one per copy's address.
func (s *Service) handingKey() string {
	return "handover/handing-" + controllink.B64URL([]byte(s.cfg.URL))
}

// putMark writes a mark whatever was there.
func (s *Service) putMark(ctx context.Context, key string, data []byte) error {
	_, err := s.cfg.Store.Put(ctx, key, data, store.Always)
	return err
}

// hasMark says whether the store has the mark.
func (s *Service) hasMark(ctx context.Context, key string) (bool, error) {
	object, err := s.cfg.Store.Get(ctx, key)
	return object != nil, err
}

func (s *Service) markHanding(ctx context.Context, mark handingMark) error {
	data, err := records.Encode(mark)
	if err != nil {
		return err
	}
	return s.putMark(ctx, s.handingKey(), data)
}

// readHanding is the handing-over mark, or nil. A mark that does not read is an error.
func (s *Service) readHanding(ctx context.Context) (*handingMark, error) {
	object, err := s.cfg.Store.Get(ctx, s.handingKey())
	if err != nil || object == nil {
		return nil, err
	}
	var mark handingMark
	if err := json.Unmarshal(object.Data, &mark); err != nil {
		return nil, fmt.Errorf("the handover's mark does not read: %w", err)
	}
	if mark.URL == "" {
		return nil, errors.New("the handover's mark has no address")
	}
	return &mark, nil
}

// clearHanding ends the handing-over mark: the new copy did not take over, members are sent
// on to it, or a person unfroze this copy.
func (s *Service) clearHanding() {
	if err := s.cfg.Store.Delete(context.Background(), s.handingKey()); err != nil {
		s.log("the handover's mark could not be removed: " + err.Error())
	}
}

// settled is how a take that got no answer ended.
type settled int

const (
	// settledTook: the new copy took over.
	settledTook settled = iota
	// settledRefused: the new copy did not take over, and refuses a later take.
	settledRefused
	// settledLeft: this copy stops, or a person unfroze it.
	settledLeft
)

// settleTake asks the new copy, until it answers, whether it took over. It stops when this
// copy stops or is no longer frozen. On settledRefused, the mark is cleared.
func (s *Service) settleTake(ctx context.Context, endpoint records.Endpoint) settled {
	every := cmp.Or(s.moving.dialEvery, 5*time.Second)
	said := ""
	for {
		if s.phase.now() != phaseFrozen {
			return settledLeft
		}
		took, err := s.askTook(ctx, endpoint)
		if err == nil {
			if !took {
				s.clearHanding()
				return settledRefused
			}
			return settledTook
		}
		if words := moveWords(err); words != said {
			said = words
			s.log("this copy stays frozen until the new copy at " + endpoint.URL + " says whether it took over: " + words)
		}
		select {
		case <-s.stop:
			return settledLeft
		case <-ctx.Done():
			return settledLeft
		case <-time.After(every):
		}
	}
}

// askTook dials the new copy and asks whether it took over. A copy that still receives is
// told to refuse a later take, and has not taken over once it agrees.
func (s *Service) askTook(ctx context.Context, endpoint records.Endpoint) (bool, error) {
	pin := ""
	if endpoint.Pin != nil {
		pin = *endpoint.Pin
	}
	dial, cancel := context.WithTimeout(ctx, handoverCallPatience)
	defer cancel()
	link, err := DialHandover(dial, endpoint.URL, pin, s.privateKey())
	if err != nil {
		return false, err
	}
	defer link.Close()
	status, err := link.Status()
	if err != nil {
		return false, err
	}
	switch status.Phase {
	case phaseServing, phaseForwarding:
		return true, nil
	case phaseReceiving:
		if _, err := link.Call("handover/refuse", nil); err != nil {
			return false, err
		}
		return false, nil
	}
	return false, fmt.Errorf("the new copy is %s", status.Phase)
}

// tookOver notes in the mark that the new copy took over, so a restart need not ask.
func (s *Service) tookOver(ctx context.Context, mark handingMark) {
	mark.Took = true
	if err := s.markHanding(ctx, mark); err != nil {
		s.log("the handover's mark could not note the take: " + err.Error())
	}
}

// resumeHandingIfMarked keeps a copy that stopped during a handover frozen, and finishes the
// handover: it asks the new copy whether it took over, then forwards or serves again. A
// forwarding mark wins over it.
func (s *Service) resumeHandingIfMarked(ctx context.Context) error {
	mark, err := s.readHanding(ctx)
	if mark == nil && err == nil {
		return nil
	}
	if s.phase.now() == phaseForwarding {
		s.clearHanding()
		return nil
	}
	s.methods.setFrozen(true)
	s.phase.set(phaseFrozen)
	if err != nil {
		// Two copies must never serve: a person unfreezes it (agents-control handover unfreeze).
		s.log("frozen: " + err.Error())
		return nil
	}
	s.log("frozen again: a handover to " + mark.URL + " was under way when this copy stopped")
	if mark.Took && mark.URL == s.cfg.URL {
		s.log("this one stays frozen: the new copy took over at this address")
		return nil
	}
	go s.resumeHanding(context.WithoutCancel(ctx), *mark)
	return nil
}

// resumeHanding finishes the handover of the mark after a restart, and keeps its move's record.
func (s *Service) resumeHanding(ctx context.Context, mark handingMark) {
	if s.moving.take(mark.Move) {
		defer s.moving.release()
	}
	move := s.keptMove(ctx, mark.Move)
	if !mark.Took {
		switch s.settleTake(ctx, mark.endpoint()) {
		case settledLeft:
			return
		case settledRefused:
			s.moveFailed(ctx, &move, "The new copy did not take over before this copy stopped.", true)
			return
		case settledTook:
		}
		s.tookOver(ctx, mark)
	}
	if mark.URL == s.cfg.URL {
		s.log("this one stays frozen: the new copy took over at this address")
		move.Phase = wire.ControlMovePhaseDone
		move.FailedPhase, move.Error = nil, nil
		s.moveChanged(ctx, &move)
		return
	}
	if err := s.forwardTo([]records.Endpoint{mark.endpoint()}, mark.Until.Time); err != nil {
		s.moveFailed(ctx, &move, fmt.Sprintf("The new copy took over, but this one could not send members to it: %v. Pair each client with %s again.", err, mark.URL), false)
		return
	}
	s.clearHanding()
	move.Phase, move.ForwardingUntil = wire.ControlMovePhaseForwarding, new(dateOf(mark.Until.Time))
	move.FailedPhase, move.Error = nil, nil
	s.moveChanged(ctx, &move)
}

// keptMove is the move of the id as the store keeps it, or one with only its id.
func (s *Service) keptMove(ctx context.Context, id string) wire.ControlMove {
	move := wire.ControlMove{ID: id, Phase: wire.ControlMovePhaseCopying, StartedAt: dateOf(moveStarted(moveKey(id)))}
	object, err := s.cfg.Store.Get(ctx, moveKey(id))
	if err == nil && object != nil {
		_ = json.Unmarshal(object.Data, &move)
	}
	return move
}

// handoverRefuse is handover/refuse: a receiving copy that has not taken over refuses any
// later take, because the old copy serves again.
func (s *Service) handoverRefuse(ctx context.Context) (any, error) {
	s.taking.Lock()
	defer s.taking.Unlock()
	took, err := s.hasMark(ctx, tookMarkKey)
	if err != nil {
		return nil, err
	}
	if took || s.phase.now() != phaseReceiving {
		return nil, refuseHandover("This copy took over already.")
	}
	if err := s.putMark(ctx, refusedMarkKey, []byte("{}")); err != nil {
		return nil, err
	}
	s.log("refuses to take over: the old copy serves again")
	return s.handoverStatus(), nil
}
