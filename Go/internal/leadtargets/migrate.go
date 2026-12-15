package leadtargets

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
)

// The move of the old leads and of Autopilot to these records (#8108, the data model of #7946,
// "Autopilot and migration"). Each machine of a scope brings in its old lead sessions (a session
// labelled lead that works on an issue) once, then says so; when every machine of the scope has,
// the scope cuts over: from then on every start, the old paths too, goes through Reserve. Before
// the cutover Reserve defers each start. Each import is a conditional write that changes nothing
// the second time; a second session that claims a target is kept as a claim, and the target
// takes no new start until a person confirms one lead.

// Import brings in host's old lead session for the target, in state (queued, active, or ended for
// an archived one, which is kept only as the last lead where the target has none). A target with
// no live lead takes the session as its lead; a target whose live lead is another session keeps
// it as a claim. The same import again changes nothing.
func (l Ledger) Import(ctx context.Context, host string, t Target, session, state string) (Lead, error) {
	var out Lead
	err := l.update(ctx, func(r *Record) (changed bool, err error) {
		out, changed, err = l.importLead(r, host, ImportEntry{Target: t, Session: session, State: state})
		return changed, err
	})
	return out, err
}

// ImportMany applies the entries in order and returns one result per entry.
// Like separate imports, a refused entry does not stop the rest.
func (l Ledger) ImportMany(ctx context.Context, host string, entries []ImportEntry) ([]ImportResult, error) {
	if len(entries) == 0 || len(entries) > MaxMigrationBatch {
		return nil, ErrInvalid
	}
	results := make([]ImportResult, len(entries))
	err := l.update(ctx, func(r *Record) (bool, error) {
		changed := false
		for i, entry := range entries {
			lead, edit, err := l.importLead(r, host, entry)
			results[i] = ImportResult{Holder: lead.Session == entry.Session && err == nil}
			switch err {
			case ErrInvalid:
				results[i].Refusal = RefusalInvalid
			case ErrFull:
				results[i].Refusal = RefusalFull
			case nil:
			default:
				return false, err
			}
			changed = changed || edit
		}
		return changed, nil
	})
	return results, err
}

func (l Ledger) importLead(r *Record, host string, entry ImportEntry) (Lead, bool, error) {
	t, session, state := entry.Target, entry.Session, entry.State
	switch state {
	case Queued, Active, Ended:
	default:
		return Lead{}, false, ErrInvalid
	}
	if !t.Valid() || !records.IsUUID(session) || host == "" || len(host) > 64 {
		return Lead{}, false, ErrInvalid
	}
	key := t.key()
	prev, had := r.Leads[key]
	claimed := slices.ContainsFunc(prev.Conflicts, func(c Claim) bool { return c.Session == session }) ||
		slices.Contains(prev.Dismissed, session)
	switch {
	case had && (prev.Session == session || claimed):
		return prev, false, nil
	case had && prev.Live():
		if state == Ended {
			return prev, false, nil
		}
		if len(prev.Conflicts) >= maxClaims {
			return prev, false, nil
		}
		prev.Conflicts = append(prev.Conflicts, Claim{Session: session, Machine: host, State: state})
		prev.Version++
		prev.At = l.now()
		r.Leads[key] = prev
		return prev, true, nil
	case state == Ended && had && prev.Session != "":
		// The target has an ended lead already: the newest is not known, so it stays.
		return prev, false, nil
	}
	lead := Lead{Target: t, Session: session, Machine: host, State: state, Version: prev.Version + 1,
		At: l.now(), Autopilot: prev.Autopilot, AutopilotSet: prev.AutopilotSet}
	if data, err := json.Marshal(lead); err != nil || len(key)+len(data) > MaxLeadBytes {
		return Lead{}, false, ErrInvalid
	}
	if !had && !r.makeRoom(l.now()) {
		return Lead{}, false, ErrFull
	}
	r.Leads[key] = lead
	return lead, true, nil
}

// MarkImported records that host brought its old leads in, and cuts the scope over when every
// machine of the scope has. It says whether the scope has cut over, and which machines it waits
// for.
func (l Ledger) MarkImported(ctx context.Context, host string) (cutover bool, waiting []string, err error) {
	if host == "" || len(host) > 64 {
		return false, nil, ErrInvalid
	}
	err = l.update(ctx, func(r *Record) (bool, error) {
		cutover, waiting = r.Cutover != nil, nil
		changed := false
		if _, ok := r.Imported[host]; !ok {
			if len(r.Imported) >= maxMachines {
				return false, ErrFull
			}
			if r.Imported == nil {
				r.Imported = make(map[string]time.Time)
			}
			r.Imported[host] = l.now()
			changed = true
		}
		waiting = l.waiting(*r, host)
		if r.Cutover == nil && len(waiting) == 0 {
			at := l.now()
			r.Cutover, cutover, changed = &at, true, true
		}
		return changed, nil
	})
	return cutover, waiting, err
}

