package controlplane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Wanted polls (#8311, spec 8311-forge-events-on-every-machine). A machine whose server
// cannot poll here (it wants a sign-in) sends the poll as a want (bus/want). The want never
// takes the poll's lease: the machine stands by on it (busStandBy), so the events of the
// machine that holds it are delivered here (busDeliverTo). The control plane passes every
// want of a person to the person's other machines (bus/wanted); one with a folder of the
// same project and a server of the same name polls it, as for a wait of its own, and takes
// the lease as usual.
//
// What a copy keeps is the wants of every machine of its own and of its peers' (the mesh
// sends each change), each for busStandbyFor from its last ask. It holds no token and no
// event data: a want is routing data, as a subscription's subject is.

const (
	// busWantsMost bounds one machine's wants, as busLeasesMost bounds a lease call.
	busWantsMost = busLeasesMost
	// busWantArgumentsMost bounds a want's arguments, encoded.
	busWantArgumentsMost = 16 << 10
	// busWantedTellEvery is how often a machine is told the same list again, so one that
	// connected since, or lost a notification, has it.
	busWantedTellEvery = time.Minute
)

// busWant is one machine's want, and when it last asked.
type busWant struct {
	want wire.BusWantedPoll
	at   time.Time
}

// busHostWants is one machine's wants, by poll, and its person.
type busHostWants struct {
	person string
	polls  map[string]busWant
}

// busTold is what a machine was last told of the wants, and when.
type busTold struct {
	sum string
	at  time.Time
}

// busWantsPeer is a change of one machine's wants, from the copy that holds it.
type busWantsPeer struct {
	Person string               `json:"person"`
	Host   string               `json:"host"`
	Wants  []wire.BusWantedPoll `json:"wants"`
}

func checkBusWant(w wire.BusWantedPoll) error {
	if err := checkBusPoll(w.Poll); err != nil {
		return err
	}
	switch {
	case w.Project == "" || len(w.Project) > busTextMost:
		return fmt.Errorf("a project is 1 to %d bytes", busTextMost)
	case w.Server == "" || len(w.Server) > busTextMost:
		return fmt.Errorf("a server is 1 to %d bytes", busTextMost)
	case w.Event == "" || len(w.Event) > busTextMost:
		return fmt.Errorf("an event is 1 to %d bytes", busTextMost)
	}
	if raw, _ := json.Marshal(w.Arguments); len(raw) > busWantArgumentsMost {
		return fmt.Errorf("the arguments are more than %d bytes", busWantArgumentsMost)
	}
	return nil
}

// busWantCall is bus/want: host's wants kept and stood by on, the ones it let go dropped,
// and who holds each poll now. A change is passed on to the person's other machines.
func (s *Service) busWantCall(ctx context.Context, host string, p wire.BusWant, now time.Time) (wire.BusWantAnswer, error) {
	if s.records.Host(host) == nil {
		return wire.BusWantAnswer{}, fail(noSuchHost, "No machine is called %s.", host)
	}
	if len(p.Wants) > busWantsMost || len(p.Release) > busWantsMost {
		return wire.BusWantAnswer{}, fail(invalidParams, "Send at most %d wants and %d to let go.", busWantsMost, busWantsMost)
	}
	for _, w := range p.Wants {
		if err := checkBusWant(w); err != nil {
			return wire.BusWantAnswer{}, fail(invalidParams, "A want: %v.", err)
		}
	}
	for _, poll := range p.Release {
		if err := checkBusPoll(poll); err != nil {
			return wire.BusWantAnswer{}, fail(invalidParams, "A poll: %v.", err)
		}
	}
	person := s.ownerOf(host)
	bus := busOf(person)
	out := wire.BusWantAnswer{Polls: []wire.BusWantHolder{}}
	var polls []string
	for _, w := range p.Wants {
		polls = append(polls, w.Poll)
		h := wire.BusWantHolder{Poll: w.Poll}
		if holder := s.busHolder(ctx, bus, host, w.Poll, now); holder != "" {
			h.Holder = &holder
		}
		out.Polls = append(out.Polls, h)
	}
	// Stand by on each, never take it: the holder's events come here.
	s.busStandBy(host, nil, polls, p.Release, now)
	changed := s.busKeepWants(person, host, p.Wants, p.Release, now)
	if changed && s.mesh != nil {
		s.mesh.broadcast(encodePeer("busWants", busWantsPeer{Person: person, Host: host, Wants: s.busWantsOf(host)}))
	}
	s.busTellWanted(person, now)
	return out, nil
}

// busHolder is the machine that holds poll's lease now, other than host; "" for none.
func (s *Service) busHolder(ctx context.Context, bus, host, poll string, now time.Time) string {
	obj, err := s.cfg.Store.Get(ctx, busLeaseKey(bus, poll))
	if err != nil || obj == nil {
		return ""
	}
	var l busLease
	if json.Unmarshal(obj.Data, &l) != nil || l.Holder == host || !now.Before(l.Until) {
		return ""
	}
	return l.Holder
}

// busKeepWants keeps host's wants, asked at now, and drops the ones it let go and the
// ones not asked again for busStandbyFor. True when the polls a machine wants changed.
func (s *Service) busKeepWants(person, host string, wants []wire.BusWantedPoll, release []string, now time.Time) bool {
	s.polls.mu.Lock()
	defer s.polls.mu.Unlock()
	if s.polls.wants == nil {
		s.polls.wants = map[string]*busHostWants{}
	}
	changed := s.busPruneWantsLocked(now)
	mine := s.polls.wants[host]
	if mine == nil {
		mine = &busHostWants{person: person, polls: map[string]busWant{}}
		s.polls.wants[host] = mine
	}
	for _, poll := range release {
		if _, ok := mine.polls[poll]; ok {
			delete(mine.polls, poll)
			changed = true
		}
	}
	for _, w := range wants {
		before, ok := mine.polls[w.Poll]
		if !ok || !sameWant(before.want, w) {
			changed = true
		}
		mine.polls[w.Poll] = busWant{want: w, at: now}
	}
	if len(mine.polls) == 0 {
		delete(s.polls.wants, host)
	}
	return changed
}

// busPruneWantsLocked drops the wants not asked again for busStandbyFor. True when any went.
func (s *Service) busPruneWantsLocked(now time.Time) bool {
	changed := false
	for host, hw := range s.polls.wants {
		for poll, w := range hw.polls {
			if now.Sub(w.at) > busStandbyFor {
				delete(hw.polls, poll)
				changed = true
			}
		}
		if len(hw.polls) == 0 {
			delete(s.polls.wants, host)
		}
	}
	return changed
}

func sameWant(a, b wire.BusWantedPoll) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// busWantsOf is host's wants, by poll.
func (s *Service) busWantsOf(host string) []wire.BusWantedPoll {
	s.polls.mu.Lock()
	defer s.polls.mu.Unlock()
	out := []wire.BusWantedPoll{}
	if hw := s.polls.wants[host]; hw != nil {
		for _, w := range hw.polls {
			out = append(out, w.want)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Poll < out[j].Poll })
	return out
}

// busWantedForLocked is every want of person's machines but host's, each poll once, by poll.
func (s *Service) busWantedForLocked(person, host string) []wire.BusWantedPoll {
	byPoll := map[string]wire.BusWantedPoll{}
	for h, hw := range s.polls.wants {
		if h == host || hw.person != person {
			continue
		}
		for poll, w := range hw.polls {
			byPoll[poll] = w.want
		}
	}
	out := make([]wire.BusWantedPoll, 0, len(byPoll))
	for _, w := range byPoll {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Poll < out[j].Poll })
	return out
}

