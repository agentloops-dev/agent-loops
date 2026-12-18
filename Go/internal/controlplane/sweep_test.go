package controlplane

// StoreHousekeepingTests' sweep cases, ported, and the kept host lists (#962).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestTheSweepRemovesTheDeadAndKeepsTheLive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	// Counted, as New wraps it: the sweep still finds the folder's leftovers (#6585).
	s := countedStore{Store: store.NewFolder(root), m: newMetrics()}
	rs := records.New(s)
	if _, err := rs.SettingsOrMake(ctx, func() records.Settings { return records.Settings{Name: "test", MachineID: "m"} }); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	day := func(ago int) string { return now.Add(-time.Duration(ago) * 24 * time.Hour).UTC().Format("2006-01-02") }
	if _, err := s.Put(ctx, "v1/events/"+day(91)+"/old.json", []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "v1/events/"+day(1)+"/new.json", []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}
	code := func(id string, expires time.Time, spent bool) {
		data, _ := records.Encode(storedCode{Purpose: "client", Expires: records.At(expires)})
		if _, err := s.Put(ctx, codeKey(id), data, store.Absent); err != nil {
			t.Fatal(err)
		}
		if spent {
			if _, err := s.Put(ctx, spentKey(id), []byte("{}"), store.Absent); err != nil {
				t.Fatal(err)
			}
		}
	}
	code("long-gone", now.Add(-48*time.Hour), true)
	code("just-expired", now.Add(-10*time.Minute), false)
	code("good", now.Add(10*time.Minute), true)
	if _, err := s.Put(ctx, spentKey("orphan"), []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}

	client := func(name string) records.ClientRecord {
		return records.ClientRecord{ID: records.NewUUID(), Name: name, Kind: records.KindIPhone, PublicKey: []byte{4}, Paired: records.Now()}
	}
	live, forgotten, legacy := client("live"), client("forgotten"), client("legacy")
	must(t, rs.SaveClient(ctx, live))
	must(t, rs.SaveClient(ctx, forgotten))
	must(t, rs.ForgetClient(ctx, forgotten.ID))
	// A tombstone from before forgottenAt was kept.
	yes := true
	legacy.Forgotten, legacy.Rev = &yes, 1
	data, _ := records.Encode(legacy)
	if _, err := s.Put(ctx, records.ClientKey(legacy.ID), data, store.Absent); err != nil {
		t.Fatal(err)
	}
	must(t, rs.Load(ctx))
	if !rs.WasForgotten(forgotten.ID) {
		t.Fatal("not forgotten")
	}
	// Leftovers: an old temporary file goes, a new one stays.
	folder := filepath.Join(root, "v1", "clients")
	oldTmp, newTmp := filepath.Join(folder, ".x.json.1.tmp"), filepath.Join(folder, ".y.json.2.tmp")
	must(t, os.WriteFile(oldTmp, nil, 0o600))
	must(t, os.WriteFile(newTmp, nil, 0o600))
	then := now.Add(-2 * time.Hour)
	must(t, os.Chtimes(oldTmp, then, then))

	first, err := sweep(ctx, rs, now, mostPerSweep, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.events != 1 || first.codes != 3 || first.tombstones != 0 || first.dated != 1 || first.leftovers != 1 {
		t.Fatalf("%+v", first)
	}
	keys := map[string]bool{}
	listed, _ := s.List(ctx, "v1/")
	for _, k := range listed {
		keys[k.Key] = true
	}
	for key, want := range map[string]bool{
		"v1/events/" + day(91) + "/old.json": false, "v1/events/" + day(1) + "/new.json": true,
		codeKey("long-gone"): false, spentKey("long-gone"): false, spentKey("orphan"): false,
		codeKey("just-expired"): true, codeKey("good"): true, spentKey("good"): true,
		records.ClientKey(forgotten.ID): true,
	} {
		if keys[key] != want {
			t.Errorf("%s: %v", key, keys[key])
		}
	}
	if _, err := os.Stat(oldTmp); err == nil {
		t.Fatal("the old temporary file stayed")
	}
	if _, err := os.Stat(newTmp); err != nil {
		t.Fatal("the new temporary file went")
	}

	// Eight days on, both tombstones go; the live client and the settings stay.
	later, err := sweep(ctx, rs, now.Add(8*24*time.Hour), mostPerSweep, nil)
	if err != nil || later.tombstones != 2 {
		t.Fatalf("%+v %v", later, err)
	}
	if o, _ := s.Get(ctx, records.ClientKey(forgotten.ID)); o != nil {
		t.Fatal("a tombstone stayed")
	}
	if rs.Client(live.ID) == nil || rs.WasForgotten(forgotten.ID) {
		t.Fatal("the records did not follow")
	}
	if o, _ := s.Get(ctx, records.SettingsKey); o == nil {
		t.Fatal("the settings went")
	}
	// A device forgotten and paired again after that pairs as new.
	if err := rs.SaveClient(ctx, forgotten); err != nil {
		t.Fatal(err)
	}
}

