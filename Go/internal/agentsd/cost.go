package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/boundmap"
	"github.com/agentloops-dev/agent-loops/Go/internal/modelprices"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// What the work costs, as the Swift host keeps it: <root>/spend.json (SpendLedger: each
// day's spend by currency and tokens, seven days, never a history), the person's limits in
// <settings>/limits.json (LimitStore, read again when it changes, failing closed when it
// cannot be read), and <root>/usage-history.json (UsageLedger: 168 hours and 90 days of
// cost and tokens per runtime, for the charts). A day is the host's own local day.

const (
	spendDaysKept  = 7
	usageHoursKept = 168
	usageDaysKept  = 90
)

type spendFile struct {
	Days   map[string]map[string]float64 `json:"days"`
	Tokens map[string]int64              `json:"tokens,omitempty"`
}

type usageFile struct {
	Days  map[string]map[string]wire.UsageBucket `json:"days"`
	Hours map[string]map[string]wire.UsageBucket `json:"hours"`
	Now   string                                 `json:"now"`
}

type costBook struct {
	costMu    sync.Mutex
	spend     *spendFile
	spendNote string
	usage     *usageFile
	// reader's running total of a session's cost, by currency (usage_update says a total)
	sessionCost map[wire.UUID]map[string]float64
	held        map[wire.UUID]bool // agents whose queue waits for a limit, told once
	lastSeenDay string
}

func dayStamp(t time.Time) string  { return t.Local().Format("2006-01-02") }
func hourStamp(t time.Time) string { return t.Local().Format("2006-01-02T15") }

// zoneName is the IANA name of the zone those stamps are in, sent with the histories so a
// viewer in another zone can put each hour in its own day (#1267): TZ when it names one,
// else what /etc/localtime links to, else UTC when the clock is UTC. Nil when none can be
// named, and a viewer reads the stamps as its own.
var zoneName = sync.OnceValue(func() *string { return namedZone(os.LookupEnv, os.Readlink, time.Now) })

func namedZone(env func(string) (string, bool), readlink func(string) (string, error), now func() time.Time) *string {
	fromPath := func(p string) string {
		if i := strings.LastIndex(p, "zoneinfo/"); i >= 0 {
			return p[i+len("zoneinfo/"):]
		}
		return ""
	}
	name := ""
	if tz, ok := env("TZ"); ok {
		tz = strings.TrimPrefix(tz, ":")
		switch {
		case tz == "":
			name = "UTC"
		case strings.HasPrefix(tz, "/"):
			name = fromPath(tz)
		default:
			if _, err := time.LoadLocation(tz); err == nil {
				name = tz
			}
		}
	} else if link, err := readlink("/etc/localtime"); err == nil {
		name = fromPath(link)
	}
	if name == "" {
		if _, offset := now().Zone(); offset == 0 {
			name = "UTC"
		}
	}
	if name == "" {
		return nil
	}
	return &name
}

func (d *Daemon) spendPath() string  { return filepath.Join(d.Store.Loc.Root, "spend.json") }
func (d *Daemon) usagePath() string  { return filepath.Join(d.Store.Loc.Root, "usage-history.json") }
func (d *Daemon) limitsPath() string { return filepath.Join(d.SettingsDir, "limits.json") }

// readStore is StoreFile.load: a file that cannot be read is set aside, and its absence
// is the empty value; it says what was set aside.
func readStore(path string, v any, meaning string) string {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err == nil && diskjson.Unmarshal(b, v) == nil {
		return ""
	}
	aside := fmt.Sprintf("%s.unreadable-%d", path, time.Now().Unix())
	if err := os.Rename(path, aside); err != nil {
		log.Printf("%s: could not set it aside: %v", filepath.Base(path), err)
	}
	store.TrimSetAsides(path)
	log.Printf("%s: unreadable, %s; kept as %s", filepath.Base(path), meaning, filepath.Base(aside))
	return filepath.Base(path) + " could not be read, so it was set aside as " + filepath.Base(aside) + "."
}

// writeStore writes a store whole. Each call declares its store.
func writeStore(path string, v any) error {
	b, err := diskjson.Marshal(v)
	if err != nil {
		return err
	}
	// store-bounds: not a store: each call of writeStore declares its own
	return store.WriteAtomically(path, b, 0o644)
}

