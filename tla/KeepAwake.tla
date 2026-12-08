---------------------------- MODULE KeepAwake ----------------------------
(***************************************************************************)
(* The keep-awake lease of one codespace (#4637, #8912):                   *)
(* Go/internal/agentsd/keepawake.go.                                       *)
(*                                                                         *)
(* The control plane asks this machine to keep a codespace awake each few  *)
(* minutes (keepAwake). The first ask starts an ssh session and a lease    *)
(* timer (time.AfterFunc); each later ask resets the timer. When the timer *)
(* fires, its callback runs on a goroutine of its own and ends the session *)
(* under the awake lock. letSleep and forget end it at once.               *)
(*                                                                         *)
(* Time is not a number here. A timer fires only when its lease has passed *)
(* since it was last set, and every ask sets it, so a fire means "no ask   *)
(* for one lease". `asked` is TRUE from an ask until the lease of that ask *)
(* has passed (the timer's fire) or the codespace is let sleep: while it   *)
(* is TRUE the control plane expects the codespace to be kept awake.       *)
(*                                                                         *)
(* A fired callback that waits for the lock is in `firing`. time.Timer's   *)
(* Stop and Reset do not stop a callback that has started, so `firing`     *)
(* keeps it, and Reset arms the timer again beside it.                     *)
(*                                                                         *)
(* Fixed = FALSE is the code before #8912: the callback ends the session   *)
(* it was made for, also when an ask reset the lease after the timer fired *)
(* and before the callback took the lock. Fixed = TRUE is the code with    *)
(* the fix: each ask writes the session's deadline (until), and the        *)
(* callback, under the lock, ends the session only when the deadline has   *)
(* passed, else it sets the timer for what is left.                        *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Fixed,     \* TRUE: the callback checks the deadline (#8912)
    MaxAsks,   \* how many keepAwake calls the control plane makes
    MaxSleeps, \* how many letSleep calls
    MaxFires   \* how many times a timer fires, over the run

Sessions == 1..MaxAsks
None == 0

VARIABLES
    held,      \* awake.held[codespace]: the session kept, or None
    running,   \* the sessions whose ssh goroutine runs (not cancelled)
    timer,     \* per session: "idle" or "armed"
    firing,    \* the sessions whose fired callback waits for the lock
    fresh,     \* per session: an ask set its deadline after its timer last fired
    asked,     \* the control plane expects the codespace awake
    asks, sleeps, fires, made

vars == <<held, running, timer, firing, fresh, asked, asks, sleeps, fires, made>>

TypeOK ==
    /\ held \in Sessions \cup {None}
    /\ running \subseteq Sessions
    /\ timer \in [Sessions -> {"idle", "armed"}]
    /\ firing \subseteq Sessions
    /\ fresh \in [Sessions -> BOOLEAN]
    /\ asked \in BOOLEAN

Init ==
    /\ held = None
    /\ running = {}
    /\ timer = [s \in Sessions |-> "idle"]
    /\ firing = {}
    /\ fresh = [s \in Sessions |-> FALSE]
    /\ asked = FALSE
    /\ asks = 0 /\ sleeps = 0 /\ fires = 0 /\ made = 0

(* keepAwake, under the lock: a new session, or the held one's timer reset. *)
KeepAwake ==
    /\ asks < MaxAsks
    /\ asks' = asks + 1
    /\ asked' = TRUE
    /\ IF held = None
       THEN LET s == made + 1 IN
            /\ made' = s
            /\ held' = s
            /\ running' = running \cup {s}
            /\ timer' = [timer EXCEPT ![s] = "armed"]
            /\ fresh' = [fresh EXCEPT ![s] = TRUE]
       ELSE /\ timer' = [timer EXCEPT ![held] = "armed"]   \* s.lease.Reset
            /\ fresh' = [fresh EXCEPT ![held] = TRUE]      \* s.until = now + lease
            /\ UNCHANGED <<made, held, running>>
    /\ UNCHANGED <<firing, sleeps, fires>>

(* A lease passes with no ask: the timer fires and its callback starts. *)
Fire(s) ==
    /\ fires < MaxFires
    /\ timer[s] = "armed"
    /\ fires' = fires + 1
    /\ timer' = [timer EXCEPT ![s] = "idle"]
    /\ firing' = firing \cup {s}
    /\ fresh' = [fresh EXCEPT ![s] = FALSE]
    /\ asked' = IF held = s THEN FALSE ELSE asked
    /\ UNCHANGED <<held, running, asks, sleeps, made>>

(* The callback takes the lock. *)
Callback(s) ==
    /\ s \in firing
    /\ firing' = firing \ {s}
    /\ IF held = s /\ ~(Fixed /\ fresh[s])
       THEN \* end: deleted from held, timer stopped, session cancelled
            /\ held' = None
            /\ timer' = [timer EXCEPT ![s] = "idle"]
            /\ running' = running \ {s}
       ELSE IF held = s
       THEN \* the deadline is still to come: the timer is set for what is left
            /\ timer' = [timer EXCEPT ![s] = "armed"]
            /\ UNCHANGED <<held, running>>
       ELSE \* not this codespace's session any more
            /\ timer' = [timer EXCEPT ![s] = "idle"]
            /\ running' = running \ {s}
            /\ UNCHANGED held
    /\ UNCHANGED <<fresh, asked, asks, sleeps, fires, made>>

(* letSleep (or forget): the held session ends now. *)
LetSleep ==
    /\ sleeps < MaxSleeps
    /\ held # None
    /\ sleeps' = sleeps + 1
    /\ held' = None
    /\ running' = running \ {held}
    /\ timer' = [timer EXCEPT ![held] = "idle"]
    /\ fresh' = [fresh EXCEPT ![held] = FALSE]
    /\ asked' = FALSE
    /\ UNCHANGED <<firing, asks, fires, made>>

Next ==
    \/ KeepAwake
    \/ LetSleep
    \/ \E s \in Sessions : Fire(s) \/ Callback(s)

Spec == Init /\ [][Next]_vars /\ WF_vars(\E s \in Sessions : Callback(s))

(***************************************************************************)
(* What must hold.                                                         *)
(***************************************************************************)

(* An ask inside its lease keeps the codespace awake: the bug lets the     *)
(* callback of a fired timer end the session that a later ask renewed.     *)
KeptWhileAsked == asked => held # None /\ held \in running

(* At most one session runs, and it is the held one: no ssh session is     *)
(* left running with nothing that ends it.                                 *)
OneSession == \A s \in running : s = held \/ s \in firing

(* A held session always has a timer or a callback that ends it, so a      *)
(* control plane that stops asking keeps no codespace up.                  *)
HeldEnds == held # None => timer[held] = "armed" \/ held \in firing

(* Every fired callback runs. *)
CallbacksRun == []<>(firing = {})
=============================================================================
