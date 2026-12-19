package agentsd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const meetingActionDelay = 90 * time.Second

func (d *Daemon) restoreMeetingActions() {
	items, err := d.meetings().PendingActions()
	if err != nil {
		log.Printf("restore meeting actions: %v", err)
	}
	for i := range items {
		item := &items[i]
		var after time.Duration
		if item.State == wire.MeetingActionItemStateProposed {
			after = item.FileAfter.Time().Sub(nowFunc())
		}
		d.scheduleMeetingAction(item, after)
	}
}

func (d *Daemon) scheduleMeetingAction(item *wire.MeetingActionItem, after time.Duration) {
	d.scheduleMeetingActionCheck(*item, after, 0)
}

func (d *Daemon) scheduleMeetingActionCheck(item wire.MeetingActionItem, after time.Duration, check int) { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	run := d.jobFunc("meeting action", func() {
		d.runMeetingAction(item.MeetingID, item.ID, check)
	})
	if d.meetingActionLater != nil {
		d.meetingActionLater(after, run)
		return
	}
	time.AfterFunc(after, run)
}

func (d *Daemon) meetingAction(meetingID, itemID wire.UUID) (wire.MeetingActionItem, error) {
	items, err := d.meetings().ActionItems(meetingID)
	if err != nil {
		return wire.MeetingActionItem{}, err
	}
	i := slices.IndexFunc(items, func(item wire.MeetingActionItem) bool { return item.ID == itemID })
	if i < 0 {
		return wire.MeetingActionItem{}, Invalid("The meeting has no action item %s.", itemID)
	}
	return items[i], nil
}

func (d *Daemon) saveMeetingFiling(item wire.MeetingActionItem) (wire.MeetingActionItem, error) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	saved, err := d.meetings().SetActionItem(item.MeetingID, item, &item.UpdatedAt, store.MeetingFilingAuthor, maxMeetingActionTime(nowFunc(), item.UpdatedAt.Time().Add(time.Millisecond)))
	if err == nil {
		d.sayMeeting(item.MeetingID, nil, []wire.MeetingActionItem{saved})
	}
	return saved, err
}

func maxMeetingActionTime(now, earliest time.Time) time.Time {
	if now.Before(earliest) {
		return earliest
	}
	return now
}

// The RPC and worker hold meetingActionMu for changes to the record. The worker
// releases it for forge calls so an X press can save its intent during a POST.
func (d *Daemon) withdrawMeetingAction(meetingID, itemID wire.UUID) (wire.MeetingActionItem, error) {
	item, err := d.meetingAction(meetingID, itemID)
	if err != nil {
		return item, err
	}
	switch item.State { //nolint:exhaustive // the default takes the other values
	case wire.MeetingActionItemStateProposed, wire.MeetingActionItemStateApproved:
		item.State = wire.MeetingActionItemStateDismissed
	case wire.MeetingActionItemStateFiling, wire.MeetingActionItemStateFiled, wire.MeetingActionItemStateCanceling:
		if item.FileAfter == nil {
			return item, Invalid("This issue was linked outside the automatic filing process.")
		}
		item.State = wire.MeetingActionItemStateCanceling
	default:
		return item, nil
	}
	item.FilingError = nil
	item, err = d.saveMeetingFiling(item)
	if err == nil && item.State == wire.MeetingActionItemStateCanceling {
		d.scheduleMeetingAction(&item, 0)
	}
	return item, err
}

