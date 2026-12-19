package agentsd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestMeetingPaceLaneKeepsUnderTheLimits(t *testing.T) {
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	lane := meetingPaceLane{gap: time.Second, perHour: 90}
	times := make([]time.Time, 0, 100)
	for i := range 100 {
		id := wire.UUID(strconv.Itoa(i))
		at := lane.slot(id, start)
		if again := lane.slot(id, start.Add(time.Millisecond)); i > 0 && !again.Equal(at) {
			t.Fatalf("item %d planned at %v, then %v", i, at, again)
		}
		times = append(times, at)
	}
	for i := 1; i < len(times); i++ {
		if times[i].Sub(times[i-1]) < time.Second {
			t.Fatalf("slots %d and %d are %v apart", i-1, i, times[i].Sub(times[i-1]))
		}
	}
	if got := times[90].Sub(times[0]); got < time.Hour {
		t.Fatalf("slot 91 is %v after the first, want an hour", got)
	}
	if at := lane.slot("5", times[5]); !at.Equal(times[5]) {
		t.Fatalf("item 5 at its time got %v", at)
	}
	if _, ok := lane.planned["5"]; ok {
		t.Fatal("item 5 kept its plan after it used it")
	}

	lane = meetingPaceLane{gap: time.Second}
	first := lane.slot("a", start)
	planned := lane.slot("b", start)
	lane.close(start.Add(2 * time.Minute))
	if !first.Equal(start) || !planned.Equal(start.Add(time.Second)) {
		t.Fatalf("slots %v %v", first, planned)
	}
	if at := lane.slot("b", planned); !at.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("a closed lane gave b %v", at)
	}
}

// meetingForge is GitHub for automatic filing: POST number limitedPost is refused for the rate
// limit, and POST number lostPost makes its issue but gives no answer.
type meetingForge struct {
	forgeGitHub
	mu                    sync.Mutex
	clock                 *testClock
	limitedPost, lostPost int
	posts                 []time.Time
	bodies                map[int]string
	searches, detailReads int
	refusedAt             time.Time
}

func (f *meetingForge) CreateIssue(_ context.Context, repo, _, body string, _ []string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, f.clock.now())
	if len(f.posts) == f.limitedPost {
		f.refusedAt = f.clock.now()
		return 0, "", &githubmcp.GitHubError{Kind: githubmcp.RateLimited, Message: "GitHub rate limit", RetryAfterMs: 120_000}
	}
	n := len(f.bodies) + 1
	f.bodies[n] = body
	if len(f.posts) == f.lostPost {
		return 0, "", &githubmcp.GitHubError{Kind: githubmcp.Failed, Message: "GitHub: EOF"}
	}
	return n, fmt.Sprintf("https://github.com/%s/issues/%d", repo, n), nil
}

func (f *meetingForge) Search(_ context.Context, repos []string, sf githubmcp.SearchFilter, _ string, _ int) (githubmcp.SearchPage, error) { //nolint:gocritic // hugeParam: the interface sets this signature
	f.mu.Lock()
	defer f.mu.Unlock()
	marker, _, _ := strings.Cut(sf.Query, " ")
	if !strings.HasPrefix(marker, "MeetingAction") {
		return githubmcp.SearchPage{}, nil // the daemon's own reads of the folder, which this test does not count
	}
	f.searches++
	page := githubmcp.SearchPage{}
	for n, body := range f.bodies {
		if strings.HasSuffix(body, marker) {
			page.Items = append(page.Items, githubmcp.Item{Repo: repos[0], Number: n, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repos[0], n)})
		}
	}
	return page, nil
}

func (f *meetingForge) ItemPage(_ context.Context, repo string, number int, _ string) (githubmcp.ItemDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detailReads++
	return githubmcp.ItemDetail{Item: githubmcp.Item{Repo: repo, Number: number}, Body: f.bodies[number]}, nil
}

// laterJob is a meeting action the daemon runs later, on the test's clock.
type laterJob struct {
	at  time.Time
	run func()
}

// laterJobs are the meeting actions a daemon runs later, run in time order on clock.
type laterJobs struct {
	mu    sync.Mutex
	clock *testClock
	jobs  []laterJob
}

func (l *laterJobs) add(after time.Duration, run func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.jobs = append(l.jobs, laterJob{l.clock.now().Add(after), run})
}

// next takes the first job due by until.
func (l *laterJobs) next(until time.Time) (laterJob, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.jobs) == 0 {
		return laterJob{}, false
	}
	i := 0
	for j := range l.jobs {
		if l.jobs[j].at.Before(l.jobs[i].at) {
			i = j
		}
	}
	job := l.jobs[i]
	if job.at.After(until) {
		return laterJob{}, false
	}
	l.jobs = slices.Delete(l.jobs, i, i+1)
	return job, true
}

// drive runs the jobs due by until, moving the clock to each.
func (l *laterJobs) drive(until time.Time) {
	for job, ok := l.next(until); ok; job, ok = l.next(until) {
		if job.at.After(l.clock.now()) {
			l.clock.set(job.at)
		}
		job.run()
	}
}

func (l *laterJobs) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.jobs = nil
}

