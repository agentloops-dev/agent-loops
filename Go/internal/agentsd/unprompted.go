package agentsd

import (
	"strings"
	"sync/atomic"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// An unprompted turn (#4323) is a runtime working after its prompt was answered. Claude's
// adapter answers session/prompt with end_turn when the model stops, also with a background
// command still running; when the command ends, Claude starts a cycle of its own on it (a
// task-notification) and streams it with no prompt in flight. The daemon took that cycle
// for a finished agent: Done in every list, and every app tool that needs a turn
// (hand_to_person, ask_question, ask_secret) refused. The cycle's first words or tool call
// begin a turn here, and its result ends it: the usage_update that names the cycle's origin
// in _meta, or, from a runtime that names none, a quiet stretch with nothing in flight.

// unpromptedQuiet is how long an unprompted turn with no tool in flight and no card open
// may go without an update before it is taken as ended.
const unpromptedQuiet = 2 * time.Minute

// promptAnswered runs as a prompt's answer comes back, before its turn ends: a test holds
// the turn there.
var promptAnswered atomic.Pointer[func(*live)]

// beginsWork is whether an update between turns is the runtime working: words, a thought or
// a new tool call. A late tool_call_update or a usage count is not.
func beginsWork(u *sdk.SessionUpdate) bool {
	return u.AgentMessageChunk != nil || u.AgentThoughtChunk != nil || u.ToolCall != nil
}

// endsCycle is whether a usage_update is the end of a cycle: Claude's adapter sends one at
// each result, with the cycle's origin in _meta when it was not the person's prompt.
func endsCycle(meta map[string]any) bool {
	_, ok := meta["_claude/origin"]
	return ok
}

// beginUnprompted begins an unprompted turn when no turn is in flight and the runtime is
// there; it is false when one was not begun.
func (l *live) beginUnprompted() bool {
	return l.beginUnpromptedSaying(false, false)
}

// beginWork is an update that is the runtime working (beginsWork): it begins an unprompted
// turn, or, while the prompt it answered still has the runtime, is noted late. Both are one
// look under l.mu (#9091): the run loop letting the runtime go between a refused begin and
// the note lost the cycle, as beginLate had already run.
func (l *live) beginWork() {
	l.beginUnpromptedSaying(false, true)
}

// beginUnpromptedSaying is beginUnprompted; with late, it is beginLate: it begins a turn
// only for work noted late, and that turn keeps the words the runtime said after its
// prompt's answer (noteLate), for its report. With note, work refused a turn because the
// prompt's turn or run loop still has the runtime is noted late.
func (l *live) beginUnpromptedSaying(late, note bool) bool {
	// No turn starts once the host is going (closeAfterTurns): the runtime's last words
	// after Shutdown stopped it are no turn to write down (#4744).
	if l.d.going() {
		return false
	}
	l.mu.Lock()
	if late {
		// The note and l.running are read in the one hold of l.mu (#9722): a run loop that
		// returned runs its deferred beginLate after l.running went false, so a kick can
		// start the next loop first. That loop has the runtime, and a cycle noted late in
		// its turn is its own beginLate's to begin; clearing the note here lost it.
		if !l.late || l.running {
			l.mu.Unlock()
			return false
		}
		l.late = false
	}
	if l.inTurn || l.running || l.session == nil {
		if note {
			l.noteLateLocked()
		}
		l.mu.Unlock()
		return false
	}
	l.turnSeq++
	// prompting, so a stop sends session/cancel: the runtime has the turn.
	l.inTurn, l.prompting, l.unprompted = true, true, true
	l.stopped, l.stopCame, l.reported, l.showedFile, l.heldBlock = false, false, false, false, nil
	said, prefix := l.lastMessage.String(), l.latePrefix
	l.lastMessage = strings.Builder{}
	if late {
		// What came after the prompt's own words; all of it when the message changed since.
		l.lastMessage.WriteString(strings.TrimPrefix(said, prefix))
	} else {
		l.lastMessageID = ""
	}
	l.failure = nil
	l.quietWork++
	l.mu.Unlock()
	defer l.finishQuietWork()
	if a := l.d.Store.Agent(l.id); a == nil || a.State == wire.AgentStateArchived {
		// An archived agent's runtime finishing off is not a turn to show.
		l.endUnprompted(wire.AgentStateFinished, wire.EndedReasonEndTurn)
		return false
	}
	l.d.setState(l.id, wire.AgentStateRunning)
	return true
}

// noteLateLocked marks work the runtime began after its prompt's answer while that turn
// still ends (#4568), or after it ended while the run loop still has the runtime (#9091):
// words, a thought or a tool call there are a cycle of its own, as they are once the run
// loop lets the runtime go, and beginLate begins it then. Without this the prompt's end
// left the agent finished while the runtime worked on, when the cycle came that soon.
// Called with l.mu held.
func (l *live) noteLateLocked() {
	if l.answered && (l.inTurn || l.running) && !l.unprompted && !l.late {
		l.late, l.latePrefix = true, l.lastMessage.String()
	}
}

// beginLate begins the unprompted turn of work noted late, once the turn it came in has
// ended and the run loop has let the runtime go. While the next run loop has the runtime,
// it leaves the note to that loop's beginLate (#9722).
func (l *live) beginLate() {
	l.beginUnpromptedSaying(true, false)
}

// cycleEnded is a cycle's result: it ends the runtime's own turn, and a cycle that came
// and went as the prompt's turn ended leaves none to begin.
func (l *live) cycleEnded() {
	l.mu.Lock()
	l.late = false
	l.mu.Unlock()
	l.endUnprompted(wire.AgentStateFinished, wire.EndedReasonEndTurn)
}

// armQuiet starts or restarts the quiet timer. Called with l.mu held.
func (l *live) armQuiet() {
	if l.quiet != nil {
		l.quiet.Stop()
	}
	l.quietGeneration++
	generation := l.quietGeneration
	l.quiet = time.AfterFunc(unpromptedQuiet, l.d.jobFunc("unprompted timer", func() { l.quietEnded(generation) }))
}

// quietEnded ends the turn after a quiet stretch. A turn start or update in progress
// will arm a fresh timer when it finishes. An open tool or card needs more time.
func (l *live) quietEnded(generation uint64) {
	l.mu.Lock()
	if !l.unprompted || l.quietWork != 0 || l.quietGeneration != generation {
		l.mu.Unlock()
		return
	}
	if len(l.tools.open) > 0 || len(l.pending) > 0 {
		l.armQuiet()
		l.mu.Unlock()
		return
	}
	l.clearUnprompted()
	l.mu.Unlock()
	l.finishUnprompted(wire.AgentStateFinished, wire.EndedReasonEndTurn)
}

// finishQuietWork starts the quiet period after the last in-flight update or turn start.
func (l *live) finishQuietWork() {
	l.mu.Lock()
	l.quietWork--
	if l.unprompted && l.quietWork == 0 {
		l.armQuiet()
	}
	l.mu.Unlock()
}

// endUnprompted ends the unprompted turn in flight, if there is one, as a prompt's end
// does: the state, its reason and the report from the last words.
func (l *live) endUnprompted(s wire.AgentState, why wire.EndedReason) {
	if !l.leaveUnprompted() {
		return
	}
	l.finishUnprompted(s, why)
}

// endUnpromptedTurn is endUnprompted for turn seq only: a stop that let go of l.mu
// while session/cancel went must not end a newer turn the runtime began since (#9721).
func (l *live) endUnpromptedTurn(seq int, s wire.AgentState, why wire.EndedReason) {
	l.mu.Lock()
	if !l.unprompted || l.turnSeq != seq {
		l.mu.Unlock()
		return
	}
	l.clearUnprompted()
	l.mu.Unlock()
	l.finishUnprompted(s, why)
}

func (l *live) finishUnprompted(s wire.AgentState, why wire.EndedReason) {
	l.flushHeld()
	l.d.end(l, s, why)
}

// leaveUnprompted clears an unprompted turn's marks; it is false when none was in flight.
func (l *live) leaveUnprompted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.unprompted {
		return false
	}
	l.clearUnprompted()
	return true
}

// clearUnprompted releases the turn and its timer. Called with l.mu held.
func (l *live) clearUnprompted() {
	l.unprompted = false
	l.inTurn, l.prompting = false, false
	if l.quiet != nil {
		l.quiet.Stop()
		l.quiet = nil
	}
}
