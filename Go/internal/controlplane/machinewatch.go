package controlplane

import (
	"context"
	"encoding/json"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The machine lifecycle watch (#10451). One machine of a person watches their machines'
// lifecycle at a time (#9032): it takes the person's watch at each look (machines/watch),
// and keeps its last look with it, so a machine that takes the watch over goes on from it.
// A watch not renewed for busLeaseFor goes to the next machine that asks. The holder lets
// it go as its daemon stops.
//
// The watch is v1/machine-watch/<person hash>.json, written with If-None-Match or If-Match,
// so several copies of the control plane give it to one machine. It moved here from the
// producer lease "machines-lifecycle" of the old bus (v1/bus/<bus>/leases/): the first take,
// with no watch written yet, reads that lease's note once, so no last look is lost.

const (
	// store-bounds: kind=key-value; count=1 a person; size=100KiB a record (a 16KiB note, escaped); age=1d; applied=on write (refused), and hourly sweep
	machineWatchPrefix = "v1/machine-watch/"
	// machineWatchMost bounds what a holder keeps with the watch.
	machineWatchMost = 16 << 10
	// machineWatchOldPoll is the old producer lease's poll key.
	machineWatchOldPoll = "machines-lifecycle"
)

func machineWatchKey(person string) string { return machineWatchPrefix + busOf(person) + ".json" }

// machineWatchCall is machines/watch: the watch taken, renewed or said to be another's, or
// let go.
func (s *Service) machineWatchCall(ctx context.Context, host string, p wire.MachineWatch, now time.Time) (wire.MachineWatching, error) {
	if s.records.Host(host) == nil {
		return wire.MachineWatching{}, fail(noSuchHost, "No machine is called %s.", host)
	}
	if p.Keep != nil && len(*p.Keep) > machineWatchMost {
		return wire.MachineWatching{}, fail(invalidParams, "Keep at most %d bytes with the watch.", machineWatchMost)
	}
	person := s.ownerOf(host)
	var w machineWatchFile
	var err error
	if p.Release != nil && *p.Release {
		w, err = s.machineWatchLetGo(ctx, person, host, now)
	} else {
		w, err = s.machineWatchTake(ctx, person, host, p.Keep, now)
	}
	if err != nil {
		return wire.MachineWatching{}, fail(storeUnavailable, "The watch could not be written: %v", err)
	}
	out := wire.MachineWatching{Holder: w.Holder, Mine: w.Holder == host && now.Before(w.Until),
		Until: w.Until.UTC().Format(time.RFC3339)}
	if w.Kept != "" {
		out.Kept = &w.Kept
	}
	return out, nil
}

// machineWatchFile is the watch's file; it has the shape of an old lease.
type machineWatchFile = busLease

// machineWatchTake gives host the watch when nobody holds it, it is host's, or it ended;
// otherwise it says who holds it. A race lost to another copy reads it again, once. keep,
// when given, is what host keeps with it now; otherwise what was kept stays, also when the
// watch moves. With no watch written yet, what the old lease kept is what stays.
func (s *Service) machineWatchTake(ctx context.Context, person, host string, keep *string, now time.Time) (machineWatchFile, error) {
	key := machineWatchKey(person)
	for attempt := 0; ; attempt++ {
		obj, err := s.cfg.Store.Get(ctx, key)
		if err != nil {
			return machineWatchFile{}, err
		}
		when := store.Absent
		var was machineWatchFile
		if obj != nil {
			if json.Unmarshal(obj.Data, &was) == nil && was.Holder != host && now.Before(was.Until) {
				return was, nil
			}
			when = store.Matching(obj.ETag)
		} else if old, err := s.cfg.Store.Get(ctx, busLeaseKey(busOf(person), machineWatchOldPoll)); err != nil {
			return machineWatchFile{}, err
		} else if old != nil {
			var o busLease
			if json.Unmarshal(old.Data, &o) == nil && len(o.Kept) <= machineWatchMost {
				was.Kept = o.Kept
			}
		}
		l := machineWatchFile{Holder: host, Until: now.Add(busLeaseFor), Kept: was.Kept}
		if keep != nil {
			l.Kept = *keep
		}
		body, _ := json.Marshal(l)
		if _, err := s.cfg.Store.Put(ctx, key, body, when); err == nil {
			return l, nil
		} else if !store.IsConflict(err) || attempt > 0 {
			return machineWatchFile{}, err
		}
	}
}

// machineWatchLetGo ends host's watch now; one another machine holds is left. It says who
// holds the watch after.
func (s *Service) machineWatchLetGo(ctx context.Context, person, host string, now time.Time) (machineWatchFile, error) {
	key := machineWatchKey(person)
	obj, err := s.cfg.Store.Get(ctx, key)
	if err != nil || obj == nil {
		return machineWatchFile{Until: now}, err
	}
	var l machineWatchFile
	if err := json.Unmarshal(obj.Data, &l); err != nil {
		return machineWatchFile{}, err
	}
	if l.Holder != host || !now.Before(l.Until) {
		return l, nil
	}
	l.Until = now
	body, _ := json.Marshal(l)
	if _, err := s.cfg.Store.Put(ctx, key, body, store.Matching(obj.ETag)); err != nil && !store.IsConflict(err) {
		return machineWatchFile{}, err
	}
	return l, nil
}

// sweepMachineWatches deletes at most most watch files that ended more than busLeaseKept
// ago. One file for each person, so one listing.
func sweepMachineWatches(ctx context.Context, st store.Store, now time.Time, most int) (int, error) {
	if most <= 0 {
		return 0, nil
	}
	keys, err := st.List(ctx, machineWatchPrefix)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		if n >= most {
			return n, nil
		}
		obj, err := st.Get(ctx, k.Key)
		if err != nil {
			return n, err
		}
		var l machineWatchFile
		if obj == nil || (json.Unmarshal(obj.Data, &l) == nil && now.Sub(l.Until) < busLeaseKept) {
			continue
		}
		if err := st.Delete(ctx, k.Key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
