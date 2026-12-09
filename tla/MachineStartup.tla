---------------------------- MODULE MachineStartup ----------------------------
(***************************************************************************)
(* A machine's set-up against its power (#9011, epic #9008, the epic's     *)
(* clarification of 2026-12-08): a set-up that makes no progress, slow     *)
(* progress, a late report, a retry and a restart.                         *)
(*                                                                         *)
(* The host's installer runs the set-up and reports each step's end        *)
(* (Go/internal/hostsetup); agentsd sends the reports                      *)
(* (Go/internal/agentsd/setupforward.go); the control plane keeps the      *)
(* record (Go/internal/controlplane/machinesetup.go). A report of an older *)
(* attempt is dropped, and so is a report onto a step that has already     *)
(* failed (acceptAttempt). The lifecycle watcher raises machine.ready and  *)
(* machine.setup_failed from the record. Power events are taken as right   *)
(* here (MachinePower.tla checks them).                                    *)
(*                                                                         *)
(* The set-up is one step. The host's installer is "working" (slow or      *)
(* quick: TLC tries both), "hung" (alive, no progress) or "gone" (not      *)
(* running: the machine was stopped, and after a restart it did not        *)
(* resume). `quiet` is TRUE when a patience has passed with the machine    *)
(* running and no report.                                                  *)
(*                                                                         *)
(* Mode says what the control plane does when it is quiet:                 *)
(*   "none"     today: nothing, except the join and Your set-up deadlines, *)
(*              which this step does not have;                             *)
(*   "fail"     it fails the step: setup_failed. A later report of the     *)
(*              same attempt is dropped, as acceptAttempt does today;      *)
(*   "failLate" it fails the step, and a later report of the same attempt  *)
(*              still counts (ready after setup_failed);                   *)
(*   "stuck"    a new state and event (machine.stuck), not an end: a later *)
(*              report moves the set-up on. Retry works from it.           *)
(***************************************************************************)
EXTENDS Naturals, Sequences

CONSTANTS
    Mode,        \* "none", "fail", "failLate" or "stuck"
    MaxAttempts, \* how many attempts (Try Again, retry_machine_setup)
    MaxPower,    \* how many stops and starts
    Hangs        \* TRUE: the installer can hang

VARIABLES
    power,      \* "running" or "stopped"
    setup,      \* the record: "running", "ready", "failed" or "stuck"
    attempt,    \* the record's attempt
    installer,  \* "working", "hung" or "gone"
    result,     \* ghost: what this attempt really got to on the host: "none", "ready", "failed"
    queue,      \* reports on their way: attempt and result
    quiet,      \* a patience passed with the machine up and no report
    events,     \* the set-up and power events, in order: type and the installer's state then
    powers,     \* how many stops and starts
    done

vars == <<power, setup, attempt, installer, result, queue, quiet, events, powers, done>>

Raise(t) == Append(events, [type |-> t, installer |-> installer, result |-> result])

TypeOK ==
    /\ power \in {"running", "stopped"}
    /\ setup \in {"running", "ready", "failed", "stuck"}
    /\ attempt \in 1..MaxAttempts
    /\ installer \in {"working", "hung", "gone"}
    /\ result \in {"none", "ready", "failed"}
    /\ queue \subseteq [attempt: 1..MaxAttempts, result: {"ready", "failed"}]
    /\ quiet \in BOOLEAN

Init ==
    /\ power = "running"
    /\ setup = "running"
    /\ attempt = 1
    /\ installer = "working"
    /\ result = "none"
    /\ queue = {}
    /\ quiet = FALSE
    /\ events = <<>>
    /\ powers = 0
    /\ done = FALSE

-----------------------------------------------------------------------------

\* The installer ends the step and queues its report.
Work ==
    /\ power = "running" /\ installer = "working" /\ result = "none"
    /\ \E r \in {"ready", "failed"} :
         /\ result' = r
         /\ queue' = queue \cup {[attempt |-> attempt, result |-> r]}
    /\ UNCHANGED <<power, setup, attempt, installer, quiet, events, powers, done>>

