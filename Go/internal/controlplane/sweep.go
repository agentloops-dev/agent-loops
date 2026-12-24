package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/audit"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/usersettings"
)

// What the store keeps, and for how long (StoreSweep, #174, contracts/store.md rule 11).
// Events are the audit (#996), kept for control.json's auditDays.
const (
	codesKeptAfterExpiry = 24 * time.Hour
	tombstonesKept       = 7 * 24 * time.Hour
	// A removed person goes once every code they made has run out (FR-029, #3126).
	removedPeopleKept = inviteLifetime + tombstonesKept
	// One with a sign-in goes 90 days on, when the provider's cutoff refuses it (#6756).
	removedSignInsKept = 90 * 24 * time.Hour
	leftoversKept      = time.Hour
	sweepEvery         = time.Hour
	mostPerSweep       = 1000
	// Between two rounds of one hour's sweep, while a round stops at mostPerSweep (#2291).
	sweepPause   = 5 * time.Second
	eventsPrefix = audit.Prefix
	// store-bounds: not a store: the codes, declared in codes.go
	codesPrefix    = "v1/codes/"
	sweptDayLayout = "2006-01-02"
)

// Copies' change events (#3648): only for a copy that missed one, so a day is plenty.
const (
	// store-bounds: kind=log; count=10_000; size=4KiB a record; age=1d; applied=on write (a long subject is cut), the hourly sweep deletes the oldest past the count and those of a day ago
	meshEventsPrefix = "v1/mesh/events/"
	meshEventsKept   = 24 * time.Hour
)

// What a copy leaves outside v1/ when it stops part way (#3748): a start-up probe, and a
// move's check mark. A folder store deletes its probes as leftovers; a bucket has no
// time on a key, so the sweep goes by when it first saw one.
var straysPrefixes = []string{"probe/", "handover/mark-"}

// sweepReport is StoreSweep.Report.
type sweepReport struct {
	events, codes, tombstones, leftovers, dated, usage, releaseKeys int
	// Leases of hosts that were removed, and org routes' tombstones (#2293).
	orphans int
	// Removed people cut to their tombstone (#3647).
	cut int
}

func (r sweepReport) total() int {
	return r.events + r.codes + r.tombstones + r.leftovers + r.usage + r.releaseKeys + r.orphans + r.cut
}

// full says whether a sweep of at most most deletions stopped at that bound, so more may
// wait. The codes keep one deletion back (a code goes with its .spent), so most-1 is full.
func (r sweepReport) full(most int) bool { return r.total()-r.leftovers >= most-1 }

func (r sweepReport) add(o sweepReport) sweepReport {
	return sweepReport{
		events: r.events + o.events, codes: r.codes + o.codes, tombstones: r.tombstones + o.tombstones,
		leftovers: r.leftovers + o.leftovers, dated: r.dated + o.dated, usage: r.usage + o.usage,
		releaseKeys: r.releaseKeys + o.releaseKeys,
		orphans:     r.orphans + o.orphans, cut: r.cut + o.cut,
	}
}

func (r sweepReport) String() string {
	return fmt.Sprintf("removed %d events, %d code files, %d tombstones, %d leftovers, %d usage periods, %d release-key records, %d orphans; dated %d tombstones; cut %d removed people",
		r.events, r.codes, r.tombstones, r.leftovers, r.usage, r.releaseKeys, r.orphans, r.dated, r.cut)
}

// sweep is StoreSweep.run: old events, spent and expired codes, old tombstones and a
// folder's leftovers out of the store, at most most deletions a time, so a store never
// swept is caught up over a few hours. Deleting is plain: a race between two copies
// changes nothing.
// events is where the last sweep left the audit; nil sweeps as the first does.
func sweep(ctx context.Context, rs *records.Records, now time.Time, most int, events *eventSweep) (sweepReport, error) {
	return sweepRound(ctx, rs, now, most, events, &sweepHour{})
}

// sweepHour is what the rounds of one hour's sweep know of each other (#7403): the steps
// with nothing more to do this hour. A step that stopped short of its bound found all it
// could delete, and one with no bound did all of its work, so neither lists the store
// again until the next hour's sweep. What is written in the hour waits for that sweep.
type sweepHour struct{ done map[string]bool }

// sweepRound is one round of an hour's sweep: each step not done this hour, in order, with
// the deletions the steps before it left. A step that may delete only within that bound
// is not run when none are left: it would list its records and delete none (#7403).
func sweepRound(ctx context.Context, rs *records.Records, now time.Time, most int, events *eventSweep, hour *sweepHour) (sweepReport, error) {
	if events == nil {
		events = &eventSweep{}
	}
	if hour.done == nil {
		hour.done = map[string]bool{}
	}
	r := &round{ctx: ctx, rs: rs, s: rs.Store, now: now, left: most, hour: hour, events: events}
	for _, steps := range [][]func() error{r.recordSteps(), r.orphanSteps(), r.copySteps()} {
		for _, step := range steps {
			if err := step(); err != nil {
				return r.report, err
			}
		}
	}
	// The records forget the tombstones that went, and see the dated ones.
	if r.report.tombstones+r.report.dated > 0 {
		if err := rs.Load(ctx); err != nil {
			return r.report, err
		}
	}
	return r.report, nil
}

