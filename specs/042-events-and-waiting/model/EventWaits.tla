----------------------------- MODULE EventWaits -----------------------------
\* Event waits and matching across several waits, deadlines, cancellation and
\* one daemon restart (#8040, epic #8038). README.md maps each action to Go.
EXTENDS Naturals, FiniteSets

CONSTANTS
    Waiters,       \* agents with one open wait on every event in Events
    Idle,          \* an agent with no wait: no event may wake it
    Events,        \* events that each match every wait
    AtomicEnd,     \* the fix: each write ends the wait only if it is still open
    RematchOnStart,\* the fix: startup matches open waits against the log
    DropEndCheck   \* the planted defect: a match ignores that the wait ended

Agents == Waiters \cup {Idle}

VARIABLES
    wait,      \* the record: "open", "matched", "timedOut" or "none" (nil)
    call,      \* a wait_for_event call is still parked (in memory)
    answered,  \* wakes given to a parked call
    queued,    \* wake prompts added to the record's queue
    cancelled, \* cancel_wait or Stop Waiting said that it stopped the wait
    logged,    \* the event is in events.jsonl
    match,     \* matchWaits' work for each event and agent (in memory)
    deadline,  \* the deadline timer's work for each agent (in memory)
    cancel,    \* endWait's work for each agent (in memory)
    daemon     \* "first", "down" or "second": one crash and one restart

vars == <<wait, call, answered, queued, cancelled, logged, match, deadline,
          cancel, daemon>>

Up == daemon \in {"first", "second"}

Init ==
    /\ wait = [a \in Agents |-> IF a \in Waiters THEN "open" ELSE "none"]
    \* A wait's call is parked, or its hold was reached and its turn ended.
    /\ call \in [Agents -> BOOLEAN]
    /\ \A a \in Agents : call[a] => a \in Waiters
    /\ answered = [a \in Agents |-> 0]
    /\ queued = [a \in Agents |-> 0]
    /\ cancelled = [a \in Agents |-> FALSE]
    /\ logged = [e \in Events |-> FALSE]
    /\ match = [e \in Events |-> [a \in Agents |-> "idle"]]
    /\ deadline = [a \in Agents |-> "idle"]
    /\ cancel = [a \in Agents |-> "idle"]
    /\ daemon = "first"

\* What a step read about the wait when it took its snapshot.
Seen(a) == IF wait[a] = "open" THEN "sawOpen"
           ELSE IF wait[a] \in {"matched", "timedOut"} THEN "sawEnded"
           ELSE "sawNone"

\* With the fix, the write checks the record it changes, in the same write.
StillOpen(a) == ~AtomicEnd \/ wait[a] = "open"

\* raiseEnveloped appends the event under eventMu, then calls matchWaits with
\* no lock held: every live agent is still to visit.
Raise(e) ==
    /\ Up /\ ~logged[e]
    /\ logged' = [logged EXCEPT ![e] = TRUE]
    /\ match' = [match EXCEPT ![e] = [a \in Agents |-> "todo"]]
    /\ UNCHANGED <<wait, call, answered, queued, cancelled, deadline, cancel,
                   daemon>>

\* matchWaits reads Store.LiveAgents() once, before it changes any record.
MatchRead(e, a) ==
    /\ Up /\ match[e][a] = "todo"
    /\ match' = [match EXCEPT ![e][a] = Seen(a)]
    /\ UNCHANGED <<wait, call, answered, queued, cancelled, logged, deadline,
                   cancel, daemon>>

\* wakeWait on what matchWaits read. A parked call is taken under waitMu and
\* answered; else the wait ends as matched with one resume prompt in one write.
\* A wait it read as ended only has its prompt's words updated
\* (countExtraWakeMatch). DropEndCheck wakes such a wait again.
MatchWrite(e, a) ==
    /\ Up /\ match[e][a] \in {"sawOpen", "sawEnded", "sawNone"}
    /\ match' = [match EXCEPT ![e][a] = "done"]
    /\ LET wake == \/ match[e][a] = "sawOpen"
                   \/ DropEndCheck /\ match[e][a] = "sawEnded"
       IN IF wake /\ (StillOpen(a) \/ DropEndCheck) THEN
            IF call[a]
            THEN /\ call' = [call EXCEPT ![a] = FALSE]
                 /\ answered' = [answered EXCEPT ![a] = @ + 1]
                 /\ wait' = [wait EXCEPT ![a] = "none"]
                 /\ UNCHANGED queued
            ELSE /\ wait' = [wait EXCEPT ![a] = "matched"]
                 /\ queued' = [queued EXCEPT ![a] = @ + 1]
                 /\ UNCHANGED <<call, answered>>
          ELSE UNCHANGED <<wait, call, answered, queued>>
    /\ UNCHANGED <<cancelled, logged, deadline, cancel, daemon>>

\* The wait timer (or startup) reads LiveAgents and finds the deadline passed.
DeadlineRead(a) ==
    /\ Up /\ deadline[a] = "idle" /\ wait[a] = "open"
    /\ deadline' = [deadline EXCEPT ![a] = "sawOpen"]
    /\ UNCHANGED <<wait, call, answered, queued, cancelled, logged, match,
                   cancel, daemon>>

\* endWaitWithNoMatch: a parked call hears the time-out; else the wait ends as
\* timed out with one prompt, in one write.
DeadlineWrite(a) ==
    /\ Up /\ deadline[a] = "sawOpen"
    /\ deadline' = [deadline EXCEPT ![a] = "done"]
    /\ IF StillOpen(a) THEN
         IF call[a]
         THEN /\ call' = [call EXCEPT ![a] = FALSE]
              /\ answered' = [answered EXCEPT ![a] = @ + 1]
              /\ wait' = [wait EXCEPT ![a] = "none"]
              /\ UNCHANGED queued
         ELSE /\ wait' = [wait EXCEPT ![a] = "timedOut"]
              /\ queued' = [queued EXCEPT ![a] = @ + 1]
              /\ UNCHANGED <<call, answered>>
       ELSE UNCHANGED <<wait, call, answered, queued>>
    /\ UNCHANGED <<cancelled, logged, match, cancel, daemon>>

\* endWait reads the record: it goes on only when the wait has not ended.
CancelRead(a) ==
    /\ Up /\ cancel[a] = "idle" /\ wait[a] = "open"
    /\ cancel' = [cancel EXCEPT ![a] = "sawOpen"]
    /\ UNCHANGED <<wait, call, answered, queued, cancelled, logged, match,
                   deadline, daemon>>

\* endWait clears the record, says the wait stopped, and a parked call hears
\* why. That answer is not a wake: the call's turn already runs.
CancelWrite(a) ==
    /\ Up /\ cancel[a] = "sawOpen"
    /\ cancel' = [cancel EXCEPT ![a] = "done"]
    /\ IF StillOpen(a)
       THEN /\ wait' = [wait EXCEPT ![a] = "none"]
            /\ cancelled' = [cancelled EXCEPT ![a] = TRUE]
            /\ call' = [call EXCEPT ![a] = FALSE]
       ELSE UNCHANGED <<wait, cancelled, call>>
    /\ UNCHANGED <<answered, queued, logged, match, deadline, daemon>>

\* The host dies: calls, matchWaits' work and timers are lost. Records and the
\* event log stay.
Crash ==
    /\ daemon = "first"
    /\ daemon' = "down"
    /\ call' = [a \in Agents |-> FALSE]
    /\ match' = [e \in Events |-> [a \in Agents |-> "idle"]]
    /\ deadline' = [a \in Agents |-> "idle"]
    /\ cancel' = [a \in Agents |-> "idle"]
    /\ UNCHANGED <<wait, answered, queued, cancelled, logged>>

\* loadEvents reads the log without matching it, and resumeEventWaits sends
\* queued wakes and ends passed deadlines. With RematchOnStart, startup ends
\* each open wait that a logged event matches, as wakeWait would: no call
\* survives a restart, so the wake is a queued prompt.
Reload ==
    /\ daemon = "down"
    /\ daemon' = "second"
    /\ LET woken == {a \in Waiters : RematchOnStart /\ wait[a] = "open"
                                      /\ \E e \in Events : logged[e]}
       IN /\ wait' = [a \in Agents |-> IF a \in woken THEN "matched" ELSE wait[a]]
          /\ queued' = [a \in Agents |-> IF a \in woken THEN queued[a] + 1
                                                       ELSE queued[a]]
    /\ UNCHANGED <<call, answered, cancelled, logged, match, deadline, cancel>>

