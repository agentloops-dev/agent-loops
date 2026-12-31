package forgejomcp

import (
	"strings"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
)

// prefixed checks that ids is one id that starts with want.
func prefixed(t *testing.T, ids []string, want string) {
	t.Helper()
	if len(ids) != 1 || !strings.HasPrefix(ids[0], want) {
		t.Fatalf("got %v, want one id starting %s", ids, want)
	}
}

// checks.passed, pr.reviewed, pr.commented and pr.blocked's check and review reasons (#6294).

func TestChecksPassedForAHeadWithAStatus(t *testing.T) {
	f := newFake(t)
	f.pulls = []obj{pull(1, "feature", dev, nil)}
	p := newPoller(t, f, "checks.passed", nil)
	p.poll()
	f.set(func() { f.statuses["sha1"] = obj{"state": "pending", "sha": "sha1", "statuses": []any{}} })
	ids, _ := p.poll()
	same(t, ids, []string(nil))
	f.set(func() {
		f.statuses["sha1"] = obj{"state": "success", "sha": "sha1", "statuses": []any{
			obj{"context": "ci / test", "status": "success", "target_url": "https://forgejo.test/acme/app/actions/runs/9/jobs/0", "updated_at": at(5)},
		}}
	})
	ids, result := p.poll()
	same(t, ids, []string{"checks.passed:acme/app:sha1:" + mcpevents.Normalized(at(5))})
	same(t, data(t, result, 0)["run"], map[string]any{"id": 9, "name": "ci / test", "url": "https://forgejo.test/acme/app/actions/runs/9/jobs/0"})
	same(t, data(t, result, 0)["completedAt"], mcpevents.Normalized(at(5)))
	ids, _ = p.poll()
	same(t, ids, []string(nil))
}

func TestReviewedIsAPersonsWordsOnAnOpenPullRequest(t *testing.T) {
	f := newFake(t)
	f.pulls = []obj{pull(1, "feature", dev, nil), pull(2, "fork", dev, obj{"head": obj{"ref": "fork", "sha": "sha2", "repo_id": 8}})}
	p := newPoller(t, f, "pr.reviewed", nil)
	p.poll()
	f.set(func() {
		f.pulls[0]["updated_at"], f.pulls[1]["updated_at"] = at(1), at(1)
		f.reviews[1] = []obj{
			{"id": 50, "user": dev, "state": "APPROVED", "body": "", "commit_id": "sha1", "submitted_at": at(1), "html_url": "https://forgejo.test/r/50"},
			{"id": 51, "user": stranger, "state": "REQUEST_CHANGES", "body": "No.", "submitted_at": at(1)},
			{"id": 52, "user": dev, "state": "COMMENT", "body": " ", "submitted_at": at(1)},
			{"id": 53, "user": dev, "state": "REQUEST_CHANGES", "body": "Old.", "dismissed": true, "submitted_at": at(1)},
			{"id": 54, "user": dev, "state": "PENDING", "body": "Draft.", "submitted_at": at(1)},
		}
		f.reviews[2] = []obj{{"id": 60, "user": dev, "state": "APPROVED", "submitted_at": at(1)}}
	})
	ids, result := p.poll()
	same(t, ids, []string{"pr.reviewed:acme/app:50"})
	same(t, data(t, result, 0)["review"], map[string]any{"author": "dev", "state": "approved", "body": "", "url": "https://forgejo.test/r/50", "commit": "sha1"})
	ids, _ = p.poll()
	same(t, ids, []string(nil))
}