// round is one round's state: what it removed, and the deletions left for its next step.
type round struct {
	ctx    context.Context
	rs     *records.Records
	s      store.Store
	now    time.Time
	left   int
	hour   *sweepHour
	events *eventSweep
	report sweepReport
}

// keeping runs the step name with the deletions left, and counts those it made in into.
// The step keeps keep of them back, so it stops at left-keep when there is more.
func (r *round) keeping(keep int, name string, into *int, step func(most int) (int, error)) error {
	if r.left <= keep || r.hour.done[name] {
		return nil
	}
	n, err := step(r.left)
	*into += n
	if err == nil && n < r.left-keep {
		r.hour.done[name] = true
	}
	r.left -= n
	return err
}

func (r *round) bounded(name string, into *int, step func(most int) (int, error)) error {
	return r.keeping(0, name, into, step)
}

// once runs the step name, which has no bound, once an hour.
func (r *round) once(name string, step func() error) error {
	if r.hour.done[name] {
		return nil
	}
	r.hour.done[name] = true
	return step()
}

func (r *round) withStore(step func(context.Context, store.Store, time.Time, int) (int, error)) func(int) (int, error) {
	return func(most int) (int, error) { return step(r.ctx, r.s, r.now, most) }
}

func (r *round) withRecords(step func(context.Context, store.Store, *records.Records, time.Time, int) (int, error)) func(int) (int, error) {
	return func(most int) (int, error) { return step(r.ctx, r.s, r.rs, r.now, most) }
}

// recordSteps are the audit's events and seals, copies' change events, codes, tombstones
// and removed people.
func (r *round) recordSteps() []func() error {
	return []func() error{
		// Events, by the day in their key: the audit's days (#996), or the days before a
		// shorter time for a day after it (#2067). Then the oldest over the count (#6755).
		func() error {
			days := audit.SweepDays(r.rs.Settings(), r.now)
			if r.events.log == nil {
				var err error
				if r.events.log, err = audit.Open(r.s, nil); err != nil {
					return err
				}
			}
			if err := r.bounded("events", &r.report.events, func(most int) (int, error) {
				return r.events.log.Sweep(r.ctx, r.now, r.now.Add(-time.Duration(days)*24*time.Hour), most)
			}); err != nil {
				return err
			}
			// The audit chain's seals (#1001), a day's each, go with their day's entries.
			return r.once("seals", func() error {
				n, err := audit.SweepSeals(r.ctx, r.s, audit.Cutoff(days, r.now))
				r.report.events += n
				r.left -= n
				return err
			})
		},
		// Copies' change events, by the day in their key.
		func() error { return r.bounded("mesh events", &r.report.events, r.withStore(sweepMeshEvents)) },
		// Codes, by their expiry; a .spent whose code is gone goes too. It keeps one
		// deletion back: a code goes with its .spent.
		func() error { return r.keeping(1, "codes", &r.report.codes, r.withStore(sweepCodes)) },
		// Tombstones, as the records found them.
		func() error {
			return r.bounded("tombstones", &r.report.tombstones, func(most int) (int, error) {
				n, dated, err := sweepTombstones(r.ctx, r.rs, r.now, most)
				r.report.dated += dated
				return n, err
			})
		},
		// Removed providers' tombstones (#3748), as a client's.
		func() error {
			return r.bounded("providers", &r.report.tombstones, func(most int) (int, error) {
				n, dated, err := sweepProviders(r.ctx, r.s, r.now, most)
				r.report.dated += dated
				return n, err
			})
		},
		// Removed people kept whole from before removal cut them to a tombstone (#3647).
		func() error {
			return r.bounded("removed people", &r.report.cut, func(most int) (int, error) {
				return sweepRemovedPeople(r.ctx, r.rs, r.now, most)
			})
		},
	}
}

// orphanSteps are what outlived what it belonged to (#2293): the lease of a host that has
// no record, once it has run out (an expired lease fences no copy), a host's folder list
// once its record is gone from the store too (#3125), and an org route's tombstone, with
// its secret, that its removal could not delete, and what is kept of machines that are
// gone (#6968, #6969) and of old failed makes (#6971).
func (r *round) orphanSteps() []func() error {
	sweeps := []func(context.Context, *records.Records, time.Time, int) (int, bool, error){
		sweepOrphanLeases, sweepOrphanFolderLists, sweepRemovedOrgRoutes, sweepMachineNames, sweepScimNames, sweepRemovedOrgProviders, sweepUserRecords,
		sweepMachineSetups, sweepMachineVersions, sweepApprovalsOfGone, providers.SweepFailedMakes,
	}
	steps := make([]func() error, 0, len(sweeps))
	for i, step := range sweeps {
		steps = append(steps, func() error {
			return r.bounded(fmt.Sprintf("orphans %d", i), &r.report.orphans, func(most int) (int, error) {
				n, _, err := step(r.ctx, r.rs, r.now, most)
				return n, err
			})
		})
	}
	return steps
}

