package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/acp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	sdk "github.com/coder/acp-go-sdk"
)

// allowanceCheckEvery is how often out credentials are looked at. One that is already
// due is asked on the first look, including the look when the host starts.
const allowanceCheckEvery = time.Minute

// allowanceProbeLimit is how long one check may hold its credential. A session that
// never answers must not keep the runtime from being asked again (#166).
const allowanceProbeLimit = 90 * time.Second

// The prompt is one short read, with no tools and no project files.
const allowanceProbePrompt = "Reply with OK. Do not use tools or edit files."

// smallModelWords is the order of the small model families a check prefers. A runtime's
// options carry no price, so the words in the name, the value or the description decide.
var smallModelWords = []string{"nano", "flash-lite", "haiku", "mini", "flash", "small", "lite", "fast", "affordable"}

// startAllowanceChecks asks each out credential again once it is due, then every minute.
func (d *Daemon) startAllowanceChecks() {
	d.goLoop("allowance checks", func(ctx context.Context) {
		d.checkDueAllowances(nowFunc())
		t := time.NewTicker(allowanceCheckEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.checkDueAllowances(nowFunc())
			}
		}
	})
}

// checkJob is one credential a check is about to ask.
type checkJob struct {
	key       string
	changedAt wire.Date
	runtimeID string
	account   *wire.AccountProfile
	skip      map[string]bool
	probe     func(ctx context.Context, runtimeID string, account *wire.AccountProfile, skip map[string]bool) bool
}

// checkDueAllowances asks every credential whose retry time has arrived. The retry time
// is only permission to ask: it never marks the runtime available. A retry earlier than
// four hours after changedAt is moved out first, so a fresh re-mark is not asked (#334).
func (d *Daemon) checkDueAllowances(at time.Time) {
	d.allowMu.Lock()
	if d.allowChecking == nil {
		d.allowChecking = map[string]bool{}
	}
	states := d.allowancesLocked()
	var jobs []checkJob
	var missing []checkJob
	moved := false
	for _, key := range slices.Sorted(maps.Keys(states)) {
		s := states[key]
		out := s.Status.Out
		if out == nil {
			continue
		}
		first := wire.DateOf(s.ChangedAt.Time().Add(retryWithoutATime))
		if out.RetryAfter == nil || out.RetryAfter.Time().Before(first.Time()) {
			out.RetryAfter = &first
			s.Status.Out = out
			states[key] = s
			moved = true
		}
		if d.allowChecking[key] || out.RetryAfter.Time().After(at) {
			continue
		}
		d.allowChecking[key] = true
		skip := map[string]bool{}
		for _, m := range s.ModelsOut {
			if m.RetryAfter.Time().After(at) {
				skip[m.Model] = true
			}
		}
		runtimeID, _, _ := strings.Cut(key, ":")
		job := checkJob{key: key, changedAt: s.ChangedAt, runtimeID: runtimeID, skip: skip, probe: d.allowProbe}
		if id := keyAccount(key); id != "" {
			missing = append(missing, job)
			continue
		}
		jobs = append(jobs, job)
	}
	if moved {
		d.saveAllowancesLocked()
	}
	d.allowMu.Unlock()
	if moved {
		d.tellAllowances()
	}
	for _, job := range missing {
		if p := d.accountProfile(job.runtimeID, keyAccount(job.key)); p != nil {
			job.account = p
			jobs = append(jobs, job)
			continue
		}
		log.Printf("availability check failed for %s: no account %s", job.runtimeID, keyAccount(job.key))
		d.finishAllowanceCheck(job.key, job.changedAt, false)
	}
	for _, job := range jobs {
		d.startAllowanceProbe(job)
	}
}

// startAllowanceProbe runs one check off the host's goroutines. When the host has stopped
// and the job does not start, the credential is free for the next look.
func (d *Daemon) startAllowanceProbe(job checkJob) {
	if !d.goJobAt("allowance check", callerSite(0), func() {
		ctx, cancel := context.WithTimeout(d.hostCtx(), allowanceProbeLimit)
		defer cancel()
		passed := false
		if job.probe != nil {
			passed = job.probe(ctx, job.runtimeID, job.account, job.skip)
		} else {
			passed = d.probeAllowance(ctx, job.runtimeID, job.account, job.skip)
		}
		d.finishAllowanceCheck(job.key, job.changedAt, passed)
	}) {
		d.clearAllowanceCheck(job.key)
	}
}

