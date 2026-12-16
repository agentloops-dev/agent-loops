package agentsd

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Forms (elicitations), as DaemonCore+Serving holds them: the daemon's rather than a
// window's, answerable from any client, and held while nobody is watching.

// questionWentUnanswered is RuntimeNote.questionWentUnanswered.
const questionWentUnanswered = "Nobody answered this question before the agent ended."

// formHoldLimit is how long an ask_question call is held open (#1641): a runtime's MCP client
// lets a tool call go at about a minute ("The operation timed out"), as eventHoldLimit
// says for wait_for_event. After it, the call says the form is still open, and the answer
// comes to the agent as a prompt.
var formHoldLimit = 45 * time.Second

// formStillOpen is what an ask_question call says when it is not answered within formHoldLimit.
const formStillOpen = "The form is still open, and nobody has answered it yet. Your place is kept: end your turn " +
	"(or go on with other work). You'll be started again with the answer when they answer, skip or cancel. " +
	"Do not ask again."

type pendingElicitation struct {
	req   wire.ElicitationRequest
	reply chan elicitationReply
	// left is an ask_question whose call came back before the answer (formStillOpen): the
	// form stays open after the turn, and its answer goes to the agent as a prompt.
	left bool
	// late is what an answer to a form left open does instead of the prompt formAnsweredWords
	// makes (personSaysYes, #4261): it is given askQuestionNote's words.
	late func(note string)
	// shown is set once showForm has said the form to every client; withdrawn is a complete
	// that found the form before then (#6832), which showForm carries out after it says it,
	// so no client hears the form taken down before it hears the form. Both under live.mu.
	shown, withdrawn bool
}

type elicitationReply struct {
	action  wire.AnswerElicitationRequestAction
	content map[string]wire.JSONValue
	// byMessage is a cancel because the person sent a message instead (dismissQuestions).
	byMessage bool
	// reason is why the person declined, in their words (#4039), or "".
	reason string
	// dismissed is a cancel the person sent from the card (#5295): Dismiss, no answer.
	dismissed bool
}

func cancelled() elicitationReply {
	return elicitationReply{action: wire.AnswerElicitationRequestActionCancel}
}

// Elicitation holds a form until it is answered, withdrawn or the turn ends, and says the
// answer to the runtime.
func (l *live) Elicitation(ctx context.Context, params json.RawMessage) (string, map[string]any) {
	d := l.d
	req, ok := parseElicitation(params, l.id)
	if !ok {
		return string(wire.AnswerElicitationRequestActionDecline), nil // a form we cannot draw
	}
	// Only a turn asks; a writer (#858) asks only through its tools, in the sheet.
	l.mu.Lock()
	inTurn := l.inTurn
	l.mu.Unlock()
	// On a bot's machine nobody answers (#1761, FR-032): declined, and the agent carries on.
	if d.isBot() {
		d.record(l.id, wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: noOneAnswersWords}})
		return string(wire.AnswerElicitationRequestActionDecline), nil
	}
	if a := d.Store.Agent(l.id); !inTurn || a == nil || a.Purpose != nil {
		d.record(l.id, wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: questionWentUnanswered}})
		return string(wire.AnswerElicitationRequestActionCancel), nil
	}
	if err := d.formRefused(&req); err != nil {
		d.record(l.id, runtimeNote(browserWords(err)))
		return string(wire.AnswerElicitationRequestActionDecline), nil
	}
	r := l.holdForm(ctx, &req)
	if r.action != wire.AnswerElicitationRequestActionAccept {
		// The protocol's decline has no words (#4039): the reason comes as the next prompt.
		if r.reason != "" {
			if err := d.promptFromApp(l.id, declinedFormWords(&req, r.reason)); err != nil {
				log.Printf("agent %s: form reason: %v", l.id, err)
			}
		}
		return string(r.action), nil
	}
	content := map[string]any{}
	for k, v := range r.content {
		content[k] = value(v)
	}
	return string(r.action), content
}

