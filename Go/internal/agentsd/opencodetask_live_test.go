//go:build live

package agentsd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
)

// TestLiveOpenCodeTask runs the real ACP adapter with a local model stub. The model
// starts Explore, then asks the child to read an .env file. An unanswered permission
// request in the child used to block the parent's Task call until cancellation.
func TestLiveOpenCodeTask(t *testing.T) {
	binary := os.Getenv("AGENTS_LIVE_OPENCODE")
	if binary == "" {
		t.Skip("set AGENTS_LIVE_OPENCODE to the path of the OpenCode executable")
	}
	var childReadRequested atomic.Bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if r.URL.Path != "/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) == 0 {
			http.Error(w, "unexpected model request", http.StatusBadRequest)
			return
		}
		last := request.Messages[len(request.Messages)-1]
		switch {
		case last.Role == "user" && strings.Contains(string(last.Content), "Start the regression task"):
			openCodeModelReply(w, "tool_calls", `{"tool_calls":[{"index":0,"id":"call_task","type":"function","function":{"name":"task","arguments":"{\"description\":\"Check file access\",\"prompt\":\"Read the regression fixture\",\"subagent_type\":\"explore\"}"}}]}`)
		case last.Role == "user" && strings.Contains(string(last.Content), "Read the regression fixture"):
			childReadRequested.Store(true)
			openCodeModelReply(w, "tool_calls", `{"tool_calls":[{"index":0,"id":"call_read","type":"function","function":{"name":"read","arguments":"{\"filePath\":\".env\"}"}}]}`)
		default:
			openCodeModelReply(w, "stop", `{"content":"Finished"}`)
		}
	}))
	defer model.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("FIXTURE=placeholder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	launch := withToolPolicy(acp.Launch{
		Command: binary, Args: []string{"acp"}, Dir: dir, Name: "OpenCode",
		Env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_DATA_HOME=" + dir,
			"XDG_CONFIG_HOME=" + dir, "XDG_CACHE_HOME=" + dir, "XDG_STATE_HOME=" + dir,
			"OPENCODE_DISABLE_MODELS_FETCH=1"},
	}, "opencode")
	const key = "OPENCODE_CONFIG_CONTENT"
	config := map[string]any{}
	value, _ := envValue(launch.Env, key)
	if err := json.Unmarshal([]byte(value), &config); err != nil {
		t.Fatal(err)
	}
	config["model"] = "fixture/test"
	config["small_model"] = "fixture/test"
	config["provider"] = map[string]any{
		"fixture": map[string]any{
			"npm":     "@ai-sdk/openai-compatible",
			"options": map[string]string{"baseURL": model.URL, "apiKey": "fixture"},
			"models":  map[string]any{"test": map[string]string{"name": "Test model"}},
		},
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	launch.Env = append(without(launch.Env, key), key+"="+string(raw))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sink := &openCodeTaskSink{}
	session, err := acp.Start(ctx, launch, sink, nil, nil, nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Stop()
	result, err := session.Prompt(ctx, []sdk.ContentBlock{sdk.TextBlock("Start the regression task")})
	if err != nil || result.StopReason != sdk.StopReasonEndTurn {
		t.Fatalf("parent turn stop reason %q, error %v", result.StopReason, err)
	}
	if !childReadRequested.Load() {
		t.Fatal("the model did not request the file read in the child session")
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if !sink.taskEnded {
		t.Fatal("parent did not receive a terminal Task update")
	}
}

func openCodeModelReply(w http.ResponseWriter, reason, delta string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"created\":0,\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":%s}]}\n\n", delta)
	fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"created\":0,\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", reason)
}

type openCodeTaskSink struct {
	nobody
	mu        sync.Mutex
	taskID    sdk.ToolCallId
	taskEnded bool
}

func (s *openCodeTaskSink) Update(n sdk.SessionNotification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if call := n.Update.ToolCall; call != nil && strings.EqualFold(call.Title, "task") {
		s.taskID = call.ToolCallId
	}
	if update := n.Update.ToolCallUpdate; update != nil && s.taskID != "" && update.ToolCallId == s.taskID && update.Status != nil {
		s.taskEnded = *update.Status == sdk.ToolCallStatusCompleted || *update.Status == sdk.ToolCallStatusFailed
	}
}
