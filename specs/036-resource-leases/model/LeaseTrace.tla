----------------------------- MODULE LeaseTrace -----------------------------
EXTENDS LeaseHandoff, RecordedLeaseTrace, Sequences

CONSTANT InvalidControl
VARIABLE step

\* Add one impossible send to the recorded execution for the negative control.
Rows == IF InvalidControl
        THEN Append(Observed, [Observed[Len(Observed)] EXCEPT
                               !.action = "SendPrompt", !.sent = @ + 1])
        ELSE Observed

Matches(row) ==
    /\ holders = row.owners
    /\ inLine = row.queued
    /\ wait = row.waitState
    /\ row.grantCount = (IF logged THEN 1 ELSE 0)
    /\ row.promptCount = (IF prompt THEN 1 ELSE 0)
    /\ turns = row.sent

TraceInit == Init /\ step = 1 /\ Rows[step].action = "Init" /\ Matches(Rows[step])

Apply(action) ==
    CASE action = "Handoff"    -> Handoff
      [] action = "Crash"      -> Crash
      [] action = "Reconcile"  -> Reconcile
      [] action = "Expire"     -> Expire
      [] action = "SendPrompt" -> SendPrompt

TraceNext ==
    IF step = Len(Rows)
    THEN UNCHANGED <<vars, step>>
    ELSE IF daemon = "down" /\ Rows[step + 1].action = "Reconcile"
         \* Go startup completes both actions before the test observes it.
         THEN Reload /\ UNCHANGED step
         \* The queue takes the prompt between the observed rows.
         ELSE IF Rows[step + 1].action = "SendPrompt" /\ ~taken
              THEN TakePrompt /\ UNCHANGED step
         ELSE /\ Apply(Rows[step + 1].action)
              /\ step' = step + 1
              /\ Matches(Rows[step])'

=============================================================================