// holdForm puts a form in front of the person and waits for the answer, the form taken
// down, or ctx: the runtime's own questions are held so.
func (l *live) holdForm(ctx context.Context, req *wire.ElicitationRequest) elicitationReply {
	d := l.d
	// The hold is one of the host's jobs (#7179): the runtime's call comes on a goroutine of
	// the connection's, and when the runtime goes at Shutdown the branch below writes the
	// request and the chat into the root. Shutdown waits for it, so nothing writes there
	// after Shutdown returns. Once the host is going, no form is shown.
	n, ok := d.enterJobAt("held form", callerSite(0))
	if !ok {
		return cancelled()
	}
	defer d.leaveJob(n)
	pe := l.showForm(req)
	select {
	case r := <-pe.reply:
		return r
	case <-d.hostCtx().Done():
		// The host goes and the runtime's call is still held: the job ends, and the
		// request stays open on disk, as when the host went with it held.
		if ctx.Err() == nil {
			return cancelled()
		}
	case <-ctx.Done():
	}
	// The runtime went (closeQuestionsOfAGoneRuntime): nothing to say to it.
	if l.take(req.ID) != nil {
		d.endRequest(req.ID, wire.RequestStateDropped, nil, wire.RequestEndedWhyAskerEnded, nil)
		d.record(l.id, wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: questionWentUnanswered}})
		d.formDown(l.id, req.ID)
	}
	return cancelled()
}

// showForm puts a form in front of the person, on every client.
func (l *live) showForm(req *wire.ElicitationRequest) *pendingElicitation {
	d := l.d
	pe := &pendingElicitation{req: *req, reply: make(chan elicitationReply, 1)}
	d.record(l.id, wire.TranscriptEntryKind{ElicitationAsked: &wire.TranscriptEntryKindElicitationAsked{Value: *req}})
	// The state moves before the form can be answered (#4568): an answer that came first
	// would move it back to running, then this to waiting on a form already gone.
	d.moveIf(l.id, wire.AgentStateRunning, wire.AgentStateWaitingOnUser)
	// The form and its request come in one step (#5974): a client that sees the form can
	// answer it at once, and that answer must find the request to end.
	r := d.formRequest(req)
	var opened *wire.Request
	l.mu.Lock()
	l.elicitations[req.ID] = pe
	if r != nil {
		c := d.keepFormRequest(r)
		d.holdFormRequest(r.ID)
		opened = &c
	}
	l.mu.Unlock()
	if opened != nil {
		d.requestOpened(*opened)
	}
	BroadcastIn(d, d.projectOfAgent(l.id), wire.NotifyAgentElicitation, wire.ElicitationNotification{AgentID: l.id, RequestID: req.ID, Request: req})
	d.raiseAgentEvent("agent.asked_form", l.id, "is asking for a form to be filled in.", nil)
	d.reconsider()
	l.mu.Lock()
	pe.shown = true
	// The runtime took it down before it was held, or while it was being said (#6832): down
	// now, after every client heard it, as if the complete came after.
	early := pe.withdrawn || req.ElicitationID != nil && l.takeCompletedEarly(*req.ElicitationID)
	l.mu.Unlock()
	if early {
		l.ElicitationComplete(*req.ElicitationID)
	}
	return pe
}

// completedEarlyMost bounds live.completedEarly: an id stays only until its form is asked,
// and a runtime that takes down forms it never asked must not grow it.
const completedEarlyMost = 16

// takeCompletedEarly says whether the runtime took this form down before it was held, and
// forgets that it did. l.mu is held.
func (l *live) takeCompletedEarly(elicitationID string) bool {
	for i, id := range l.completedEarly {
		if id == elicitationID {
			l.completedEarly = append(l.completedEarly[:i], l.completedEarly[i+1:]...)
			return true
		}
	}
	return false
}