// finishAllowanceCheck applies one probe. A pass marks the credential available the way a
// turn that worked does, and raises cost.allowance_back with how "check". A fail keeps it
// out and moves retryAfter forward four hours, without moving changedAt. A result is
// dropped when changedAt moved while the probe ran.
func (d *Daemon) finishAllowanceCheck(key string, changedAt wire.Date, passed bool) {
	d.allowMu.Lock()
	delete(d.allowChecking, key)
	states := d.allowancesLocked()
	s, ok := states[key]
	if !ok || s.Status.Out == nil || s.ChangedAt != changedAt {
		d.allowMu.Unlock()
		return
	}
	if passed {
		t := now()
		s.Status = wire.AllowanceStateStatus{Available: &struct{}{}}
		s.Since, s.ChangedAt, s.RateLimitStreak = t, t, []wire.Date{}
		states[key] = s
		d.saveAllowancesLocked()
		d.allowMu.Unlock()
		d.raiseAllowanceBack(key, "check")
		d.allowanceBack(key)
		d.tellAllowances()
		return
	}
	retry := wire.DateOf(nowFunc().Add(retryWithoutATime))
	s.Status.Out.RetryAfter = &retry
	states[key] = s
	d.saveAllowancesLocked()
	d.allowMu.Unlock()
	d.tellAllowances()
}

func (d *Daemon) clearAllowanceCheck(key string) {
	d.allowMu.Lock()
	delete(d.allowChecking, key)
	d.allowMu.Unlock()
}

// probeAllowance is one short conversation in the daemon's own folder. It has no app
// tools. A runtime that advertises a mode is asked in plan, ask or read-only, and on the
// smallest model that is not still marked out.
func (d *Daemon) probeAllowance(ctx context.Context, runtimeID string, account *wire.AccountProfile, skip map[string]bool) bool {
	rt := runtimeByID(runtimeID)
	if rt == nil {
		log.Printf("availability check failed for %s: not a runtime this app knows", runtimeID)
		return false
	}
	launch, err := d.launchAs(rt, d.Store.Loc.Root, account)
	if err != nil {
		log.Printf("availability check failed for %s: %v", runtimeID, err)
		return false
	}
	sink := &probeListener{}
	meta := sessionMeta(runtimeID)
	s, err := acp.Start(ctx, launch, sink, nil, meta, meta, "", "")
	if err != nil {
		log.Printf("availability check failed for %s: %v", runtimeID, err)
		return false
	}
	defer s.Stop()
	offers := configOptions(s.NewResult.ConfigOptions)
	var chosen []string
	if id, value, hasMode, ok := readOnlyChoice(offers); hasMode {
		if !ok {
			log.Printf("availability check for %s: failed, no read-only mode to check in", runtimeID)
			return false
		}
		if _, err := s.SetOption(ctx, id, value); err != nil {
			log.Printf("availability check failed for %s: %v", runtimeID, err)
			return false
		}
		chosen = append(chosen, "mode "+value)
	}
	if id, value, ok := probeModel(offers, skip); ok {
		if _, err := s.SetOption(ctx, id, value); err != nil {
			log.Printf("availability check failed for %s: %v", runtimeID, err)
			return false
		}
		chosen = append(chosen, "model "+value)
	}
	resp, err := s.Prompt(ctx, []sdk.ContentBlock{sdk.TextBlock(allowanceProbePrompt)})
	if err != nil {
		log.Printf("availability check failed for %s: %v", runtimeID, err)
		return false
	}
	sink.mu.Lock()
	reply := sink.text.String()
	failure := sink.failure
	window := sink.window
	sink.mu.Unlock()
	failure = failure.supersededBy(failureIn(resp.Meta))
	if w := rateLimitIn(resp.Meta); w != nil {
		window = w
	}
	passed := allowanceCheckPassed(runtimeID, resp.StopReason, failure, window, reply)
	shown := strings.TrimSpace(reply)
	if len(shown) > 80 {
		shown = shown[:80]
	}
	word := "failed"
	if passed {
		word = "passed"
	}
	log.Printf("availability check for %s: %s (%s; reply %q)", runtimeID, word, strings.Join(chosen, ", "), shown)
	return passed
}