// The spend ledger, under costMu.

func (d *Daemon) spendLocked() *spendFile {
	if d.spend == nil {
		d.spend = &spendFile{}
		d.spendNote = readStore(d.spendPath(), d.spend, "today's spend starts again from nothing")
		if d.spendNote != "" {
			d.spendNote += " Today's spend may be under-counted."
		}
		if d.spend.Days == nil {
			d.spend.Days = map[string]map[string]float64{}
		}
		if d.spend.Tokens == nil {
			d.spend.Tokens = map[string]int64{}
		}
		boundSpend(d.spend)
	}
	return d.spend
}

// keepSince drops each key of a day or hour stamp older than oldest (#3686): a store is
// bounded by age, so a quiet machine keeps no old data and a busy one loses none of the
// days it keeps. Then at most n keys stay, and the one being written: a key from a clock
// that was set ahead is never older than oldest, so the count still bounds it. It says how
// many keys went.
func keepSince[V any](m map[string]V, oldest string, n int, keep string) int {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	gone := 0
	for i, k := range keys {
		if k != keep && (k < oldest || i < len(keys)-n) {
			delete(m, k)
			gone++
		}
	}
	return gone
}

// oldestDay and oldestHour are the first stamps that a store of n days or hours keeps at
// now: today is one of the n days, this hour one of the n hours.
func oldestDay(now time.Time, n int) string { return dayStamp(now.AddDate(0, 0, -(n - 1))) }
func oldestHour(now time.Time, n int) string {
	return hourStamp(now.Add(-time.Duration(n-1) * time.Hour))
}

// pruneSpend bounds spend.json to its days.
func pruneSpend(s *spendFile, now time.Time) int {
	today, oldest := dayStamp(now), oldestDay(now, spendDaysKept)
	return keepSince(s.Days, oldest, spendDaysKept, today) + keepSince(s.Tokens, oldest, spendDaysKept, today)
}

// pruneUsage bounds usage-history.json to its hours and days.
func pruneUsage(u *usageFile, now time.Time) int {
	return keepSince(u.Hours, oldestHour(now, usageHoursKept), usageHoursKept, hourStamp(now)) +
		keepSince(u.Days, oldestDay(now, usageDaysKept), usageDaysKept, dayStamp(now))
}

func (d *Daemon) flushSpendLocked() {
	s := d.spendLocked()
	pruneSpend(s, nowFunc())
	// store-bounds: kind=time series; count=7; size=4KiB a day; age=7d; applied=write (a currency past 16 goes on "other") and hourly sweep
	if err := writeStore(d.spendPath(), s); err != nil {
		log.Printf("spend.json: could not save: %v", err)
	}
}

// The usage history, under costMu.

func (d *Daemon) usageLocked() *usageFile {
	if d.usage == nil {
		d.usage = &usageFile{}
		readStore(d.usagePath(), d.usage, "the usage charts start again")
		if d.usage.Days == nil {
			d.usage.Days = map[string]map[string]wire.UsageBucket{}
		}
		if d.usage.Hours == nil {
			d.usage.Hours = map[string]map[string]wire.UsageBucket{}
		}
		boundUsage(d.usage)
	}
	return d.usage
}

func addBucket(m map[string]map[string]wire.UsageBucket, key, runtime string, add *wire.UsageBucket) {
	if m[key] == nil {
		m[key] = map[string]wire.UsageBucket{}
	}
	addRow(m[key], runtime, periodRows, *add, sumUsage)
}

// sumUsage is b and add together, in maps of its own.
func sumUsage(b, add wire.UsageBucket) wire.UsageBucket { //nolint:gocritic // hugeParam: the function is used as a value of this type
	b.Cost = maps.Clone(b.Cost)
	if b.Cost == nil {
		b.Cost = map[string]float64{}
	}
	for c, v := range add.Cost {
		boundmap.AddMoney(b.Cost, c, v)
	}
	b.InputTokens += add.InputTokens
	b.OutputTokens += add.OutputTokens
	b.ThoughtTokens += add.ThoughtTokens
	b.CachedReadTokens += add.CachedReadTokens
	b.CachedWriteTokens += add.CachedWriteTokens
	b.Turns += add.Turns
	b.UnpricedTurns += add.UnpricedTurns
	b.EstimatedCost = addEstimated(b.EstimatedCost, add.EstimatedCost)
	b.EstimatedTurns = addCount(b.EstimatedTurns, add.EstimatedTurns)
	return b
}

