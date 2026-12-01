---------------------------- MODULE LeaseHandoff ----------------------------
EXTENDS Naturals, FiniteSets

CONSTANT DropResumePrompt

VARIABLES holders, inLine, logged, wait, prompt, daemon, delivery, kicked,
          taken, replayed, turns, expiredWithoutWake

vars == <<holders, inLine, logged, wait, prompt, daemon, delivery, kicked,
          taken, replayed, turns, expiredWithoutWake>>

Init ==
    /\ holders = {"holder"}
    /\ inLine = TRUE
    /\ logged = FALSE
    /\ wait = "open"
    /\ prompt = FALSE
    /\ daemon = "initial"
    /\ delivery = "none"
    /\ kicked = FALSE
    /\ taken = FALSE
    /\ replayed = FALSE
    /\ turns = 0
    /\ expiredWithoutWake = FALSE

Up == daemon \in {"initial", "restarted"}

\* The lease book stores removal, handoff, and dequeue in one write.
Handoff ==
    /\ Up /\ inLine
    /\ holders' = (holders \ {"holder"}) \cup {"waiter"}
    /\ inLine' = FALSE
    /\ delivery' = "publish"
    /\ UNCHANGED <<logged, wait, prompt, daemon, kicked, taken, replayed,
                    turns, expiredWithoutWake>>

AppendGrant ==
    /\ Up /\ delivery = "publish"
    /\ logged' = TRUE
    /\ delivery' = "match"
    /\ UNCHANGED <<holders, inLine, wait, prompt, daemon, kicked, taken,
                    replayed, turns, expiredWithoutWake>>

\* The wait ending and its resume prompt share one agent record write.
MatchGrant ==
    /\ Up /\ delivery = "match"
    /\ delivery' = "none"
    /\ wait' = IF wait = "open" THEN "matched" ELSE wait
    /\ prompt' = IF wait = "open" THEN ~DropResumePrompt ELSE prompt
    /\ UNCHANGED <<holders, inLine, logged, daemon, kicked, taken,
                    replayed, turns, expiredWithoutWake>>

\* Inject one duplicate into matchWaits. Startup does not redeliver the log.
ReplayGrant ==
    /\ Up /\ logged /\ delivery = "none" /\ ~replayed
    /\ delivery' = "match"
    /\ replayed' = TRUE
    /\ UNCHANGED <<holders, inLine, logged, wait, prompt, daemon, kicked,
                    taken, turns, expiredWithoutWake>>

Kick ==
    /\ Up /\ prompt /\ ~kicked
    /\ kicked' = TRUE
    /\ UNCHANGED <<holders, inLine, logged, wait, prompt, daemon, delivery,
                    taken, replayed, turns, expiredWithoutWake>>

TakePrompt ==
    /\ Up /\ kicked /\ prompt
    /\ prompt' = FALSE
    /\ taken' = TRUE
    /\ kicked' = FALSE
    /\ UNCHANGED <<holders, inLine, logged, wait, daemon, delivery, replayed,
                    turns, expiredWithoutWake>>

SendPrompt ==
    /\ Up /\ taken
    /\ taken' = FALSE
    /\ turns' = turns + 1
    /\ UNCHANGED <<holders, inLine, logged, wait, prompt, daemon, delivery,
                    kicked, replayed, expiredWithoutWake>>

Crash ==
    /\ daemon = "initial"
    /\ daemon' = "down"
    /\ delivery' = "none"
    /\ kicked' = FALSE
    /\ taken' = FALSE
    /\ UNCHANGED <<holders, inLine, logged, wait, prompt, replayed, turns,
                    expiredWithoutWake>>

Reload ==
    /\ daemon = "down"
    /\ daemon' = "reconciling"
    /\ kicked' = ((wait = "matched") /\ prompt)
    /\ UNCHANGED <<holders, inLine, logged, wait, prompt, delivery, taken,
                    replayed, turns, expiredWithoutWake>>

\* An open wait for a resource the agent already holds is woken as a grant
\* would: the grant is in the log (raised now, or already there), the wait
\* ends and its resume prompt is queued once, and the queue is signalled.
Reconcile ==
    /\ daemon = "reconciling"
    /\ daemon' = "restarted"
    /\ LET wake == wait = "open" /\ "waiter" \in holders IN
       /\ wait' = IF wake THEN "matched" ELSE wait
       /\ prompt' = IF wake THEN ~DropResumePrompt ELSE prompt
       /\ logged' = IF wake THEN TRUE ELSE logged
       /\ kicked' = IF wake THEN ~DropResumePrompt ELSE kicked
    /\ UNCHANGED <<holders, inLine, delivery, taken, replayed, turns,
                    expiredWithoutWake>>

\* Give runnable delivery work time to finish. This tests a lost wake even
\* with time to schedule it, independent of a timer racing a runnable wake.
Expire ==
    /\ Up /\ "waiter" \in holders
    /\ delivery = "none" /\ ~prompt /\ ~taken
    /\ holders' = holders \ {"waiter"}
    /\ expiredWithoutWake' = (turns = 0)
    /\ UNCHANGED <<inLine, logged, wait, prompt, daemon, delivery, kicked,
                    taken, replayed, turns>>

Next ==
    \/ Handoff \/ AppendGrant \/ MatchGrant \/ ReplayGrant
    \/ Kick \/ TakePrompt \/ SendPrompt \/ Crash \/ Reload \/ Reconcile \/ Expire

Spec ==
    /\ Init /\ [][Next]_vars
    /\ WF_vars(Handoff) /\ WF_vars(AppendGrant) /\ WF_vars(MatchGrant)
    /\ WF_vars(Kick) /\ WF_vars(TakePrompt) /\ WF_vars(SendPrompt)
    /\ WF_vars(Reload) /\ WF_vars(Reconcile) /\ WF_vars(Expire)

ExclusiveOwnership == Cardinality(holders) <= 1
AtMostOneTurn == turns <= 1
NoSilentExpiry == ~expiredWithoutWake
ProgressAfterRestart == (daemon = "restarted") ~> (turns = 1)

=============================================================================
