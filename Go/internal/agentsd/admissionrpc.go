package agentsd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) registerAdmission() {
	On(d, wire.CallFoldersProjectAdmission, func(_ context.Context, _ *Client, r wire.FolderRequest) (wire.ProjectAdmissionSummary, error) {
		folder := store.FolderPath(r.Folder)
		if err := d.checkAdmissionFolder(folder); err != nil {
			return wire.ProjectAdmissionSummary{}, err
		}
		answer, err := d.admissionCall(d.admissionScope(folder), sessionadmission.Request{Operation: sessionadmission.Snapshot})
		if err != nil {
			return wire.ProjectAdmissionSummary{ReadAt: now()}, nil
		}
		return admissionSummary(answer), nil
	})
	On(d, wire.CallFoldersConfigureProjectAdmission, func(_ context.Context, _ *Client, r wire.ProjectAdmissionConfigure) (wire.ProjectAdmissionSummary, error) {
		folder := store.FolderPath(r.Folder)
		if err := d.checkAdmissionFolder(folder); err != nil {
			return wire.ProjectAdmissionSummary{}, err
		}
		var limits sessionadmission.Limits
		if r.Limits != nil {
			limits = sessionadmission.Limits{Working: int(r.Limits.Working), Total: int(r.Limits.Total), Pending: int(r.Limits.Pending)}
			if !limits.Valid() {
				return wire.ProjectAdmissionSummary{}, Invalid("Project session limits are out of range.")
			}
		}
		answer, err := d.configureAdmission(folder, limits)
		return admissionSummary(answer), err
	})
	On(d, wire.CallFoldersProjectPendingStarts, func(_ context.Context, _ *Client, r wire.ProjectPendingStartsRequest) (wire.ProjectPendingStarts, error) {
		return d.projectPendingStarts(r)
	})
	On(d, wire.CallFoldersCancelProjectPendingStart, func(_ context.Context, _ *Client, r wire.ProjectPendingStartCancel) (wire.Empty, error) {
		folder := store.FolderPath(r.Folder)
		if err := d.checkAdmissionFolder(folder); err != nil {
			return wire.Empty{}, err
		}
		return wire.Empty{}, d.cancelAdmissionStart(r.ID, folder)
	})
}

func (d *Daemon) checkAdmissionFolder(folder string) error {
	for _, entry := range d.Store.Folders() {
		if store.FolderPath(entry.Folder) == folder {
			return nil
		}
	}
	return noSuchFolder("The folder is not on this machine.")
}

func admissionSummary(a sessionadmission.Answer) wire.ProjectAdmissionSummary {
	return wire.ProjectAdmissionSummary{
		Preparing: a.Preparing, Active: a.Active, Available: true, ReadAt: now(),
		Working: int64(a.Working), Total: int64(a.Total),
		Limits: wire.ProjectAdmissionLimits{Working: int64(a.Limits.Working), Total: int64(a.Limits.Total), Pending: int64(a.Limits.Pending)},
	}
}

type pendingStartCursor struct {
	Scope string    `json:"scope"`
	At    time.Time `json:"at"`
	ID    wire.UUID `json:"id"`
}

func (d *Daemon) projectPendingStarts(r wire.ProjectPendingStartsRequest) (wire.ProjectPendingStarts, error) {
	folder := store.FolderPath(r.Folder)
	if err := d.checkAdmissionFolder(folder); err != nil {
		return wire.ProjectPendingStarts{}, err
	}
	scope := d.admissionScope(folder)
	var cursor pendingStartCursor
	if r.After != nil {
		if len(*r.After) > 512 {
			return wire.ProjectPendingStarts{}, Invalid("The pending start cursor is not valid.")
		}
		b, err := base64.RawURLEncoding.DecodeString(*r.After)
		if err != nil || json.Unmarshal(b, &cursor) != nil || cursor.Scope != scope.key {
			return wire.ProjectPendingStarts{}, Invalid("The pending start cursor is not valid for this project.")
		}
	}
	answer, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Snapshot})
	if err != nil {
		return wire.ProjectPendingStarts{}, err
	}
	local := make(map[wire.UUID]pendingAdmissionStart)
	for _, start := range d.admissionPendingStarts() {
		local[start.ID] = start
	}
	starts := make([]wire.ProjectPendingStart, 0, len(answer.Starts))
	for key, start := range answer.Starts {
		id := wire.UUID(key)
		if start.At.Before(cursor.At) || start.At.Equal(cursor.At) && id <= cursor.ID {
			continue
		}
		row := wire.ProjectPendingStart{ID: id, Machine: start.Host, At: wire.DateOf(start.At), Wait: start.Wait}
		if payload, exists := local[id]; exists {
			row.Title = new(titleFrom(payload.Request.Prompt))
			if d.capacityHold() != "" {
				row.Wait = "waiting for machine capacity"
			}
		}
		starts = append(starts, row)
	}
	slices.SortFunc(starts, func(a, b wire.ProjectPendingStart) int {
		if diff := a.At.Time().Compare(b.At.Time()); diff != 0 {
			return diff
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	limit := int64(50)
	if r.Limit != nil {
		limit = max(1, min(*r.Limit, 100))
	}
	page := wire.ProjectPendingStarts{Starts: starts}
	if int64(len(starts)) > limit {
		last := starts[limit-1]
		b, _ := json.Marshal(pendingStartCursor{Scope: scope.key, At: answer.Starts[string(last.ID)].At, ID: last.ID})
		page.After = new(base64.RawURLEncoding.EncodeToString(b))
		page.Starts = starts[:limit]
	}
	return page, nil
}

func (d *Daemon) cancelAdmissionStart(id wire.UUID, folder string) error {
	d.admission.mu.Lock()
	start := d.findAdmissionStart(id)
	if start == nil {
		d.admission.mu.Unlock()
		return noSuchAgent()
	}
	startFolder := store.FolderPath(start.Request.Cwd)
	scope := d.admissionScope(startFolder)
	if folder != "" && d.admissionScope(folder).key != scope.key {
		d.admission.mu.Unlock()
		return noSuchAgent()
	}
	if a := d.Store.Agent(id); a != nil && !legacyPendingStart(a) {
		d.admission.mu.Unlock()
		return &Error{Code: wire.FailureNotAllowed, Message: "The session has already started."}
	}
	if _, err := d.admissionCall(scope, sessionadmission.Request{Operation: sessionadmission.Cancel,
		Reservation: sessionadmission.Reserve{Session: string(id), Token: string(id)},
	}); sessionadmission.LinkLost(err) || errors.Is(err, sessionadmission.ErrUnavailable) {
		// No answer from the control plane: the start is cancelled here at once, and the
		// ledger is told when the link is back (#8344), so Stop and Archive never stick.
		if err := d.keepAdmissionCancel(id); err != nil {
			d.admission.mu.Unlock()
			return err
		}
	} else if err != nil {
		d.admission.mu.Unlock()
		return err
	} else if err := os.Remove(d.admissionStartPath(id)); err != nil {
		d.admission.mu.Unlock()
		return err
	}
	d.admission.mu.Unlock()
	Broadcast(d, wire.NotifyAgentRemoved, wire.AgentRemovedNotification{AgentID: id})
	// A wait on the start ends with it: the session will never run (#8080).
	// Close synchronously so a wait recorded just before cancel is never missed under load (#8791).
	d.closeWaits(start.ID, wire.WaitEndingHow{Gone: &struct{}{}})
	return nil
}