// addEstimated is the estimated part of two sums of cost (#5524), in a map of its own; nil
// when neither has one.
func addEstimated(to, add map[string]float64) map[string]float64 {
	if len(add) == 0 {
		return to
	}
	out := maps.Clone(to)
	if out == nil {
		out = map[string]float64{}
	}
	for c, v := range add {
		boundmap.AddMoney(out, c, v)
	}
	return out
}

// addSeconds is two optional sums of seconds added (#10459); nil when neither is.
func addSeconds(to, add *float64) *float64 {
	if add == nil {
		return to
	}
	n := *add
	if to != nil {
		n += *to
	}
	return &n
}

// addCount is two optional counts added; nil when neither is.
func addCount(to, add *int64) *int64 {
	if add == nil {
		return to
	}
	n := *add
	if to != nil {
		n += *to
	}
	return &n
}

func (d *Daemon) recordUsageLocked(runtime string, add wire.UsageBucket) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	u := d.usageLocked()
	hour := hourStamp(time.Now())
	addBucket(u.Hours, hour, runtime, &add)
	addBucket(u.Days, hour[:10], runtime, &add)
	pruneUsage(u, nowFunc())
	u.Now = ""
	d.saveUsageLocked()
}

func (d *Daemon) saveUsageLocked() {
	// store-bounds: kind=time series; count=258; size=128KiB an hour or a day; age=90d; applied=write (a runtime past 32 goes on "other") and hourly sweep
	if err := writeStore(d.usagePath(), d.usageLocked()); err != nil {
		log.Printf("usage-history.json: could not save: %v", err)
	}
}

// The limits: your layer's budgets rule (#2957, FR-002), moved from limits.json on the
// first start (FR-012) and not read again. limitsLocked keeps its name for its many
// callers under costMu, but needs no lock itself: yourPolicyRules is lock-free once warmed
// (WarmYourPolicy), so there is no risk of a lock-order deadlock with policy/setYours
// (which takes yoursMu, then this package's costMu through policyChanged -> tellCost).
func (d *Daemon) limitsLocked() wire.CostLimits {
	r := d.yourPolicyRules().Budgets
	if r == nil {
		return wire.CostLimits{}
	}
	return wire.CostLimits{PerAgent: r.PerAgent, Daily: r.Daily, PerAgentTokens: r.PerAgentTokens, DailyTokens: r.DailyTokens}
}

// costStateLocked is currentCostState.
func (d *Daemon) costStateLocked() wire.CostState {
	limits := d.limitsLocked()
	s := d.spendLocked()
	today := dayStamp(time.Now())
	spent := map[string]float64{}
	for c, v := range s.Days[today] {
		spent[c] = v
	}
	st := wire.CostState{Limits: limits, Today: spent, Day: today, TokensToday: s.Tokens[today]}
	// The organisation's budgets over the person's own limits (#998, FR-016).
	if p := d.orgPolicy(); p != nil {
		if org := d.orgBudgets(p); org != nil {
			st.Organisation = org
			st.SetBy = setBy(orgLayerRef(p), "budgets", budgetWords(*org))
		}
	}
	// The budgets at a warning or reached that cover the person's work (#5523).
	st.Budgets = d.budgetNotices(time.Now())
	var notes []string
	for _, n := range []string{d.spendNote} {
		if n != "" {
			notes = append(notes, n)
		}
	}
	if len(notes) > 0 {
		n := strings.Join(notes, " ")
		st.Note = &n
	}
	return st
}

func (d *Daemon) costState() wire.CostState {
	d.costMu.Lock()
	defer d.costMu.Unlock()
	return d.costStateLocked()
}

func (d *Daemon) tellCost() { Broadcast(d, wire.NotifyCostChanged, d.costState()) }