// copySteps are the release keys, the reports' periods and the other counted copies (bots'
// run claims, lineage, the bus log and its leases, build timings and deploys), a folder's
// leftovers, and the probes and marks.
func (r *round) copySteps() []func() error {
	return []func() error{
		func() error { return r.bounded("release keys", &r.report.releaseKeys, r.withRecords(sweepReleaseKeys)) },
		// The reports' hours and days (#1811).
		func() error { return r.bounded("usage", &r.report.usage, r.withStore(sweepUsage)) },
		// Bots' run claims (#1761), counted with the usage periods.
		func() error { return r.bounded("runs", &r.report.usage, r.withStore(sweepRuns)) },
		// A removed machine's cost on links (#2350), and old nodes (#6768).
		func() error { return r.bounded("lineage", &r.report.usage, r.withRecords(sweepLineage)) },
		// Set-up times past 90 days (#6760): one object, written only when it changes. A copy
		// that wrote at the same time leaves it for the next hour.
		func() error {
			return r.once("setup times", func() error {
				if err := (setupTimeSeries{r.s}).Rollup(r.ctx, r.now, 24*time.Hour); err != nil && !isConflict(err) {
					return err
				}
				return nil
			})
		},
		// The bus log's age, count and byte bounds (#4729). Its own deletion cap: a busy bus
		// can add more records than one sweep removes.
		func() error {
			if r.hour.done["bus"] {
				return nil
			}
			n, err := sweepBusAt(r.ctx, r.s, r.now, busLogKept, busLogMaxBytes, busLogMaxAge, busLogKept/10)
			r.report.usage += n
			r.left -= n
			if err == nil && n < busLogKept/10 {
				r.hour.done["bus"] = true
			}
			return err
		},
		// Producer leases that ended a day ago (#4731).
		func() error { return r.bounded("bus leases", &r.report.usage, r.withStore(sweepBusLeases)) },
		// The machine watches that ended a day ago (#10451).
		func() error { return r.bounded("machine watches", &r.report.usage, r.withStore(sweepMachineWatches)) },
		// The merged copy of lineage (#4275): old links and states, and a removed machine's.
		func() error { return r.bounded("lineage graph", &r.report.usage, r.withRecords(sweepLineageGraph)) },
		// The copy of the build timings (#5232): a stopped machine's, and a removed machine's.
		func() error { return r.bounded("build timings", &r.report.usage, r.withRecords(sweepBuildTimings)) },
		// The copy of the deploys (#5496): a removed machine's.
		func() error { return r.bounded("deploys", &r.report.usage, r.withRecords(sweepDeploys)) },
		// A folder's leftovers: a walk of the whole folder, so once an hour.
		func() error {
			return r.once("leftovers", func() error {
				if folder := folderOf(r.s); folder != nil {
					r.report.leftovers += folder.RemoveLeftovers(r.now.Add(-leftoversKept))
				}
				return nil
			})
		},
		// Probes and marks an hour after the sweep first saw them, on any store (#3748).
		func() error {
			return r.bounded("strays", &r.report.leftovers, func(most int) (int, error) {
				return r.events.sweepStrays(r.ctx, r.s, r.now, most)
			})
		},
	}
}

// folderOf is the folder store under s and the wrappers that count it (#6585), or nil
// when s keeps no folder.
func folderOf(s store.Store) *store.Folder {
	for {
		switch t := s.(type) {
		case *store.Folder:
			return t
		case interface{ Unwrap() store.Store }:
			s = t.Unwrap()
		default:
			return nil
		}
	}
}

// sweepCodes deletes, at most most, the codes a day past their expiry with their .spent,
// and each .spent whose code is gone, and says how many files went.
func sweepCodes(ctx context.Context, s store.Store, now time.Time, most int) (int, error) {
	deleted := 0
	left := most
	codes, err := s.List(ctx, codesPrefix)
	if err != nil {
		return deleted, err
	}
	named := map[string]bool{}
	for _, c := range codes {
		named[c.Key] = true
	}
	expiredBefore := now.Add(-codesKeptAfterExpiry)
	for _, c := range codes {
		// Two left at least: a code may go with its .spent.
		if left <= 1 {
			break
		}
		if strings.HasSuffix(c.Key, ".spent") {
			if named[strings.TrimSuffix(c.Key, ".spent")+".json"] {
				continue
			}
		} else {
			due, spentGone, err := sweepExpiredCode(ctx, s, c.Key, named, expiredBefore)
			if spentGone {
				deleted++
				left--
			}
			if err != nil {
				return deleted, err
			}
			if !due {
				continue
			}
		}
		if err := s.Delete(ctx, c.Key); err != nil {
			return deleted, err
		}
		deleted++
		left--
	}
	return deleted, nil
}