func (d *Daemon) editMeetingAction(r wire.MeetingSetActionItemRequest) (wire.MeetingActionItem, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	r.Item.FileAfter, r.Item.FilingRepo, r.Item.FilingError = nil, nil, nil
	item, err := d.meetingAction(r.MeetingID, r.Item.ID)
	if err == nil && item.FileAfter != nil &&
		(item.State != r.Item.State || !sameMeetingIssue(item.Issue, r.Item.Issue)) {
		return item, Invalid("The app manages filing for this action item.")
	}
	switch r.Item.State {
	case wire.MeetingActionItemStateFiling, wire.MeetingActionItemStateCanceling, wire.MeetingActionItemStateClosed:
		if err != nil || item.FileAfter == nil {
			return item, Invalid("The app manages filing for this action item.")
		}
	case wire.MeetingActionItemStateProposed, wire.MeetingActionItemStateApproved, wire.MeetingActionItemStateDismissed, wire.MeetingActionItemStateFiled:
		// Nothing to do for these.
	}
	return d.meetings().SetActionItem(r.MeetingID, r.Item, r.BaseUpdatedAt, wire.MeetingAuthorPerson, nowFunc())
}

func sameMeetingIssue(a, b *wire.MeetingActionItemIssue) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (d *Daemon) runMeetingAction(meetingID, itemID wire.UUID, check int) {
	d.meetingActionMu.Lock()
	item, create, err := d.claimMeetingAction(meetingID, itemID, check)
	d.meetingActionMu.Unlock()
	if err != nil {
		log.Printf("claim meeting action %s: %v", itemID, err)
	}
	if item.ID == "" || err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(d.hostCtx(), 30*time.Second)
	defer cancel()
	issue := item.Issue
	if issue == nil {
		var limited time.Duration
		issue, limited = d.findOrCreateMeetingIssue(ctx, &item, create)
		if limited > 0 {
			d.limitedMeetingFiling(&item, create, check, limited)
			return
		}
	}
	d.finishMeetingFiling(ctx, &item, issue)
	// A GitHub search may be empty while the new issue is still being indexed, so a POST
	// with no answer is looked for 30 and 90 seconds later, not at once. The durable
	// filing state prevents another POST.
	const checks = 2
	if issue == nil && check < checks {
		d.scheduleMeetingActionCheck(item, time.Duration(check+1)*30*time.Second, check+1)
	}
}

func (d *Daemon) claimMeetingAction(meetingID, itemID wire.UUID, check int) (wire.MeetingActionItem, bool, error) {
	var skip wire.MeetingActionItem
	if d.meetingActionActive[itemID] {
		return skip, false, nil
	}
	item, err := d.meetingAction(meetingID, itemID)
	if err != nil {
		return skip, false, err
	}
	switch item.State { //nolint:exhaustive // the default takes the other values
	case wire.MeetingActionItemStateProposed, wire.MeetingActionItemStateFiling, wire.MeetingActionItemStateCanceling:
	default:
		return skip, false, nil
	}
	if !d.meetingModeOn() {
		d.scheduleMeetingAction(&item, time.Minute)
		return skip, false, nil
	}
	create := item.State == wire.MeetingActionItemStateProposed
	if create {
		if item.FileAfter == nil || item.FilingError != nil {
			return skip, false, nil
		}
		if wait := item.FileAfter.Time().Sub(nowFunc()); wait > 0 {
			d.scheduleMeetingAction(&item, wait)
			return skip, false, nil
		}
		m, err := d.meetings().Meeting(meetingID)
		if err != nil {
			return skip, false, err
		}
		repo := d.folderRepo(store.FolderPath(m.Folder))
		if repo.forge != "github" || repo.path == "" {
			item.FilingError = new("Cannot file this action. Connect a GitHub repository to the meeting folder.")
			_, err = d.saveMeetingFiling(item)
			return skip, false, err
		}
		if _, err := d.forgeGitHub(); err != nil {
			item.FilingError = new("Cannot file this action. Check the GitHub connection.")
			_, err = d.saveMeetingFiling(item)
			return skip, false, err
		}
		if at := d.meetingPaced().writes.slot(item.ID, nowFunc()); at.After(nowFunc()) {
			d.scheduleMeetingAction(&item, at.Sub(nowFunc()))
			return skip, false, nil
		}
		// Save the intent before POST. A restart may search for this issue, but
		// must never repeat a POST that GitHub could already have accepted.
		item.FilingRepo = new(repo.path)
		item.State = wire.MeetingActionItemStateFiling
		item, err = d.saveMeetingFiling(item)
		if err != nil {
			return skip, false, err
		}
	} else if lane := d.meetingPacedLane(&item); lane != nil {
		if at := lane.slot(item.ID, nowFunc()); at.After(nowFunc()) {
			d.scheduleMeetingActionCheck(item, at.Sub(nowFunc()), check)
			return skip, false, nil
		}
	}
	if d.meetingActionActive == nil {
		d.meetingActionActive = map[wire.UUID]bool{}
	}
	d.meetingActionActive[itemID] = true
	return item, create, nil
}