// endedMeetingWithActions is an ended meeting in a GitHub folder with n actions due now.
func endedMeetingWithActions(t *testing.T, d *Daemon, c *conn, clock *testClock, n int) (wire.Meeting, []wire.MeetingActionItem) {
	t.Helper()
	folder := gitFolder(t, "https://github.com/example/meeting")
	c.call(t, 1, "preferences/set", map[string]any{meetingFlag: true})
	var started wire.MeetingStarted
	mustUnmarshal(t, c.call(t, 2, "meetings/start", map[string]any{
		"folder": "file://" + folder, "sources": []string{"mic"}, "runtimeID": "claude",
	}), &started)
	meeting := started.Meeting
	c.call(t, 3, "meetings/append", map[string]any{"meetingID": meeting.ID, "segments": []map[string]any{
		{"seq": 1, "source": "mic", "audioStart": 0, "audioEnd": 2, "text": "Quote"},
	}})
	c.call(t, 4, "meetings/setState", map[string]any{"meetingID": meeting.ID, "state": "ended"})
	c.drain() // the test reads the records, not the notifications
	items := make([]wire.MeetingActionItem, 0, n)
	for i := range n {
		item, err := d.meetings().SetActionItem(meeting.ID, wire.MeetingActionItem{
			ID: store.NewUUID(), Text: fmt.Sprintf("Action %d", i), Quote: "Quote", SegmentSeqs: []int64{1},
			FileAfter: new(wire.DateOf(clock.now().Add(-time.Second))), State: wire.MeetingActionItemStateProposed,
		}, nil, wire.MeetingAuthorAgent, clock.now())
		must(t, err)
		items = append(items, item)
	}
	return meeting, items
}

// mostInAMinute is the most of times in any minute.
func mostInAMinute(times []time.Time) int {
	most := 0
	for i, at := range times {
		in := 0
		for _, other := range times[i:] {
			if other.Sub(at) < time.Minute {
				in++
			}
		}
		most = max(most, in)
	}
	return most
}

// checkMeetingFiled fails t unless every item but withdrawn is filed with its own issue, and
// withdrawn is dismissed with none.
func checkMeetingFiled(t *testing.T, items []wire.MeetingActionItem, withdrawn wire.UUID) {
	t.Helper()
	numbers := map[int64]bool{}
	for i := range items {
		item := &items[i]
		if item.ID == withdrawn {
			if item.State != wire.MeetingActionItemStateDismissed || item.Issue != nil {
				t.Fatalf("withdrawn item: %+v", *item)
			}
			continue
		}
		if item.State != wire.MeetingActionItemStateFiled || item.Issue == nil || item.FilingError != nil || numbers[item.Issue.Number] {
			t.Fatalf("item %q: state %s, issue %+v, error %v", item.Text, item.State, item.Issue, deref(item.FilingError))
		}
		numbers[item.Issue.Number] = true
	}
}

// 100 actions due at once go to GitHub paced, a rate limit refusal goes again after its wait
// and a lost answer is looked for, with one POST for each issue, also over a restart (#8538).
func TestMeetingActionsArePacedAndRetried(t *testing.T) {
	fakeRuntimes(t)
	d, c, _, _ := forgeDaemon(t)
	clock := atTime(t, time.Now().Truncate(time.Second))
	forge := &meetingForge{clock: clock, limitedPost: 3, lostPost: 5, bodies: map[int]string{}}
	d.newForgeGitHub = func(string) forgeGitHub { return forge }
	later := &laterJobs{clock: clock}
	d.meetingActionLater = later.add
	meeting, items := endedMeetingWithActions(t, d, c, clock, 100)

	start := clock.now()
	for _, item := range items {
		d.runMeetingAction(meeting.ID, item.ID, 0)
	}
	if len(forge.posts) != 1 {
		t.Fatalf("%d POSTs at once, want 1", len(forge.posts))
	}
	withdrawn := items[60]
	d.meetingActionMu.Lock()
	_, err := d.withdrawMeetingAction(meeting.ID, withdrawn.ID)
	d.meetingActionMu.Unlock()
	must(t, err)

	later.drive(start.Add(150 * time.Second)) // past the reset GitHub gave, which a restart forgets
	// The daemon restarts: its timers and plan are gone, the records stay.
	later.forget()
	d.meetingActionMu.Lock()
	d.meetingActionPace = nil
	d.meetingActionMu.Unlock()
	d.restoreMeetingActions()
	later.drive(start.Add(time.Hour))

	if most := mostInAMinute(forge.posts); most > 61 { // the restart may give one POST a second time in the same second
		t.Fatalf("%d POSTs in a minute", most)
	}
	if len(forge.posts) != 100 { // 99 kept, 1 refused and sent again; the withdrawn one never
		t.Fatalf("%d POSTs, want 100", len(forge.posts))
	}
	reset := forge.refusedAt.Add(2 * time.Minute)
	if at := slices.MinFunc(forge.posts[forge.limitedPost:], time.Time.Compare); at.Before(reset) {
		t.Fatalf("POST at %v, before the rate limit's reset at %v", at.Sub(start), reset.Sub(start))
	}
	if forge.searches != 1 || forge.detailReads != 1 {
		t.Fatalf("%d searches and %d detail reads for one lost answer, want 1 each", forge.searches, forge.detailReads)
	}
	kept, err := d.meetings().ActionItems(meeting.ID)
	must(t, err)
	checkMeetingFiled(t, kept, withdrawn.ID)
	if len(forge.bodies) != 99 {
		t.Fatalf("GitHub has %d issues, want 99", len(forge.bodies))
	}
}
