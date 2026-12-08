------------------------------ MODULE MoveTrace ------------------------------
\* Replays TestSessionMoveLostAnswerTrace's rows: each row names the model
\* actions Go took between two observations, and what the test then saw.
EXTENDS SessionMove, RecordedMoveTrace, Sequences

CONSTANT InvalidControl
VARIABLES step, sub

\* The negative control: a second machine's copy goes away on its own.
Rows == IF InvalidControl
        THEN Append(Observed, [Observed[Len(Observed)] EXCEPT
                               !.actions = <<"PromptThere">>, !.dstHas = FALSE])
        ELSE Observed

Matches(row) ==
    /\ srcHas = row.srcHas /\ dstHas = row.dstHas
    /\ srcRun = row.srcRun /\ dstRun = row.dstRun
    /\ (pc \in {"idle", "done", "failed"}) => pc = row.pc

Apply(a) ==
    CASE a = "Begin"       -> Begin
      [] a = "SendBranch"  -> SendBranch
      [] a = "Ask"         -> Ask
      [] a = "Deliver"     -> Deliver
      [] a = "LoseReply"   -> LoseReply
      [] a = "Timeout"     -> Timeout
      [] a = "Check"       -> Check
      [] a = "Answer"      -> Answer
      [] a = "PromptHere"  -> PromptHere
      [] a = "PromptThere" -> PromptThere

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
