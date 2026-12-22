package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/betterstackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/projectforgeevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/sentrymcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const projectPollInterval = time.Minute

type projectPollLease struct {
	request wire.ProjectEventLeaseRequest
	renewAt time.Time
}

func (d *Daemon) projectMCPPollClock(ctx context.Context) {
	connections := newMCPEventConns(nil)
	defer connections.endAll()
	leases := map[string]projectPollLease{}
	defer func() {
		for _, lease := range leases {
			d.releaseProjectPollLease(&lease)
		}
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(d.pollProjectConnectors(ctx, leases, connections))
		}
	}
}

func (d *Daemon) pollProjectConnectors(ctx context.Context, leases map[string]projectPollLease, connections *mcpEventConns) time.Duration {
	delay := projectPollInterval
	used, projects := map[string]bool{}, map[string]bool{}
	for _, folder := range d.folderPaths() {
		if ctx.Err() != nil || !d.controlHas(wire.CapEventsProject1) || !d.controlHas(wire.CapProjectsConnectors1) {
			break
		}
		project := projectOfFolder(folder)
		if project == "" || projects[project] {
			continue
		}
		entries, _ := d.projectMCPEntries(folder, d.secrets(), nil)
		entries = slices.DeleteFunc(entries, func(entry sessionEntry) bool {
			return entry.project.topic.Organisation() == ""
		})
		if len(entries) == 0 {
			continue
		}
		projects[project] = true
		scope := wire.ProjectDeliveryScope{OrganisationId: entries[0].project.topic.Organisation(), ProjectId: project}
		lease, polls, ok := d.projectPollPlan(ctx, project, folder, scope, leases)
		if !ok {
			continue
		}
		for i := range polls {
			poll := &polls[i]
			index := slices.IndexFunc(entries, func(entry sessionEntry) bool {
				return entry.name == poll.Connector && entry.project.revision == poll.Revision && entry.project.topic == poll.Source.TopicId
			})
			if index < 0 {
				continue
			}
			entry := &entries[index]
			server := eventServer{name: entry.name, scope: project, cwd: folder, beta: true,
				entry: entry.project.digest + ":" + serverDigest(entry.server), filled: entry.server}
			used[server.pool()] = true
			more, err := d.pollProjectConnector(ctx, connections, &server, &lease.request, poll, entry.project.space)
			if err != nil {
				continue
			}
			if more {
				delay = min(delay, 5*time.Second)
			}
		}
	}
	for project, lease := range leases {
		if !projects[project] {
			d.releaseProjectPollLease(&lease)
			delete(leases, project)
		}
	}
	connections.keepOnly(used)
	return delay
}

func (d *Daemon) projectPollPlan(ctx context.Context, project, folder string, scope wire.ProjectDeliveryScope, leases map[string]projectPollLease) (projectPollLease, []wire.ProjectEventPoll, bool) {
	lease := leases[project]
	if lease.request.Generation != nil && lease.request.FolderId != string(store.FolderURL(folder)) {
		d.releaseProjectPollLease(&lease)
		lease = projectPollLease{}
	}
	if lease.request.Generation == nil {
		lease.request.Scope, lease.request.FolderId = scope, string(store.FolderURL(folder))
		wanted, err := projectPollAsk[wire.ProjectEventPolls](ctx, d, wire.CallBusProjectPolls.Name, lease.request)
		if err != nil || len(wanted.Polls) == 0 {
			return projectPollLease{}, nil, false
		}
	}
	if lease.request.Generation == nil || !time.Now().Before(lease.renewAt) {
		lease.request.Scope, lease.request.FolderId = scope, string(store.FolderURL(folder))
		grant, err := projectPollAsk[wire.ProjectEventLeaseResult](ctx, d, wire.CallBusProjectLease.Name, lease.request)
		if err != nil || !grant.Granted || grant.Generation == nil {
			delete(leases, project)
			return projectPollLease{}, nil, false
		}
		lease.request.Generation = grant.Generation
		lease.renewAt = time.Now().Add(projectPollInterval)
		leases[project] = lease
	}
	polls, err := projectPollAsk[wire.ProjectEventPolls](ctx, d, wire.CallBusProjectPolls.Name, lease.request)
	if err != nil || len(polls.Polls) == 0 {
		d.releaseProjectPollLease(&lease)
		delete(leases, project)
		return projectPollLease{}, nil, false
	}
	return lease, polls.Polls, true
}

