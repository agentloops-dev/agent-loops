package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Ask for More (#3262, spec 998 FR-019): a person at the organisation's budget asks an admin
// to raise it for today (UTC). An admin sees the request on Console ▸ Requests, and raises it
// with policy/raise or refuses it with policy/refuseMore.
//
// At a Budget (#5528, spec #5519 question 4): a person whose turn a Stop budget refused asks
// for an amount more of that budget, with a reason. Its holder answers on the web (the
// budget's holder, else its cost centre's holders, else the admins): policy/raise with the
// request and an amount approves that much more until the budget's period ends, and
// policy/refuseMore refuses it. A raised request is the budget change: it counts on top of the
// budget's amount in its period, so a stop it lifts is lifted on every machine.
//
// The store, with a bound: v1/policy/requests/<id>.json, one a person a UTC day (the id is
// of the day and the person) and one a person a budget a day, at most 1000 in all. A
// request of an earlier day, or a budget's of an ended period, goes when the requests are next
// read, as a raise does.

const (
	// store-bounds: kind=document; count=1000; size=8KiB a record; age=32d; applied=on write, refused past the count, the reason and names cut to size, on read and hourly
	policyRequestsPrefix = "v1/policy/requests/"
	policyRequestsMost   = 1000
	// The most a request keeps of a name and of its reason.
	askNameMost = 200
	askWhyMost  = 500
)

// budgetRequestID is the one request a person may have on a day.
func budgetRequestID(day, user string) string {
	sum := sha256.Sum256([]byte(day + "\x00" + user))
	return hex.EncodeToString(sum[:12])
}

// boundedBudgetRequest is a request's record, within its largest size (#7249): the names are
// cut, and then the reason until the rest fits, so a request can always be answered.
func boundedBudgetRequest(r *wire.BudgetRequest) ([]byte, error) {
	r.UserName, r.DecidedBy = cut(r.UserName, askNameMost), cutOptional(r.DecidedBy, askNameMost)
	for most := askWhyMost; ; most /= 2 {
		r.Why = cutOptional(r.Why, most)
		data, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		if err = fitsRecord("The request", data, requestMostBytes); err == nil || most == 0 {
			return data, err
		}
	}
}

// policySelfAudited are the policy calls that write their own entry, naming whose budget and
// how much: policy/raise raises a person's budget a day or a budget's period (#5528).
var policySelfAudited = methodSet("policy/raise")

// budgetAskID is the one request a person may have of a budget on a day (#5528).
func budgetAskID(day, budget, user string) string {
	return budgetRequestID(day+"\x00"+budget, user)
}

// requestLive says whether a request can still be answered and is kept: a person's of today,
// a budget's until its period ends.
func requestLive(r *wire.BudgetRequest, now time.Time) bool {
	if r.Budget != nil {
		return r.Until != nil && now.Before(r.Until.Time())
	}
	return r.Day == now.UTC().Format(time.DateOnly)
}

func budgetRequestKey(id string) string { return policyRequestsPrefix + id + ".json" }

// budgetRequests is the live requests, oldest first: today's, and the budgets' of their
// period. Those that ended, and a removed person's, are deleted.
func (s *Service) budgetRequests(ctx context.Context, now time.Time) ([]wire.BudgetRequest, error) {
	keys, err := s.cfg.Store.List(ctx, policyRequestsPrefix)
	if err != nil {
		return nil, fail(storeUnavailable, "The requests could not be read: %v", err)
	}
	out := []wire.BudgetRequest{}
	for _, k := range keys {
		object, err := s.cfg.Store.Get(ctx, k.Key)
		if err != nil {
			return nil, fail(storeUnavailable, "A request could not be read: %v", err)
		}
		var r wire.BudgetRequest
		if object == nil || json.Unmarshal(object.Data, &r) != nil {
			continue
		}
		if p := s.records.Person(r.User); !requestLive(&r, now) || p != nil && p.IsRemoved() {
			_ = s.cfg.Store.Delete(ctx, k.Key)
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// askForMore is policy/askForMore. Asking again the same day answers the request already
// made, whatever its state, so a refusal is not asked again and again.
func (s *Service) askForMore(ctx context.Context, actor wire.AuditActor, ask wire.PolicyAskForMore, now time.Time) (wire.BudgetRequest, error) {
	if ask.Budget != nil {
		return s.askForMoreOf(ctx, actor, ask, now)
	}
	kept, err := s.readPolicy(ctx)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if b := kept.policy; b == nil || b.Budgets == nil || b.Budgets.Daily == nil && b.Budgets.DailyTokens == nil {
		return wire.BudgetRequest{}, fail(invalidParams, "Your organisation sets no budget a day to raise.")
	}
	all, err := s.budgetRequests(ctx, now)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	day := now.UTC().Format(time.DateOnly)
	id := budgetRequestID(day, actor.User)
	for i := range all {
		r := &all[i]
		if r.ID == id {
			return *r, nil
		}
	}
	if len(all) >= policyRequestsMost {
		return wire.BudgetRequest{}, fail(invalidParams, "Too many requests wait for an admin. Try again later.")
	}
	r := wire.BudgetRequest{ID: id, User: actor.User, UserName: s.shownPerson(actor.User), Day: day, At: dateOf(now),
		Why: cutOptional(ask.Why, askWhyMost), State: wire.BudgetRequestStateWaiting}
	data, err := boundedBudgetRequest(&r)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if _, err := s.cfg.Store.Put(ctx, budgetRequestKey(id), data, store.Absent); err != nil {
		if store.IsConflict(err) {
			// Asked twice at once: the first one stands.
			return s.budgetRequest(ctx, id)
		}
		return wire.BudgetRequest{}, fail(storeUnavailable, "The request could not be kept: %v", err)
	}
	s.tellAdmins(wire.NotifyControlBudgetRequested.Name, r)
	s.auditAs(actor, "policy/askedForMore", "today's budget for "+r.UserName)
	return r, nil
}

// askForMoreOf is policy/askForMore at a Budget (#5528): an amount more of it, with a reason,
// to its holders. Asking again the same day answers the request already made.
func (s *Service) askForMoreOf(ctx context.Context, actor wire.AuditActor, ask wire.PolicyAskForMore, now time.Time) (wire.BudgetRequest, error) {
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	i := slices.IndexFunc(policy.Budgets, func(b wire.Budget) bool { return b.ID == *ask.Budget })
	if i < 0 {
		return wire.BudgetRequest{}, fail(invalidParams, "There is no such budget to ask more of.")
	}
	b := policy.Budgets[i]
	amount := deref(ask.Amount)
	if math.IsNaN(amount) || amount <= 0 || amount > mostBudgetUSD {
		return wire.BudgetRequest{}, fail(invalidParams, "Ask for more than 0 and at most %d.", mostBudgetUSD)
	}
	all, err := s.budgetRequests(ctx, now)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	day := now.UTC().Format(time.DateOnly)
	id := budgetAskID(day, b.ID, actor.User)
	for j := range all {
		r := &all[j]
		if r.ID == id {
			return *r, nil
		}
	}
	if len(all) >= policyRequestsMost {
		return wire.BudgetRequest{}, fail(invalidParams, "Too many requests wait for an answer. Try again later.")
	}
	_, until := budgetPeriod(&b, now)
	untilDate := wire.DateOf(until)
	r := wire.BudgetRequest{ID: id, User: actor.User, UserName: s.shownPerson(actor.User), Day: day, At: dateOf(now),
		Why: cutOptional(ask.Why, askWhyMost), State: wire.BudgetRequestStateWaiting,
		Budget: optional(b.ID), BudgetName: optional(cut(s.budgetName(&b, centres), askNameMost)), Currency: optional(b.Currency),
		Amount: optional(amount), Until: &untilDate}
	data, err := boundedBudgetRequest(&r)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if _, err := s.cfg.Store.Put(ctx, budgetRequestKey(id), data, store.Absent); err != nil {
		if store.IsConflict(err) {
			return s.budgetRequest(ctx, id)
		}
		return wire.BudgetRequest{}, fail(storeUnavailable, "The request could not be kept: %v", err)
	}
	s.tellAnswerers(&r, policy, centres)
	s.auditAs(actor, "policy/askedForMore", askTarget(&r, amount))
	return r, nil
}

// askTarget is a budget request in the audit: "$500 more of Platform's budget for Sam".
func askTarget(r *wire.BudgetRequest, amount float64) string {
	return moneyWords(amount, deref(r.Currency)) + " more of " + deref(r.BudgetName) + "'s budget for " + r.UserName
}

// budgetAnswerers is who answers a request of a budget: its holder; else, for a cost centre's,
// the centre's holders; else nobody named, and the admins answer.
func budgetAnswerers(budget string, policy wire.ReportPolicy, centres wire.CostCentres) []string {
	i := slices.IndexFunc(policy.Budgets, func(b wire.Budget) bool { return b.ID == budget })
	if i < 0 {
		return nil
	}
	b := policy.Budgets[i]
	if b.Holder != nil {
		return []string{*b.Holder}
	}
	if b.Scope == wire.BudgetScopeCentre {
		for _, c := range centres.Centres {
			if c.ID == deref(b.Of) {
				return c.Holders
			}
		}
	}
	return nil
}

// canAnswer says whether a person answers a request: an admin a person's budget a day; a
// budget's holders theirs, and the admins those with no holder who is still here.
func (s *Service) canAnswer(user string, r *wire.BudgetRequest, policy wire.ReportPolicy, centres wire.CostCentres) bool {
	if r.Budget == nil {
		return s.isAdmin(user)
	}
	holders := s.liveHolders(budgetAnswerers(*r.Budget, policy, centres))
	if len(holders) == 0 {
		return s.isAdmin(user)
	}
	return slices.Contains(holders, user)
}

// liveHolders is the holders who are people here, not removed.
func (s *Service) liveHolders(holders []string) []string {
	return slices.DeleteFunc(slices.Clone(holders), func(h string) bool {
		p := s.records.Person(h)
		return p == nil || p.IsRemoved()
	})
}

// tellAnswerers tells who answers a request that it was asked or answered: the admins for a
// person's budget a day or a budget with no holder, else the budget's holders.
func (s *Service) tellAnswerers(r *wire.BudgetRequest, policy wire.ReportPolicy, centres wire.CostCentres) {
	var holders []string
	if r.Budget != nil {
		holders = s.liveHolders(budgetAnswerers(*r.Budget, policy, centres))
	}
	if len(holders) == 0 {
		s.tellAdmins(wire.NotifyControlBudgetRequested.Name, *r)
		return
	}
	for _, h := range holders {
		s.router.TellPerson(h, wire.NotifyControlBudgetRequested.Name, *r)
	}
}

// budgetRaised is how much more each budget's holders approved for its period that is now
// (#5528): the raised requests of each budget id, live.
func (s *Service) budgetRaised(ctx context.Context, budgets []wire.Budget, now time.Time) (map[string]float64, error) {
	all, err := s.budgetRequests(ctx, now)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for k := range all {
		r := &all[k]
		if r.Budget == nil || r.State != wire.BudgetRequestStateRaised || r.Granted == nil {
			continue
		}
		i := slices.IndexFunc(budgets, func(b wire.Budget) bool { return b.ID == *r.Budget })
		if i < 0 {
			continue
		}
		// Only for the period it was asked in: a period that ended took it with it.
		if _, until := budgetPeriod(&budgets[i], now); r.Until != nil && r.Until.Time().Equal(until) && deref(r.Currency) == budgets[i].Currency {
			out[*r.Budget] += *r.Granted
		}
	}
	return out, nil
}

func (s *Service) budgetRequest(ctx context.Context, id string) (wire.BudgetRequest, error) {
	object, err := s.cfg.Store.Get(ctx, budgetRequestKey(id))
	if err != nil {
		return wire.BudgetRequest{}, fail(storeUnavailable, "The request could not be read: %v", err)
	}
	var r wire.BudgetRequest
	if object == nil || json.Unmarshal(object.Data, &r) != nil {
		return wire.BudgetRequest{}, fail(invalidParams, "There is no such request.")
	}
	return r, nil
}

// answerBudgetRequest keeps an admin's answer to a waiting request: refused, or raised to
// what the raise says. A request answered already says so.
func (s *Service) answerBudgetRequest(ctx context.Context, actor wire.AuditActor, id string, raise *wire.BudgetRaise,
	now time.Time) (wire.BudgetRequest, error) {
	r, err := s.settleRequest(ctx, actor, id, now, func(r *wire.BudgetRequest) error {
		if r.Budget != nil {
			return fail(invalidParams, "This request asks more of a budget: answer it with an amount.")
		}
		if raise != nil {
			r.State, r.Daily, r.DailyTokens = wire.BudgetRequestStateRaised, raise.Daily, raise.DailyTokens
		}
		return nil
	})
	if err == nil && raise == nil {
		s.auditAs(actor, "policy/refusedMore", "today's budget for "+r.UserName)
	}
	return r, err
}

// settleRequest keeps an answer to a waiting request: refused, unless decide makes it raised.
// A request answered already, or one that ended, says so. Who asked and who answers are told.
func (s *Service) settleRequest(ctx context.Context, actor wire.AuditActor, id string, now time.Time,
	decide func(*wire.BudgetRequest) error) (wire.BudgetRequest, error) {
	object, err := s.cfg.Store.Get(ctx, budgetRequestKey(id))
	if err != nil {
		return wire.BudgetRequest{}, fail(storeUnavailable, "The request could not be read: %v", err)
	}
	var r wire.BudgetRequest
	if object == nil || json.Unmarshal(object.Data, &r) != nil || !requestLive(&r, now) {
		return wire.BudgetRequest{}, fail(invalidParams, "There is no such request now.")
	}
	if r.State != wire.BudgetRequestStateWaiting {
		return r, fail(changedElsewhere, "Somebody else answered this request.")
	}
	by := deref(actor.UserName)
	if by == "" {
		by = actor.User
	}
	r.State, r.DecidedBy, r.DecidedAt = wire.BudgetRequestStateRefused, optional(by), optional(dateOf(now))
	if err := decide(&r); err != nil {
		return wire.BudgetRequest{}, err
	}
	data, err := boundedBudgetRequest(&r)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if _, err := s.cfg.Store.Put(ctx, budgetRequestKey(id), data, store.Matching(object.ETag)); err != nil {
		if store.IsConflict(err) {
			return wire.BudgetRequest{}, fail(changedElsewhere, "Somebody else answered this request.")
		}
		return wire.BudgetRequest{}, fail(storeUnavailable, "The answer could not be kept: %v", err)
	}
	if r.Budget == nil {
		s.tellAdmins(wire.NotifyControlBudgetRequested.Name, r)
	} else if policy, err := s.reportPolicy(ctx); err == nil {
		if centres, err := s.costCentres(ctx); err == nil {
			s.tellAnswerers(&r, policy, centres)
		}
	}
	s.router.TellPerson(r.User, wire.NotifyControlBudgetRequested.Name, r)
	return r, nil
}

// answerBudgetAsk is a holder's answer to an Ask for More of a budget (#5528): amount more for
// the budget's period, or refused when amount is nil. A raise counts at once: the Stop budgets
// are added up again, so a stop it lifts is lifted on the machines.
func (s *Service) answerBudgetAsk(ctx context.Context, actor wire.AuditActor, id string, amount *float64, now time.Time) (wire.BudgetRequest, error) {
	r, err := s.budgetRequest(ctx, id)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if r.Budget == nil {
		return wire.BudgetRequest{}, fail(invalidParams, "This request is for a person's budget a day: raise it with daily or dailyTokens.")
	}
	policy, err := s.reportPolicy(ctx)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	centres, err := s.costCentres(ctx)
	if err != nil {
		return wire.BudgetRequest{}, err
	}
	if !s.canAnswer(actor.User, &r, policy, centres) {
		return wire.BudgetRequest{}, fail(notPermitted, "Only the budget's holder can answer this request.")
	}
	if amount != nil && (math.IsNaN(*amount) || *amount <= 0 || *amount > mostBudgetUSD) {
		return wire.BudgetRequest{}, fail(invalidParams, "Approve more than 0 and at most %d.", mostBudgetUSD)
	}
	r, err = s.settleRequest(ctx, actor, id, now, func(r *wire.BudgetRequest) error {
		if amount != nil {
			r.State, r.Granted = wire.BudgetRequestStateRaised, optional(*amount)
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	if amount != nil {
		s.auditAs(actor, "policy/raisedMore", askTarget(&r, *amount))
		s.checkBudgets(ctx, now)
	} else {
		s.auditAs(actor, "policy/refusedMore", askTarget(&r, deref(r.Amount)))
	}
	return r, nil
}

// raisedFor answers a person's waiting request of today with the raise just kept, whether
// the admin raised it from Requests or from elsewhere.
func (s *Service) raisedFor(ctx context.Context, actor wire.AuditActor, raise *wire.BudgetRaise, now time.Time) {
	r, err := s.budgetRequest(ctx, budgetRequestID(raise.Day, raise.User))
	if err == nil && r.State == wire.BudgetRequestStateWaiting {
		_, _ = s.answerBudgetRequest(ctx, actor, r.ID, raise, now)
	}
}

// policyAskMethod answers policy/askForMore and policy/requests, anyone's, and
// policy/refuseMore, an admin's, or a budget holder's for a budget's request (#5528).
func (m *Methods) policyAskMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	actor := m.s.actorFor(from.Client)
	actor.User = m.callerPerson(from)
	admin := m.s.isAdmin(actor.User)
	now := time.Now()
	switch method {
	case "policy/askForMore":
		ask, err := require[wire.PolicyAskForMore](params, "PolicyAskForMore")
		if err != nil {
			return nil, err
		}
		return m.s.askForMore(ctx, actor, ask, now)
	case "policy/requests":
		all, err := m.s.budgetRequests(ctx, now)
		if err != nil {
			return nil, err
		}
		var policy wire.ReportPolicy
		var centres wire.CostCentres
		if slices.ContainsFunc(all, func(r wire.BudgetRequest) bool { return r.Budget != nil }) {
			if policy, err = m.s.reportPolicy(ctx); err != nil {
				return nil, err
			}
			if centres, err = m.s.costCentres(ctx); err != nil {
				return nil, err
			}
		}
		out := wire.BudgetRequestList{Requests: []wire.BudgetRequest{}}
		for i := range all {
			r := &all[i]
			if r.User == actor.User || r.State == wire.BudgetRequestStateWaiting && m.s.canAnswer(actor.User, r, policy, centres) {
				out.Requests = append(out.Requests, *r)
			}
		}
		return out, nil
	case "policy/refuseMore":
		request, err := require[wire.PolicyRefuseMore](params, "PolicyRefuseMore")
		if err != nil {
			return nil, err
		}
		if r, err := m.s.budgetRequest(ctx, request.Request); err == nil && r.Budget != nil {
			return m.s.answerBudgetAsk(ctx, actor, request.Request, nil, now)
		}
		if !admin {
			return nil, fail(notPermitted, "Only an admin can answer a request for more budget.")
		}
		return m.s.answerBudgetRequest(ctx, actor, request.Request, nil, now)
	}
	return nil, notFound(method)
}
