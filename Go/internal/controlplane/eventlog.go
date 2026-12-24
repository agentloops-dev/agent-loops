package controlplane

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	// eventLogPage and eventLogPageMost are events/log's page, as the wire says.
	eventLogPage     = 100
	eventLogPageMost = 500
	// eventLogReadMost bounds the project events one events/log call reads from a
	// partition; a narrow filter that finds too few says next, and the client reads on.
	eventLogReadMost = 256
)

// eventLogCursor is events/log's "next": where each log reads on from. Parts holds, for each
// partition of the project event log, the first offset not to read (an offset below it is
// older); math.MaxInt64 reads from the newest and 0 has nothing older. Bus is the old bus
// log's file name to read below, and BusDone says the old log has nothing older.
type eventLogCursor struct {
	Parts   [projectEventPartitions]int64 `json:"p"`
	Bus     string                        `json:"b,omitempty"`
	BusDone bool                          `json:"d,omitempty"`
}

func newEventLogCursor() eventLogCursor {
	var c eventLogCursor
	for i := range c.Parts {
		c.Parts[i] = math.MaxInt64
	}
	return c
}

func (c *eventLogCursor) encode() string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeEventLogCursor(text string) (eventLogCursor, bool) {
	if text == "" {
		return newEventLogCursor(), true
	}
	var c eventLogCursor
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(raw) > 1<<10 || json.Unmarshal(raw, &c) != nil {
		return c, false
	}
	return c, true
}

// eventLogEntry is an event read, with what orders it.
type eventLogEntry struct {
	entry wire.EventLogEntry
	at    time.Time
	// partition and offset say where a project event was read; partition is -1 for the old bus log.
	partition int
	offset    int64
	bus       string
}

// eventLogMethod is events/log (#10379): a page of the events the caller may see, newest
// first. It reads the project event log, for the projects the caller owns (an admin: every
// project), and the old bus log's envelopes that the 90-day sweep has not aged out yet, each
// marked `older`.
func (m *Methods) eventLogMethod(ctx context.Context, params json.RawMessage, from Caller) (any, error) {
	q, err := require[wire.EventLogQuery](params, "EventLogQuery")
	if err != nil {
		return nil, err
	}
	person := m.callerPerson(from)
	return m.s.eventLog(ctx, person, m.s.isAdmin(person), q)
}

func (s *Service) eventLog(ctx context.Context, person string, admin bool, q wire.EventLogQuery) (wire.EventLogPage, error) {
	limit := eventLogPage
	if q.Limit != nil {
		limit = max(1, min(int(*q.Limit), eventLogPageMost))
	}
	cursor, ok := decodeEventLogCursor(deref(q.Before))
	if !ok {
		return wire.EventLogPage{}, fail(invalidParams, "That place in the event log is not one this control plane gave.")
	}
	match := wire.BusSubscription{ID: "events/log", Provider: q.Provider, Type: q.Type}
	if q.Topic != nil && *q.Topic != "" {
		match.Topics = []string{strings.ToLower(*q.Topic)}
	}
	unavailable := func(err error) (wire.EventLogPage, error) {
		return wire.EventLogPage{}, fail(storeUnavailable, "The event log could not be read: %v", err)
	}
	// Each log gives its newest events below the cursor, and the place it has read down to.
	read, scanned, err := s.readProjectEventLog(ctx, person, admin, &cursor, limit, match)
	if err != nil {
		return unavailable(err)
	}
	busScanned, busDone := cursor.Bus, cursor.BusDone
	if !cursor.BusDone {
		var found []eventLogEntry
		found, busScanned, busDone, err = s.readOldBusLog(ctx, person, cursor.Bus, limit, match)
		if err != nil {
			return unavailable(err)
		}
		read = append(read, found...)
	}
	// Newest first; the same time puts the larger offset first.
	slices.SortStableFunc(read, func(a, b eventLogEntry) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return cmp.Compare(b.offset, a.offset)
	})
	taken, left := read[:min(limit, len(read))], read[min(limit, len(read)):]
	// A log with events left over reads on below the lowest it gave, and again from the
	// cursor when it gave none. A log with none left over has been read to the place it
	// scanned down to: the events between were not the filter's.
	next := cursor
	next.Parts, next.Bus, next.BusDone = scanned, busScanned, busDone
	var leftPart [projectEventPartitions]bool
	leftBus := false
	for i := range left {
		if left[i].partition >= 0 {
			leftPart[left[i].partition] = true
			next.Parts[left[i].partition] = cursor.Parts[left[i].partition]
		} else {
			leftBus = true
			next.Bus, next.BusDone = cursor.Bus, cursor.BusDone
		}
	}
	lowBus := ""
	for i := range taken {
		t := &taken[i]
		switch {
		case t.partition >= 0 && leftPart[t.partition]:
			next.Parts[t.partition] = min(next.Parts[t.partition], t.offset)
		case t.partition < 0 && leftBus:
			if lowBus == "" || t.bus < lowBus {
				lowBus = t.bus
			}
			next.Bus = lowBus
		}
	}
	out := wire.EventLogPage{Events: make([]wire.EventLogEntry, 0, len(taken))}
	for i := range taken {
		out.Events = append(out.Events, taken[i].entry)
	}
	out.HasMore = !next.BusDone || slices.ContainsFunc(next.Parts[:], func(bound int64) bool { return bound != 0 })
	if out.HasMore {
		page := next.encode()
		out.Next = &page
	}
	return out, nil
}