// forgetAgentInMemory lets go of what is held in memory for an agent while it runs, when it
// is archived or deleted (#3650): its session's running cost, its views' calls and its undo
// notes. A
// session that runs again starts its running total afresh, as after a restart.
func (d *Daemon) forgetAgentInMemory(id wire.UUID) {
	d.costMu.Lock()
	delete(d.sessionCost, id)
	d.costMu.Unlock()
	d.viewMu.Lock()
	delete(d.viewCalls, id)
	delete(d.viewContexts, id)
	d.viewMu.Unlock()
	d.undoNotes.forget(id)
}

// bankSessionCost is DaemonCore.bank: a usage_update's cost is the session's running
// total, so what is new is what it rose by.
func (d *Daemon) bankSessionCost(id wire.UUID, c wire.Cost) {
	if c.Amount == 0 || c.Currency == "" {
		return
	}
	d.costMu.Lock()
	if d.sessionCost == nil {
		d.sessionCost = map[wire.UUID]map[string]float64{}
	}
	if d.sessionCost[id] == nil {
		d.sessionCost[id] = map[string]float64{}
	}
	prev := d.sessionCost[id][c.Currency]
	added := c.Amount
	if c.Amount >= prev {
		added = c.Amount - prev
	}
	d.sessionCost[id][c.Currency] = c.Amount
	if added <= 0 {
		d.costMu.Unlock()
		return
	}
	s := d.spendLocked()
	today := dayStamp(time.Now())
	if s.Days[today] == nil {
		s.Days[today] = map[string]float64{}
	}
	boundmap.AddMoney(s.Days[today], c.Currency, added)
	d.flushSpendLocked()
	a := d.Store.Agent(id)
	runtime := ""
	if a != nil {
		runtime = a.RuntimeID
	}
	d.recordUsageLocked(runtime, wire.UsageBucket{Cost: map[string]float64{c.Currency: added}})
	at := time.Now()
	d.costMu.Unlock()
	d.bankCharge(a, runtime, at, wire.LineageCost{Cost: map[string]float64{c.Currency: added}}, false)
	d.change(id, func(a *wire.Agent) {
		to := map[string]float64{}
		for k, v := range a.CostToDate {
			to[k] = v
		}
		to[c.Currency] += added
		a.CostToDate = to
	})
	d.tellCost()
}

// limitTokens is TurnUsage.limitTokens: fresh input and output, no cache reads or thoughts.
// With no provider-side relay count, limits use the runtime's reported usage.
func limitTokens(u wire.TurnUsage) int64 {
	read, write, thought := int64(0), int64(0), int64(0)
	if u.CachedReadTokens != nil {
		read = *u.CachedReadTokens
	}
	if u.CachedWriteTokens != nil {
		write = *u.CachedWriteTokens
	}
	if u.ThoughtTokens != nil {
		thought = *u.ThoughtTokens
	}
	fresh := u.InputTokens + write
	if read > 0 && read <= u.InputTokens && (u.TotalTokens == u.InputTokens+u.OutputTokens || u.TotalTokens == u.InputTokens+u.OutputTokens+thought) {
		fresh = u.InputTokens - read
	}
	return max(0, fresh+u.OutputTokens)
}

// estimateTurnUSD is a turn's tokens at its model's list price (#5524), in US dollars:
// fresh input, cache reads and writes, and output with thoughts when the runtime counts them
// apart. False when the model is not in the table or the turn has no tokens. It is not
// counted against a dollar budget (spend.json): a budget counts what a runtime reports, and
// the token budget holds a runtime that reports none (spec 998).
func estimateTurnUSD(model string, u wire.TurnUsage) (float64, bool) {
	p, ok := modelprices.Lookup(model)
	if !ok {
		return 0, false
	}
	read, write, thought := int64(0), int64(0), int64(0)
	if u.CachedReadTokens != nil {
		read = *u.CachedReadTokens
	}
	if u.CachedWriteTokens != nil {
		write = *u.CachedWriteTokens
	}
	if u.ThoughtTokens != nil {
		thought = *u.ThoughtTokens
	}
	// Input counts the cache reads when the total says so, as limitTokens reads it.
	fresh := u.InputTokens
	if read > 0 && read <= u.InputTokens && (u.TotalTokens == u.InputTokens+u.OutputTokens || u.TotalTokens == u.InputTokens+u.OutputTokens+thought) {
		fresh = u.InputTokens - read
	}
	output := u.OutputTokens
	if thought > 0 && u.TotalTokens == u.InputTokens+u.OutputTokens+thought {
		output += thought
	}
	if fresh+read+write+output <= 0 {
		return 0, false
	}
	return p.USD(fresh, read, write, output), true
}

