------------------------------ MODULE SessionTrace ------------------------------
EXTENDS SessionStatus, RecordedSessionTrace, Sequences

\* Replays what the daemon's records said, one row after each thing the test did. A row
\* can stand for up to three model steps (a session that starts and runs, and is then
\* stopped, is one observation), and the model must reach the row's record and the daemon's
\* Group(a) in them.

CONSTANT Reach
VARIABLE step, micro

Rows == Observed

Matches(r) == /\ state = r.state /\ report = r.report /\ asked = r.asked /\ wait = r.wait
              /\ ended = r.ended /\ allow = r.allow
              /\ DaemonGroupOf(r.state, r.report, r.asked, r.wait, r.ended, r.allow) = r.group

\* The first row is what the test saw first: any record the daemon can write.
TraceInit == /\ state = Rows[1].state /\ report = Rows[1].report /\ asked = Rows[1].asked
             /\ wait = Rows[1].wait /\ ended = Rows[1].ended /\ allow = Rows[1].allow
             /\ armed = Rows[1].allow /\ back = FALSE /\ up = TRUE /\ turns = 0 /\ crashes = 0
             /\ step = 1 /\ micro = 0
             /\ DaemonGroupOf(state, report, asked, wait, ended, allow) = Rows[1].group

TraceNext ==
    \/ step < Len(Rows) /\ micro < 3 /\ Next /\ UNCHANGED step /\ micro' = micro + 1
    \/ step < Len(Rows) /\ Matches(Rows[step + 1]) /\ step' = step + 1 /\ micro' = 0 /\ UNCHANGED vars
    \/ step = Len(Rows) /\ UNCHANGED <<vars, step, micro>>

\* The row that the check asks about: an invariant that is violated when it is reached.
NotReached == step # Reach


=============================================================================