// holdAskedForm is ask_question's form: held until until (formHoldLimit after the call
// began, #4986), then left open, with false, for the answer to come as a prompt (#1641), or to
// go to late when it is not nil (#4261).
func (l *live) holdAskedForm(req *wire.ElicitationRequest, late func(note string), until time.Time) (elicitationReply, bool) {
	pe := l.showForm(req)
	// What showForm took (the record and the request go to disk) is part of the hold (#6993).
	timer := time.NewTimer(max(until.Sub(nowFunc()), 0))
	defer timer.Stop()
	select {
	case r := <-pe.reply:
		return r, true
	case <-timer.C:
	}
	l.mu.Lock()
	_, open := l.elicitations[req.ID]
	pe.left = open
	pe.late = late
	l.mu.Unlock()
	if !open {
		return <-pe.reply, true // answered in the same instant
	}
	// The turn goes on: the agent is not held by this form any more.
	if !l.asking() {
		l.d.moveIf(l.id, wire.AgentStateWaitingOnUser, wire.AgentStateRunning)
	}
	return elicitationReply{}, false
}

// asking is whether a card holds the agent's turn: a permission or a form whose call
// waits. A form left open (pendingElicitation.left) does not hold it.
func (l *live) asking() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pending) > 0 {
		return true
	}
	for _, pe := range l.elicitations {
		if !pe.left {
			return true
		}
	}
	return false
}

// take removes a pending form, and is nil when it has gone already.
func (l *live) take(id wire.UUID) *pendingElicitation {
	l.mu.Lock()
	defer l.mu.Unlock()
	pe := l.elicitations[id]
	delete(l.elicitations, id)
	return pe
}

func (d *Daemon) formDown(agentID, requestID wire.UUID) {
	// A hand-off in the real window (#5208): the window goes back, and the app before it.
	d.hideHandOffWindow(requestID)
	BroadcastIn(d, d.projectOfAgent(agentID), wire.NotifyAgentElicitation, wire.ElicitationNotification{AgentID: agentID, RequestID: requestID})
	d.reconsider()
}

// ElicitationComplete is the runtime taking its own form down (withdrawElicitation):
// everything an answer would have done still happens, and the runtime hears cancel.
func (l *live) ElicitationComplete(elicitationID string) {
	l.mu.Lock()
	var ids []wire.UUID
	found := false
	for id, pe := range l.elicitations {
		if pe.req.ElicitationID != nil && *pe.req.ElicitationID == elicitationID {
			found = true
			if !pe.shown {
				pe.withdrawn = true // showForm takes it down once it has said it (#6832)
				continue
			}
			ids = append(ids, id)
		}
	}
	if !found {
		// Not held yet (#6832): the complete passed its create, which showForm finishes.
		if len(l.completedEarly) == completedEarlyMost {
			l.completedEarly = l.completedEarly[1:]
		}
		l.completedEarly = append(l.completedEarly, elicitationID)
	}
	l.mu.Unlock()
	for _, id := range ids {
		pe := l.elicitationFor(id)
		if pe == nil {
			continue
		}
		l.d.record(l.id, wire.TranscriptEntryKind{ElicitationAnswered: &wire.TranscriptEntryKindElicitationAnswered{ID: id,
			Summary: outcomeSummary(wire.AnswerElicitationRequestActionCancel)}})
		// The state moves before the form is dropped: a client that sees no form must
		// not see an agent still waiting on one.
		l.d.moveIf(l.id, wire.AgentStateWaitingOnUser, wire.AgentStateRunning)
		if l.take(id) != nil {
			l.d.endRequest(id, wire.RequestStateDropped, nil, wire.RequestEndedWhyAskerEnded, nil)
			pe.reply <- cancelled()
		}
		l.d.formDown(l.id, id)
	}
}

func (l *live) elicitationFor(id wire.UUID) *pendingElicitation {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.elicitations[id]
}