// bankTurnUsage is finishTurn's banking: the turn's tokens on the agent, the day and the
// charts.
func (d *Daemon) bankTurnUsage(id wire.UUID, u wire.TurnUsage) {
	a := d.Store.Agent(id)
	if a == nil {
		return
	}
	priced := !(len(a.CostToDate) == 0 && u.Cost == nil && (a.Usage == nil || a.Usage.Cost == nil))
	counted := limitTokens(u)
	d.costMu.Lock()
	if counted > 0 {
		s := d.spendLocked()
		s.Tokens[dayStamp(time.Now())] += counted
		d.flushSpendLocked()
	}
	b := wire.UsageBucket{Cost: map[string]float64{}, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, Turns: 1}
	if u.ThoughtTokens != nil {
		b.ThoughtTokens = *u.ThoughtTokens
	}
	if u.CachedReadTokens != nil {
		b.CachedReadTokens = *u.CachedReadTokens
	}
	if u.CachedWriteTokens != nil {
		b.CachedWriteTokens = *u.CachedWriteTokens
	}
	var estimated *int64
	if !priced {
		// Tokens and no price (Codex, OpenCode, Copilot): the model's list price, marked
		// Estimated (#5524). A model the table lacks stays not priced.
		if usd, ok := estimateTurnUSD(agentModel(a), u); ok {
			b.Cost["USD"] = usd
			b.EstimatedCost = map[string]float64{"USD": usd}
			one := int64(1)
			b.EstimatedTurns, estimated = &one, &one
		} else {
			b.UnpricedTurns = 1
		}
	}
	d.recordUsageLocked(a.RuntimeID, b)
	at := time.Now()
	d.addReport(a, a.RuntimeID, at, wire.UsageRollupRow{Route: u.Route, InputTokens: b.InputTokens,
		OutputTokens: b.OutputTokens, ThoughtTokens: b.ThoughtTokens, CachedReadTokens: b.CachedReadTokens,
		CachedWriteTokens: b.CachedWriteTokens, Turns: b.Turns, UnpricedTurns: b.UnpricedTurns, LimitTokens: &counted,
		EstimatedTurns: estimated})
	d.costMu.Unlock()
	if len(b.EstimatedCost) > 0 {
		d.bankCharge(a, a.RuntimeID, at, wire.LineageCost{Cost: b.EstimatedCost}, true)
	}
	d.bankWork(a, wire.LineageCost{Cost: map[string]float64{}, InputTokens: b.InputTokens, OutputTokens: b.OutputTokens,
		LimitTokens: &counted, Turns: 1})
	d.change(id, func(a *wire.Agent) {
		a.LastTurnUsage = &u
		if counted > 0 {
			n := counted
			if a.TokensToDate != nil {
				n += *a.TokensToDate
			}
			a.TokensToDate = &n
		}
	})
	if counted > 0 {
		d.tellCost()
		// An org account's row says its tokens today (#999, FR-025).
		if reportRoute(a) != "" {
			d.tellAllowances()
		}
	}
}

// usageHistory is usage/history: bounded, and saying the host's hour.
func (d *Daemon) usageHistory() wire.UsageHistory {
	d.costMu.Lock()
	defer d.costMu.Unlock()
	u := d.usageLocked()
	pruneUsage(u, nowFunc())
	h := wire.UsageHistory{Hours: map[string]map[string]wire.UsageBucket{}, Days: map[string]map[string]wire.UsageBucket{}, Now: hourStamp(time.Now()), TimeZone: zoneName()}
	for k, v := range u.Hours {
		h.Hours[k] = v
	}
	for k, v := range u.Days {
		h.Days[k] = v
	}
	return h
}

