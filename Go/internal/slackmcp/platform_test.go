package slackmcp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/slack-go/slack"
)

func TestVerifyPlatformChannelChecksBotAppAndChannelMembership(t *testing.T) {
	t.Parallel()

	var outside atomic.Bool
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth.test":
			fmt.Fprint(w, `{"ok":true,"team_id":"T123","bot_id":"B123"}`)
		case "/bots.info":
			fmt.Fprint(w, `{"ok":true,"bot":{"id":"B123","app_id":"A123"}}`)
		case "/conversations.info":
			fmt.Fprintf(w, `{"ok":true,"channel":{"id":"C123","is_member":%t}}`, !outside.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()
	client := slack.New("test", slack.OptionAPIURL(service.URL+"/"), slack.OptionHTTPClient(service.Client()))
	result, err := VerifyPlatformChannel(t.Context(), client, "C123")
	if err != nil || result != (PlatformChannel{App: "A123", Workspace: "T123", Bot: "B123", Channel: "C123"}) {
		t.Fatalf("verified channel: %+v, %v", result, err)
	}
	outside.Store(true)
	if _, err := VerifyPlatformChannel(t.Context(), client, "C123"); err == nil {
		t.Fatal("approved a channel that the bot cannot read")
	}
}