// closeForms takes every form of the agent's turn down as the turn stops: the runtime
// hears cancel, the record says nobody answered. A form left open (pendingElicitation.left)
// stays after the turn. Workflow help also stays after archive as a request without a live call.
func (l *live) closeForms(every bool) {
	a := l.d.Store.Agent(l.id)
	archived := every && a != nil && a.State == wire.AgentStateArchived
	l.mu.Lock()
	var pes []*pendingElicitation
	for id, pe := range l.elicitations {
		if pe.left && !every {
			continue
		}
		delete(l.elicitations, id)
		if archived && keepsFormOnArchive(&pe.req) {
			l.d.requests.mu.Lock()
			delete(l.d.requests.held, id)
			l.d.requests.mu.Unlock()
			pe.reply <- cancelled()
			continue
		}
		pes = append(pes, pe)
	}
	l.mu.Unlock()
	for _, pe := range pes {
		l.d.endRequest(pe.req.ID, wire.RequestStateDropped, nil, wire.RequestEndedWhyAskerEnded, nil)
		l.d.record(l.id, wire.TranscriptEntryKind{RuntimeNote: &wire.TranscriptEntryKindRuntimeNote{Value: questionWentUnanswered}})
		pe.reply <- cancelled()
		l.d.formDown(l.id, pe.req.ID)
	}
}

// questionTitle is how a message sent instead of an answer names the question it answers.
func questionTitle(req *wire.ElicitationRequest) string {
	if req.Message != nil && strings.TrimSpace(*req.Message) != "" {
		return "your question \"" + strings.TrimSpace(*req.Message) + "\""
	}
	return "your question"
}

// dismissedByMessage is the record's line for a question taken down by the person's message.
const dismissedByMessage = "You sent a message instead of answering"

// dismissQuestions takes down the agent's questions (ask_question and the runtime's own
// forms, not ask_secret or hand_to_person) when the person sends a message instead of
// answering: the message is the answer. A held call hears cancel, with byMessage; a form
// left open goes quietly, and its title comes back to say what the message answers.
func (l *live) dismissQuestions() (left []string) {
	l.mu.Lock()
	var pes []*pendingElicitation
	for id, pe := range l.elicitations {
		if pe.req.Secret != nil || pe.req.HandOff != nil || pe.req.Mode.Form == nil {
			continue
		}
		pes = append(pes, pe)
		delete(l.elicitations, id)
	}
	l.mu.Unlock()
	sort.Slice(pes, func(i, j int) bool { return pes[i].req.AskedAt < pes[j].req.AskedAt })
	for _, pe := range pes {
		l.d.endRequest(pe.req.ID, wire.RequestStateDropped, nil, wire.RequestEndedWhyByPerson, nil)
		l.d.record(l.id, wire.TranscriptEntryKind{ElicitationAnswered: &wire.TranscriptEntryKindElicitationAnswered{ID: pe.req.ID,
			Summary: dismissedByMessage}})
		if pe.left {
			left = append(left, questionTitle(&pe.req))
		} else {
			pe.reply <- elicitationReply{action: wire.AnswerElicitationRequestActionCancel, byMessage: true}
		}
		l.d.formDown(l.id, pe.req.ID)
	}
	// A lost form (#4990) goes as a form left open does.
	for _, req := range l.d.lostForms(l.id) {
		// A sign-in card is the daemon's, not the agent's question: it stays (#7472).
		if req.Secret != nil || req.HandOff != nil || req.Mode.Form == nil || l.d.signInCardOf(req.ID) != "" {
			continue
		}
		if !l.d.endRequest(req.ID, wire.RequestStateDropped, nil, wire.RequestEndedWhyByPerson, nil) {
			continue
		}
		l.d.record(l.id, wire.TranscriptEntryKind{ElicitationAnswered: &wire.TranscriptEntryKindElicitationAnswered{ID: req.ID,
			Summary: dismissedByMessage}})
		left = append(left, questionTitle(&req))
		l.d.formDown(l.id, req.ID)
	}
	if len(pes) > 0 && !l.asking() {
		l.d.moveIf(l.id, wire.AgentStateWaitingOnUser, wire.AgentStateRunning)
	}
	return left
}

