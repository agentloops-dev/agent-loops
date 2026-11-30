package hostsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// SmokePrompt is what step 8 asks: a short answer, then the app's own end-of-turn call.
const SmokePrompt = "This is a check that this machine can run you. Reply with one short sentence that says hello, then call finish_turn. Do not read or change any file."

// SmokeTimeout is how long step 8 waits for the answer (the spec: 2 minutes).
const SmokeTimeout = 2 * time.Minute

var cheapWords = []string{"haiku", "nano", "flash-lite", "lite", "mini", "flash", "small"}

// CheapestModel is the cheapest model a runtime offers, by the first of cheapWords that any
// of its models carries, or nil (the runtime's own default) when none does.
func CheapestModel(options []wire.ConfigOption) *string {
	return smokeModel(options, "")
}

func smokeModelOption(options []wire.ConfigOption) *wire.ConfigOption {
	for i := range options {
		if options[i].Type == "select" && options[i].Category != nil && *options[i].Category == "model" {
			return &options[i]
		}
	}
	for i := range options {
		if options[i].Type == "select" && options[i].ID == "model" {
			return &options[i]
		}
	}
	return nil
}

// smokeModel can limit the smoke session to one provider. With a provider, use its
// first model if none matches the usual preferences.
func smokeModel(options []wire.ConfigOption, provider string) *string {
	model := smokeModelOption(options)
	if model == nil {
		return nil
	}
	type choice struct{ value, words string }
	var choices []choice
	var walk func(raw json.RawMessage)
	walk = func(raw json.RawMessage) {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return
		}
		for _, item := range list {
			var c struct {
				Value   json.RawMessage `json:"value"`
				Name    string          `json:"name"`
				Options json.RawMessage `json:"options"`
			}
			_ = json.Unmarshal(item, &c)
			var v string
			if json.Unmarshal(c.Value, &v) == nil && (provider == "" || strings.HasPrefix(v, provider+"/")) {
				choices = append(choices, choice{v, strings.ToLower(v + " " + c.Name)})
			}
			if len(c.Options) > 0 {
				walk(c.Options)
			}
		}
	}
	walk(json.RawMessage(model.Options))
	for _, w := range cheapWords {
		for _, c := range choices {
			if strings.Contains(c.words, w) {
				v := c.value
				return &v
			}
		}
	}
	if provider != "" && len(choices) > 0 {
		return &choices[0].value
	}
	return nil
}