Next ==
    \/ \E e \in Events : Raise(e)
    \/ \E e \in Events, a \in Agents : MatchRead(e, a) \/ MatchWrite(e, a)
    \/ \E a \in Agents : DeadlineRead(a) \/ DeadlineWrite(a)
                         \/ CancelRead(a) \/ CancelWrite(a)
    \/ Crash \/ Reload

\* matchWaits and startup run to the end while the host is up. Raising an event,
\* a deadline, a cancel and a crash may never come.
Spec ==
    /\ Init /\ [][Next]_vars
    /\ \A e \in Events, a \in Agents :
         WF_vars(MatchRead(e, a)) /\ WF_vars(MatchWrite(e, a))
    /\ \A a \in Agents : WF_vars(DeadlineWrite(a)) /\ WF_vars(CancelWrite(a))
    /\ WF_vars(Reload)

TypeOK ==
    /\ wait \in [Agents -> {"open", "matched", "timedOut", "none"}]
    /\ call \in [Agents -> BOOLEAN]
    /\ daemon \in {"first", "down", "second"}

\* One wait gives its agent at most one wake: an answer or a queued prompt.
AtMostOneWake == \A a \in Agents : answered[a] + queued[a] <= 1
\* An agent with no matching wait is never woken.
NoStrayWake == answered[Idle] + queued[Idle] = 0
\* A wait the agent or the person stopped does not wake the agent too.
NoWakeAfterCancel == \A a \in Agents : cancelled[a] => answered[a] + queued[a] = 0

\* A logged event ends every open wait it matches without the deadline's help.
EventEndsWait ==
    \A a \in Waiters, e \in Events :
        (logged[e] /\ wait[a] = "open" /\ Up) ~> (wait[a] # "open")

=============================================================================