// readProjectEventLog reads, from each partition, the newest events below the cursor that
// the caller may see and that pass the filter, at most limit from each. It answers the
// events, and for each partition the bound it has read down to: 0 for the partition's start.
func (s *Service) readProjectEventLog(ctx context.Context, person string, admin bool, cursor *eventLogCursor, limit int, match wire.BusSubscription) ([]eventLogEntry, [projectEventPartitions]int64, error) {
	var scanned [projectEventPartitions]int64
	if !s.cfg.ProjectEvents {
		return nil, scanned, nil
	}
	visible := map[string]bool{}
	projects := s.records.Projects()
	for i := range projects {
		if p := &projects[i]; !p.IsRemoved() && (admin || p.Owner == person) {
			visible[p.ID] = true
		}
	}
	if len(visible) == 0 {
		return nil, scanned, nil
	}
	var out []eventLogEntry
	for partition := range projectEventPartitions {
		bound := cursor.Parts[partition]
		if bound == 0 {
			continue
		}
		found, read, err := s.readEventPartition(ctx, partition, bound, limit, visible, match)
		if err != nil {
			return nil, scanned, err
		}
		scanned[partition] = read
		out = append(out, found...)
	}
	return out, scanned, nil
}

// readEventPartition reads a partition's newest events below bound, and answers the bound it
// has read down to: 0 when it read to the start.
func (s *Service) readEventPartition(ctx context.Context, partition int, bound int64, limit int, visible map[string]bool, match wire.BusSubscription) ([]eventLogEntry, int64, error) {
	keys, err := s.cfg.Store.List(ctx, projectEventLogDir(partition))
	if err != nil {
		return nil, bound, err
	}
	var out []eventLogEntry
	reads := 0
	for i := len(keys) - 1; i >= 0; i-- {
		offset, err := projectEventOffset(keys[i].Key)
		if err != nil || offset >= bound {
			continue
		}
		if len(out) >= limit || reads >= eventLogReadMost {
			return out, offset + 1, nil
		}
		reads++
		object, err := s.cfg.Store.Get(ctx, keys[i].Key)
		if err != nil {
			return nil, bound, err
		}
		if object == nil {
			continue
		}
		record, err := decodeProjectEvent(object.Data)
		if err != nil || !visible[record.Routing.Project] {
			continue
		}
		envelope, at, ok := projectEventEnvelope(&record)
		if ok && busMatches(match, &envelope) {
			out = append(out, eventLogEntry{entry: wire.EventLogEntry{Event: envelope}, at: at, partition: partition, offset: offset})
		}
	}
	return out, 0, nil
}

// projectEventSubject is the ref of what a project event happened to (#10387), read from the
// occurrence's data: the event name's first word is the type (pr.opened: pr), the data's
// repositoryId the topic and its number the id, such as github:pr:123#4702. None when the
// data has no such pair, or the ref is not valid.
func projectEventSubject(provider string, occurrence *wire.MCPOccurrence) *wire.Ref {
	kind, _, _ := strings.Cut(occurrence.Name, ".")
	repository, number := dataWord(occurrence.Data["repositoryId"]), dataWord(occurrence.Data["number"])
	if repository == "" || number == "" {
		return nil
	}
	ref := wire.Ref{Provider: strings.ToLower(provider), Type: strings.ToLower(kind), Topic: repository, ID: number}
	if ref.Check() != nil {
		return nil
	}
	return &ref
}

// dataWord is a JSON number or string as text, and "" for any other value.
func dataWord(raw json.RawMessage) string {
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// projectEventEnvelope is a project event as the Events page's row: no data, the project as
// its topic, the connection's provider, and the subject the data names.
func projectEventEnvelope(record *projectEventRecord) (wire.BusEvent, time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, record.Occurrence.Timestamp)
	if err != nil {
		return wire.BusEvent{}, at, false
	}
	provider, _, _ := strings.Cut(record.Routing.Connection, ":")
	topic := strings.ToLower(record.Routing.Project)
	return wire.BusEvent{
		Specversion: "1.0", ID: record.Occurrence.EventId, Type: record.Occurrence.Name, Provider: provider,
		Topic: topic, Source: provider + ":" + topic, Subject: projectEventSubject(provider, &record.Occurrence), Time: at.UTC().Format(time.RFC3339Nano), Producer: "agents:control",
	}, at, true
}

// readOldBusLog reads the old bus log's envelopes below before, newest first, at most limit
// of those that pass the filter, each marked older. It answers the file name it has read
// down to, and whether it has read the whole log.
func (s *Service) readOldBusLog(ctx context.Context, person, before string, limit int, match wire.BusSubscription) ([]eventLogEntry, string, bool, error) {
	log, err := newBusLogReader(ctx, s.cfg.Store, busOf(person), before)
	if err != nil {
		return nil, before, false, err
	}
	var out []eventLogEntry
	scanned := before
	for read := 0; len(out) < limit && read < busLogReadMost; read++ {
		key, ok, err := log.older(ctx)
		if err != nil {
			return nil, before, false, err
		}
		if !ok {
			return out, scanned, true, nil
		}
		scanned = busLogName(key)
		obj, err := s.cfg.Store.Get(ctx, key)
		if err != nil {
			return nil, before, false, err
		}
		var e wire.BusEvent
		if obj == nil || json.Unmarshal(obj.Data, &e) != nil || !busMatches(match, &e) {
			continue
		}
		e.Sealed = nil
		at, err := time.Parse(time.RFC3339Nano, e.Time)
		if err != nil {
			continue
		}
		yes := true
		out = append(out, eventLogEntry{entry: wire.EventLogEntry{Event: e, Older: &yes}, at: at, partition: -1, bus: scanned})
	}
	more, err := log.more(ctx)
	return out, scanned, !more, err
}
