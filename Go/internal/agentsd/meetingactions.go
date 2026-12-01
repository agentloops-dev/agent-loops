package agentsd

import (
	"context"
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
	for cursor := ""; ; {
		page, err := d.meetings().List(cursor, store.MeetingsPage)
		if err != nil {
			log.Printf("restore meeting actions: %v", err)
			return
		}
		for _, m := range page.Meetings {
			items, err := d.meetings().ActionItems(m.ID)
			if err != nil {
				log.Printf("restore meeting actions: %v", err)
				continue
			}
			for _, item := range items {
				switch item.State {
				case wire.MeetingActionItemStateProposed:
					if item.FileAfter != nil && item.FilingError == nil {
						d.scheduleMeetingAction(item, item.FileAfter.Time().Sub(nowFunc()))
					}
				case wire.MeetingActionItemStateFiling, wire.MeetingActionItemStateCanceling:
					d.scheduleMeetingAction(item, 0)
				}
			}
		}
		if page.Cursor == nil {
			return
		}
		cursor = *page.Cursor
	}
}

func (d *Daemon) scheduleMeetingAction(item wire.MeetingActionItem, after time.Duration) {
	d.scheduleMeetingActionCheck(item, after, 0)
}

func (d *Daemon) scheduleMeetingActionCheck(item wire.MeetingActionItem, after time.Duration, check int) {
	time.AfterFunc(after, d.jobFunc("meeting action", func() {
		d.runMeetingAction(item.MeetingID, item.ID, check)
	}))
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

func (d *Daemon) saveMeetingFiling(item wire.MeetingActionItem) (wire.MeetingActionItem, error) {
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
	switch item.State {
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
		d.scheduleMeetingAction(item, 0)
	}
	return item, err
}

func (d *Daemon) editMeetingAction(r wire.MeetingSetActionItemRequest) (wire.MeetingActionItem, error) {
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
	item, create, err := d.claimMeetingAction(meetingID, itemID)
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
		issue = d.findOrCreateMeetingIssue(ctx, item, create)
	}
	d.finishMeetingFiling(ctx, item, issue)
	// A GitHub search may be empty while the new issue is still being indexed.
	// Retry the read twice. The durable filing state prevents another POST.
	const checks = 2
	if issue == nil && check < checks {
		d.scheduleMeetingActionCheck(item, time.Duration(check+1)*30*time.Second, check+1)
	}
}

func (d *Daemon) claimMeetingAction(meetingID, itemID wire.UUID) (wire.MeetingActionItem, bool, error) {
	var skip wire.MeetingActionItem
	if d.meetingActionActive[itemID] {
		return skip, false, nil
	}
	item, err := d.meetingAction(meetingID, itemID)
	if err != nil {
		return skip, false, err
	}
	switch item.State {
	case wire.MeetingActionItemStateProposed, wire.MeetingActionItemStateFiling, wire.MeetingActionItemStateCanceling:
	default:
		return skip, false, nil
	}
	if !d.meetingModeOn() {
		d.scheduleMeetingAction(item, time.Minute)
		return skip, false, nil
	}
	create := item.State == wire.MeetingActionItemStateProposed
	if create {
		if item.FileAfter == nil || item.FilingError != nil {
			return skip, false, nil
		}
		if wait := item.FileAfter.Time().Sub(nowFunc()); wait > 0 {
			d.scheduleMeetingAction(item, wait)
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
		// Save the intent before POST. A restart may search for this issue, but
		// must never repeat a POST that GitHub could already have accepted.
		item.FilingRepo = new(repo.path)
		item.State = wire.MeetingActionItemStateFiling
		item, err = d.saveMeetingFiling(item)
		if err != nil {
			return skip, false, err
		}
	}
	if d.meetingActionActive == nil {
		d.meetingActionActive = map[wire.UUID]bool{}
	}
	d.meetingActionActive[itemID] = true
	return item, create, nil
}

func (d *Daemon) findOrCreateMeetingIssue(ctx context.Context, item wire.MeetingActionItem, create bool) *wire.MeetingActionItemIssue {
	gh, err := d.forgeGitHub()
	repo := deref(item.FilingRepo)
	if err != nil || repo == "" {
		return nil
	}
	marker := "MeetingAction" + strings.ReplaceAll(string(item.ID), "-", "")
	if create {
		m, err := d.meetings().Meeting(item.MeetingID)
		if err != nil {
			return nil
		}
		body := fmt.Sprintf("%s\n\nSource meeting session (use read_session with this ID): %s\n\nAction reference: %s", item.Text, m.AgentID, marker)
		title := []rune(item.Text)
		n, url, err := gh.CreateIssue(ctx, repo, string(title[:min(len(title), forgeTitleMost)]), body, nil)
		if err == nil && n > 0 && url != "" {
			d.forgeWrote()
			return &wire.MeetingActionItemIssue{Forge: "github", Repo: repo, Number: int64(n), URL: wire.URL(url)}
		}
	}
	page, err := gh.Search(ctx, []string{repo}, githubmcp.SearchFilter{State: "all", Query: marker + " in:body"}, "", 5)
	if err != nil {
		return nil
	}
	for _, candidate := range page.Items {
		if candidate.PR || !strings.EqualFold(candidate.Repo, repo) || candidate.Number < 1 {
			continue
		}
		detail, err := gh.ItemPage(ctx, repo, candidate.Number, "")
		if err == nil && !detail.PR && strings.HasSuffix(detail.Body, "\n\nAction reference: "+marker) {
			return &wire.MeetingActionItemIssue{Forge: "github", Repo: repo, Number: int64(candidate.Number), URL: wire.URL(candidate.URL)}
		}
	}
	return nil
}

func (d *Daemon) finishMeetingFiling(ctx context.Context, started wire.MeetingActionItem, issue *wire.MeetingActionItemIssue) {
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