func (d *Daemon) everyLive() []*live {
	d.mu.Lock()
	defer d.mu.Unlock()
	ls := make([]*live, 0, len(d.lives))
	for _, l := range d.lives {
		ls = append(ls, l)
	}
	return ls
}

// pendingElicitations is every form in front of the person: the ones held in memory, and
// the lost ones (#4990), whose call a restart took but whose request is still open, so the
// chat draws the card that Needs You lists.
func (d *Daemon) pendingElicitations() []wire.ElicitationRequest {
	out := []wire.ElicitationRequest{}
	held := map[wire.UUID]bool{}
	for _, l := range d.everyLive() {
		l.mu.Lock()
		for _, pe := range l.elicitations {
			out = append(out, pe.req)
			held[pe.req.ID] = true
		}
		l.mu.Unlock()
	}
	for _, req := range d.lostForms("") {
		if !held[req.ID] {
			out = append(out, req)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AskedAt < out[j].AskedAt })
	return out
}

// answerElicitation is DaemonCore.answerElicitation.
func (d *Daemon) answerElicitation(r wire.AnswerElicitationRequest) error {
	var l *live
	var pe *pendingElicitation
	for _, each := range d.everyLive() {
		if pe = each.elicitationFor(r.RequestID); pe != nil {
			l = each
			break
		}
	}
	if pe == nil {
		// A lost form (#4990): its card is drawn again, so its answer comes here too.
		if rec := d.request(r.RequestID); rec != nil && rec.State == wire.RequestStateOpen && rec.Detail.Elicitation != nil {
			return d.answerLostForm(rec.Detail.Elicitation, r.Action, r.Content, d.takeAnsweredBy(r.RequestID))
		}
		return &Error{Code: wire.FailureNoSuchAgent, Message: "That form has already been answered."}
	}
	action := r.Action
	if action == "" {
		action = wire.AnswerElicitationRequestActionCancel
	}
	content := r.Content
	if content == nil {
		content = map[string]wire.JSONValue{}
	}
	reason := declineReason(r.Reason, action)
	form := pe.req.Mode.Form
	secret := pe.req.Secret
	sessionOnly := secret != nil && askedSessionOnly(content)
	switch {
	case action != wire.AnswerElicitationRequestActionAccept:
	case secret != nil:
		// A secret is saved here (#2885), and from here on only its name goes anywhere.
		if err := d.saveAskedSecret(l.id, *secret, content); err != nil {
			return err
		}
		content = map[string]wire.JSONValue{}
	case form != nil:
		// An answer that does not fit is not sent, and the form is still waiting.
		if why := problems(form.Value, content); len(why) > 0 {
			return Invalid("%s", strings.Join(why, ". "))
		}
	}
	if pe = l.take(r.RequestID); pe == nil {
		return &Error{Code: wire.FailureNoSuchAgent, Message: "That form has already been answered."}
	}
	if hold := formTaken.Load(); hold != nil {
		(*hold)(l, r.RequestID)
	}
	var said []wire.ElicitationAnswer
	switch {
	case secret != nil:
		said = secretAnswered(*secret, action, sessionOnly)
	case action == wire.AnswerElicitationRequestActionAccept && form != nil:
		said = answers(form.Value, content, pe.req.Message)
	}
	// The record keeps the reason in the person's bubble, as it keeps an answer.
	kept := said
	if reason != "" {
		kept = []wire.ElicitationAnswer{{Question: declinedBecause(action), Answer: reason}}
	}
	if err := l.answerTaken(pe, formAnswerSummary(action, kept)); err != nil {
		return err
	}
	d.record(l.id, wire.TranscriptEntryKind{ElicitationAnswered: &wire.TranscriptEntryKindElicitationAnswered{ID: r.RequestID,
		Summary: answeredSummary(action), Answers: kept}})
	d.moveIf(l.id, wire.AgentStateWaitingOnUser, wire.AgentStateRunning)
	d.formDown(l.id, r.RequestID)
	dismissed := action == wire.AnswerElicitationRequestActionCancel
	// A form whose call came back already (#1641): the answer starts the agent again.
	if pe.left && pe.late != nil {
		note := askQuestionNote(action, said, reason)
		if dismissed {
			note = dismissedWords
		}
		// Off the client's call: what the answer does can take a while (providers/create).
		d.goJob("late form answer", func() { pe.late(note) })
		return nil
	}
	// A dismissed form left open (#5295): the person's next message is the reply, so
	// nothing starts the agent now.
	if pe.left && dismissed {
		return nil
	}
	if pe.left {
		if err := d.promptFromApp(l.id, d.formAnsweredWords(&pe.req, action, content, said, reason)); err != nil {
			log.Printf("agent %s: form answer: %v", l.id, err)
		}
		return nil
	}
	// The runtime hears last, so what it says next follows the answer in the record.
	pe.reply <- elicitationReply{action: action, content: content, reason: reason, dismissed: dismissed}
	return nil
}

