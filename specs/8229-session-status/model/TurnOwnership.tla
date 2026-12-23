---------------------------- MODULE TurnOwnership ----------------------------
EXTENDS Naturals, FiniteSets

\* Who owns a session's turn in the daemon (#9308, epic #9304): the run loop that sends one
\* queued prompt at a time (live.run, live.turn), the runtime's own cycles (#4323,
\* unprompted.go), work begun as a prompt is answered (#4568, noted late), and the
\* callbacks that end a turn from another goroutine: the quiet timer, the reply to the
\* session/cancel of a stop, and cancelAgain. SessionStatus.tla says what a record reads
\* as; this module says which turn a reply or a callback may end. NoteLateNeedsAnswered and
\* MoveMayUnarchive bring back a fixed bug (TRUE), and BeginLateYields one (FALSE);
\* CancelChecksTurn and OldDeferRuns are the code as it is (FALSE and TRUE), and the other
\* value is a fix the model checks.
CONSTANTS NoteLateNeedsAnswered, \* before #9102: answered is set after the answer is handed on,
                                 \* and work is noted late only while inTurn (#9091)
          MoveMayUnarchive,      \* before #8395: the turn's move to running undoes an archive (#8388)
          CancelChecksTurn,      \* a stop's endUnprompted ends only the turn it was sent for (a fix)
          OldDeferRuns,          \* a run loop that returned may run its deferred beginLate after
                                 \* the next run loop has begun (the code; FALSE is a fix)
          BeginLateYields,       \* since #9722: a beginLate that finds a run loop running leaves
                                 \* the late note to that loop's own beginLate
          PersonQuiet,           \* the person does nothing (progress runs)
          MaxTurns,              \* prompts and runtime cycles begun
          MaxCallbacks,          \* callbacks in flight
          MaxCrashes

VARIABLES rec,        \* Agent.state
          queue,      \* Agent.queuedPrompts holds a prompt (one slot)
          rl,         \* the run loop's place: idle (l.running false) ... returned
          lateDefer,  \* the run loop that let the runtime go has still to run beginLate
          inTurn, unprompted, answered, late, \* live's flags of the same names
          seq,        \* live.turnSeq: the id of the current turn
          session,    \* the runtime is there (l.session)
          work,       \* the runtime works on a cycle of its own: "none" or "working"
          inflight,   \* callbacks in flight: [id |-> the turn they were made for, kind |-> ...]
          harm,       \* a callback made for an older turn changed a newer one
          starts, crashes,
          archives,   \* archives by the person (at most one)
          cut         \* the run loop's last turn was stopped before its answer (cancelAgain)

vars == <<rec, queue, rl, lateDefer, inTurn, unprompted, answered, late, seq, session, work,
          inflight, harm, starts, crashes, archives, cut>>

States == {"starting", "running", "finished", "stopped", "archived"}
Places == {"idle", "loop", "reset", "taken", "prompting", "answered", "returned"}
Kinds == {"quiet", "cancel", "again"}

Running == rl # "idle"
Owner == IF ~inTurn THEN "none" ELSE IF unprompted THEN "runtime" ELSE "prompt"

\* d.end keeps an archived session archived (#1611, #6619): the ending is not said.
EndAs(s) == rec' = IF rec = "archived" THEN "archived" ELSE s

\* The run loop's turn ends (turn's defer clears inTurn) and the loop looks at the queue again.
EndLoopTurn(s) == /\ EndAs(s) /\ inTurn' = FALSE /\ rl' = "loop"

\* beginUnpromptedSaying: a turn of the runtime's own, its quiet timer armed. An archived
\* session's runtime finishing off is no turn to show (unprompted.go:88-93).
BeginOwn == /\ seq' = seq + 1 /\ late' = FALSE
            /\ IF rec = "archived"
               THEN /\ inTurn' = FALSE /\ unprompted' = FALSE /\ UNCHANGED <<rec, inflight>>
               ELSE /\ inTurn' = TRUE /\ unprompted' = TRUE /\ rec' = "running"
                    /\ inflight' = inflight \union {[id |-> seq + 1, kind |-> "quiet"]}

\* noteLateLocked: work begun after the prompt's answer while its turn, or the run loop, still
\* has the runtime (#4568, #9091).
NoteLate == IF /\ answered /\ ~unprompted /\ ~late
               /\ IF NoteLateNeedsAnswered THEN inTurn ELSE inTurn \/ Running
            THEN late' = TRUE ELSE UNCHANGED late

\* --- The person ----------------------------------------------------------------------

QueuePrompt == /\ ~PersonQuiet /\ queue = 0 /\ rec # "archived" /\ starts < MaxTurns
               /\ queue' = 1 /\ starts' = starts + 1
               /\ UNCHANGED <<rec, rl, lateDefer, inTurn, unprompted, answered, late, seq, session,
                              work, inflight, harm, crashes, archives, cut>>

\* agents/stop of a turn the runtime began: session/cancel goes, and the turn ends when its
\* reply comes (live.cancel, turns.go:2379-2397). A stop of a prompt's turn sends
\* session/cancel and arms cancelAgain (:2420-2425), which checks turnSeq (:2456).
Stop == /\ ~PersonQuiet /\ inTurn /\ Cardinality(inflight) < MaxCallbacks
        /\ \/ unprompted /\ inflight' = inflight \union {[id |-> seq, kind |-> "cancel"]}
           \/ ~unprompted /\ rl = "prompting" /\ inflight' = inflight \union {[id |-> seq, kind |-> "again"]}
        /\ UNCHANGED <<rec, queue, rl, lateDefer, inTurn, unprompted, answered, late, seq, session,
                       work, harm, starts, crashes, archives, cut>>

\* agents/archive: saved first, then halt (methods.go archive, live.halt): the runtime stops,
\* and a turn the runtime began ends at once (live.cancel); a prompt's turn ends by its own
\* steps, and d.end keeps the archive.
Archive == /\ ~PersonQuiet /\ archives = 0 /\ archives' = 1 /\ rec # "archived" /\ rec' = "archived"
           /\ session' = FALSE /\ work' = "none"
           /\ IF unprompted THEN inTurn' = FALSE /\ unprompted' = FALSE ELSE UNCHANGED <<inTurn, unprompted>>
           /\ UNCHANGED <<queue, rl, lateDefer, answered, late, seq, inflight, harm, starts, crashes, cut>>

\* Only unarchive takes a session out of the archive (#1611, #8388); it looks at the queue.
Unarchive == /\ ~PersonQuiet /\ rec = "archived" /\ rec' = "finished"
             /\ UNCHANGED <<queue, rl, lateDefer, inTurn, unprompted, answered, late, seq, session,
                            work, inflight, harm, starts, crashes, archives, cut>>

\* --- The run loop (live.kick, live.run, live.turn) -------------------------------------

\* l.running is false once a run loop returns, so a kick can start the next one before the
\* last one's deferred beginLate has run (turns.go:806, :797).
Kick == /\ queue = 1 /\ rl = "idle" /\ rec # "archived" /\ (OldDeferRuns \/ ~lateDefer) /\ rl' = "loop"
        /\ UNCHANGED <<rec, queue, lateDefer, inTurn, unprompted, answered, late, seq, session,
                       work, inflight, harm, starts, crashes, archives, cut>>

\* With a prompt queued, resetForTurn (turns.go:965-984): turnSeq++, a prompt takes over from
\* the runtime's own turn. With none, the loop lets the runtime go: running is false, and
\* its deferred beginLate is still to run (:797, :806).
Loop == /\ rl = "loop"
        /\ IF queue = 1
           THEN /\ rl' = "reset" /\ seq' = seq + 1 /\ inTurn' = TRUE /\ unprompted' = FALSE
                /\ answered' = FALSE /\ late' = FALSE
                /\ UNCHANGED lateDefer
           ELSE /\ rl' = "idle" /\ lateDefer' = TRUE
                /\ UNCHANGED <<seq, inTurn, unprompted, answered, late>>
        /\ UNCHANGED <<rec, queue, session, work, inflight, harm, starts, crashes, archives, cut>>

\* open and takeTurnWords: the runtime is started if it is not there, and the prompt is taken
\* off the queue in the same write that moves the record to running (#8161). A turn that finds
\* its session archived returns (turns.go:879).
TakeWords == /\ rl = "reset"
             /\ IF rec = "archived"
                THEN /\ inTurn' = FALSE /\ rl' = "idle" /\ lateDefer' = TRUE
                     /\ UNCHANGED <<rec, queue, session>>
                ELSE /\ queue' = 0 /\ rec' = "running" /\ session' = TRUE /\ rl' = "taken"
                     /\ UNCHANGED <<inTurn, lateDefer>>
             /\ UNCHANGED <<unprompted, answered, late, seq, work, inflight, harm, starts, crashes, archives, cut>>

\* The turnGoesRunning hook's window (daemon.go:25-27, turns.go:916-926). Before #8395 the
\* move to running here undid an archive; now the turn reads the record again and ends as a
\* stop while it got ready.
GoRunning == /\ rl = "taken"
             /\ IF MoveMayUnarchive
                THEN rec' = "running" /\ rl' = "prompting" /\ UNCHANGED inTurn
                ELSE IF rec = "archived"
                     THEN EndLoopTurn("stopped")
                     ELSE rl' = "prompting" /\ UNCHANGED <<rec, inTurn>>
             /\ UNCHANGED <<queue, lateDefer, unprompted, answered, late, seq, session, work, inflight,
                            harm, starts, crashes, archives, cut>>

\* The runtime answers the prompt, after the result of any cycle of its own (one stream).
\* PromptThen's callback sets answered before the runtime's next update is handed on
\* (turns.go:1224-1227, the answer gate of #9102); before #9102 it was set after Prompt
\* returned.
Answer == /\ rl = "prompting" /\ work = "none" /\ rl' = "answered"
          /\ answered' = ~NoteLateNeedsAnswered
          /\ UNCHANGED <<rec, queue, lateDefer, inTurn, unprompted, late, seq, session, work, inflight,
                         harm, starts, crashes, archives, cut>>

Return == /\ NoteLateNeedsAnswered /\ rl = "answered" /\ rl' = "returned" /\ answered' = TRUE
          /\ UNCHANGED <<rec, queue, lateDefer, inTurn, unprompted, late, seq, session, work, inflight,
                         harm, starts, crashes, archives, cut>>

\* endAnsweredTurn → d.end (turns.go:953, :1371, :1554). d.end reads no turnSeq: the reply is
\* the run loop's own turn, as the loop sends one prompt at a time.
EndReply == /\ rl = IF NoteLateNeedsAnswered THEN "returned" ELSE "answered"
            /\ EndLoopTurn("finished") /\ cut' = FALSE
            /\ UNCHANGED <<queue, lateDefer, unprompted, answered, late, seq, session, work, inflight,
                           harm, starts, crashes, archives>>

\* beginLate, deferred by the run loop that let the runtime go (beginUnpromptedSaying with
\* late, unprompted.go). Since #9722 it reads the note and l.running in one hold of l.mu,
\* and leaves the note while the next run loop runs; before, it cleared the note first.
BeginLate == /\ lateDefer /\ lateDefer' = FALSE
             /\ IF late /\ ~inTurn /\ ~Running /\ session
                THEN BeginOwn
                ELSE /\ late' = IF BeginLateYields /\ Running THEN late ELSE FALSE
                     /\ UNCHANGED <<rec, inTurn, unprompted, seq, inflight>>
             /\ UNCHANGED <<queue, rl, answered, session, work, harm, starts, crashes, archives, cut>>

\* --- The runtime -----------------------------------------------------------------------

\* The first words of a cycle the runtime begins itself: beginWork (turns.go:1905,
\* unprompted.go:53-97) begins its turn, or, while a turn or the run loop has the runtime,
\* notes it late. While a prompt waits for its answer, what the runtime says is that prompt's.
RuntimeBegins == /\ session /\ work = "none" /\ starts < MaxTurns /\ rl # "prompting"
                 /\ work' = "working" /\ starts' = starts + 1
                 /\ IF inTurn \/ Running
                    THEN NoteLate /\ UNCHANGED <<rec, inTurn, unprompted, seq, inflight>>
                    ELSE BeginOwn
                 /\ UNCHANGED <<queue, rl, lateDefer, answered, session, harm, crashes, archives, cut>>

\* The cycle's result. With its origin in _meta, cycleEnded (unprompted.go:125-130) ends the
\* runtime's own turn and a late note; with none, the quiet timer ends it.
CycleEnds == /\ work = "working" /\ work' = "none"
             /\ \/ /\ late' = FALSE
                   /\ IF unprompted
                      THEN EndAs("finished") /\ inTurn' = FALSE /\ unprompted' = FALSE
                      ELSE UNCHANGED <<rec, inTurn, unprompted>>
                \/ UNCHANGED <<rec, inTurn, unprompted, late>>
             /\ UNCHANGED <<queue, rl, lateDefer, answered, seq, session, inflight, harm, starts, crashes, archives, cut>>

\* --- Callbacks from other goroutines ----------------------------------------------------

\* A callback ends a turn of the runtime's own. One made for an older turn that changes the
\* newer one is harm.
EndsOwn(cb, s) == /\ EndAs(s) /\ inTurn' = FALSE /\ unprompted' = FALSE
                  /\ harm' = (harm \/ cb.id # seq)

Gone(cb) == inflight' = inflight \ {cb}

Callback == \E cb \in inflight :
    /\ CASE cb.kind = "quiet" ->
              \* quietEnded(generation) (unprompted.go:144-158): only the current timer, and only
              \* once the runtime is quiet; else it is armed again.
              IF unprompted /\ cb.id = seq
              THEN IF work = "none"
                   THEN Gone(cb) /\ EndsOwn(cb, "finished") /\ UNCHANGED <<rl, work, cut>>
                   ELSE UNCHANGED <<inflight, rec, inTurn, unprompted, harm, rl, work, cut>>
              ELSE Gone(cb) /\ UNCHANGED <<rec, inTurn, unprompted, harm, rl, work, cut>>
         [] cb.kind = "cancel" ->
              \* A stop's session/cancel is written, then endUnprompted (turns.go:2380-2396) ends the
              \* turn the runtime began. It looks only at unprompted, not at the turn the stop was
              \* for. The runtime drops the cycle it was told to cancel.
              /\ Gone(cb)
              /\ IF unprompted /\ (cb.id = seq \/ ~CancelChecksTurn)
                 THEN /\ EndsOwn(cb, "stopped") /\ UNCHANGED <<rl, cut>>
                      /\ work' = IF cb.id = seq THEN "none" ELSE work
                 ELSE UNCHANGED <<rec, inTurn, unprompted, harm, rl, work, cut>>
         [] cb.kind = "again" ->
              \* cancelAgain (turns.go:2452-2476): while the same turn goes on, its context ends,
              \* and the prompt ends as a stop.
              /\ Gone(cb)
              /\ IF inTurn /\ ~unprompted /\ cb.id = seq /\ rl = "prompting"
                 THEN EndLoopTurn("stopped") /\ cut' = TRUE /\ UNCHANGED <<unprompted, harm, work>>
                 ELSE UNCHANGED <<rec, inTurn, unprompted, harm, rl, work, cut>>
    /\ UNCHANGED <<queue, lateDefer, answered, late, seq, session, starts, crashes, archives>>

\* The daemon stops and starts again: what was in memory is gone (a new live, its turnSeq at
\* 0, no timers), the runtime with it, and a working record is stopped with the daemon.
Crash == /\ crashes < MaxCrashes /\ crashes' = crashes + 1
         /\ rec' = IF rec \in {"starting", "running"} THEN "stopped" ELSE rec
         /\ rl' = "idle" /\ lateDefer' = FALSE /\ inTurn' = FALSE /\ unprompted' = FALSE
         /\ answered' = FALSE /\ late' = FALSE /\ seq' = 0 /\ session' = FALSE /\ work' = "none"
         /\ inflight' = {}
         /\ cut' = FALSE /\ UNCHANGED <<queue, harm, starts, archives>>

\* --- The specification -----------------------------------------------------------------

\* A session started with its first prompt queued.
Init == /\ rec = "starting" /\ queue = 1 /\ rl = "idle" /\ lateDefer = FALSE
        /\ inTurn = FALSE /\ unprompted = FALSE /\ answered = FALSE /\ late = FALSE
        /\ seq = 0 /\ session = FALSE /\ work = "none" /\ inflight = {} /\ harm = FALSE
        /\ starts = 1 /\ crashes = 0 /\ archives = 0 /\ cut = FALSE

Person == QueuePrompt \/ Stop \/ Archive \/ Unarchive
Daemon == Kick \/ Loop \/ TakeWords \/ GoRunning \/ Answer \/ Return \/ EndReply \/ BeginLate
          \/ RuntimeBegins \/ CycleEnds \/ Callback

Next == Person \/ Daemon \/ Crash

Fairness == /\ WF_vars(Kick) /\ WF_vars(Loop) /\ WF_vars(TakeWords) /\ WF_vars(GoRunning)
            /\ WF_vars(Answer) /\ WF_vars(Return) /\ WF_vars(EndReply) /\ WF_vars(BeginLate)
            /\ WF_vars(CycleEnds) /\ WF_vars(Callback)

Spec == Init /\ [][Next]_vars /\ Fairness

\* --- Properties ------------------------------------------------------------------------

TypeOK == /\ rec \in States /\ queue \in 0..1 /\ rl \in Places /\ lateDefer \in BOOLEAN
          /\ inTurn \in BOOLEAN /\ unprompted \in BOOLEAN /\ answered \in BOOLEAN /\ late \in BOOLEAN
          /\ seq \in 0..MaxTurns + 2 /\ session \in BOOLEAN /\ work \in {"none", "working"}
          /\ \A cb \in inflight : cb.id \in 0..MaxTurns + 2 /\ cb.kind \in Kinds
          /\ harm \in BOOLEAN /\ starts \in 0..MaxTurns /\ archives \in 0..1 /\ cut \in BOOLEAN
          \* One turn at a time: the run loop's turn is in flight from resetForTurn to its end,
          \* and a turn of the runtime's own only while the run loop does not hold one.
          /\ (rl \in {"reset", "taken", "prompting", "answered", "returned"} => inTurn /\ ~unprompted)
          /\ (unprompted => inTurn)

\* A callback made for an older turn changes nothing of a newer one.
OldCallbackHarmless == ~harm

\* A cycle the runtime works on is a turn once the run loop has let the runtime go: begun at
\* once, begun by beginLate, or taken over by a prompt's turn. Only an archived session's
\* runtime is let finish off with no turn. A turn stopped before its answer is outside this
\* (cut): answered is false, so nothing is noted late after it (README, Scope).
RuntimeTurnKept == (work = "working" /\ ~Running /\ ~lateDefer /\ ~cut) =>
                       (inTurn /\ unprompted) \/ rec = "archived"

\* No step but Unarchive takes a session out of the archive.
ArchivedStays == [][rec = "archived" => rec' = "archived" \/ Unarchive]_vars

\* A queued prompt is sent, unless the session is archived.
QueuedPromptRuns == (queue = 1 /\ rec # "archived") ~> (queue = 0 \/ rec = "archived")

==============================================================================
