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
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// SmokePrompt is what step 8 asks: a short answer, with no tool call. It once asked for
// finish_turn, which the host does not serve; Grok looked for it and stopped on a permission
// card (#8023).
const SmokePrompt = "This is a check that this machine can run you. Reply with one short sentence that says hello and then stop. Call no tool. Do not read or change any file."

// SmokeTimeout is how long step 8 waits for the answer (the spec: 2 minutes).
const SmokeTimeout = 2 * time.Minute

// SmokeLabel identifies machine setup sessions.
const SmokeLabel = "machine-smoke"

// OpenCodeSmokeModel selects a model that OpenCode provides.
func OpenCodeSmokeModel(options []wire.ConfigOption) *string {
	return smokeModel(options, "opencode")
}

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

func call[T any](d *Deps, method string, params any) (T, error) {
	var out T
	raw, err := d.Call(method, params)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out)
	return out, err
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
func smokeFolder(o *Options) (folder string, cleanup func(), err error) {
	if len(o.Projects) > 0 {
		return o.Projects[0], func() {}, nil
	}
	scratch, err := makeScratchProject(o.Home)
	if err != nil {
		return "", nil, err
	}
	return scratch, func() { _ = os.RemoveAll(scratch) }, nil
}

// Smoke starts an Auto session on this machine. All attempts share one timeout.
func Smoke(ctx context.Context, o *Options, deps *Deps, rep *Reporter, say func(string, ...any)) error {
	d := *deps // Smoke fills it in for itself.
	d.defaults()
	step := wire.MachineSetupStepIDSmoke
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
	timeout := fmt.Errorf("the session did not answer and finish in %s", d.SmokeWait)
	ctx, cancel := context.WithTimeoutCause(ctx, d.SmokeWait, timeout)
	defer cancel()
	// An RPC can still be in progress at the deadline. Report the failure then,
	// and keep waiting for the RPC so a late start can still be archived.
	var reportMu sync.Mutex
	var last, timedOut error
	var finished bool
	reportTimeout := func() error {
		reportMu.Lock()
		defer reportMu.Unlock()
		if !finished && timedOut == nil {
			timedOut = context.Cause(ctx)
			if timedOut == timeout && last != nil {
				timedOut = fmt.Errorf("%w: %s", timeout, last)
			}
			rep.Say(step, wire.MachineSetupStateFailed, "", timedOut.Error())
		}
		return timedOut
	}
	stopReport := context.AfterFunc(ctx, func() { _ = reportTimeout() })
	defer stopReport()
	report := func(update func()) {
		reportMu.Lock()
		defer reportMu.Unlock()
		if ctx.Err() == nil {
			update()
		}
	}
	complete := func(err error, detail string) bool {
		reportMu.Lock()
		defer reportMu.Unlock()
		if ctx.Err() != nil {
			return false
		}
		finished = true
		if err != nil {
			rep.Say(step, wire.MachineSetupStateFailed, "", err.Error())
		} else {
			rep.Say(step, wire.MachineSetupStateDone, detail, "")
		}
		return true
	}
	result := runSmokeAttempts(ctx, &d, folder, rep.retryWake(step), func(detail string) {
		report(func() { rep.Say(step, wire.MachineSetupStateRunning, detail, "") })
	}, func(detail string) {
		if complete(nil, detail) {
			say("Smoke session: %s", detail)
		}
	}, func(err error) {
		report(func() { last = err })
	}, func(next time.Time, detail string) {
		report(func() { rep.retry(step, next, detail) })
		say("Smoke session: %s", detail)
	})
	if finished {
		return nil
	}
	if !complete(result, "") {
		result = reportTimeout()
	}
	say("%s: %v", step, result)
	return fmt.Errorf("%s: %w", step, result)
}

