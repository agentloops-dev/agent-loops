----------------------------- MODULE EventTrace -----------------------------
\* Checks a recorded Go run (EventWaitTrace in Go/internal/agentsd) against
\* EventWaits with one waiter and one event. validate-trace.sh writes
\* RecordedEventTrace, whose Observed is the run's rows.
EXTENDS EventWaits, RecordedEventTrace, Sequences

VARIABLE step

W == CHOOSE a \in Waiters : TRUE
E == CHOOSE e \in Events : TRUE

Matches(row) ==
    /\ wait[W] = row.waitState
    /\ Cardinality({e \in Events : logged[e]}) = row.logged
    /\ queued[W] = row.queued
    /\ answered[W] = 0

TraceInit ==
    /\ Init /\ step = 1 /\ call = [a \in Agents |-> FALSE]
    /\ Observed[1].action = "Init" /\ Matches(Observed[1])

Apply(action) ==
    CASE action = "Raise"         -> Raise(E)
      [] action = "MatchRead"     -> MatchRead(E, W)
      [] action = "MatchWrite"    -> MatchWrite(E, W)
      [] action = "DeadlineWrite" -> DeadlineWrite(W)
      [] action = "Crash"         -> Crash
      [] action = "Reload"        -> Reload

TraceNext ==
    IF step = Len(Observed)
    THEN UNCHANGED <<vars, step>>
    \* waitDeadlinesPassed reads and writes before the test observes it.
    ELSE IF Observed[step + 1].action = "DeadlineWrite" /\ deadline[W] = "idle"
         THEN DeadlineRead(W) /\ UNCHANGED step
         ELSE /\ Apply(Observed[step + 1].action)
              /\ step' = step + 1
              /\ Matches(Observed[step])'

=============================================================================
