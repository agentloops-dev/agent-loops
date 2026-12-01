------------------------------ MODULE LaneTrace ------------------------------
EXTENDS AutopilotLane, RecordedLaneTrace, Sequences

VARIABLE step

Rows == Observed


TraceInit == Init /\ step = 1 /\ Rows[1].lanes = 0 /\ Rows[1].run = 0

TraceNext ==
    IF step = Len(Rows)
    THEN UNCHANGED <<vars, step>>
    ELSE /\ \E i \in Items : Run(i)
         /\ step' = step + 1
         /\ Own' = Rows[step + 1].lanes

=============================================================================