// busTellWanted tells each of person's machines held here the wants of the others: when
// it was not told this list, or was told it longer than busWantedTellEvery ago. A machine told nothing yet that has nothing to be told is skipped.
func (s *Service) busTellWanted(person string, now time.Time) {
	type tell struct {
		host  string
		wants []wire.BusWantedPoll
	}
	var out []tell
	s.polls.mu.Lock()
	s.busPruneWantsLocked(now)
	if s.polls.told == nil {
		s.polls.told = map[string]busTold{}
	}
	for _, host := range s.router.HeldHere() {
		if s.ownerOf(host) != person {
			continue
		}
		wants := s.busWantedForLocked(person, host)
		raw, _ := json.Marshal(wants)
		sum := sha256.Sum256(raw)
		sumText := hex.EncodeToString(sum[:8])
		before, told := s.polls.told[host]
		if !told && len(wants) == 0 {
			continue
		}
		if told && before.sum == sumText && now.Sub(before.at) < busWantedTellEvery {
			continue
		}
		s.polls.told[host] = busTold{sum: sumText, at: now}
		out = append(out, tell{host, wants})
	}
	for host := range s.polls.told {
		if !s.router.Holds(host) {
			delete(s.polls.told, host)
		}
	}
	s.polls.mu.Unlock()
	for _, t := range out {
		s.router.Tell(t.host, wire.NotifyBusWanted.Name, wire.BusWanted{Wants: t.wants})
	}
}

// busWantsFromPeer is a change of a machine's wants at another copy: kept here, and told
// to the machines of its person held here.
func (s *Service) busWantsFromPeer(raw json.RawMessage) {
	var p busWantsPeer
	if json.Unmarshal(raw, &p) != nil || p.Person == "" || p.Host == "" || len(p.Wants) > busWantsMost {
		return
	}
	now := time.Now()
	s.polls.mu.Lock()
	if s.polls.wants == nil {
		s.polls.wants = map[string]*busHostWants{}
	}
	hw := &busHostWants{person: p.Person, polls: map[string]busWant{}}
	for _, w := range p.Wants {
		if checkBusWant(w) == nil {
			hw.polls[w.Poll] = busWant{want: w, at: now}
		}
	}
	if len(hw.polls) == 0 {
		delete(s.polls.wants, p.Host)
	} else {
		s.polls.wants[p.Host] = hw
	}
	s.polls.mu.Unlock()
	s.busTellWanted(p.Person, now)
}
