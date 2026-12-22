package agentsd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/emailmcp"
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
			d.releaseProjectPollLease(lease)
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
		lease := leases[project]
		if lease.request.Generation != nil && lease.request.FolderId != string(store.FolderURL(folder)) {
			d.releaseProjectPollLease(lease)
			lease = projectPollLease{}
		}
		if lease.request.Generation == nil {
			lease.request.Scope, lease.request.FolderId = scope, string(store.FolderURL(folder))
			wanted, err := projectPollAsk[wire.ProjectEventPolls](ctx, d, wire.CallBusProjectPolls.Name, lease.request)
			if err != nil || len(wanted.Polls) == 0 {
				continue
			}
		}
		if lease.request.Generation == nil || !time.Now().Before(lease.renewAt) {
			lease.request.Scope, lease.request.FolderId = scope, string(store.FolderURL(folder))
			grant, err := projectPollAsk[wire.ProjectEventLeaseResult](ctx, d, wire.CallBusProjectLease.Name, lease.request)
			if err != nil || !grant.Granted || grant.Generation == nil {
				delete(leases, project)
				continue
			}
			lease.request.Generation = grant.Generation
			lease.renewAt = time.Now().Add(projectPollInterval)
			leases[project] = lease
		}
		polls, err := projectPollAsk[wire.ProjectEventPolls](ctx, d, wire.CallBusProjectPolls.Name, lease.request)
		if err != nil {
			d.releaseProjectPollLease(lease)
			delete(leases, project)
			continue
		}
		if len(polls.Polls) == 0 {
			d.releaseProjectPollLease(lease)
			delete(leases, project)
			continue
		}
		for i := range polls.Polls {
			poll := &polls.Polls[i]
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
			more, err := d.pollProjectEmail(ctx, connections, &server, lease.request, poll)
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
			d.releaseProjectPollLease(lease)
			delete(leases, project)
		}
	}
	connections.keepOnly(used)
	return delay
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

func (d *Daemon) releaseProjectPollLease(lease projectPollLease) {
	if lease.request.Generation == nil {
		return
	}
	lease.request.Release = new(true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = projectPollAsk[wire.ProjectEventLeaseResult](ctx, d, wire.CallBusProjectLease.Name, lease.request)
}

func (d *Daemon) pollProjectEmail(ctx context.Context, conns *mcpEventConns, server *eventServer, lease wire.ProjectEventLeaseRequest, plan *wire.ProjectEventPoll) (bool, error) {
	var result mcpPollResult
	err := conns.with(server, func(conn *mcpEventConn) error {
		if !conn.listedEmail {
			defs, err := conn.listEvents(conns.timeout)
			if err != nil {
				return err
			}
			conn.listedEmail = slices.ContainsFunc(defs, func(def mcpEventDef) bool {
				return def.Name == emailmcp.EventName && def.offersPoll()
			})
			if !conn.listedEmail {
				return errors.New("the project email connector did not offer email.received polling")
			}
		}
		var err error
		result, err = conn.poll(conns.timeout, emailmcp.EventName, map[string]json.RawMessage{}, plan.Cursor)
		return err
	})
	if err != nil {
		return false, err
	}
	if result.Cursor == nil || *result.Cursor == "" {
		return false, errors.New("the project email connector returned no replay cursor")
	}
	events := make([]wire.MCPOccurrence, 0, len(result.Events))
	for _, occurrence := range result.Events {
		var data struct {
			ID string `json:"id"`
		}
		if deref(occurrence.Name) != emailmcp.EventName || occurrence.Timestamp == nil ||
			json.Unmarshal(occurrence.Data, &data) != nil || !emailmcp.EventMessageIDValid(data.ID) {
			return false, errors.New("the project email connector returned an invalid occurrence")
		}
		events = append(events, wire.MCPOccurrence{Name: emailmcp.EventName, Timestamp: *occurrence.Timestamp,
			EventId: emailmcp.ProjectOccurrenceID(plan.Source.TopicId, data.ID), Data: map[string]wire.JSONValue{"id": mustRaw(data.ID)}})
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
		log.Printf("project email poll: the connector could not replay all messages after its committed cursor")
	}
	return result.HasMore, nil
}