// runSmokeAttempts retries only a spent allowance or a transient runtime failure.
func runSmokeAttempts(ctx context.Context, d *Deps, folder string, wake func(time.Time) bool,
	progress, done func(string), remember func(error), reportRetry func(time.Time, string)) error {
	began := time.Now()
	retry := setupRetry{wake: wake}
	spent := map[string]bool{}
	for ctx.Err() == nil {
		progress("Starting a session with Auto")
		err := smokeAttempt(ctx, d, folder, began, progress, done)
		if err == nil {
			return nil
		}
		var allowance smokeAllowanceError
		if errors.As(err, &allowance) {
			if spent[allowance.runtime] {
				return err
			}
			spent[allowance.runtime] = true
			remember(err)
			// The host marks this credential out before it stops the turn.
			// A fresh Auto start can then pick another eligible runtime.
			continue
		}
		var modelError smokeModelError
		if !errors.As(err, &modelError) || !setupNetworkError(err) {
			return err
		}
		remember(err)
		if err := retry.wait(ctx, err, d.retryDelay, reportRetry); err != nil {
			return err
		}
	}
	return ctx.Err()
}

type smokeAllowanceError struct {
	runtime string
}

func (e smokeAllowanceError) Error() string { return e.runtime + " ran out of allowance" }

// smokeModelError carries the runtime's reason from a session that has ended.
type smokeModelError string

func (e smokeModelError) Error() string { return string(e) }

func smokeAttempt(ctx context.Context, d *Deps, folder string, began time.Time, progress, done func(string)) error {
	cwd := wire.URL((&url.URL{Scheme: "file", Path: folder}).String())
	start := wire.StartRequest{RuntimeID: "auto", Cwd: cwd, Prompt: SmokePrompt,
		Attachments: []wire.Attachment{}, AdditionalDirectories: []wire.URL{}, McpServers: []wire.MCPServer{},
		Labels: []string{SmokeLabel}, Levels: &wire.Levels{Model: new(wire.ModelLevelFast)}}
	id, err := call[wire.UUID](d, wire.CallAgentsStart.Name, start)
	if err != nil {
		return err
	}
	// Archive at the end, also when the run was cut off.
	defer func() {
		_, _ = d.Call(wire.CallAgentsArchive.Name, wire.AgentRequest{AgentID: id})
	}()

	var first time.Duration
	for ctx.Err() == nil {
		agents, err := call[[]wire.Agent](d, wire.CallAgentsList.Name, wire.ListRequest{AgentID: &id})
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
		if err := ctx.Err(); err != nil {
			return err
		}
		answered := smokeReplied(page.Entries)
		if answered && first == 0 {
			first = time.Since(began)
			progress("First word after " + shortDuration(first))
		}
		switch agent.State {
		case wire.AgentStateFinished, wire.AgentStateStopped, wire.AgentStateArchived:
			if agent.EndedReason != nil && *agent.EndedReason == wire.EndedReasonAllowanceSpent {
				return smokeAllowanceError{runtime: agent.RuntimeID}
			}
			if problem := smokeFailure(page.Entries, agent.EndedReason); problem != nil {
				return problem
			}
			if agent.State != wire.AgentStateFinished || !answered {
				return errors.New("the session ended without an answer and a finished turn")
			}
			done("Answered with " + agent.RuntimeID + ", first word after " + shortDuration(first))
			return nil
		case wire.AgentStateWaitingOnUser:
			return errors.New("the session stopped to ask a question; it was told to only say hello")
		case wire.AgentStateStarting, wire.AgentStateRunning, wire.AgentStateQueued:
			// Still going: look again.
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.Poll):
		}
	}
	return ctx.Err()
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
	case wire.EndedReasonEndTurn, wire.EndedReasonMaxTokens, wire.EndedReasonMaxTurnRequests,
		wire.EndedReasonRefusal, wire.EndedReasonCancelled, wire.EndedReasonDaemonGone,
		wire.EndedReasonCostLimit, wire.EndedReasonUnrecognised, wire.EndedReasonStoppedByAgent,
		wire.EndedReasonSignInRefused, wire.EndedReasonAllowanceSpent, wire.EndedReasonSandboxFailed,
		wire.EndedReasonImported, wire.EndedReasonStoppedByAdmin:
		// Said below.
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

// smokeReplied reports whether the transcript has an answer with words.
func smokeReplied(entries []wire.TranscriptEntry) bool {
	for i := range entries {
		if m := entries[i].Kind.AgentMessage; m != nil && strings.TrimSpace(m.Text) != "" {
			return true
		}
	}
	return false
}

func shortDuration(d time.Duration) string {
	if d < time.Second {
		return "under a second"
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}
