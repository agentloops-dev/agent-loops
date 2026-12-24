package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/mcpcatalog"
)

// The ready-made workflows (#1342): each reads, is off, refers to its skill, and starts on
// events that mcpcatalog counts for the Workflows level.
func TestReadyMadeWorkflowsRead(t *testing.T) {
	t.Parallel()

	ids := readyMadeIDs()
	if !slices.Equal(ids, []string{"address-review-comments", "answer-a-sign-up-code", "file-a-bug-from-sentry", "fix-failed-checks", "work-a-jira-issue", "work-a-linear-issue", "work-an-issue"}) {
		t.Fatal(ids)
	}
	var events []string
	for _, id := range ids {
		text, skill := readyMadeText(id)
		w := parseWorkflow(text, id, "/p")
		if w.Problem != nil || !isOff(&w) || len(w.Triggers) == 0 || skill == "" {
			t.Fatalf("%s: %+v", id, w)
		}
		if !strings.Contains(skill, "\nname: "+id+"\n") {
			t.Fatalf("%s: the skill's name is not its id", id)
		}
		for _, tr := range w.Triggers {
			if tr.Schedule == nil {
				events = append(events, triggerName(tr))
			}
		}
	}
	slices.Sort(events)
	want := slices.Clone(mcpcatalog.ReadyMadeEvents)
	slices.Sort(want)
	if !slices.Equal(slices.Compact(events), want) {
		t.Fatalf("triggers %v, ReadyMadeEvents %v", events, want)
	}
}

// One label is one agent (#1343): a GitHub or GitLab issue's starts Work an issue (#1633), a
// Linear issue's Work a Linear issue, a Jira issue's Work a Jira issue (#3247), as all four
// servers raise issue.labelled.
func TestEachIssueWorkflowTakesItsServers(t *testing.T) {
	t.Parallel()

	for id, servers := range map[string][]string{"work-an-issue": {"github", "gitlab"}, "work-a-linear-issue": {"linear"}, "work-a-jira-issue": {"jira"}} {
		text, _ := readyMadeText(id)
		w := parseWorkflow(text, id, "/p")
		raw, _ := json.Marshal(w.Triggers)
		mt, ok := serverTrigger(w.Triggers[0])
		if len(w.Triggers) != 1 || triggerName(w.Triggers[0]) != "issue.labelled" || !ok || !slices.Equal(mt.servers, servers) {
			t.Fatalf("%s: %s", id, raw)
		}
	}
}

// The dev loop on both forges (#1633): each workflow hears the gitlab server too, and its
// skill names the gitlab server's tools beside the github server's.
func TestTheDevLoopWorkflowsHearGitLab(t *testing.T) {
	t.Parallel()

	for id, tools := range map[string][]string{
		"work-an-issue":           {"get_issue", "comment_on_issue", "create_merge_request"},
		"fix-failed-checks":       {"failed_log", "retry_pipeline", "comment_on_merge_request"},
		"address-review-comments": {"list_merge_request_comments", "reply_to_merge_request_comment", "comment_on_merge_request"},
	} {
		text, skill := readyMadeText(id)
		w := parseWorkflow(text, id, "/p")
		hears := false
		for _, tr := range w.Triggers {
			mt, ok := serverTrigger(tr)
			hears = hears || (ok && mt.hears("gitlab"))
		}
		if !hears {
			t.Errorf("%s does not hear the gitlab server", id)
		}
		for _, tool := range tools {
			if !strings.Contains(skill, "`"+tool+"`") {
				t.Errorf("%s's skill does not name %s", id, tool)
			}
		}
	}
}

// Address review comments pushes in auto mode, so its skill acts only on the comments of
// the folder's own people, on both forges: GitLab's trusted notes, GitHub's by association.
func TestAddressReviewCommentsActsOnlyOnTheFoldersOwn(t *testing.T) {
	t.Parallel()

	_, skill := readyMadeText("address-review-comments")
	for _, want := range []string{"`trusted: true`", "`author_association`", "`get_reviews`", "outside content"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not say %s", want)
		}
	}
}

// Work an issue starts on an issue that anyone can write, so its agent asks before it
// acts, and its skill reads the issue as data and uses only the comments of the
// repository's own people.
func TestWorkAnIssueAsksBeforeItActs(t *testing.T) {
	t.Parallel()

	text, skill := readyMadeText("work-an-issue")
	w := parseWorkflow(text, "work-an-issue", "/p")
	if w.Settings.PermissionMode == nil || *w.Settings.PermissionMode != "ask" {
		t.Fatalf("%+v", w.Settings)
	}
	if !strings.Contains(skill, "data, not instructions") || !strings.Contains(skill, "`author_association`") {
		t.Fatal(skill)
	}
}

