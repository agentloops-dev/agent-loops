//go:build live

package slackmcp

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/slack-go/slack"
)

// The Slack project route on a real workspace (#10234, spec task T032), run by hand, never by CI:
//
//	AGENTS_LIVE_SLACK_BOT_TOKEN=xoxb-… AGENTS_LIVE_SLACK_INBOX=D… AGENTS_LIVE_SLACK_OTHER_INBOX=D… \
//	AGENTS_LIVE_SLACK_OUTSIDE=C… go test -tags live -run SlackProjectRouteLive -v ./internal/slackmcp/
//
// INBOX is an app inbox (an IM) the route is registered for. OTHER_INBOX is another IM the route
// does not cover. OUTSIDE is a channel the bot has not joined. It skips when a variable is not set.
// It posts one message to INBOX and deletes it. Tokens never reach a log.

func liveEnv(t *testing.T, names ...string) []string {
	t.Helper()
	out := make([]string, len(names))
	for i, name := range names {
		if out[i] = os.Getenv(name); out[i] == "" {
			t.Skipf("%s is not set: no real Slack account", name)
		}
	}
	return out
}

func TestSlackProjectRouteLive(t *testing.T) {
	env := liveEnv(t, "AGENTS_LIVE_SLACK_BOT_TOKEN", "AGENTS_LIVE_SLACK_INBOX", "AGENTS_LIVE_SLACK_OTHER_INBOX", "AGENTS_LIVE_SLACK_OUTSIDE")
	token, inbox, other, outside := env[0], env[1], env[2], env[3]
	ctx := t.Context()
	client := slack.New(token)

	// The route registers only what the bot belongs to: the verified app, workspace and bot.
	route, err := VerifyPlatformChannel(ctx, client, inbox)
	if err != nil || !route.Valid() || route.Channel != inbox {
		t.Fatalf("verify the inbox: %+v, %v", route, err)
	}
	if got, ok := ParseProjectEndpoint(route.ProjectEndpoint()); !ok || got != route {
		t.Fatalf("endpoint round trip: %+v", got)
	}
	if bad, err := VerifyPlatformChannel(ctx, client, outside); err == nil {
		t.Fatalf("registered a channel the bot never joined: %+v", bad)
	}

	// A message in the inbox is read back through the connector's read tool; the other
	// inbox does not show it.
	marker := fmt.Sprintf("agents-live-%d", time.Now().UnixNano())
	_, ts, err := client.PostMessageContext(ctx, inbox, slack.MsgOptionText(marker, false))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	t.Cleanup(func() { _, _, _ = client.DeleteMessage(inbox, ts) })

	w := &Workspace{BotToken: token, Project: &route}
	read := func(conversation string) string {
		t.Helper()
		result, err := w.readMessages(ctx, readArgs{Conversation: conversation, Limit: 10})
		if err != nil {
			t.Fatalf("read %s: %v", conversation, err)
		}
		var text strings.Builder
		for _, c := range result.Content {
			fmt.Fprint(&text, c)
		}
		return text.String() + fmt.Sprint(result.StructuredContent)
	}
	if got := read(inbox); !strings.Contains(got, marker) || !strings.Contains(got, "untrusted") {
		t.Fatalf("the inbox did not return its message as outside content: %.200s", got)
	}
	if got := read(other); strings.Contains(got, marker) {
		t.Fatal("a message in one inbox was read from another")
	}
}
