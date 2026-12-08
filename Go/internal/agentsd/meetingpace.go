package agentsd

import (
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Automatic meeting action filing paces its GitHub calls (#8538). GitHub's secondary limits
// allow about 80 content writes a minute and 500 an hour, and 30 searches a minute
// (docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api). Filing keeps
// below them, so a meeting with 100 actions does not make GitHub refuse the app's other
// writes. A refusal GitHub sends closes the lane until its reset.
const (
	meetingWriteGap     = time.Second // at most 60 POSTs a minute
	meetingWritesInHour = 400
	meetingReadGap      = 3 * time.Second // at most 20 searches a minute
)

// meetingPaceLane gives each action item a time for its next call to one GitHub resource.
// Times are in order, gap apart, and at most perHour of them are in any hour. The plan is
// in memory: after a restart, each item gets a new time.
type meetingPaceLane struct {
	gap     time.Duration
	perHour int // 0 is no hourly limit
	// times are the times given in the last hour, sent or planned, oldest first.
	times   []time.Time
	planned map[wire.UUID]time.Time
	// until is when GitHub said the resource opens again.
	until time.Time
}

// slot is when item may make its call: now, which takes the time, or a later time to try
// again. An item keeps its time until it uses it, unless GitHub closed the lane over it.
func (l *meetingPaceLane) slot(item wire.UUID, now time.Time) time.Time {
	l.prune(now)
	if at, ok := l.planned[item]; ok {
		if at.Before(l.until) {
			l.drop(item, at)
		} else if now.Before(at) {
			return at
		} else {
			delete(l.planned, item)
			return now
		}
	}
	at := maxMeetingActionTime(now, l.until)
	if n := len(l.times); n > 0 {
		at = maxMeetingActionTime(at, l.times[n-1].Add(l.gap))
		if l.perHour > 0 && n >= l.perHour {
			at = maxMeetingActionTime(at, l.times[n-l.perHour].Add(time.Hour))
		}
	}
	l.times = append(l.times, at)
	if at.After(now) {
		if l.planned == nil {
			l.planned = map[wire.UUID]time.Time{}
		}
		l.planned[item] = at
	}
	return at
}

// close keeps every call off the lane until until.
func (l *meetingPaceLane) close(until time.Time) {
	if until.After(l.until) {
		l.until = until
	}
}

func (l *meetingPaceLane) drop(item wire.UUID, at time.Time) {
	delete(l.planned, item)
	if i := slices.IndexFunc(l.times, at.Equal); i >= 0 {
		l.times = slices.Delete(l.times, i, i+1)
	}
}

// prune forgets the times more than an hour old, and the plans of items that did not use
// them (withdrawn, or gone with their meeting).
func (l *meetingPaceLane) prune(now time.Time) {
	old := now.Add(-time.Hour)
	i := 0
	for i < len(l.times) && l.times[i].Before(old) {
		i++
	}
	l.times = slices.Delete(l.times, 0, i)
	for item, at := range l.planned {
		if at.Before(old) {
			delete(l.planned, item)
		}
	}
}

// meetingPace is the pace of automatic filing's writes (issue POSTs) and of its reads that
// look for an issue a POST may have made. meetingActionMu guards it.
type meetingPace struct {
	writes, reads meetingPaceLane
}

func (d *Daemon) meetingPaced() *meetingPace {
	if d.meetingActionPace == nil {
		d.meetingActionPace = &meetingPace{
			writes: meetingPaceLane{gap: meetingWriteGap, perHour: meetingWritesInHour},
			reads:  meetingPaceLane{gap: meetingReadGap},
		}
	}
	return d.meetingActionPace
}
