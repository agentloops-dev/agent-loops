------------------------------- MODULE TurnTrace -------------------------------
EXTENDS TurnOwnership, RecordedSessionTrace, Sequences

\* Replays who had the turn in a recorded run (#9308): each row is the record's state, the
\* live turnSeq, who owns the turn (prompt, runtime or none) and whether work is noted late.
\* Between two rows the daemon and the runtime take up to six steps of their own, and the
\* person only does what the row says the test did (a prompt, an archive).

CONSTANT Reach
VARIABLE step, micro

Rows == Observed

\* The rows written in the turnGoesRunning hook (TestSessionStatusArchiveRaceTrace's "Prompt"
\* and "ArchiveInHook") are the run loop between the take and its move to running.
Hooked(r) == r.action \in {"Prompt", "ArchiveInHook"} => rl = "taken"

Matches(r) == rec = r.state /\ seq = r.turn /\ Owner = r.owner /\ late = r.late /\ Hooked(r)

PersonDid(a) == CASE a = "Prompt" -> QueuePrompt
                  [] a = "ArchiveInHook" -> Archive
                  [] OTHER -> FALSE

\* The first row is a turn that waits for its runtime, or a session between turns.
TraceInit == /\ rec = Rows[1].state /\ seq = Rows[1].turn /\ late = Rows[1].late
             /\ IF Rows[1].owner = "prompt"
                THEN rl = "reset" /\ queue = 1 /\ inTurn = TRUE /\ session = FALSE
                ELSE rl = "idle" /\ queue = 0 /\ inTurn = FALSE /\ session = TRUE
             /\ unprompted = FALSE /\ answered = FALSE /\ lateDefer = FALSE /\ work = "none"
             /\ inflight = {} /\ harm = FALSE /\ starts = 0 /\ crashes = MaxCrashes /\ archives = 0 /\ cut = FALSE
             /\ step = 1 /\ micro = 0

TraceNext ==
    \/ /\ step < Len(Rows) /\ micro < 6 /\ (Daemon \/ PersonDid(Rows[step + 1].action))
       /\ UNCHANGED step /\ micro' = micro + 1
    \/ step < Len(Rows) /\ Matches(Rows[step + 1]) /\ step' = step + 1 /\ micro' = 0 /\ UNCHANGED vars
    \/ step = Len(Rows) /\ UNCHANGED <<vars, step, micro>>

\* The row that the check asks about: an invariant that is violated when it is reached.
NotReached == step # Reach

=============================================================================
