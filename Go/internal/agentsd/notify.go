package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/noticebucket"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// notify is the person told something happened (#2805): a notice, which goes the way a
// need does (spec 021: silent where the chat is in front of them,
// the Mac when they are at it, else the control plane's device), but asks nothing and is
// no Needs you row. The person's attention is one bucket for every agent and every machine
// of theirs (#2859): a short burst, then one notice back each cool-down, and nothing
// queued. With a control plane, the bucket is the control plane's (notices/take); without
// one, or when it cannot be asked, this host keeps its own.

const (
	// noticeLife is how long a notice stays posted when nobody opens its chat.
	noticeLife = 24 * time.Hour
	// noticePatience is how long notify waits for the control plane's bucket before it
	// takes from this host's.
	noticePatience = 5 * time.Second
)

// postedNotice is a notice still posted: withdrawn when its chat is opened, the session
// goes, or a day passes. Its id is its transcript entry's, so the banner names the line a
// tap goes to (#2860); to is where its line last said it went. A budget's notice (#5523)
// has no chat: budget is its title. A machine's notice
// (#3682) has no chat: mount is its volume, and it is withdrawn when the volume climbs
// back.
type postedNotice struct {
	id      string
	agentID wire.UUID
	h3      string
	raised  wire.Date
	to      wire.NoticeDevice
	mount   string
	// budget is a budget notice's title (#5523): it has no chat either.
	budget string
}

// noticeLimits are the person's burst and cool-down, from your settings (noticeLimits,
// #10659), or the defaults.
func (d *Daemon) noticeLimits() (int, time.Duration) {
	var burst int64
	var cooldown float64
	if n := d.yourSettings().NoticeLimits; n != nil {
		if n.Burst != nil {
			burst = *n.Burst
		}
		if n.WaitMinutes != nil {
			cooldown = float64(*n.WaitMinutes)
		}
	}
	return noticebucket.Limits(burst, cooldown)
}

// noticeLimitsWire is the limits as the control plane takes them.
func noticeLimitsWire(burst int, cooldown time.Duration) wire.NoticeLimits {
	return wire.NoticeLimits{Burst: int64(burst), CooldownMinutes: cooldown.Minutes()}
}

// takeNotice takes one notice from this host's bucket. Called with attentionMu held.
func (d *Daemon) takeNotice(at time.Time, burst int, cooldown time.Duration) (left int, next time.Time, ok bool) {
	return d.noticeBucket.Take(at, burst, cooldown)
}

// takeNoticeOnControl takes one notice from the person's bucket on the control plane.
// asked is false when this host has no control plane or it could not be asked: then this
// host's own bucket decides.
func (d *Daemon) takeNoticeOnControl(burst int, cooldown time.Duration) (taken wire.NoticeTaken, asked bool) {
	ask := d.askControl.Load()
	if ask == nil {
		return taken, false
	}
	ctx, cancel := context.WithTimeout(d.ctx, noticePatience)
	defer cancel()
	out, err := (*ask)(ctx, wire.CallNoticesTake.Name, noticeLimitsWire(burst, cooldown))
	if err != nil || json.Unmarshal(out, &taken) != nil {
		log.Printf("notices/take: this host's own bucket decides: %v", err)
		return wire.NoticeTaken{}, false
	}
	return taken, true
}

// noticeNeedsLocked is every notice still posted, as needs; a notice whose chat is in
// front of the person, whose session went, or that is a day old is dropped. Called with
// attentionMu held, from needs().
func (d *Daemon) noticeNeedsLocked(at time.Time) []wire.Need {
	var out []wire.Need
	kept := d.notices[:0]
	for _, n := range d.notices {
		if n.budget != "" {
			if at.Sub(n.raised.Time()) >= noticeLife {
				continue
			}
			kept = append(kept, n)
			id := n.id
			out = append(out, wire.Need{ID: wire.NeedID{Notice: &id}, Folder: fileURL(d.Store.Loc.Root, true),
				Kind: wire.NeedKindNotice, RaisedAt: n.raised,
				Headline: truncating(wire.Headline{H1: macName(), H2: n.budget, H3: n.h3})})
			continue
		}
		if n.mount != "" {
			kept = append(kept, n)
			id := n.id
			out = append(out, wire.Need{ID: wire.NeedID{Notice: &id}, Folder: fileURL(d.Store.Loc.Root, true),
				Kind: wire.NeedKindNotice, RaisedAt: n.raised,
				Headline: truncating(wire.Headline{H1: macName(), H2: diskNoticeTitle, H3: n.h3})})
			continue
		}
		a := d.Store.Agent(n.agentID)
		watched := false
		for _, p := range d.presences {
			watched = watched || (p.active && p.watching != nil && *p.watching == n.agentID)
		}
		if a == nil || a.State == wire.AgentStateArchived || watched || at.Sub(n.raised.Time()) >= noticeLife {
			continue
		}
		kept = append(kept, n)
		id, agentID := n.id, n.agentID
		folder := folderPath(a)
		title := ""
		if a.Title != nil {
			title = *a.Title
		}
		out = append(out, wire.Need{ID: wire.NeedID{Notice: &id}, AgentID: &agentID, Folder: fileURL(folder, true),
			Kind: wire.NeedKindNotice, RaisedAt: n.raised,
			Headline: truncating(wire.Headline{H1: filepath.Base(folder), H2: title, H3: n.h3})})
	}
	d.notices = kept
	return out
}

