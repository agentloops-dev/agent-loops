package agentsd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Use the real GitHub client against a scratch HTTP server. No forge credentials
// or requests leave the test.
func TestMeetingActionTimerAndWithdrawal(t *testing.T) {
	fakeRuntimes(t)
	d, c, _, _ := forgeDaemon(t)
	var created, closed atomic.Int32
	postStarted := make(chan struct{})
	postDone := make(chan struct{})
	finishPost := sync.OnceFunc(func() { close(postDone) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/example/meeting/issues":
			var issue map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&issue); err != nil {
				t.Error(err)
			}
			body := string(issue["body"])
			if !strings.Contains(body, "Source meeting session") || !strings.Contains(body, "Action reference:") ||
				strings.Contains(body, "Private quote") || issue["assignees"] != nil || issue["due_date"] != nil {
				t.Errorf("unexpected issue fields: %v", issue)
			}
			number := created.Add(1)
			if number == 2 {
				close(postStarted)
				<-postDone
			}
			fmt.Fprintf(w, `{"number":%d,"html_url":"https://github.com/example/meeting/issues/%d"}`, number, number)
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/example/meeting/issues/"):
			var issue struct{ State string }
			if err := json.NewDecoder(r.Body).Decode(&issue); err != nil || issue.State != "closed" {
				t.Errorf("close request: %+v, %v", issue, err)
			}
			closed.Add(1)
			fmt.Fprint(w, "{}")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer finishPost()
	d.newForgeGitHub = func(token string) forgeGitHub {
		client := githubmcp.NewRealGitHub(server.URL+"/", func() string { return token }, nil)
		client.Client = server.Client()
		return client
	}

	folder := gitFolder(t, "https://github.com/example/meeting")
	c.call(t, 1, "preferences/set", map[string]any{meetingFlag: true})
	var started wire.MeetingStarted
	mustUnmarshal(t, c.call(t, 2, "meetings/start", map[string]any{
		"folder": "file://" + folder, "sources": []string{"mic"}, "runtimeID": "claude",
	}), &started)
	meeting := started.Meeting
	c.call(t, 3, "meetings/append", map[string]any{"meetingID": meeting.ID, "segments": []map[string]any{
		{"seq": 1, "source": "mic", "audioStart": 0, "audioEnd": 2, "text": "Private quote"},
	}})
	args := meetingNotesArgs{Items: []meetingNewAction{
		{Text: "Write the guide", Quote: "Private quote", SegmentSeqs: []int64{1}},
		{Text: "Check the examples", Quote: "Private quote", SegmentSeqs: []int64{1}},
		{Text: "Update the figures", Quote: "Private quote", SegmentSeqs: []int64{1}},
	}}
	for range 2 {
		_, err := d.meetingNotesAdd(&meeting, &args)
		must(t, err)
	}
	items, err := d.meetings().ActionItems(meeting.ID)
	must(t, err)
	if len(items) != 3 {
		t.Fatalf("repeated add made %d items", len(items))
	}
	for _, item := range items {
		if item.FileAfter == nil || item.FileAfter.Time().Sub(item.UpdatedAt.Time()).Round(time.Second) != 90*time.Second {
			t.Fatalf("wrong filing deadline: %+v", item)
		}
	}
	c.call(t, 4, "meetings/setState", map[string]any{"meetingID": meeting.ID, "state": "ended"})
	d.runMeetingAction(meeting.ID, items[0].ID, 0)
	if got := created.Load(); got != 0 {
		t.Fatalf("filed %d issues before the deadline", got)
	}
	withdraw := func(callID int, item wire.MeetingActionItem) {
		c.call(t, callID, "meetings/setActionItem", wire.MeetingSetActionItemRequest{
			MeetingID: meeting.ID, Item: item, Withdraw: new(true),
		})
	}
	withdraw(5, items[0])
	for i, item := range items {
		item, err = d.meetingAction(meeting.ID, item.ID)
		must(t, err)
		item.FileAfter = new(wire.DateOf(nowFunc().Add(-time.Second)))
		items[i], err = d.meetings().SetActionItem(meeting.ID, item, &item.UpdatedAt, store.MeetingFilingAuthor, nowFunc())
		must(t, err)
	}
	d.runMeetingAction(meeting.ID, items[0].ID, 0)
	d.runMeetingAction(meeting.ID, items[1].ID, 0)
	d.runMeetingAction(meeting.ID, items[1].ID, 0)
	withdraw(6, items[1]) // Uses the pending snapshot even though the issue has since been filed.
	waitForMeetingClose(t, c, items[1].ID)
	d.scheduleMeetingAction(&items[2], 0)
	select {
	case <-postStarted:
	case <-afterLimit(t):
		t.Fatal("scratch forge did not receive the second create request")
	}
	withdraw(7, items[2])
	finishPost()
	waitForMeetingClose(t, c, items[2].ID)
	if got, done := created.Load(), closed.Load(); got != 2 || done != 2 {
		t.Fatalf("scratch forge got %d creates and %d closes, want 2 each", got, done)
	}
}

func waitForMeetingClose(t *testing.T, c *conn, itemID wire.UUID) {
	t.Helper()
	c.until(t, "meeting issue closed", func(method string, p json.RawMessage) bool {
		var n wire.MeetingChangedNotification
		if method != "meetings/changed" || json.Unmarshal(p, &n) != nil {
			return false
		}
		for i := range n.ActionItems {
			item := &n.ActionItems[i]
			if item.ID == itemID && item.State == wire.MeetingActionItemStateClosed && item.Issue != nil {
				return true
			}
		}
		return false
	})
}