// allowanceCheckPassed is a probe that ended cleanly and answered OK. A warning is a retry
// the runtime is making, as on a turn, so it does not fail the check (#7713).
func allowanceCheckPassed(runtimeID string, stop sdk.StopReason, failure *sessionFailure, window *wire.RateLimitInfo, reply string) bool {
	if stop != sdk.StopReasonEndTurn || rateLimitRejected(window) {
		return false
	}
	// An error-severity typed failure, a recognised limit and paid extra usage all fail it.
	// A warning is not an error, and classifyLimit leaves it out.
	if classifyLimit(runtimeID, failure, window, nil, "", reply).kind != limitNone {
		return false
	}
	r := strings.ToLower(strings.TrimSpace(reply))
	return r == "ok" || r == "ok."
}

// probeListener hears the check's answer and refuses every tool and form.
type probeListener struct {
	mu      sync.Mutex
	text    strings.Builder
	failure *sessionFailure
	window  *wire.RateLimitInfo
}

func (l *probeListener) Update(n sdk.SessionNotification) { //nolint:gocritic // hugeParam: the interface sets this signature
	u := n.Update
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := u.AgentMessageChunk; c != nil && c.Content.Text != nil {
		l.text.WriteString(c.Content.Text.Text)
	}
	if u.SessionInfoUpdate != nil {
		l.failure = l.failure.supersededBy(failureIn(u.SessionInfoUpdate.Meta))
	}
	if u.UsageUpdate != nil {
		if w := rateLimitIn(u.UsageUpdate.Meta); w != nil {
			l.window = w
		}
	}
}

func (l *probeListener) Permission(context.Context, sdk.RequestPermissionRequest) string {
	return ""
}
func (l *probeListener) Served(string, string) {}
func (l *probeListener) Elicitation(context.Context, json.RawMessage) (string, map[string]any) {
	return "cancel", nil
}
func (l *probeListener) ElicitationComplete(string) {}

// probeChoice is one value of a select, with the words a check ranks.
type probeChoice struct {
	Value, Name, Description string
}

func selectChoices(raw wire.JSONValue) []probeChoice {
	var items []struct {
		Value       string `json:"value"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Options     []struct {
			Value       string `json:"value"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"options"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []probeChoice
	for _, it := range items {
		if it.Value != "" {
			out = append(out, probeChoice{it.Value, it.Name, it.Description})
		}
		for _, g := range it.Options {
			if g.Value != "" {
				out = append(out, probeChoice{g.Value, g.Name, g.Description})
			}
		}
	}
	return out
}

func modeToken(value string) string {
	if i := strings.LastIndex(value, "#"); i >= 0 {
		return value[i+1:]
	}
	return value
}

// readOnlyChoice is the first plan, ask or read-only mode. hasMode is false when the
// runtime advertises no mode, and the check then keeps the runtime's own mode. ok is
// false when it advertises a mode and none of those three is offered: the check does
// not prompt.
func readOnlyChoice(options []wire.ConfigOption) (id, value string, hasMode, ok bool) {
	mo := modeOption(options)
	if mo == nil {
		return "", "", false, true
	}
	for _, c := range selectChoices(mo.Options) {
		switch modeToken(c.Value) {
		case "plan", "ask", "read-only":
			return mo.ID, c.Value, true, true
		}
	}
	return "", "", true, false
}

func modelSelect(options []wire.ConfigOption) *wire.ConfigOption {
	for i := range options {
		o := &options[i]
		if o.Type == "select" && o.Category != nil && *o.Category == "model" {
			return o
		}
	}
	return nil
}

func modelRank(c probeChoice) (int, bool) {
	words := strings.ToLower(c.Name + " " + c.Value + " " + c.Description)
	for i, w := range smallModelWords {
		if strings.Contains(words, w) {
			return i, true
		}
	}
	return 0, false
}

// probeModel is the smallest offered model that skip does not hold. ok is false when
// none says it is small: the runtime's default stays.
func probeModel(options []wire.ConfigOption, skip map[string]bool) (id, value string, ok bool) {
	mo := modelSelect(options)
	if mo == nil {
		return "", "", false
	}
	best, rank := "", len(smallModelWords)
	for _, c := range selectChoices(mo.Options) {
		if skip[c.Value] {
			continue
		}
		n, matched := modelRank(c)
		if matched && n < rank {
			best, rank, id = c.Value, n, mo.ID
		}
	}
	if best == "" {
		return "", "", false
	}
	return id, best, true
}