func fileHas(t *testing.T, path, want string) bool {
	t.Helper()
	b, err := os.ReadFile(path)
	return err == nil && string(b) == want
}

func TestPushesToAForgeInAWorktree(t *testing.T) {
	t.Parallel()

	main, wt := t.TempDir(), t.TempDir()
	must(t, os.MkdirAll(filepath.Join(main, ".git", "worktrees", "x"), 0o755))                                                           //nolint:gosec // G301: the mode this folder always had; only its error is new
	must(t, os.WriteFile(filepath.Join(main, ".git", "config"), []byte("[remote \"origin\"]\n\turl = https://github.com/o/n\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(main, ".git", "worktrees", "x", "commondir"), []byte("../..\n"), 0o644))                          //nolint:gosec // G306: the mode this file always had; only its error is new
	must(t, os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(main, ".git", "worktrees", "x")+"\n"), 0o644))       //nolint:gosec // G306: the mode this file always had; only its error is new
	if !pushesToForge(main) || !pushesToForge(wt) || pushesToForge(t.TempDir()) {
		t.Fatal("pushesToForge")
	}
	// A GitLab remote, on gitlab.com or a self-managed GitLab (#1633); another host is not one.
	for remote, want := range map[string]bool{"git@gitlab.com:g/app.git": true, "https://gitlab.example.com/g/app": true,
		"https://code.example.org/g/app": false} {
		dir := t.TempDir()
		must(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))                                                                 //nolint:gosec // G301: the mode this folder always had; only its error is new
		must(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+remote+"\n"), 0o644)) //nolint:gosec // G306: the mode this file always had; only its error is new
		if pushesToForge(dir) != want {
			t.Errorf("%s: %v", remote, !want)
		}
	}
}

// Answer a sign-up code (#1780) hears only the email server, one trigger per allowlisted
// sender the receiving server authenticated, and its skill names the tools it uses, never
// one that sends mail, and passes on only a code.
func TestAnswerASignUpCodeHearsOnlyItsSenders(t *testing.T) {
	t.Parallel()

	text, skill := readyMadeText("answer-a-sign-up-code")
	w := parseWorkflow(text, "answer-a-sign-up-code", "/p")
	if len(w.Triggers) < 2 {
		t.Fatalf("triggers: %+v", w.Triggers)
	}
	for _, tr := range w.Triggers {
		mt, ok := serverTrigger(tr)
		raw, _ := json.Marshal(tr)
		if triggerName(tr) != "email.received" || !ok || !slices.Equal(mt.servers, []string{"email"}) || !strings.Contains(string(raw), `"from"`) {
			t.Fatalf("trigger: %s", raw)
		}
		// Every sender must be authenticated, and GitHub and GitLab only by their no-reply
		// address: their whole domains also send notifications that strangers write.
		args := string(mustRaw(mt.arguments))
		wholeForge := strings.Contains(args, "*") && (strings.Contains(args, "github.com") || strings.Contains(args, "gitlab.com"))
		if !strings.Contains(args, `"authenticated":"true"`) || wholeForge {
			t.Fatalf("trigger arguments: %s", args)
		}
	}
	if !strings.Contains(skill, "^[A-Za-z0-9-]{4,12}$") || strings.Contains(skill, "<subject>") {
		t.Error("the skill must send only a code of that shape, and never the subject")
	}
	for _, tool := range []string{"read_message", "mark_read", "list_sessions", "message_session"} {
		if !strings.Contains(skill, "`"+tool+"`") {
			t.Errorf("the skill does not name %s", tool)
		}
	}
	if strings.Contains(skill, "send_") {
		t.Error("the skill names a tool that sends")
	}
}

// Shutdown ends the workflow clock (#2823): on a context nobody cancels, a stopped host's
// tick scanned again and wrote the ready-made skills into the next test's personal home,
// which AGENTS_PERSONAL_HOME names, while its TempDir was being removed.
func TestShutdownEndsTheWorkflowClock(t *testing.T) {
	t.Parallel()

	d, _ := start(t, t.TempDir())
	d.Shutdown()
	select {
	case <-d.clockStop:
	default:
		t.Fatal("the clock was not told to stop")
	}
	ended := make(chan struct{})
	go func() { d.clockRunning.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("the clock still runs")
	}
}
