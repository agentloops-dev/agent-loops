----------------------------- MODULE QueueTrace -----------------------------
\* Replays the rows TestLeaseQueueTrace logs against LeaseQueue.
EXTENDS LeaseQueue, RecordedQueueTrace

CONSTANT InvalidControl
VARIABLE step

Last == Observed[Len(Observed)]

\* The negative control: after the last restart the lease timer hands x on to
\* a1 before a3's lease has run out. LeaseQueue rejects that.
Rows == IF InvalidControl
        THEN Observed \o
             << [Last EXCEPT !.action = "Lapse", !.agent = "", !.res = "",
                             !.held = [@ EXCEPT !.x = {"a1"}],
                             !.line = [@ EXCEPT !.x = <<>>]] >>
        ELSE Observed

Matches(row) == held = row.held /\ line = row.line /\ timer = row.timer

Apply(row) ==
    CASE row.action = "Ask"     -> Ask(row.agent, row.res)
      [] row.action = "Release" -> Release(row.agent, row.res)
      [] row.action = "TickDue" -> TickDue(row.agent, row.res)
      [] row.action = "Crash"   -> Crash
      [] row.action = "Start"   -> Start
      [] row.action = "Lapse"   -> Lapse

TraceInit == Init /\ step = 1 /\ Rows[1].action = "Init" /\ Matches(Rows[1])

TraceNext ==
    IF step = Len(Rows)
    THEN UNCHANGED <<vars, step>>
    ELSE /\ Apply(Rows[step + 1])
         /\ step' = step + 1
         /\ Matches(Rows[step])'

=============================================================================