// waiting are the machines of the scope that have not brought their old leads in.
func (l Ledger) waiting(r Record, host string) []string {
	machines := l.Machines
	if machines == nil {
		machines = []string{host}
	}
	var out []string
	for _, m := range machines {
		if _, ok := r.Imported[m]; !ok {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// Confirm makes session the target's one lead: the lead it has, or one of its claims. The
// other claims leave the record; their sessions and work stay as they are.
func (l Ledger) Confirm(ctx context.Context, t Target, session string) (Lead, error) {
	if !t.Valid() || !records.IsUUID(session) {
		return Lead{}, ErrInvalid
	}
	var out Lead
	err := l.update(ctx, func(r *Record) (bool, error) {
		lead, ok := r.Leads[t.key()]
		out = lead
		if !ok {
			return false, ErrNotHolder
		}
		if lead.Session == session {
			if len(lead.Conflicts) == 0 {
				return false, nil
			}
		} else {
			i := slices.IndexFunc(lead.Conflicts, func(c Claim) bool { return c.Session == session })
			if i < 0 {
				return false, ErrNotHolder
			}
			c := lead.Conflicts[i]
			lead.Dismissed = append(lead.Dismissed, lead.Session)
			lead.Session, lead.Machine, lead.State, lead.Request = c.Session, c.Machine, c.State, ""
		}
		for _, c := range lead.Conflicts {
			if c.Session != lead.Session {
				lead.Dismissed = append(lead.Dismissed, c.Session)
			}
		}
		if len(lead.Dismissed) > maxClaims {
			lead.Dismissed = lead.Dismissed[len(lead.Dismissed)-maxClaims:]
		}
		lead.Conflicts = nil
		lead.Version++
		lead.At = l.now()
		r.Leads[t.key()] = lead
		out = lead
		return true, nil
	})
	return out, err
}

// Enroll records whether Autopilot may start and restart the issue's lead: a person's choice
// (imported false), or the import of the old scheduler's open work (imported true), which does
// not change a person's choice.
func (l Ledger) Enroll(ctx context.Context, t Target, on, imported bool) (Lead, error) {
	var out Lead
	err := l.update(ctx, func(r *Record) (changed bool, err error) {
		out, changed, err = l.enroll(r, t, on, imported)
		return changed, err
	})
	return out, err
}

// EnrollMany imports the old scheduler's choices in order. As with individual
// enrollments, a full ledger can still accept a choice for an existing target.
func (l Ledger) EnrollMany(ctx context.Context, targets []Target) error {
	if len(targets) == 0 || len(targets) > MaxMigrationBatch {
		return ErrInvalid
	}
	return l.update(ctx, func(r *Record) (bool, error) {
		changed := false
		for _, t := range targets {
			_, edit, err := l.enroll(r, t, true, true)
			if err != nil && !errors.Is(err, ErrFull) {
				return false, err
			}
			changed = changed || edit
		}
		return changed, nil
	})
}

func (l Ledger) enroll(r *Record, t Target, on, imported bool) (Lead, bool, error) {
	if !t.Valid() || t.Kind != KindIssue {
		return Lead{}, false, ErrInvalid
	}
	key := t.key()
	lead, had := r.Leads[key]
	if imported && lead.AutopilotSet || lead.Autopilot == on && (imported || lead.AutopilotSet) {
		return lead, false, nil
	}
	if !had {
		if !on {
			return lead, false, nil
		}
		if !r.makeRoom(l.now()) {
			return Lead{}, false, ErrFull
		}
		lead = Lead{Target: t}
	}
	lead.Autopilot, lead.AutopilotSet = on, lead.AutopilotSet || !imported
	lead.Version++
	lead.At = l.now()
	r.Leads[key] = lead
	return lead, true, nil
}

// MarkScheduled records that host brought in the old Autopilot's open work, once after the
// cutover.
func (l Ledger) MarkScheduled(ctx context.Context, host string) error {
	if host == "" || len(host) > 64 {
		return ErrInvalid
	}
	return l.update(ctx, func(r *Record) (bool, error) {
		if _, ok := r.Scheduled[host]; ok {
			return false, nil
		}
		if len(r.Scheduled) >= maxMachines {
			return false, ErrFull
		}
		if r.Scheduled == nil {
			r.Scheduled = make(map[string]time.Time)
		}
		r.Scheduled[host] = l.now()
		return true, nil
	})
}