// formTaken runs as an answer has taken its form and has not ended its request yet: a test
// holds it there while a second answer comes (#6475, specs/9309-card-races).
var formTaken atomic.Pointer[func(*live, wire.UUID)]

// declineReason is why the person declined or dismissed a form, or "".
func declineReason(reason *string, action wire.AnswerElicitationRequestAction) string {
	if reason == nil || action == wire.AnswerElicitationRequestActionAccept {
		return ""
	}
	return strings.TrimSpace(*reason)
}

// answerTaken ends the request of a form that was taken. One whose answer is not kept is put
// back, so its card stays.
func (l *live) answerTaken(pe *pendingElicitation, answer *string) error {
	_, err := l.d.answerFormRequest(pe.req.ID, answer, l.d.takeAnsweredBy(pe.req.ID))
	if err != nil {
		l.mu.Lock()
		l.elicitations[pe.req.ID] = pe
		l.mu.Unlock()
	}
	return err
}

// formAnsweredWords is the prompt that brings an answer to a form left open.
func (d *Daemon) formAnsweredWords(req *wire.ElicitationRequest, action wire.AnswerElicitationRequestAction, content map[string]wire.JSONValue, said []wire.ElicitationAnswer, reason string) string {
	if req.Secret != nil {
		return "The person replied to your ask_secret for " + req.Secret.Name + ". " +
			d.secretNote(req.AgentID, req.Secret.Name, action, reason)
	}
	if req.HandOff != nil {
		return "The person replied to your hand_to_person. " + handOffNoteFor(req.HandOff.Step, action, content)
	}
	form := "your form"
	if req.Message != nil && strings.TrimSpace(*req.Message) != "" {
		form = "your form \"" + strings.TrimSpace(*req.Message) + "\""
	}
	return "The person replied to " + form + " (ask_question). " + askQuestionNote(action, said, reason)
}

// declinedFormWords is the prompt that brings the reason for declining a runtime's own form
// (#4039): its protocol's decline carries no words.
func declinedFormWords(req *wire.ElicitationRequest, reason string) string {
	form := "your form"
	if req.Message != nil && strings.TrimSpace(*req.Message) != "" {
		form = "your form \"" + strings.TrimSpace(*req.Message) + "\""
	}
	return "They declined " + form + " and said: " + reason
}

// moveIf moves an agent from one state to another, and does nothing from any other
// (AgentState's permissionAsked and permissionAnswered). The test and the move are one
// change: a turn's end between them would be undone (#6367).
func (d *Daemon) moveIf(id wire.UUID, from, to wire.AgentState) {
	d.moveState(id, to, &from)
}