\* The installer hangs: alive, and it never reports.
Hang ==
    /\ Hangs /\ power = "running" /\ installer = "working" /\ result = "none"
    /\ installer' = "hung"
    /\ UNCHANGED <<power, setup, attempt, result, queue, quiet, events, powers, done>>

\* agentsd sends a queued report while the host runs (a late one, too: after a patience, a
\* retry or a restart).
Accepts(r) ==
    /\ r.attempt = attempt
    /\ \/ setup \in {"running", "stuck"}
       \/ setup = "failed" /\ Mode = "failLate" /\ result # "failed"

Deliver ==
    /\ power = "running"
    /\ \E r \in queue :
         /\ queue' = queue \ {r}
         /\ IF Accepts(r)
            THEN /\ setup' = r.result
                 /\ events' = Raise(IF r.result = "ready" THEN "ready" ELSE "setup_failed")
            ELSE UNCHANGED <<setup, events>>
    /\ quiet' = FALSE
    /\ UNCHANGED <<power, attempt, installer, result, powers, done>>

\* A patience passes with the machine up and no report on its way.
Wait ==
    /\ power = "running" /\ setup = "running" /\ ~quiet /\ queue = {}
    /\ quiet' = TRUE
    /\ UNCHANGED <<power, setup, attempt, installer, result, queue, events, powers, done>>

\* The control plane acts on a quiet set-up.
Deadline ==
    /\ Mode # "none"
    /\ quiet /\ power = "running" /\ setup = "running"
    /\ setup' = IF Mode = "stuck" THEN "stuck" ELSE "failed"
    /\ events' = Raise(IF Mode = "stuck" THEN "stuck" ELSE "setup_failed")
    /\ quiet' = FALSE
    /\ UNCHANGED <<power, attempt, installer, result, queue, powers, done>>

\* A stop (a person, an agent, idle stop, a reclaim) ends the installer; reports wait in
\* agentsd's queue.
Stop ==
    /\ powers < MaxPower /\ power = "running"
    /\ power' = "stopped"
    /\ installer' = "gone"
    /\ events' = Raise("stopped")
    /\ quiet' = FALSE
    /\ powers' = powers + 1
    /\ UNCHANGED <<setup, attempt, result, queue, done>>

\* A start: the installer resumes from its checkpoint, or it does not (a stop before the join
\* wrote one). A reboot ends a hang.
Start ==
    /\ powers < MaxPower /\ power = "stopped"
    /\ power' = "running"
    /\ installer' \in IF result = "none" THEN {"working", "gone"} ELSE {"gone"}
    /\ events' = Raise("started")
    /\ quiet' = FALSE
    /\ powers' = powers + 1
    /\ UNCHANGED <<setup, attempt, result, queue, done>>

\* Try Again or retry_machine_setup: a new attempt on a running machine.
Retry ==
    /\ attempt < MaxAttempts /\ power = "running" /\ setup \in {"failed", "stuck"}
    /\ attempt' = attempt + 1
    /\ setup' = "running"
    /\ installer' = "working"
    /\ result' = "none"
    /\ quiet' = FALSE
    /\ UNCHANGED <<power, queue, events, powers, done>>

\* A quiet point: the machine runs and nothing more happens on its own.
End ==
    /\ ~done /\ power = "running"
    /\ ~ENABLED (Work \/ Deliver \/ Wait \/ Deadline)
    /\ done' = TRUE
    /\ UNCHANGED <<power, setup, attempt, installer, result, queue, quiet, events, powers>>

Next ==
    \/ done /\ UNCHANGED vars
    \/ ~done /\ (Work \/ Hang \/ Deliver \/ Wait \/ Deadline \/ Stop \/ Start \/ Retry \/ End)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Checks.                                                                 *)

\* A running machine whose set-up can no longer move does not still say "running": the person
\* and the agents that wait are told.
Told == done => setup # "running"

\* The record ends in failed only when the host did not get to ready.
NoWrongEnd == done => ~(setup = "failed" /\ result = "ready")

\* setup_failed is raised only when the step failed, or the installer can never report.
NoWrongFailure ==
    \A i \in 1..Len(events) :
        events[i].type = "setup_failed" =>
            events[i].result = "failed" \/ events[i].installer \in {"hung", "gone"}
=============================================================================