// meetingPacedLane is the lane of the call item makes when it is not a new issue's POST: a
// search for the issue a POST may have made, or the close of a withdrawn one.
func (d *Daemon) meetingPacedLane(item *wire.MeetingActionItem) *meetingPaceLane {
	switch {
	case item.Issue == nil:
		return &d.meetingPaced().reads
	case item.State == wire.MeetingActionItemStateCanceling:
		return &d.meetingPaced().writes
	}
	return nil
}

// findOrCreateMeetingIssue is the issue item made, or nil when that is not known. With
// create, it POSTs the issue and does not look for it: GitHub's search does not have a new
// issue at once. limited is the wait GitHub gave when it refused the call for its rate limit,
// so the call made nothing and can go again.
func (d *Daemon) findOrCreateMeetingIssue(ctx context.Context, item *wire.MeetingActionItem, create bool) (issue *wire.MeetingActionItemIssue, limited time.Duration) {
	// The kept client keeps GitHub's rate limit gates from call to call (#6163): while a
	// limit is used up, a call fails at once and sends nothing.
	gh, err := d.forgeGitHubKept()
	repo := deref(item.FilingRepo)
	if err != nil || repo == "" {
		return nil, 0
	}
	marker := "MeetingAction" + strings.ReplaceAll(string(item.ID), "-", "")
	if create {
		m, err := d.meetings().Meeting(item.MeetingID)
		if err != nil {
			return nil, 0
		}
		body := fmt.Sprintf("%s\n\nSource meeting session (use read_session with this ID): %s\n\nAction reference: %s", item.Text, m.AgentID, marker)
		title := []rune(item.Text)
		n, url, err := gh.CreateIssue(ctx, repo, string(title[:min(len(title), forgeTitleMost)]), body, nil)
		if err == nil && n > 0 && url != "" {
			d.forgeWrote()
			return &wire.MeetingActionItemIssue{Forge: "github", Repo: repo, Number: int64(n), URL: wire.URL(url)}, 0
		}
		return nil, meetingRateLimited(err)
	}
	// The marker is in one issue's body, so two results are enough to skip a pull request
	// that quotes it; each costs one detail read.
	page, err := gh.Search(ctx, []string{repo}, githubmcp.SearchFilter{State: "all", Query: marker + " in:body"}, "", 2)
	if err != nil {
		return nil, meetingRateLimited(err)
	}
	for index := range page.Items {
		candidate := &page.Items[index]
		if candidate.PR || !strings.EqualFold(candidate.Repo, repo) || candidate.Number < 1 {
			continue
		}
		detail, err := gh.ItemPage(ctx, repo, candidate.Number, "")
		if err == nil && !detail.PR && strings.HasSuffix(detail.Body, "\n\nAction reference: "+marker) {
			return &wire.MeetingActionItemIssue{Forge: "github", Repo: repo, Number: int64(candidate.Number), URL: wire.URL(candidate.URL)}, 0
		}
		if limited := meetingRateLimited(err); limited > 0 {
			return nil, limited
		}
	}
	return nil, 0
}