// sweepExpiredCode reads a code and says whether it is a day past its expiry, so it goes.
// When it goes, its .spent is deleted first, and spentGone says so.
func sweepExpiredCode(ctx context.Context, s store.Store, key string, named map[string]bool, expiredBefore time.Time) (due, spentGone bool, err error) {
	object, err := s.Get(ctx, key)
	if err != nil {
		return false, false, err
	}
	var stored storedCode
	if object == nil || json.Unmarshal(object.Data, &stored) != nil || !stored.Expires.Before(expiredBefore) {
		return false, false, nil
	}
	spentKey := strings.TrimSuffix(key, ".json") + ".spent"
	if named[spentKey] {
		if err := s.Delete(ctx, spentKey); err != nil {
			return false, false, err
		}
		return true, true, nil
	}
	return true, false, nil
}

// tombstoneMark is what the sweep reads of a record: whether it is a tombstone, and since
// when.
type tombstoneMark struct {
	Forgotten   *bool            `json:"forgotten"`
	ForgottenAt *records.Stamp   `json:"forgottenAt"`
	Removed     *bool            `json:"removed"`
	RemovedAt   *records.Stamp   `json:"removedAt"`
	SignIns     []records.SignIn `json:"signIns"`
}

// sweepTombstones deletes, at most most, the tombstones the records found that are past
// their time, and dates those with no time. It says how many went and how many it dated.
func sweepTombstones(ctx context.Context, rs *records.Records, now time.Time, most int) (deleted, dated int, err error) {
	left := most
	for _, key := range rs.TombstoneKeys() {
		if left <= 0 {
			break
		}
		gone, wasDated, err := sweepTombstone(ctx, rs.Store, key, now)
		if err != nil {
			return deleted, dated, err
		}
		if wasDated {
			dated++
		}
		if gone {
			deleted++
			left--
		}
	}
	return deleted, dated, nil
}

// sweepTombstone deletes one tombstone past its time, or gives one with no time today's,
// so it goes a week on. It says which it did.
func sweepTombstone(ctx context.Context, s store.Store, key string, now time.Time) (gone, dated bool, err error) {
	object, err := s.Get(ctx, key)
	if err != nil {
		return false, false, err
	}
	var mark tombstoneMark
	if object == nil || json.Unmarshal(object.Data, &mark) != nil {
		return false, false, nil
	}
	before, ok := tombstoneBefore(key, &mark, now)
	if !ok || mark.Forgotten == nil || !*mark.Forgotten {
		return false, false, nil
	}
	if mark.ForgottenAt == nil {
		// One written before forgottenAt was kept is given today's, so it goes a week on.
		dated, err := dateTombstone(ctx, s, key, object, now)
		return false, dated, err
	}
	if !mark.ForgottenAt.Before(before) {
		return false, false, nil
	}
	// Read again just before: a record written over it since is not a tombstone.
	again, err := s.Get(ctx, key)
	if err != nil {
		return false, false, err
	}
	if again == nil || again.ETag != object.ETag {
		return false, false, nil
	}
	// The cutoff before the delete: a sign-in is always refused by one of the two (#6756).
	if strings.HasPrefix(key, records.PeoplePrefix) {
		if err := closeJoins(ctx, s, mark.SignIns, records.At(now)); err != nil {
			return false, false, err
		}
	}
	if err := s.Delete(ctx, key); err != nil {
		return false, false, err
	}
	return true, false, nil
}

// tombstoneBefore is the time before which a tombstone at key was forgotten goes, or false
// when the record is kept. A removed project (#2711), group or person (#3126) is forgotten
// when it was removed; removing one always gives it removedAt.
func tombstoneBefore(key string, mark *tombstoneMark, now time.Time) (time.Time, bool) {
	before := now.Add(-tombstonesKept)
	if !strings.HasPrefix(key, records.ProjectsPrefix) && !strings.HasPrefix(key, records.GroupsPrefix) &&
		!strings.HasPrefix(key, records.PeoplePrefix) {
		return before, true
	}
	if mark.Removed == nil || !*mark.Removed || mark.RemovedAt == nil {
		return before, false
	}
	if strings.HasPrefix(key, records.PeoplePrefix) {
		if len(mark.SignIns) > 0 {
			before = now.Add(-removedSignInsKept)
		} else {
			before = now.Add(-removedPeopleKept)
		}
	}
	mark.Forgotten, mark.ForgottenAt = mark.Removed, mark.RemovedAt
	return before, true
}

