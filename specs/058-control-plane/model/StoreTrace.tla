----------------------------- MODULE StoreTrace -----------------------------
\* Replays TestControlMoveRestartTrace's rows: each row names the model
\* actions Go took between two observations, and what the test then saw.
EXTENDS StoreHandover, RecordedStoreTrace, Sequences

CONSTANT InvalidControl
VARIABLES step, sub

\* The negative control: the old copy forwards after a restart with no mark.
Rows == IF InvalidControl
        THEN Append(Observed, [Observed[Len(Observed)] EXCEPT
                               !.actions = <<"WriteOld">>, !.old = "forwarding"])
        ELSE Observed

Matches(row) ==
    /\ old = row.old /\ new = row.new
    /\ took = row.took /\ mark = row.mark /\ endpointsNew = row.endpointsNew

Apply(a) ==
    CASE a = "Receive"      -> Receive
      [] a = "Freeze"       -> Freeze
      [] a = "Copy"         -> Copy
      [] a = "SendTake"     -> SendTake
      [] a = "Take"         -> Take
      [] a = "TakeAnswered" -> TakeAnswered
      [] a = "CrashOld"     -> CrashOld
      [] a = "RestartOld"   -> RestartOld
      [] a = "Check"        -> Check
      [] a = "SetEndpoints" -> SetEndpoints
      [] a = "MarkForwarding" -> MarkForwarding
      [] a = "WriteOld"     -> WriteOld

TraceInit == Init /\ step = 1 /\ sub = 1 /\ Matches(Rows[1])

TraceNext ==
    IF step = Len(Rows)
    THEN UNCHANGED <<vars, step, sub>>
    ELSE LET acts == Rows[step + 1].actions IN
         /\ Apply(acts[sub])
         /\ IF sub = Len(acts)
            THEN step' = step + 1 /\ sub' = 1 /\ Matches(Rows[step])'
            ELSE step' = step /\ sub' = sub + 1

=============================================================================
