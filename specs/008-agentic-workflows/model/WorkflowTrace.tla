----------------------------- MODULE WorkflowTrace -----------------------------
EXTENDS HeldTriggers, RecordedWorkflowTrace, Sequences

\* Replays a run of Go/internal/agentsd/workflowtrace_test.go (#9310). Each row is one step
\* the test took or waited for, named by op, and the record after it: the file's version as
\* the daemon scanned it, the approved version, triggers on or off, the hold (hours closed),
\* a labelled workflow, the held fire, the queue, a run or broadcast in progress, and whether
\* that broadcast began with triggers off. Before each row, the daemon and the world can take
\* up to three steps of their own (an event, releaseQueued, the hours opening, a stop). The
\* row's own step is the action its op names.

CONSTANT Reach
VARIABLE step, micro

Rows == Observed

RowStep(r) ==
    CASE r.op = "held" -> Fire("event")
      [] r.op = "runnow" -> RunNow
      [] r.op = "end" -> RunEnds
      [] r.op = "edit" -> EditFile
      [] r.op = "tick" -> Release
      [] r.op = "restart" -> Start
      [] r.op = "approve" -> Approve
      [] r.op = "run" -> \E k \in Kept : Fire(k)
      [] r.op = "offcheck" -> OffCheck
      [] r.op = "turnon" -> TurnOn
      [] r.op = "turnoff" -> TurnOff

Recorded(r) ==
    \* Turn On and Turn Off write the file as the person's own save: a new digest that stays
    \* approved. The model keeps the version, so a row says only whether the file awaits approval.
    /\ (version' # approved') = (r.version # r.approved) /\ enabled' = r.enabled
    /\ closed' = r.closed /\ labelled' = r.labelled /\ held' = r.held /\ queued' = r.queued
    /\ run'.on = r.run /\ (r.run => run'.offStart = r.offStart)

TraceInit == Init /\ step = 0 /\ micro = 0

TraceNext ==
    \/ step < Len(Rows) /\ micro < 3 /\ Next /\ UNCHANGED step /\ micro' = micro + 1
    \/ step < Len(Rows) /\ RowStep(Rows[step + 1]) /\ Recorded(Rows[step + 1])
       /\ step' = step + 1 /\ micro' = 0
    \/ step = Len(Rows) /\ UNCHANGED <<vars, step, micro>>

\* The row that the check asks about: an invariant that is violated when it is reached.
NotReached == step # Reach

=============================================================================
