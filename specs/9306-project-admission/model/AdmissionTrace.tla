----------------------------- MODULE AdmissionTrace -----------------------------
EXTENDS ProjectAdmission, RecordedAdmissionTrace, Sequences

\* Replays TestProjectAdmissionTrace (Go/internal/sessionadmission/admissiontrace_test.go).
\* Each row is one ledger step (a reserve, a cancel, a wake or a release) and the record
\* after it. Before each row the hosts can take up to four steps of their own: ask, ask
\* again, cancel, lose an answer, crash and restart. The ledger changes only in a row's step.

CONSTANT Reach
VARIABLE step, micro

Rows == Observed

HostOnly ==
    \/ \E h \in Hosts : HostStep(h)
    \/ \E t \in Tokens : Request(t) \/ Retry(t) \/ Cancel(t) \/ Resend(t)

RowStep(r) ==
    CASE r.op = "reserve" -> \E h \in Hosts : call[h].tok = r.tok /\ LedgerReserve(h) /\ call'[h].res = r.res
      [] r.op = "cancel" -> \E h \in Hosts : call[h].tok = r.tok /\ LedgerCancel(h) /\ call'[h].res = r.res
      [] r.op = "wake" -> Wake(r.tok)
      [] r.op = "release" -> Release(r.tok)

Recorded(r) == /\ claims' = r.claims /\ pend' = r.pend /\ rcpt' = r.rcpt /\ (Window)' = r.window

TraceInit == Init /\ step = 0 /\ micro = 0

TraceNext ==
    \/ step < Len(Rows) /\ micro < 4 /\ HostOnly /\ UNCHANGED step /\ micro' = micro + 1
    \/ step < Len(Rows) /\ RowStep(Rows[step + 1]) /\ Recorded(Rows[step + 1])
       /\ step' = step + 1 /\ micro' = 0
    \/ step = Len(Rows) /\ UNCHANGED <<vars, step, micro>>

\* The row that the check asks about: an invariant that is violated when it is reached.
NotReached == step # Reach

=============================================================================
