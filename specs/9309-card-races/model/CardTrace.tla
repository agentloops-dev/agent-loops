------------------------------- MODULE CardTrace -------------------------------
EXTENDS CardRaces, RecordedCardTrace, Sequences

\* Replays a run of Go/internal/agentsd/cardtrace_test.go (#9309). Each row is one step the
\* test took or waited for, named by op, and the record after it: the session's state,
\* whether the card is live (in l.pending or l.elicitations), its request record, whether the
\* daemon holds its call, and the answers recorded. Before each row the runtime, the daemon
\* and the clients can take up to three steps of their own (an ask, a register, a stop, a
\* client hearing and sending). The row's own step is the action its op names.

CONSTANT Reach
VARIABLE step, micro

Rows == Observed

LiveNext(i) == IF kind'[i] = "perm" THEN ph'[i] \in {"open", "taken"} ELSE ph'[i] = "open"

RowStep(r) ==
    CASE r.op = "show" -> PermShow(r.id) \/ FormShow(r.id)
      [] r.op = "register" -> PermRegister(r.id) /\ ph'[r.id] = "open"
      [] r.op = "refuse" -> PermRegister(r.id)
      [] r.op = "wake" -> PermWake(r.id)
      [] r.op = "end" -> TurnEnd
      [] r.op = "move" -> PermMove(r.id)
      [] r.op = "take" -> \E c \in Clients : FormTake(c, r.id)
      [] r.op = "answer" -> \E c \in Clients : FormOther(c, r.id)
      [] r.op = "finish" -> FormEnd(r.id)
      [] r.op = "withdraw" -> Withdraw(r.id)
      [] r.op = "down" -> WithdrawDown(r.id)

Recorded(r) ==
    /\ st' = r.st /\ LiveNext(r.id) = r.live /\ rec'[r.id] = r.rec /\ held'[r.id] = r.held
    /\ answers'[r.id] = r.answers

TraceInit == Init /\ step = 0 /\ micro = 0

TraceNext ==
    \/ step < Len(Rows) /\ micro < 3 /\ Next /\ UNCHANGED step /\ micro' = micro + 1
    \/ step < Len(Rows) /\ RowStep(Rows[step + 1]) /\ Recorded(Rows[step + 1])
       /\ step' = step + 1 /\ micro' = 0
    \/ step = Len(Rows) /\ UNCHANGED <<vars, step, micro>>

\* The row that the check asks about: an invariant that is violated when it is reached.
NotReached == step # Reach

=============================================================================