func projectPollAsk[R any](ctx context.Context, d *Daemon, method string, params any) (R, error) {
	var result R
	ask := d.askControl.Load()
	if ask == nil {
		return result, errors.New("the project event control link is unavailable")
	}
	work, cancel := context.WithTimeout(ctx, mcpEventTimeout)
	defer cancel()
	raw, err := (*ask)(work, method, params)
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	return result, err
}

func (d *Daemon) releaseProjectPollLease(lease *projectPollLease) {
	if lease.request.Generation == nil {
		return
	}
	lease.request.Release = new(true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = projectPollAsk[wire.ProjectEventLeaseResult](ctx, d, wire.CallBusProjectLease.Name, lease.request)
}

func (d *Daemon) pollProjectConnector(ctx context.Context, conns *mcpEventConns, server *eventServer, lease *wire.ProjectEventLeaseRequest, plan *wire.ProjectEventPoll, space string) (bool, error) {
	eventName, args, err := projectConnectorPollInput(plan, space)
	if err != nil {
		return false, err
	}
	return d.pollProjectConnectorEvent(ctx, conns, server, lease, plan, space, eventName, args)
}

func projectConnectorPollInput(plan *wire.ProjectEventPoll, space string) (string, map[string]json.RawMessage, error) {
	if provider, ok := projectforgeevents.ForConnection(plan.Source.ConnectionId); ok {
		event := deref(plan.Event)
		if !provider.ValidScope(space) || !slices.Contains(provider.EventNames(), event) {
			return "", nil, errors.New("the forge connector has no scoped repository event")
		}
		args := map[string]json.RawMessage{}
		if provider.Argument != "" {
			args[provider.Argument] = mustRaw(provider.PollValue(space))
		}
		return event, args, nil
	}
	eventName := emailmcp.EventName
	args := map[string]json.RawMessage{}
	switch {
	case strings.HasPrefix(plan.Source.ConnectionId, "project-googlechat:"):
		if space == "" {
			return "", nil, errors.New("the Google Chat connector has no project space")
		}
		eventName = googlechatmcp.MessageEvent
		args["space"] = mustRaw(space)
	case strings.HasPrefix(plan.Source.ConnectionId, "project-sentry:"):
		_, project, ok := sentrymcp.ParseProjectEndpoint(space)
		eventName = deref(plan.Event)
		if !ok || !slices.Contains(sentrymcp.EventNames(), eventName) {
			return "", nil, errors.New("the Sentry connector has no scoped project event")
		}
		args["project"] = mustRaw(project)
	case strings.HasPrefix(plan.Source.ConnectionId, "project-betterstack:"):
		_, monitor, ok := betterstackmcp.ParseProjectEndpoint(space)
		eventName = deref(plan.Event)
		if !ok || !slices.Contains(betterstackmcp.EventNames(), eventName) {
			return "", nil, errors.New("the Better Stack connector has no scoped monitor event")
		}
		args["monitor"] = mustRaw(monitor)
	}
	return eventName, args, nil
}

func (d *Daemon) pollProjectConnectorEvent(ctx context.Context, conns *mcpEventConns, server *eventServer,
	lease *wire.ProjectEventLeaseRequest, plan *wire.ProjectEventPoll, space, eventName string, args map[string]json.RawMessage) (bool, error) {
	var result mcpPollResult
	err := conns.with(server, func(conn *mcpEventConn) error {
		if conn.listedProjectEvent != eventName {
			defs, err := conn.listEvents(conns.timeout)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(defs, func(def mcpEventDef) bool { return def.Name == eventName && def.offersPoll() }) {
				return fmt.Errorf("the project connector did not offer %s polling", eventName)
			}
			conn.listedProjectEvent = eventName
		}
		var err error
		result, err = conn.poll(conns.timeout, eventName, args, plan.Cursor)
		return err
	})
	if err != nil {
		return false, err
	}
	if result.Cursor == nil || *result.Cursor == "" {
		return false, errors.New("the project connector returned no replay cursor")
	}
	events, err := projectPollReferences(result.Events, eventName, space, &plan.Source)
	if err != nil {
		return false, err
	}
	if len(events) == 0 && !result.Truncated && plan.Cursor != nil && *plan.Cursor == *result.Cursor {
		return result.HasMore, nil
	}
	batch := wire.ProjectEventBatch{Scope: lease.Scope, Source: plan.Source, FolderId: lease.FolderId, Generation: *lease.Generation,
		SubscriptionId: plan.SubscriptionId, Events: events, PreviousCursor: plan.Cursor, Cursor: result.Cursor}
	if result.Truncated {
		batch.Truncated = new(true)
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		return false, err
	}
	batch.BatchId = fmt.Sprintf("%x", sha256.Sum256(raw))
	if _, err := projectPollAsk[wire.ProjectEventCommitResult](ctx, d, wire.CallBusProjectCommit.Name, batch); err != nil {
		return false, err
	}
	if result.Truncated {
		log.Printf("project connector poll: %s could not replay all events after its committed cursor", plan.Connector)
	}
	return result.HasMore, nil
}

func projectPollReferences(occurrences []mcpPolled, eventName, space string, source *wire.ProjectEventSource) ([]wire.MCPOccurrence, error) {
	events := make([]wire.MCPOccurrence, 0, len(occurrences))
	checkReference := projectHealthOccurrenceCheck(eventName)
	if provider, ok := projectforgeevents.ForConnection(source.ConnectionId); ok {
		checkReference = provider.OccurrenceInScope
	}
	for i := range occurrences {
		occurrence := &occurrences[i]
		name := deref(occurrence.Name)
		chatAnswer := eventName == googlechatmcp.MessageEvent && name == googlechatmcp.AnswerEvent
		if (name != eventName && !chatAnswer) || occurrence.Timestamp == nil || occurrence.EventID == nil {
			return nil, errors.New("the project connector returned an invalid occurrence")
		}
		if checkReference != nil {
			event := wire.MCPOccurrence{Name: eventName, EventId: *occurrence.EventID, Timestamp: *occurrence.Timestamp}
			if json.Unmarshal(occurrence.Data, &event.Data) != nil || !checkReference(space, eventName, &event) {
				return nil, errors.New("the occurrence is outside the approved project scope")
			}
			events = append(events, event)
			continue
		}
		if eventName == googlechatmcp.MessageEvent {
			event := wire.MCPOccurrence{Name: name, EventId: *occurrence.EventID, Timestamp: *occurrence.Timestamp}
			if err := json.Unmarshal(occurrence.Data, &event.Data); err != nil {
				return nil, errors.New("the Google Chat connector returned an invalid message reference")
			}
			_, message := googlechatmcp.ProjectMessageSender(&event, space)
			_, answer := googlechatmcp.ProjectAnswer(&event, space)
			if !message && !answer {
				return nil, errors.New("the Google Chat occurrence is outside the project space")
			}
			events = append(events, event)
			continue
		}
		var data struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(occurrence.Data, &data) != nil || !emailmcp.EventMessageIDValid(data.ID) {
			return nil, errors.New("the project email connector returned an invalid occurrence")
		}
		events = append(events, wire.MCPOccurrence{Name: emailmcp.EventName, Timestamp: *occurrence.Timestamp,
			EventId: emailmcp.ProjectOccurrenceID(source.TopicId, data.ID), Data: map[string]wire.JSONValue{"id": mustRaw(data.ID)}})
	}
	return events, nil
}

func projectHealthOccurrenceCheck(event string) func(string, string, *wire.MCPOccurrence) bool {
	switch event {
	case sentrymcp.IssueNew, sentrymcp.IssueRegressed:
		return sentrymcp.ProjectOccurrenceInScope
	case betterstackmcp.IncidentStarted, betterstackmcp.IncidentResolved:
		return betterstackmcp.ProjectOccurrenceInScope
	default:
		return nil
	}
}
