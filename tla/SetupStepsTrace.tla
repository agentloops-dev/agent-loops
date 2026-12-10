-------------------------- MODULE SetupStepsTrace --------------------------
(***************************************************************************)
(* Replays the rows that TestSetupProtocolTrace records from the Go set-up *)
(* record (SetupStepsRecorded.tla) through the model's control plane:      *)
(* Apply for a report, DoRetry for a retry. Each row's record must be the  *)
(* model's, and a refused report must be refused in the model too (#9009). *)
(* InvalidControl adds a row that the model cannot give, so the check is   *)
(* seen to fail.                                                           *)
(***************************************************************************)
EXTENDS SetupSteps, SetupStepsRecorded

CONSTANT InvalidControl
VARIABLE row, matched

Rows == IF InvalidControl
        THEN Append(Observed, [Observed[Len(Observed)] EXCEPT !.ready = ~@])
        ELSE Observed

Seen(r) == [st |-> r.st, att |-> r.att, retry |-> r.retry, kept |-> r.kept, now |-> r.now, next |-> r.next,
            inst |-> r.inst, ready |-> r.ready, targeted |-> r.targeted]

AsReport(r) == [step |-> r.step, st |-> r.rst, att |-> r.ratt, next |-> r.rnext, inst |-> r.rinst]

\* What the model's control plane does with row r, from c.
Step(c, r) ==
    CASE r.action = "Report" -> Apply(c, AsReport(r))
      [] r.action = "Retry"  -> Out("apply", DoRetry(c, r.sel, TRUE))

TraceInit ==
    /\ Init
    /\ row = 1
    /\ matched = (Rows[1].action = "Init" /\ Seen(Rows[1]) = cp)

TraceNext ==
    /\ row < Len(Rows)
    /\ LET r == Rows[row + 1]
           o == Step(cp, r)
       IN /\ cp' = o.cp
          /\ matched' = (matched /\ (o.kind = "refuse") = r.refused /\ Seen(r) = o.cp)
    /\ row' = row + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, online, queue, pending,
                   retries, crashes, lost, backoffs, offline>>

TraceSpec == TraceInit /\ [][TraceNext]_<<vars, row, matched>>

\* Every row so far is what the model gives.
TraceMatches == matched

=============================================================================