// setLimits is cost/setLimits: a key absent leaves its limit; null takes it away; zero is
// a limit.
func (d *Daemon) setLimits(raw json.RawMessage) (wire.CostState, error) {
	var keys map[string]json.RawMessage
	if len(raw) > 0 && json.Unmarshal(raw, &keys) != nil {
		return wire.CostState{}, Invalid("cost/setLimits: the limits are not an object")
	}
	// cost/setLimits is the old way to change the person's own budgets (#2957); it now
	// writes your layer (policy-yours.json) instead of limits.json, which is not read again
	// (FR-012). Kept so an older client, or the window before slice 4 ships Agents ▸ Policy,
	// still changes the limit it shows, not a method it cannot reach any more.
	var budgets wire.PolicyRuleBudgets
	var err error
	cost := func(k string, to **wire.Cost) {
		v, ok := keys[k]
		if !ok || err != nil {
			return
		}
		if string(v) == "null" {
			*to = nil
			return
		}
		var c wire.Cost
		if e := json.Unmarshal(v, &c); e != nil {
			err = Invalid("cost/setLimits: %s: %v", k, e)
			return
		}
		*to = &c
	}
	count := func(k string, to **int64) {
		v, ok := keys[k]
		if !ok || err != nil {
			return
		}
		if string(v) == "null" {
			*to = nil
			return
		}
		var n int64
		if e := json.Unmarshal(v, &n); e != nil {
			err = Invalid("cost/setLimits: %s: %v", k, e)
			return
		}
		*to = &n
	}
	saveErr := d.editYoursLocked(func(rules *wire.PolicyRules) error {
		if rules.Budgets != nil {
			budgets = *rules.Budgets
		}
		cost("perAgent", &budgets.PerAgent)
		cost("daily", &budgets.Daily)
		count("perAgentTokens", &budgets.PerAgentTokens)
		count("dailyTokens", &budgets.DailyTokens)
		if err != nil {
			return err
		}
		rules.Budgets = &budgets
		if budgets == (wire.PolicyRuleBudgets{}) {
			rules.Budgets = nil
		}
		return nil
	})
	if saveErr != nil {
		if _, ok := saveErr.(*Error); ok {
			return wire.CostState{}, saveErr
		}
		return wire.CostState{}, &Error{Code: wire.FailureCouldNotSave, Message: "The spending limit could not be saved: " + saveErr.Error()}
	}
	st := d.costState()
	Broadcast(d, wire.NotifyCostChanged, st)
	// A limit raised lets what waited go now.
	d.drainHeld()
	return st, nil
}

func (d *Daemon) registerCost() {
	On(d, wire.CallCostState, func(ctx context.Context, c *Client, _ wire.Empty) (wire.CostState, error) { return d.costState(), nil })
	d.handlers[wire.CallCostSetLimits.Name] = func(ctx context.Context, c *Client, raw json.RawMessage) (any, error) {
		return d.setLimits(raw)
	}
	On(d, wire.CallUsageHistory, func(ctx context.Context, c *Client, _ wire.Empty) (wire.UsageHistory, error) {
		return d.usageHistory(), nil
	})
	On(d, wire.CallAgentsCharge, d.chargeSession)
	On(d, wire.CallUsageSpend, func(_ context.Context, _ *Client, r wire.SpendRequest) (wire.SpendBreakdown, error) {
		return d.localSpend(r, time.Now())
	})
	d.registerProjectUsage()
	On(d, wire.CallTimeHistory, func(ctx context.Context, c *Client, _ wire.Empty) (wire.TimeHistory, error) {
		h := d.timeHistory()
		// How long PRs waited for the person (#4553), for Reports ▸ Time.
		h.ApprovalWait = d.approvalWait()
		return h, nil
	})
	On(d, wire.CallVelocityHistory, func(ctx context.Context, c *Client, r wire.ProjectScope) (wire.VelocityHistory, error) {
		return d.velocityHistory(nowFunc(), d.scopeRepos(r)), nil
	})
	On(d, wire.CallCycletimeHistory, func(ctx context.Context, c *Client, r wire.ProjectScope) (wire.CycleTimeHistory, error) {
		return d.cycletimeHistory(nowFunc(), d.scopeRepos(r)), nil
	})
	On(d, wire.CallFollowonHistory, func(ctx context.Context, c *Client, r wire.ProjectScope) (wire.FollowOnHistory, error) {
		return d.followonHistory(nowFunc(), d.scopeRepos(r)), nil
	})
	On(d, wire.CallAchievementsState, func(ctx context.Context, c *Client, _ wire.Empty) (wire.Achievements, error) {
		return d.achievements(), nil
	})
}