func call[T any](d Deps, method string, params any) (T, error) {
	var out T
	raw, err := d.Call(method, params)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// waitSignedIn waits until the runtime says it is available. A runtime that needs a sign-in
// is step 7's: this step says nothing until it is done, as the control plane takes step 8
// only after step 7.
func waitSignedIn(ctx context.Context, d Deps, runtime string) error {
	deadline := time.Now().Add(d.SignInWait)
	for {
		raw, err := d.Call(wire.CallRuntimesList.Name, wire.Empty{})
		if err != nil {
			return err
		}
		var all []wire.RuntimeStatus
		if err := json.Unmarshal(raw, &all); err != nil {
			return err
		}
		known := false
		for _, r := range all {
			if r.Runtime.ID != runtime {
				continue
			}
			known = true
			if r.Availability.Available != nil {
				return nil
			}
		}
		if !known {
			return fmt.Errorf("the host does not know a runtime called %s", runtime)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s was not signed in within %s", runtime, d.SignInWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.Poll):
		}
	}
}

// ScratchProjectOf is the folder the smoke session runs in when the machine has no project:
// inside the host's own folder, so the machine user's home never becomes a folder.
func ScratchProjectOf(home string) string { return filepath.Join(LayoutOf(home).Dir, "smoke") }

// makeScratchProject makes it empty.
func makeScratchProject(home string) (string, error) {
	dir := ScratchProjectOf(home)
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("the scratch project: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("the scratch project: %w", err)
	}
	return dir, nil
}

// smokeFolder is the first project, else a scratch project that cleanup removes.
func smokeFolder(o Options) (folder string, cleanup func(), err error) {
	if len(o.Projects) > 0 {
		return o.Projects[0], func() {}, nil
	}
	scratch, err := makeScratchProject(o.Home)
	if err != nil {
		return "", nil, err
	}
	return scratch, func() { _ = os.RemoveAll(scratch) }, nil
}

// Smoke is step 8: one short session with the cheapest model of the first runtime, in the
// first project (else a scratch project of its own, never the machine user's home), with a
// fixed prompt. It must answer and end
// its turn; the step says the time to the first word. The session is archived at the end,
// whatever came of it. A step that failed says the runtime's own error, after SmokeTimeout.
func Smoke(ctx context.Context, o Options, d Deps, rep *Reporter, say func(string, ...any)) error {
	d.defaults()
	step := wire.MachineSetupStepIDSmoke
	runtime := DefaultRuntimes[0]
	if len(o.Runtimes) > 0 {
		runtime = o.Runtimes[0]
	}
	fail := func(err error) error {
		rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		say("%s: %v", step, err)
		return fmt.Errorf("%s: %w", step, err)
	}
	folder, cleanup, err := smokeFolder(o)
	if err != nil {
		return fail(err)
	}
	defer cleanup()
	if err := waitSignedIn(ctx, d, runtime); err != nil {
		// Not step 8's failure: it did not begin. Step 7 says why the runtime is not signed in.
		say("Smoke session: not started: %v", err)
		return fmt.Errorf("smoke session: %w", err)
	}
	rep.Say(step, wire.MachineSetupStateRunning, "Starting a session with "+runtime, "")
	retry := setupRetry{wake: rep.retryWake(step)}
	for {
		attemptCtx, cancel := retry.attemptContext(ctx)
		err := smokeAttempt(attemptCtx, d, rep, say, folder, runtime)
		cancel()
		if err == nil {
			return nil
		}
		var modelError smokeModelError
		if !errors.As(err, &modelError) && (retry.last == nil || !errors.Is(err, context.DeadlineExceeded)) {
			return fail(err)
		}
		if err := retry.wait(ctx, err, d.retryDelay, func(next time.Time, detail string) {
			rep.retry(step, next, detail)
			say("Smoke session: %s", detail)
		}); err != nil {
			return fail(err)
		}
		rep.Say(step, wire.MachineSetupStateRunning, "Starting a session with "+runtime, "")
	}
}

// smokeModelError carries the runtime's reason from a session that has ended.
type smokeModelError string

func (e smokeModelError) Error() string { return string(e) }

func smokeRequest(d Deps, cwd wire.URL, runtime string) (wire.StartRequest, *string, error) {
	opts, err := call[wire.OptionsResponse](d, wire.CallAgentsOptions.Name, wire.OptionsRequest{RuntimeID: runtime, Cwd: cwd, McpServers: []wire.MCPServer{}})
	if err != nil {
		return wire.StartRequest{}, nil, err
	}
	start := wire.StartRequest{RuntimeID: runtime, Cwd: cwd, Prompt: SmokePrompt, DraftID: &opts.DraftID,
		Attachments: []wire.Attachment{}, AdditionalDirectories: []wire.URL{}, McpServers: []wire.MCPServer{},
		Labels: []string{"machine-smoke"}}
	var model *string
	if runtime == "opencode" {
		model = smokeModel(opts.Options, "openai")
		if model == nil {
			return wire.StartRequest{}, nil, errors.New("OpenCode offers no OpenAI model. Check its ChatGPT sign-in on this machine")
		}
	} else {
		model = CheapestModel(opts.Options)
	}
	if model != nil {
		raw, _ := json.Marshal(*model)
		start.StartOptions = wire.StartOptions{Values: map[string]wire.JSONValue{"model": raw}}
	}
	return start, model, nil
}

func smokeAttempt(ctx context.Context, d Deps, rep *Reporter, say func(string, ...any), folder, runtime string) error {
	step := wire.MachineSetupStepIDSmoke
	cwd := wire.URL((&url.URL{Scheme: "file", Path: folder}).String())
	start, model, err := smokeRequest(d, cwd, runtime)
	if err != nil {
		return err
	}
	began := time.Now()
	id, err := call[wire.UUID](d, wire.CallAgentsStart.Name, start)
	if err != nil {
		return err
	}
	// Archive at the end, also when the run was cut off.
	defer func() {
		_, _ = d.Call(wire.CallAgentsArchive.Name, wire.AgentRequest{AgentID: id})
	}()

	deadline := began.Add(d.SmokeWait)
	var first time.Duration
	for {
		agents, err := call[[]wire.Agent](d, wire.CallAgentsList.Name, wire.ListRequest{})
		if err != nil {
			return err
		}
		agent := findAgent(agents, id)
		if agent == nil {
			return errors.New("the session is not on the host any more")
		}
		page, err := call[wire.TranscriptPage](d, wire.CallAgentsTranscript.Name, wire.TranscriptRequest{AgentID: id, Limit: 200})
		if err != nil {
			return err
		}
		answered, finished := smokeReplied(page.Entries)
		if answered && first == 0 {
			first = time.Since(began)
			rep.Say(step, wire.MachineSetupStateRunning, "First word after "+shortDuration(first), "")
		}
		ended := agent.State == wire.AgentStateFinished || agent.State == wire.AgentStateStopped || agent.State == wire.AgentStateArchived
		if ended && (!answered || !finished) {
			if problem := smokeFailure(page.Entries, agent.EndedReason); problem != nil {
				return problem
			}
		}
		switch {
		case answered && (finished || ended):
			text := smokeAnswered(first, finished, model)
			rep.Say(step, wire.MachineSetupStateDone, text, "")
			say("Smoke session: %s", text)
			return nil
		case ended:
			return errors.New("the session ended with no answer")
		case agent.State == wire.AgentStateWaitingOnUser:
			return errors.New("the session stopped to ask a question; it was told to only say hello")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the session did not answer in %s", d.SmokeWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.Poll):
		}
	}
}

// smokeFailure reads the last error from the runtime. Some runtimes report the
// failure as a notice and others return it as a runtime note.
func smokeFailure(entries []wire.TranscriptEntry, reason *wire.EndedReason) error {
	if reason == nil || *reason == wire.EndedReasonEndTurn {
		return nil
	}
	switch *reason {
	case wire.EndedReasonRateLimited:
		return smokeModelError("HTTP 429: the runtime rate limit was reached")
	case wire.EndedReasonRuntimeError, wire.EndedReasonProcessDied:
		for i := len(entries) - 1; i >= 0; i-- {
			kind := entries[i].Kind
			if notice := kind.Notice; notice != nil && notice.Value.Severity == "error" {
				if notice.Value.Detail != nil {
					return smokeModelError(*notice.Value.Detail)
				}
				return smokeModelError(notice.Value.Title)
			}
			if note := kind.RuntimeNote; note != nil && setupNetworkError(errors.New(note.Value)) {
				return smokeModelError(note.Value)
			}
		}
	}
	return fmt.Errorf("the session ended without completing the turn (%s)", *reason)
}

// findAgent is the session with this id in the host's list, or nil.
func findAgent(agents []wire.Agent, id wire.UUID) *wire.Agent {
	var agent *wire.Agent
	for i := range agents {
		if agents[i].ID == id {
			agent = &agents[i]
		}
	}
	return agent
}

// smokeReplied says whether the transcript has an answer with words, and whether the session
// called finish_turn.
func smokeReplied(entries []wire.TranscriptEntry) (answered, finished bool) {
	for _, e := range entries {
		switch {
		case e.Kind.AgentMessage != nil && strings.TrimSpace(e.Kind.AgentMessage.Text) != "":
			answered = true
		case e.Kind.ToolCall != nil:
			c := e.Kind.ToolCall.Value
			name := c.Title
			if c.Name != nil {
				name = *c.Name
			}
			if strings.HasSuffix(name, "finish_turn") {
				finished = true
			}
		}
	}
	return answered, finished
}

// smokeAnswered is the done line of step 8.
func smokeAnswered(first time.Duration, finished bool, model *string) string {
	text := "Answered, first word after " + shortDuration(first)
	if !finished {
		text += " (it did not call finish_turn)"
	}
	if model != nil {
		text += ", model " + *model
	}
	return text
}

func shortDuration(d time.Duration) string {
	if d < time.Second {
		return "under a second"
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}