// noticeTime is a time as the agent is told it: the host's clock, to the minute.
func noticeTime(t time.Time) string { return t.Local().Format("15:04") }

// notify is the notify tool.
func (d *Daemon) notify(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	title := strings.TrimSpace(argString(args, "title"))
	body := strings.TrimSpace(argString(args, "body"))
	if title == "" {
		return "", Invalid("Nothing was sent: send a `title` that says what happened.")
	}
	if d.Store.Agent(id) == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nothing was sent."}
	}
	notice := wire.SentNotice{Title: title}
	if body != "" {
		notice.Body = &body
	}
	burst, cooldown := d.noticeLimits()
	at := nowFunc()
	entryID := store.NewUUID()
	var reply string
	switch {
	case d.watched(id):
		notice.Outcome = wire.NoticeOutcomeShownHere
		reply = "Not sent as a notification: the person is looking at this conversation, so it is shown here."
	default:
		taken, asked := d.takeNoticeOnControl(burst, cooldown)
		d.attentionMu.Lock()
		left, next, ok := taken.Left, taken.NextAt.Time(), taken.Sent
		if !asked {
			var l int
			l, next, ok = d.takeNotice(at, burst, cooldown)
			left = int64(l)
		}
		if ok {
			h3 := title
			if body != "" {
				h3 += " — " + body
			}
			d.notices = append(d.notices, postedNotice{id: string(entryID), agentID: id, h3: h3, raised: wire.DateOf(at)})
		}
		d.attentionMu.Unlock()
		if !ok {
			nextAt := wire.DateOf(next)
			notice.Outcome, notice.NextAt = wire.NoticeOutcomeCoolingDown, &nextAt
			wait := max(int(math.Ceil(next.Sub(at).Seconds())), 0)
			reply = fmt.Sprintf("In the cool-down: the next notice can go at %s (in %d seconds). Nothing was sent or queued.",
				noticeTime(next), wait)
			break
		}
		notice.Outcome = wire.NoticeOutcomeSent
		reply = fmt.Sprintf("Sent. %d more can go now; the next comes back at %s.", left, noticeTime(next))
	}
	d.recordEntry(id, entryID, &wire.TranscriptEntryKind{Notified: &wire.TranscriptEntryKindNotified{Value: notice}}, nil)
	// Something new for the person, as a reply is (#70): unread until they look.
	if notice.Outcome != wire.NoticeOutcomeShownHere {
		d.change(id, func(a *wire.Agent) {
			yes := true
			a.IsUnread = &yes
		})
	}
	if notice.Outcome == wire.NoticeOutcomeSent {
		d.reconsider()
	}
	return reply, nil
}

// noticeWentTo records where a posted notice went (#2860), after its line, once each time
// it goes somewhere new: the computer, when reconsider sends it to the window, or a device,
// when the control plane says so (notices/delivered). A notice no longer posted is not
// recorded: its chat was opened, so the line is in front of the person already. Nor is a
// pause or push notice (#4079): no notify line in the chat says it.
func (d *Daemon) noticeWentTo(id string, to wire.NoticeDevice) {
	if strings.HasPrefix(id, pauseNoticePrefix) || strings.HasPrefix(id, pushNoticePrefix) || strings.HasPrefix(id, budgetNoticePrefix) {
		return
	}
	d.attentionMu.Lock()
	var agentID wire.UUID
	found := false
	for i := range d.notices {
		if d.notices[i].id == id && d.notices[i].to != to && d.notices[i].mount == "" {
			d.notices[i].to, agentID, found = to, d.notices[i].agentID, true
		}
	}
	d.attentionMu.Unlock()
	if !found {
		return
	}
	delivery := wire.NoticeDelivery{Notice: wire.UUID(id), To: to}
	d.record(agentID, wire.TranscriptEntryKind{NoticeDelivered: &wire.TranscriptEntryKindNoticeDelivered{Value: delivery}})
}

// toldNoticeDelivered is notices/delivered: the control plane sent one of this host's
// notices to a device of the person's.
func (d *Daemon) toldNoticeDelivered(params json.RawMessage) {
	var told wire.NoticeDelivered
	if err := json.Unmarshal(params, &told); err != nil || told.Need.Notice == nil {
		log.Printf("notices/delivered: %v", err)
		return
	}
	d.noticeWentTo(*told.Need.Notice, told.To)
}