// #2711: a removed project's record goes a week on, as a forgotten client's does; a live
// one stays.
func TestTheSweepRemovesRemovedProjects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	rs := records.New(s)
	if _, err := rs.SettingsOrMake(ctx, func() records.Settings { return records.Settings{Name: "test", MachineID: "m"} }); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"p-live", "p-gone"} {
		if _, err := rs.ChangeProject(ctx, id, func(*records.Project) (*records.Project, error) {
			return &records.Project{ID: id, Name: id, Owner: "u", MadeAt: records.Now()}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rs.ChangeProject(ctx, "p-gone", func(p *records.Project) (*records.Project, error) {
		yes, now := true, records.Now()
		next := *p
		next.Removed, next.RemovedAt = &yes, &now
		return &next, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := rs.ProjectsOwnedBy("u"); got != 2 {
		t.Fatal(got)
	}
	now := time.Now()
	if report, err := sweep(ctx, rs, now, mostPerSweep, nil); err != nil || report.tombstones != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	if report, err := sweep(ctx, rs, now.Add(8*24*time.Hour), mostPerSweep, nil); err != nil || report.tombstones != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if o, _ := s.Get(ctx, records.ProjectKey("p-gone")); o != nil {
		t.Fatal("the removed project stayed")
	}
	if rs.Project("p-live") == nil || rs.ProjectsOwnedBy("u") != 1 {
		t.Fatal("the records did not follow")
	}
}

// #3126: a removed group goes a week on, as a project does; a removed person goes once
// every code they made has run out, or 90 days on when a sign-in of theirs is refused (#6756).
func TestTheSweepRemovesRemovedGroupsAndPeople(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	rs := records.New(s)
	if _, err := rs.SettingsOrMake(ctx, func() records.Settings { return records.Settings{Name: "test", MachineID: "m"} }); err != nil {
		t.Fatal(err)
	}
	yes, now := true, records.Now()
	for _, id := range []string{"g-live", "g-gone"} {
		if _, err := rs.ChangeGroup(ctx, id, func(*records.Group) (*records.Group, error) {
			return &records.Group{ID: id, Name: id}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rs.ChangeGroup(ctx, "g-gone", func(g *records.Group) (*records.Group, error) {
		next := *g
		next.Removed, next.RemovedAt = &yes, &now
		return &next, nil
	}); err != nil {
		t.Fatal(err)
	}
	must(t, rs.ChangePeople(ctx, func(map[string]records.Person) ([]records.Person, error) {
		return []records.Person{
			{ID: "u-live", Name: "Live"},
			{ID: "u-gone", Name: "Gone", Removed: &yes, RemovedAt: &now},
			{ID: "u-refused", Name: "Refused", Removed: &yes, RemovedAt: &now,
				SignIns: []records.SignIn{{Provider: "google", Account: "1"}}},
		}, nil
	}))
	at := time.Now()
	if report, err := sweep(ctx, rs, at, mostPerSweep, nil); err != nil || report.tombstones != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	// A week on, the group goes; the person's invite could still be spent.
	if report, err := sweep(ctx, rs, at.Add(8*24*time.Hour), mostPerSweep, nil); err != nil || report.tombstones != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if o, _ := s.Get(ctx, records.GroupKey("g-gone")); o != nil {
		t.Fatal("the removed group stayed")
	}
	if report, err := sweep(ctx, rs, at.Add(15*24*time.Hour), mostPerSweep, nil); err != nil || report.tombstones != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if o, _ := s.Get(ctx, records.PersonKey("u-gone")); o != nil {
		t.Fatal("the removed person stayed")
	}
	if o, _ := s.Get(ctx, records.PersonKey("u-refused")); o == nil {
		t.Fatal("the removed person with a sign-in went, so the sign-in is no longer refused")
	}
	// At 90 days it goes too, and the provider's cutoff is there.
	if report, err := sweep(ctx, rs, now.Add(removedSignInsKept), mostPerSweep, nil); err != nil || report.tombstones != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	if report, err := sweep(ctx, rs, now.Add(removedSignInsKept+time.Second), mostPerSweep, nil); err != nil || report.tombstones != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if rs.Person("u-refused") != nil {
		t.Fatal("the tombstone is still held")
	}
	if o, _ := s.Get(ctx, joinCutoffKey("google")); o == nil {
		t.Fatal("no cutoff was kept")
	}
	if rs.Group("g-live") == nil || rs.Person("u-live") == nil {
		t.Fatal("the live ones went")
	}
}

// A person removed before removal cut them to a tombstone is cut by the sweep (#3647).
func TestTheSweepCutsARemovedPersonToTheirTombstone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	rs := records.New(s)
	yes, now := true, records.Now()
	must(t, rs.ChangePeople(ctx, func(map[string]records.Person) ([]records.Person, error) {
		return []records.Person{
			{ID: "u-live", Name: "Live", GitHubLogin: "live"},
			{ID: "u-refused", Name: "Refused", Removed: &yes, RemovedAt: &now, GitHubLogin: "refused",
				SignIns: []records.SignIn{{Provider: "google", Account: "1", Email: "refused@example.com"}}},
		}, nil
	}))
	if report, err := sweep(ctx, rs, time.Now(), mostPerSweep, nil); err != nil || report.cut != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	o, _ := s.Get(ctx, records.PersonKey("u-refused"))
	if o == nil || strings.Contains(string(o.Data), "@example.com") || strings.Contains(string(o.Data), "Refused") ||
		strings.Contains(string(o.Data), "gitHubLogin") {
		t.Fatalf("kept as %s", o.Data)
	}
	if p := rs.PersonWithSignIn("google", "1"); p == nil || !p.IsRemoved() || !p.RemovedAt.Equal(now.Time) {
		t.Fatalf("the sign-in is no longer refused: %+v", p)
	}
	if p := rs.Person("u-live"); p == nil || p.GitHubLogin != "live" {
		t.Fatalf("the live one changed: %+v", p)
	}
	// Once cut, the next sweep has nothing to do.
	if report, err := sweep(ctx, rs, time.Now(), mostPerSweep, nil); err != nil || report.total() != 0 {
		t.Fatalf("%+v %v", report, err)
	}
}

func TestTheSweepStopsAtItsBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	for n := range 12 {
		if _, err := s.Put(ctx, "v1/events/2000-01-01/"+itoa(n)+".json", []byte("{}"), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	report, _ := sweep(ctx, records.New(s), time.Now(), 5, nil)
	if left, _ := s.List(ctx, "v1/events/"); report.events != 5 || len(left) != 7 {
		t.Fatal(report, len(left))
	}
}

// #2291: more expired than one round deletes goes within a bounded number of rounds of the
// same hour, not a round an hour for ever.
func TestTheSweepCatchesUpWithinTheHour(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	for _, day := range []string{"2000-01-01", "2000-01-02", "2000-01-03"} {
		for n := range 17 {
			if _, err := s.Put(ctx, "v1/events/"+day+"/"+itoa(n)+".json", []byte("{}"), store.Absent); err != nil {
				t.Fatal(err)
			}
		}
	}
	kept := now.Format(sweptDayLayout)
	if _, err := s.Put(ctx, "v1/events/"+kept+"/0.json", []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}
	pauses := 0
	report, rounds, err := sweepRounds(ctx, records.New(s), func() time.Time { return now }, 10, &eventSweep{},
		time.Second, func(time.Duration) bool { pauses++; return true })
	left, _ := s.List(ctx, eventsPrefix)
	// 51 expired, 10 a round: 6 rounds, the last one not full.
	if err != nil || report.events != 51 || rounds != 6 || pauses != 5 || len(left) != 1 || left[0].Key != "v1/events/"+kept+"/0.json" {
		t.Fatalf("%+v rounds %d pauses %d left %v %v", report, rounds, pauses, left, err)
	}
}

// #7403: the rounds of one hour do not list the store again for what they did not reach.
// A step runs only while deletions are left for it, and not again once it has found all it
// could delete, so each list is taken once in the hour, but by a step still catching up.
func TestTheRoundsOfAnHourListEachStepOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &listCounter{Store: store.NewMemory()}
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	put := func(key string) {
		if _, err := s.Put(ctx, key, []byte("{}"), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 51 {
		put("v1/events/2000-01-01/" + itoa(n) + ".json")
	}
	for n := range 25 {
		put(meshEventsPrefix + "2000-01-01/" + itoa(n) + ".json")
	}
	for n := range 3 {
		put(fmt.Sprintf("v1/runs/run-%d.json", n))
	}
	report, rounds, err := sweepRounds(ctx, records.New(s), func() time.Time { return now }, 10, &eventSweep{},
		0, func(time.Duration) bool { return true })
	// 51 events, 10 a round, then the 25 mesh events: 1 with the last events, 10, 6.
	if err != nil || report.events != 76 || rounds != 8 {
		t.Fatalf("%+v rounds %d %v", report, rounds, err)
	}
	lists := map[string]int{}
	for _, prefix := range s.lists {
		lists[prefix]++
	}
	for prefix, n := range lists {
		// The steps that catch up list again in each of their rounds, and two steps list
		// the buses.
		want := map[string]int{"v1/events/2000-01-01/": 6, meshEventsPrefix: 3, busPrefix: 2}[prefix]
		if want == 0 {
			want = 1
		}
		if n != want {
			t.Errorf("%s listed %d times, want %d", prefix, n, want)
		}
	}
	if left, _ := s.Store.List(ctx, "v1/runs/"); len(left) != 3 {
		t.Fatalf("runs: %v", left)
	}
}

// The rounds stop when told to (the copy stops serving, or the service stops), and when
// the next hour's sweep is due: the rest is the next hour's.
func TestTheSweepRoundsStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fill := func() store.Store {
		s := store.NewMemory()
		for n := range 50 {
			if _, err := s.Put(ctx, "v1/events/2000-01-01/"+itoa(n)+".json", []byte("{}"), store.Absent); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	start := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)

	s := fill()
	report, rounds, _ := sweepRounds(ctx, records.New(s), func() time.Time { return start }, 10, &eventSweep{},
		time.Second, func(time.Duration) bool { return false })
	if report.events != 10 || rounds != 1 {
		t.Fatalf("told to stop: %+v %d", report, rounds)
	}

	s = fill()
	clock := start
	report, rounds, _ = sweepRounds(ctx, records.New(s), func() time.Time { return clock }, 10, &eventSweep{},
		25*time.Minute, func(pause time.Duration) bool { clock = clock.Add(pause); return true })
	// Rounds at :00, :25 and :50; a fourth would start after the hour.
	if report.events != 30 || rounds != 3 {
		t.Fatalf("the hour: %+v %d", report, rounds)
	}
}

// #2293: an expired lease of a host with no record goes, a live one or a known host's
// stays; an org route's tombstone goes with its secret.
func TestTheSweepRemovesOrphans(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	rs := records.New(s)
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	if err := rs.SaveHost(ctx, records.MachineRecord{ID: "KNOWN", Name: "known"}); err != nil {
		t.Fatal(err)
	}
	lease := func(host string, expires time.Time) {
		data, _ := records.Encode(hostLease{Host: host, Copy: "c", Epoch: 3, Expires: records.At(expires)})
		if _, err := s.Put(ctx, leaseKey(host), data, store.Always); err != nil {
			t.Fatal(err)
		}
	}
	lease("KNOWN", now.Add(-time.Hour))
	lease("GONE", now.Add(-time.Hour))
	lease("GOING", now.Add(time.Minute))
	if _, err := s.Put(ctx, orgRouteKey("r1"), []byte(`{"removed":true}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, orgSecretKey("r1"), []byte(`{}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, orgRouteKey("r2"), []byte(`{"id":"r2","name":"live"}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, orgSecretKey("r2"), []byte(`{}`), store.Always); err != nil {
		t.Fatal(err)
	}
	// A removed machine's folder list goes (#3125); one whose record this copy has not
	// read yet stays.
	if _, err := s.Put(ctx, projectFoldersKey("KNOWN"), []byte(`{"folders":[]}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, projectFoldersKey("GONE"), []byte(`{"folders":[]}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, projectFoldersKey("ELSEWHERE"), []byte(`{"folders":[]}`), store.Always); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, records.HostKey("ELSEWHERE"), []byte(`{"id":"ELSEWHERE"}`), store.Always); err != nil {
		t.Fatal(err)
	}
	// A removed person's machine names go (#6759), and those of a person with no record. A
	// live one's stay, as do the owner's and the admin's with no person, and those of one whose
	// record this copy has not read yet.
	here := records.Person{ID: records.NewPersonID(), Name: "Here", Role: "member"}
	removed := records.Person{ID: records.NewPersonID(), Name: "Removed", Role: "member"}
	if err := rs.SavePerson(ctx, here); err != nil {
		t.Fatal(err)
	}
	if err := rs.SavePerson(ctx, removed.Tombstone(records.At(now))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, records.PersonKey("AFAR"), []byte(`{"id":"AFAR"}`), store.Always); err != nil {
		t.Fatal(err)
	}
	names := func(person string) string { return providers.MachineNamesPrefix + person + ".json" }
	for _, person := range []string{here.ID, removed.ID, "AFAR", "GONE", "local", "-"} {
		if _, err := s.Put(ctx, names(person), []byte(`{"next":3}`), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	approval := func(person string) string { return approvalsOf(person) + "workflow-x.json" }
	for _, person := range []string{here.ID, removed.ID, "AFAR", "GONE", "local", ""} {
		if _, err := s.Put(ctx, approval(person), []byte("{}"), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	report, err := sweep(ctx, rs, now, mostPerSweep, nil)
	if err != nil || report.orphans != 7 {
		t.Fatalf("%+v %v", report, err)
	}
	for key, kept := range map[string]bool{leaseKey("KNOWN"): true, leaseKey("GONE"): false, leaseKey("GOING"): true,
		orgRouteKey("r1"): false, orgSecretKey("r1"): false, orgRouteKey("r2"): true, orgSecretKey("r2"): true,
		projectFoldersKey("KNOWN"): true, projectFoldersKey("GONE"): false, projectFoldersKey("ELSEWHERE"): true,
		names(here.ID): true, names(removed.ID): false, names("AFAR"): true, names("GONE"): false,
		names("local"): true, names("-"): true,
		approval(here.ID): true, approval(removed.ID): false, approval("AFAR"): true, approval("GONE"): false,
		approval("local"): true, approval(""): true} {
		if o, _ := s.Get(ctx, key); (o != nil) != kept {
			t.Errorf("%s kept %v", key, o != nil)
		}
	}
}

// listCounter is a store that counts its lists.
type listCounter struct {
	store.Store
	lists []string
}

func (l *listCounter) List(ctx context.Context, prefix string) ([]store.Key, error) {
	l.lists = append(l.lists, prefix)
	return l.Store.List(ctx, prefix)
}

// #2053: the hourly sweep lists the audit's events once, at its first sweep. After that it
// lists only each day that has expired since, and yesterday and today for their count
// (#6755), not the 90 days kept.
func TestTheSweepListsOnlyTheExpiredDays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &listCounter{Store: store.NewMemory()}
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	for ago := range 93 {
		day := now.AddDate(0, 0, -ago).Format("2006-01-02")
		for n := range 20 {
			if _, err := s.Put(ctx, "v1/events/"+day+"/by/x/"+itoa(n)+".json", []byte("{}"), store.Absent); err != nil {
				t.Fatal(err)
			}
		}
	}
	rs := records.New(s)
	events := &eventSweep{}
	eventLists := func() (n int) {
		for _, prefix := range s.lists {
			if strings.HasPrefix(prefix, eventsPrefix) {
				n++
			}
		}
		s.lists = nil
		return n
	}

	// The first: one list of every event, then each of the two expired days.
	first, err := sweep(ctx, rs, now, mostPerSweep, events)
	if err != nil || first.events != 40 || eventLists() != 3 {
		t.Fatalf("%+v %v", first, err)
	}
	// An hour on, nothing has expired: only the two newest days are counted.
	if again, _ := sweep(ctx, rs, now.Add(time.Hour), mostPerSweep, events); again.events != 0 || eventLists() != 2 {
		t.Fatalf("%+v", again)
	}
	// A day on, that day's folder, and the days since yesterday.
	if later, _ := sweep(ctx, rs, now.Add(24*time.Hour), mostPerSweep, events); later.events != 20 || eventLists() != 4 {
		t.Fatalf("%+v", later)
	}
	// At its bound, a day is finished by the next sweep.
	if part, _ := sweep(ctx, rs, now.Add(48*time.Hour), 15, events); part.events != 15 {
		t.Fatalf("%+v", part)
	}
	if rest, _ := sweep(ctx, rs, now.Add(49*time.Hour), mostPerSweep, events); rest.events != 5 {
		t.Fatalf("%+v", rest)
	}
	if left, _ := s.Store.List(ctx, eventsPrefix); len(left) != 89*20 {
		t.Fatalf("%d left", len(left))
	}
}

// A window's whole lists of a host are kept, and said by machines/lastHeard while the host
// is offline (#962); a narrowed list is not.
func TestWhatAHostLastListedIsKept(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	box := p.host("MACHINE-2")
	_, window := p.client("Window")
	call(t, window, box.member.Host, "agents/list", map[string]any{"lean": true})
	call(t, window, box.member.Host, "agents/list", map[string]any{"lean": true, "query": "x"})
	p.waitFor(func() bool {
		o, _ := p.store.Get(context.Background(), copyKey(box.member.Host))
		return o != nil
	}, "the copy kept")
	box.stop()
	var heard map[string]json.RawMessage
	must(t, json.Unmarshal(call(t, window, "", "machines/lastHeard", map[string]string{"host": box.member.Host}), &heard))
	if string(heard["agents"]) != "[]" || heard["heardAt"] == nil || heard["folders"] != nil {
		t.Fatalf("%s", heard)
	}
	if !keepsList("folders/list", nil) || keepsList("agents/list", json.RawMessage(`{"lean":true,"includeArchived":true}`)) {
		t.Fatal("keeps the wrong lists")
	}
	// A removed host's copy goes.
	call(t, window, "", "machines/remove", map[string]string{"host": box.member.Host})
	if o, _ := p.store.Get(context.Background(), copyKey(box.member.Host)); o != nil {
		t.Fatal("the copy stayed")
	}
	if e := callError(t, window, "", "machines/lastHeard", map[string]string{"host": box.member.Host}); !strings.Contains(e, "-32091") {
		t.Fatal(e)
	}
}

// machines/lastHeardAll is one call for every offline machine of the caller (#7368).
// A machine that answers, and another person's machine, are not in it.
func TestLastHeardAllIsOneList(t *testing.T) {
	t.Parallel()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	_, window := p.client("Window")
	offline := p.host("MACHINE-OFF")
	live := p.host("MACHINE-ON")
	call(t, window, offline.member.Host, "agents/list", map[string]any{"lean": true})
	call(t, window, live.member.Host, "agents/list", map[string]any{"lean": true})
	p.waitFor(func() bool {
		o, _ := p.store.Get(context.Background(), copyKey(offline.member.Host))
		return o != nil
	}, "the offline machine's copy")
	offline.stop()
	p.waitFor(func() bool {
		s, _ := p.s.Router().State(offline.member.Host)
		return !s.online()
	}, "the host offline")
	var status wire.ControlStatus
	must(t, json.Unmarshal(call(t, window, "", "control/status", map[string]any{}), &status))
	if !containsString(status.Capabilities, "machines.last-heard/1") {
		t.Fatal("machines.last-heard/1 is not advertised")
	}
	heard := lastHeardAll(t, window)
	if heard.NotAsked != 0 || !heard.has(offline.member.Host) || heard.has(live.member.Host) {
		t.Fatalf("%+v", heard.hosts())
	}
	sam := p.invite(window, "Sam", wire.UserRoleMember)
	samBox := p.machine(sam, "MACHINE-SAM")
	samBox.stop()
	p.waitFor(func() bool {
		s, _ := p.s.Router().State(samBox.member.Host)
		return !s.online()
	}, "Sam's machine offline")
	if lastHeardAll(t, window).has(samBox.member.Host) {
		t.Fatal("another person's machine was listed")
	}
	sams := lastHeardAll(t, sam.window)
	if !sams.has(samBox.member.Host) || sams.has(offline.member.Host) {
		t.Fatalf("Sam's list: %+v", sams.hosts())
	}
}

func TestPackLastHeardStopsAtEightMiB(t *testing.T) {
	t.Parallel()
	// Two copies' payloads fit, but their result envelope does not.
	pad := strings.Repeat("x", lastHeardAllBytes/2-len(`{"folders":"","host":"a"}`))
	reads := 0
	answer := packLastHeard(3, func(i int) map[string]any {
		reads++
		return map[string]any{"host": "a", "folders": pad}
	})
	raw, err := json.Marshal(answer)
	must(t, err)
	if len(raw) > lastHeardAllBytes || len(answer.Heard) != 1 || answer.NotAsked != 2 || reads != 2 {
		t.Fatalf("size %d, kept %d, omitted %d, read %d", len(raw), len(answer.Heard), answer.NotAsked, reads)
	}

	oversized := packLastHeard(1, func(int) map[string]any {
		return map[string]any{"host": "a", "folders": pad + pad + "extra"}
	})
	if len(oversized.Heard) != 0 || oversized.NotAsked != 1 {
		t.Fatalf("oversized first copy: kept %d, omitted %d", len(oversized.Heard), oversized.NotAsked)
	}
}

func TestLastHeardBatchDoesNotCacheStoredCopies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMemory()
	data, err := records.Encode(hostCopy{Folders: json.RawMessage(`[]`), HeardAt: records.Now()})
	must(t, err)
	_, err = st.Put(ctx, copyKey("cold"), data, store.Always)
	must(t, err)
	copies := newHostCopies(st)
	answer := packLastHeard(1, func(int) map[string]any {
		return copies.lastHeardUncached(ctx, "cold")
	})
	if len(answer.Heard) != 1 || !strings.Contains(string(answer.Heard[0]), `"folders":[]`) {
		t.Fatalf("batch did not return the stored folders: %s", answer.Heard)
	}
	if len(copies.held) != 0 || len(copies.read) != 0 {
		t.Fatal("batch cached a cold copy")
	}
}

type lastHeardAllAnswer struct {
	Heard    []map[string]json.RawMessage `json:"heard"`
	NotAsked int                          `json:"notAsked"`
}

func (a lastHeardAllAnswer) has(host string) bool {
	for _, item := range a.Heard {
		if string(item["host"]) == `"`+host+`"` {
			return true
		}
	}
	return false
}

func (a lastHeardAllAnswer) hosts() []string {
	ids := make([]string, 0, len(a.Heard))
	for _, item := range a.Heard {
		ids = append(ids, string(item["host"]))
	}
	return ids
}

func lastHeardAll(t *testing.T, window *controllink.Session) lastHeardAllAnswer {
	t.Helper()
	var heard lastHeardAllAnswer
	must(t, json.Unmarshal(call(t, window, "", "machines/lastHeardAll", map[string]any{}), &heard))
	return heard
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// The hour's sweep deletes the ended requests, not only a list someone asks for (#3649).
func TestTheSweepDeletesEndedRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMemory()
	p := startPlane(t, st, controllink.NewPrivateKey())
	now := time.Now()
	put := func(key string, v any) {
		data, err := records.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Put(ctx, key, data, store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	old, live := records.At(now.Add(-2*linkKept)), records.At(now.Add(time.Minute))
	oldJoin, liveJoin := newJoinID(), newJoinID()
	put(joinKey(oldJoin), joinRecord{ID: oldJoin, Expires: old})
	put(joinKey(liveJoin), joinRecord{ID: liveJoin, Expires: live})
	oldLock, liveLock := newJoinID(), newJoinID()
	put(lockJoinKey(oldLock), lockJoinRecord{ID: oldLock, Expires: old})
	put(lockJoinKey(liveLock), lockJoinRecord{ID: liveLock, Expires: live})
	oldSignIn, liveSignIn := newJoinID(), newJoinID()
	put(signInRequestKey(oldSignIn), signInRequest{ID: oldSignIn, Expires: old})
	put(signInRequestKey(liveSignIn), signInRequest{ID: liveSignIn, Expires: live})
	oldLink, liveLink := newJoinID(), newJoinID()
	put(linkRequestKey(oldLink), linkRequestRecord{ID: oldLink, Expires: old})
	put(linkRequestKey(liveLink), linkRequestRecord{ID: liveLink, Expires: live})
	yesterday, today := now.Add(-24*time.Hour).UTC().Format(time.DateOnly), now.UTC().Format(time.DateOnly)
	put(budgetRequestKey("old"), map[string]string{"id": "old", "user": "U", "day": yesterday})
	put(budgetRequestKey("live"), map[string]string{"id": "live", "user": "U", "day": today})
	// Nobody lists any of them: the sweep alone deletes the ended ones.
	p.s.sweepRequests(ctx, now)
	for key, want := range map[string]bool{
		joinKey(oldJoin): false, joinKey(liveJoin): true,
		lockJoinKey(oldLock): false, lockJoinKey(liveLock): true,
		signInRequestKey(oldSignIn): false, signInRequestKey(liveSignIn): true,
		linkRequestKey(oldLink): false, linkRequestKey(liveLink): true,
		budgetRequestKey("old"): false, budgetRequestKey("live"): true,
	} {
		object, err := st.Get(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if (object != nil) != want {
			t.Errorf("%s: kept %v, want %v", key, object != nil, want)
		}
	}
}

// #3648: copies' change events go after a day, not with the audit's days.
func TestTheSweepKeepsMeshEventsADay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := store.NewMemory()
	rs := records.New(s)
	if _, err := rs.SettingsOrMake(ctx, func() records.Settings { return records.Settings{Name: "test", MachineID: "m"} }); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	for _, day := range []string{"2026-11-04", "2026-11-05", "2026-11-06"} {
		if _, err := s.Put(ctx, meshEventsPrefix+day+"/0000000000001-abcdefgh.json", []byte("{}"), store.Absent); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Put(ctx, eventsPrefix+"2026-11-04/audit.json", []byte("{}"), store.Absent); err != nil {
		t.Fatal(err)
	}
	if _, err := sweep(ctx, rs, now, mostPerSweep, nil); err != nil {
		t.Fatal(err)
	}
	keys, _ := s.List(ctx, "v1/")
	var got []string
	for _, k := range keys {
		if strings.Contains(k.Key, "events/") {
			got = append(got, k.Key)
		}
	}
	want := "v1/events/2026-11-04/audit.json v1/mesh/events/2026-11-05/0000000000001-abcdefgh.json v1/mesh/events/2026-11-06/0000000000001-abcdefgh.json"
	if strings.Join(got, " ") != want {
		t.Fatalf("left %v", got)
	}
}