// meetingRateLimited is the wait GitHub gave when err is its rate limit refusal, else 0.
func meetingRateLimited(err error) time.Duration {
	var ge *githubmcp.GitHubError
	if errors.As(err, &ge) && ge.Kind == githubmcp.RateLimited {
		return max(time.Second, time.Duration(ge.RetryAfterMs)*time.Millisecond)
	}
	return 0
}

// limitedMeetingFiling is the end of a call GitHub refused for its rate limit, which made
// nothing: the lane closes until GitHub's reset, and the call goes again then. A refused
// POST makes the item proposed again, due at the reset, so a restart POSTs it once; a
// withdrawal during that POST dismisses it, as there is no issue to close.
func (d *Daemon) limitedMeetingFiling(started *wire.MeetingActionItem, create bool, check int, wait time.Duration) {
	d.meetingActionMu.Lock()
	defer d.meetingActionMu.Unlock()
	delete(d.meetingActionActive, started.ID)
	until := nowFunc().Add(wait)
	if !create {
		if lane := d.meetingPacedLane(started); lane != nil {
			lane.close(until)
		}
		d.scheduleMeetingActionCheck(*started, wait, check)
		return
	}
	d.meetingPaced().writes.close(until)
	item, err := d.meetingAction(started.MeetingID, started.ID)
	if err != nil {
		return
	}
	switch item.State { //nolint:exhaustive // the default takes the other values
	case wire.MeetingActionItemStateFiling:
		item.State, item.FileAfter = wire.MeetingActionItemStateProposed, new(wire.DateOf(until))
	case wire.MeetingActionItemStateCanceling:
		item.State = wire.MeetingActionItemStateDismissed
	default:
		return
	}
	item.FilingRepo, item.FilingError = nil, nil
	item, err = d.saveMeetingFiling(item)
	if err != nil {
		log.Printf("save meeting filing %s: %v", item.ID, err)
		return
	}
	if item.State == wire.MeetingActionItemStateProposed {
		d.scheduleMeetingAction(&item, wait)
	}
}

func (d *Daemon) finishMeetingFiling(ctx context.Context, started *wire.MeetingActionItem, issue *wire.MeetingActionItemIssue) {
	d.meetingActionMu.Lock()
	item, err := d.meetingAction(started.MeetingID, started.ID)
	if err != nil {
		delete(d.meetingActionActive, started.ID)
		d.meetingActionMu.Unlock()
		return
	}
	item.Issue = issue
	item.FilingError = nil
	switch {
	case issue == nil:
		item.FilingError = new("Could not confirm whether the issue was filed.")
	case item.State != wire.MeetingActionItemStateCanceling:
		item.State = wire.MeetingActionItemStateFiled
	}
	item, err = d.saveMeetingFiling(item)
	closeIssue := err == nil && issue != nil && item.State == wire.MeetingActionItemStateCanceling
	if !closeIssue {
		delete(d.meetingActionActive, started.ID)
	}
	d.meetingActionMu.Unlock()
	if err != nil {
		log.Printf("save meeting filing %s: %v", item.ID, err)
		return
	}
	if !closeIssue {
		return
	}

	target, closeErr := d.forgeTargetOf(ctx, "close meeting action", (forgeRepo{issue.Forge, issue.Repo}).issue(int(issue.Number)), false)
	if closeErr == nil {
		closeErr = target.forge.SetState(ctx, target.ref, true, "")
	}
	if closeErr == nil {
		d.forgeWrote()
	}
	d.meetingActionMu.Lock()
	defer d.meetingActionMu.Unlock()
	defer delete(d.meetingActionActive, started.ID)
	item, err = d.meetingAction(started.MeetingID, started.ID)
	if err != nil {
		return
	}
	if closeErr == nil {
		item.State = wire.MeetingActionItemStateClosed
	} else {
		item.State = wire.MeetingActionItemStateFiled
		item.FilingError = new("Could not close the issue. Try again.")
	}
	if _, err := d.saveMeetingFiling(item); err != nil {
		log.Printf("save meeting close %s: %v", item.ID, err)
	}
}