func TestCommentedIsAPersonsCommentOnAPullRequest(t *testing.T) {
	f := newFake(t)
	f.pulls = []obj{pull(1, "feature", dev, obj{"body": "Fixes #9"})}
	p := newPoller(t, f, "pr.commented", nil)
	p.poll()
	comment := func(id int, who obj, body string, onPR bool) obj {
		c := obj{"id": id, "body": body, "user": who, "issue_url": "https://forgejo.test/api/v1/repos/acme/app/issues/1",
			"html_url": "https://forgejo.test/acme/app/pulls/1#issuecomment-1", "created_at": at(1), "updated_at": at(1)}
		if onPR {
			c["pull_request_url"] = "https://forgejo.test/acme/app/pulls/1"
		}
		return c
	}
	f.set(func() {
		f.comments = []obj{comment(70, dev, "Looks close.", true), comment(71, dev, "<!-- agent -->\nDone.", true),
			comment(72, stranger, "Spam.", true), comment(73, dev, "On an issue.", false)}
	})
	ids, result := p.poll()
	same(t, ids, []string{"pr.commented:acme/app:70"})
	same(t, data(t, result, 0)["comment"], map[string]any{"author": "dev", "url": "https://forgejo.test/acme/app/pulls/1#issuecomment-1", "body": "Looks close."})
	same(t, data(t, result, 0)["pr"].(map[string]any)["fixes"], []string{"#9"})
}

func TestBlockedReadsTheHeadsChecksAndTheReviews(t *testing.T) {
	f := newFake(t)
	f.pulls = []obj{pull(1, "feature", dev, nil)}
	p := newPoller(t, f, "pr.blocked", nil)
	p.poll()
	f.set(func() {
		f.statuses["sha1"] = obj{"state": "failure", "sha": "sha1", "statuses": []any{
			obj{"context": "ci / test", "status": "failure", "target_url": "https://forgejo.test/t", "updated_at": at(1)},
			obj{"context": "ci / lint", "status": "success", "updated_at": at(1)},
		}}
	})
	ids, result := p.poll()
	prefixed(t, ids, "pr.blocked:acme/app:1:sha1:required_check_failed:")
	same(t, data(t, result, 0)["failedChecks"], []any{map[string]any{"name": "ci / test", "url": "https://forgejo.test/t"}})

	// The reviews are read once while the pull request is not updated; the status each poll.
	reviews, statuses := f.reads["/api/v1/repos/acme/app/pulls/1/reviews"], f.reads["/api/v1/repos/acme/app/commits/sha1/status"]
	ids, _ = p.poll()
	same(t, ids, []string(nil))
	same(t, f.reads["/api/v1/repos/acme/app/pulls/1/reviews"], reviews)
	same(t, f.reads["/api/v1/repos/acme/app/commits/sha1/status"], statuses+1)

	// A check that runs again keeps the reason; changes asked add one.
	f.set(func() {
		f.statuses["sha1"] = obj{"state": "pending", "sha": "sha1", "statuses": []any{}}
		f.pulls[0]["updated_at"] = at(2)
		f.reviews[1] = []obj{{"id": 40, "user": dev, "state": "REQUEST_CHANGES", "body": "Change it.", "submitted_at": at(2),
			"html_url": "https://forgejo.test/r/40"}}
	})
	ids, result = p.poll()
	prefixed(t, ids, "pr.blocked:acme/app:1:sha1:required_check_failed,changes_requested:")
	same(t, data(t, result, 0)["reviewUrl"], "https://forgejo.test/r/40")

	// The same reviewer's approval after it takes the request back; the check passes.
	f.set(func() {
		f.statuses["sha1"] = obj{"state": "success", "sha": "sha1", "statuses": []any{}}
		f.pulls[0]["updated_at"] = at(3)
		f.reviews[1] = append(f.reviews[1], obj{"id": 41, "user": dev, "state": "APPROVED", "submitted_at": at(3)})
	})
	ids, _ = p.poll()
	same(t, ids, []string(nil))
	f.set(func() {
		f.pulls[0]["updated_at"] = at(4)
		f.reviews[1] = append(f.reviews[1], obj{"id": 42, "user": stranger, "state": "REQUEST_CHANGES", "submitted_at": at(4), "dismissed": true})
	})
	ids, _ = p.poll()
	same(t, ids, []string(nil))
}