// sweepOrphanLeases deletes, at most most, the leases of hosts with no record once they
// have run out. full says it stopped at most.
func sweepOrphanLeases(ctx context.Context, rs *records.Records, now time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	leases, err := s.List(ctx, leasesPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range leases {
		if deleted >= most {
			return deleted, true, nil
		}
		host, ok := strings.CutSuffix(strings.TrimPrefix(k.Key, leasesPrefix), ".json")
		if !ok || rs.Host(host) != nil {
			continue
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return deleted, false, err
		}
		var lease hostLease
		if object == nil || (json.Unmarshal(object.Data, &lease) == nil && lease.Expires.After(now)) {
			continue
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// personGone says a person was removed. The owner is never gone, also with no record, nor is
// the admin who signs in with no person.
func personGone(ctx context.Context, rs *records.Records, person string) (bool, error) {
	if person == "" || person == "local" {
		return false, nil
	}
	if settings := rs.Settings(); settings != nil && settings.Owner != nil && *settings.Owner == person {
		return false, nil
	}
	if held := rs.Person(person); held != nil {
		return held.IsRemoved(), nil
	}
	// One made at another copy, and not read here yet, has a record in the store.
	record, err := rs.Store.Get(ctx, records.PersonKey(person))
	return err == nil && record == nil, err
}

// sweepScimNames deletes, at most most, the SCIM names of removed people (#7249). A person whose
// record is gone is left: a sync claims a name before it makes the person. full says it
// stopped at most.
func sweepScimNames(ctx context.Context, rs *records.Records, _ time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	keys, err := s.List(ctx, scimPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range keys {
		if !strings.Contains(k.Key, "/names/") {
			continue
		}
		if deleted >= most {
			return deleted, true, nil
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return deleted, false, err
		}
		var held struct {
			User string `json:"user"`
		}
		if object == nil || json.Unmarshal(object.Data, &held) != nil {
			continue
		}
		if p := rs.Person(held.User); p == nil || !p.IsRemoved() {
			continue
		}
		// Read again just before: another person can have claimed it since.
		again, err := s.Get(ctx, k.Key)
		if err != nil {
			return deleted, false, err
		}
		if again == nil || again.ETag != object.ETag {
			continue
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// sweepMachineNames deletes, at most most, the machine-N counters of removed people (#6759):
// those removed before it went with them, and one a make wrote as its person was removed.
// The owner keeps theirs, also with no record. full says it stopped at most.
func sweepMachineNames(ctx context.Context, rs *records.Records, _ time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	keys, err := s.List(ctx, providers.MachineNamesPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range keys {
		if deleted >= most {
			return deleted, true, nil
		}
		person, ok := providers.MachineNamesPerson(k.Key)
		if !ok {
			continue
		}
		if gone, err := personGone(ctx, rs, person); err != nil {
			return deleted, false, err
		} else if !gone {
			continue
		}
		if err := providers.ForgetMachineNames(ctx, s, person); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// sweepOrphanFolderLists deletes, at most most, the folder lists of hosts whose record is
// gone from the store too (#3125). full says it stopped at most.
func sweepOrphanFolderLists(ctx context.Context, rs *records.Records, _ time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	folders, err := s.List(ctx, projectFoldersPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range folders {
		if deleted >= most {
			return deleted, true, nil
		}
		host := joinedHost(k.Key)
		if rs.Host(host) != nil {
			continue
		}
		// A machine that joined at another copy has a record this one has not read yet,
		// and a removed one keeps its tombstone a while: either keeps its list.
		if record, err := s.Get(ctx, records.HostKey(host)); err != nil {
			return deleted, false, err
		} else if record != nil {
			continue
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// sweepRemovedOrgRoutes deletes, at most most, the org routes' tombstones with their
// secrets, which their removal could not delete. full says it stopped at most.
func sweepRemovedOrgRoutes(ctx context.Context, rs *records.Records, _ time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	routes, err := s.List(ctx, orgRoutesPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range routes {
		if deleted >= most-1 {
			return deleted, true, nil
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(k.Key, orgRoutesPrefix), ".json")
		if !ok || strings.HasSuffix(k.Key, orgSecretSuffix) {
			continue
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return deleted, false, err
		}
		var mark struct {
			Removed bool `json:"removed"`
		}
		if object == nil || json.Unmarshal(object.Data, &mark) != nil || !mark.Removed {
			continue
		}
		if err := s.Delete(ctx, orgSecretKey(id)); err != nil {
			return deleted, false, err
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// sweepUserRecords lists the person's store prefix once for removed secrets and expired setup sends.
func sweepUserRecords(ctx context.Context, rs *records.Records, now time.Time, most int) (int, bool, error) {
	keys, err := rs.Store.List(ctx, usersettings.Prefix)
	if err != nil {
		return 0, false, err
	}
	secrets, err := usersettings.SweepRemovedSecrets(ctx, rs.Store, keys, now, most)
	if err != nil {
		return secrets, false, err
	}
	sends, err := sweepSetupSends(ctx, rs.Store, keys, now, most-secrets)
	deleted := secrets + sends
	return deleted, deleted >= most, err
}

// removedOrgProvidersKept is how long a removed org provider's tombstone stays (#6774).
const removedOrgProvidersKept = 90 * 24 * time.Hour

// sweepRemovedOrgProviders deletes, at most most, removed org providers' tombstones 90 days
// after their removal (#6774). A tombstone keeps a new provider from the id, and so from the
// sign-ins, the suspensions and the SCIM tokens and names of the one before: while one of
// those is there, it stays. full says it stopped at most.
func sweepRemovedOrgProviders(ctx context.Context, rs *records.Records, now time.Time, most int) (deleted int, full bool, err error) {
	s := rs.Store
	keys, err := s.List(ctx, orgProvidersPrefix)
	if err != nil {
		return 0, false, err
	}
	var old []string
	for _, k := range keys {
		id, ok := strings.CutSuffix(strings.TrimPrefix(k.Key, orgProvidersPrefix), ".json")
		if !ok || strings.HasSuffix(k.Key, orgProviderSecret) {
			continue
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return 0, false, err
		}
		var stored orgProviderStored
		if object != nil && json.Unmarshal(object.Data, &stored) == nil && stored.ID == id && stored.Removed != nil &&
			now.Sub(stored.Removed.Time) >= removedOrgProvidersKept {
			old = append(old, id)
		}
	}
	if len(old) == 0 {
		return 0, false, nil
	}
	named, ok, err := orgProvidersNamed(ctx, rs)
	if err != nil || !ok {
		return 0, false, err
	}
	for _, id := range old {
		if deleted >= most {
			return deleted, true, nil
		}
		names, err := s.List(ctx, scimPrefix+id+"/")
		if err != nil {
			return deleted, false, err
		}
		if named[id] || len(names) > 0 {
			continue
		}
		// Its secret too, which its removal could not delete.
		if err := s.Delete(ctx, orgProviderSecretKey(id)); err != nil {
			return deleted, false, err
		}
		if err := s.Delete(ctx, orgProviderKey(id)); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}

// orgProvidersNamed is each provider that a person, removed or not, or a SCIM token names.
// ok is false when a record cannot be read, and so may name any.
func orgProvidersNamed(ctx context.Context, rs *records.Records) (names map[string]bool, ok bool, err error) {
	named := map[string]bool{}
	people, err := rs.Store.List(ctx, records.PeoplePrefix)
	if err != nil {
		return nil, false, err
	}
	tokens, err := rs.Store.List(ctx, scimTokensPrefix)
	if err != nil {
		return nil, false, err
	}
	for _, k := range append(people, tokens...) {
		object, err := rs.Store.Get(ctx, k.Key)
		if err != nil {
			return nil, false, err
		}
		if object == nil {
			continue
		}
		// What both records name a provider by: a person's parts, and a token's own field.
		var r struct {
			Provider string           `json:"provider"`
			SignIns  []records.SignIn `json:"signIns"`
			SCIM     *struct {
				Provider string `json:"provider"`
			} `json:"scim"`
			Suspended *struct {
				Provider string `json:"provider"`
			} `json:"suspended"`
		}
		if err := json.Unmarshal(object.Data, &r); err != nil {
			return nil, false, nil
		}
		named[r.Provider] = true
		for _, in := range r.SignIns {
			named[in.Provider] = true
		}
		if r.SCIM != nil {
			named[r.SCIM.Provider] = true
		}
		if r.Suspended != nil {
			named[r.Suspended.Provider] = true
		}
	}
	return named, true, nil
}

// sweepRequests reads each request store, so the ended requests go within the hour
// (#3649), not only when someone next lists them: each list deletes what is past its
// own bound on the way (joins, lock joins and sign-ins an hour after they end, link
// requests a day after, budget requests the next day, decided governance requests after
// 30 days, and a removed person's or machine's at once), the channel links not used for
// linkUnusedKept (#6763), the governance approvals of a person or group that is gone
// (#3748), the policy versions replaced policyVersionAge ago (#6765), and the SCIM and read
// tokens that stopped working deadTokenKept ago (#6766, #6767). Last, the capacity samples of copies that
// crashed (#7251).
func (s *Service) sweepRequests(ctx context.Context, now time.Time) {
	failed := func(what string, err error) {
		if err != nil {
			s.log("store: " + what + " not swept: " + err.Error())
		}
	}
	_, err := s.joins.all(ctx)
	failed("joins", err)
	_, err = s.lockJoins.all(ctx)
	failed("lock joins", err)
	_, err = s.signInApprovals.all(ctx)
	failed("sign-in requests", err)
	s.links.readAgain()
	_, err = s.links.all(ctx)
	failed("link requests", err)
	failed("channel links", s.links.expire(ctx, now, mostPerSweep))
	_, err = s.budgetRequests(ctx, now)
	failed("budget requests", err)
	_, err = s.governanceUsage(ctx)
	failed("governance reports", err)
	_, err = s.governanceRequests(ctx, now)
	failed("governance requests", err)
	failed("governance approvals", s.sweepApprovals(ctx))
	failed("policy versions", s.sweepPolicyVersions(ctx, now))
	failed("SCIM tokens", s.scimTokens.sweep(ctx, now))
	failed("read API tokens", s.readAPI.sweep(ctx, now))
	_, err = s.removeRequests(ctx)
	failed("remove requests", err)
	failed("capacity samples", sweepControlCapacity(ctx, s.cfg.Store, now))
}

// dateTombstone gives a tombstone from before forgottenAt today's date, against the
// version read.
func dateTombstone(ctx context.Context, s store.Store, key string, object *store.Object, now time.Time) (bool, error) {
	var data []byte
	var err error
	at := records.At(now)
	if strings.HasPrefix(key, records.ClientsPrefix) {
		var r records.ClientRecord
		if json.Unmarshal(object.Data, &r) != nil {
			return false, nil
		}
		r.ForgottenAt, r.Rev = &at, r.Rev+1
		data, err = records.Encode(r)
	} else {
		var r records.MachineRecord
		if json.Unmarshal(object.Data, &r) != nil {
			return false, nil
		}
		r.ForgottenAt, r.Rev = &at, r.Rev+1
		data, err = records.Encode(r)
	}
	if err != nil {
		return false, err
	}
	if _, err := s.Put(ctx, key, data, store.Matching(object.ETag)); err != nil {
		if store.IsConflict(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// eventSweep is what one sweep leaves the next. log is the audit's entries, which knows how
// many each day holds, so a sweep does not list every day the audit keeps (#2053, #6755).
// strays is when the sweep first saw each probe and mark (#3748), only those still there.
type eventSweep struct {
	log    *store.DayLog
	strays map[string]time.Time
}

// sweepStrays deletes, at most most, the probes and move marks the sweep first saw
// leftoversKept ago or more: each lives for seconds, so one an hour old was left by a copy
// that stopped part way. A copy started again since forgets what it saw, and waits an
// hour more.
func (e *eventSweep) sweepStrays(ctx context.Context, s store.Store, now time.Time, most int) (int, error) {
	seen := map[string]time.Time{}
	deleted := 0
	for _, prefix := range straysPrefixes {
		keys, err := s.List(ctx, prefix)
		if err != nil {
			return deleted, err
		}
		for _, k := range keys {
			first, ok := e.strays[k.Key]
			if !ok {
				first = now
			}
			if deleted < most && now.Sub(first) >= leftoversKept {
				if err := s.Delete(ctx, k.Key); err != nil {
					return deleted, err
				}
				deleted++
				continue
			}
			seen[k.Key] = first
		}
	}
	e.strays = seen
	return deleted, nil
}

// sweepMeshEvents deletes, at most most, copies' change events from the days before
// meshEventsKept ago. They are a day or two of changes, so one list holds them.
func sweepMeshEvents(ctx context.Context, s store.Store, now time.Time, most int) (int, error) {
	return sweepMeshEventsTo(ctx, s, now, most, meshEventsMost)
}

// sweepMeshEventsTo is sweepMeshEvents with at most kept events left.
func sweepMeshEventsTo(ctx context.Context, s store.Store, now time.Time, most, kept int) (int, error) {
	cutoff := now.UTC().Add(-meshEventsKept).Format(sweptDayLayout)
	keys, err := s.List(ctx, meshEventsPrefix)
	if err != nil {
		return 0, err
	}
	deleted := 0
	// Past meshEventsMost the oldest go, whatever their day (#7248).
	over := len(keys) - kept
	for i, k := range keys {
		day, _, _ := strings.Cut(strings.TrimPrefix(k.Key, meshEventsPrefix), "/")
		if deleted >= most || day >= cutoff && i >= over {
			break
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

// sweepProviders deletes, at most most, removed machine providers' tombstones a week
// after their removal (#3748), and dates one written before forgottenAt was kept, so it
// goes a week on. Past providers.MostTombstones the oldest go sooner (#6762). It says how
// many it deleted, and how many it dated.
func sweepProviders(ctx context.Context, s store.Store, now time.Time, most int) (int, int, error) {
	keys, err := s.List(ctx, providers.ProvidersPrefix)
	if err != nil {
		return 0, 0, err
	}
	deleted, dated := 0, 0
	type tombstone struct {
		key string
		at  time.Time
	}
	var kept []tombstone
	for _, k := range keys {
		if deleted >= most {
			break
		}
		object, err := s.Get(ctx, k.Key)
		if err != nil {
			return deleted, dated, err
		}
		var record providers.ProviderRecord
		if object == nil || json.Unmarshal(object.Data, &record) != nil || record.Forgotten == nil || !*record.Forgotten {
			continue
		}
		if record.ForgottenAt == nil {
			at := records.At(now)
			record.ForgottenAt, record.Rev = &at, record.Rev+1
			data, err := records.Encode(record)
			if err != nil {
				return deleted, dated, err
			}
			if _, err := s.Put(ctx, k.Key, data, store.Matching(object.ETag)); err == nil {
				dated++
			} else if !store.IsConflict(err) {
				return deleted, dated, err
			}
			continue
		}
		if !record.ForgottenAt.Before(now.Add(-tombstonesKept)) {
			kept = append(kept, tombstone{k.Key, record.ForgottenAt.Time})
			continue
		}
		if err := s.Delete(ctx, k.Key); err != nil {
			return deleted, dated, err
		}
		deleted++
	}
	slices.SortFunc(kept, func(a, b tombstone) int { return a.at.Compare(b.at) })
	for len(kept) > providers.MostTombstones && deleted < most {
		if err := s.Delete(ctx, kept[0].key); err != nil {
			return deleted, dated, err
		}
		deleted++
		kept = kept[1:]
	}
	return deleted, dated, nil
}

// sweepRemovedPeople cuts at most most removed people to their tombstone (#3647): each was
// removed before removal did it, and still holds their name, emails and logins.
func sweepRemovedPeople(ctx context.Context, rs *records.Records, now time.Time, most int) (int, error) {
	ids := rs.RemovedToCut()
	if len(ids) == 0 || most <= 0 {
		return 0, nil
	}
	ids = ids[:min(len(ids), most)]
	cut := 0
	err := rs.ChangePeople(ctx, func(all map[string]records.Person) ([]records.Person, error) {
		var out []records.Person
		for _, id := range ids {
			if p, ok := all[id]; ok && p.IsRemoved() && !p.IsTombstone() {
				out = append(out, p.Tombstone(records.At(now)))
			}
		}
		cut = len(out)
		return out, nil
	})
	return cut, err
}

// sweepRounds is one hour's sweep (#2291): a round of at most most deletions, then, while a
// round stops at that bound, another after pause, until nothing more has expired, the hour
// is over, or wait says to stop. So when more expires in an hour than one round deletes
// (the audit at scale, usage of many machines), the store still comes back to its bound.
// It says what all the rounds removed, and how many there were.
func sweepRounds(ctx context.Context, rs *records.Records, now func() time.Time, most int, events *eventSweep,
	pause time.Duration, wait func(time.Duration) bool,
) (sweepReport, int, error) {
	start := now()
	var report sweepReport
	hour := &sweepHour{}
	for rounds := 1; ; rounds++ {
		round, err := sweepRound(ctx, rs, now(), most, events, hour)
		report = report.add(round)
		if err != nil || !round.full(most) || now().Sub(start)+pause >= sweepEvery || !wait(pause) {
			return report, rounds, err
		}
	}
}

// sweepServing is one hour's sweep on a serving copy: it seals the audit chain, sweeps
// the store in rounds, prunes the orphaned backups once a day (backupsSwept is the day
// they last were), sweeps the requests and the kept ones, and renews and forgets members.
func (s *Service) sweepServing(events *eventSweep, backupsSwept *string) (sweepReport, error) {
	// Today's head of this copy's audit chain, sealed (#1001).
	if err := s.auditChain.Seal(context.Background(), s.cfg.Store, time.Now()); err != nil {
		s.log("audit: could not seal the chain: " + err.Error())
	}
	report, _, err := sweepRounds(context.Background(), s.records, time.Now, mostPerSweep, events, sweepPause,
		func(pause time.Duration) bool {
			select {
			case <-s.stop:
				return false
			case <-time.After(pause):
				return s.phase.now() == phaseServing
			}
		})
	// Once a day, the backups no host of their owner prunes any more (#2293).
	if day := time.Now().UTC().Format(sweptDayLayout); err == nil && s.backups != nil && day != *backupsSwept {
		if err := s.backups.pruneOrphans(context.Background()); err != nil {
			s.log("store: backups not swept: " + err.Error())
		} else {
			*backupsSwept = day
		}
	}
	if groupErr := records.NewMachineGroups(s.cfg.Store).Sweep(context.Background(), s.now().Add(-tombstonesKept)); groupErr != nil {
		s.log("machine groups: could not sweep: " + groupErr.Error())
	}
	s.sweepRequests(context.Background(), time.Now())
	// Kept requests not sent for a week, with their attachments (#3647).
	if s.providers != nil {
		if kept := s.providers.Kept(); kept != nil {
			kept.Expire(time.Now())
		}
	}
	s.renewConnected(context.Background())
	s.forgetExpired(context.Background(), time.Now(), mostPerSweep)
	s.dropPreviousKey(context.Background())
	// The folder walk for the store gauges is inside measureStores, on the 6-hour cadence,
	// and paced. It runs last, so the hour's retention work above never waits on it (#7690,
	// #8415).
	if err == nil {
		if sizesErr := s.measureStores(context.Background(), s.now()); sizesErr != nil {
			s.log("store: sizes not measured: " + sizesErr.Error())
		}
	}
	return report, err
}

// askSweep asks for a sweep before the hour: a store is past twice its limit (#6755).
func (s *Service) askSweep(context.Context) {
	select {
	case s.sweepSoon <- struct{}{}:
	default:
	}
}

// sweepEveryHour runs the sweep once an hour, the first a minute after start (#174).
func (s *Service) sweepEveryHour() {
	select {
	case <-s.stop:
		return
	case <-time.After(time.Minute):
	}
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	events := eventSweep{log: s.auditEntries}
	backupsSwept := ""
	for {
		// Only while serving: a receiving or forwarding copy leaves the store alone.
		var report sweepReport
		var err error
		if s.phase.now() == phaseServing {
			report, err = s.sweepServing(&events, &backupsSwept)
		}
		switch {
		case err != nil:
			s.log("store: sweep stopped: " + err.Error())
		case report.total()+report.dated > 0:
			s.log("store: swept; " + report.String())
		}
		select {
		case <-s.stop:
			return
		case <-s.sweepSoon:
		case <-t.C:
		}
	}
}

// knownHosts is the id of each machine in rs, in lower case, as a sweep matches a store key.
func knownHosts(rs *records.Records) map[string]bool {
	hosts := rs.Hosts()
	known := make(map[string]bool, len(hosts))
	for i := range hosts {
		known[strings.ToLower(hosts[i].ID)] = true
	}
	return known
}
