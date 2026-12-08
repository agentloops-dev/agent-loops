--------------------------- MODULE RunningTool ---------------------------
(***************************************************************************)
(* The sidebars' running tool of one agent (#1902, #2046, #8912):          *)
(* Go/internal/agentsd/runningtool.go.                                     *)
(*                                                                         *)
(* The turn's tool calls change on the ACP reader (noteToolCall); `want`   *)
(* is the newest open tool's title, "" for thinking. A change of `want`    *)
(* goes on the record (`shown`) only once it has held for toolSettle: each *)
(* change sets one timer (time.AfterFunc) aimed at the new `target`, and   *)
(* stops the one before. When a timer fires, showTool runs on a goroutine  *)
(* of its own and, under the live lock, puts `want` on the record when it  *)
(* is still the target. forgetTools (a turn begins or ends) clears it all. *)
(*                                                                         *)
(* Time is not a number here. A timer fires only once toolSettle has       *)
(* passed since it was set, so `steady[t]` says whether `want` has been    *)
(* timer t's target all the time since t was set. markHold only makes a   *)
(* wait longer, so it is left out.                                         *)
(*                                                                         *)
(* time.Timer's Stop does not stop a callback that has started, so a fired *)
(* callback waits in `firing` beside the timers set after it.              *)
(*                                                                         *)
(* Fixed = FALSE is the code before #8912: showTool checks only that want  *)
(* is the target, so a stale callback whose title came back as the target  *)
(* of a newer timer shows it at once. Fixed = TRUE is the fix: each timer  *)
(* has a number (gen), and showTool does nothing unless its number is the  *)
(* newest timer's.                                                         *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Fixed,       \* TRUE: showTool checks the timer's number (#8912)
    Titles,      \* the tools' titles; "" is thinking
    MaxChanges,  \* how many times the tools in flight change
    MaxForgets   \* how many times a turn begins or ends

ASSUME "" \in Titles

Timers == 1..MaxChanges

VARIABLES
    want,     \* the newest open tool's title, "" for none
    shown,    \* Agent.RunningTool on the record
    target,   \* toolsInFlight.target
    cur,      \* toolsInFlight.timer: the timer set and not stopped, 0 for none
    gen,      \* the newest timer's number (Fixed)
    armed,    \* the timers set and not fired nor stopped
    firing,   \* the timers fired whose showTool waits for the lock
    tgt,      \* each timer's target when it was set
    steady,   \* each timer: want has been its target since it was set
    badShow,  \* a title went on the record before it held for toolSettle
    changes, forgets, made

vars == <<want, shown, target, cur, gen, armed, firing, tgt, steady, badShow,
          changes, forgets, made>>

TypeOK ==
    /\ want \in Titles /\ shown \in Titles /\ target \in Titles
    /\ cur \in Timers \cup {0}
    /\ armed \subseteq Timers /\ firing \subseteq Timers
    /\ badShow \in BOOLEAN

Init ==
    /\ want = "" /\ shown = "" /\ target = ""
    /\ cur = 0 /\ gen = 0
    /\ armed = {} /\ firing = {}
    /\ tgt = [t \in Timers |-> ""]
    /\ steady = [t \in Timers |-> FALSE]
    /\ badShow = FALSE
    /\ changes = 0 /\ forgets = 0 /\ made = 0

(* settleToolLocked, for a new want w. *)
Settle(w) ==
    IF w = shown
    THEN \* the record says it already: the timer stops
         /\ armed' = armed \ {cur}
         /\ cur' = 0
         /\ target' = w
         /\ UNCHANGED <<gen, made, tgt>>
    ELSE IF cur # 0 /\ target = w
    THEN UNCHANGED <<armed, cur, target, gen, made, tgt>>
    ELSE \* stop the timer (if any) and set a new one aimed at w
         LET t == made + 1 IN
         /\ made' = t
         /\ armed' = (armed \ {cur}) \cup {t}
         /\ cur' = t
         /\ gen' = t
         /\ target' = w
         /\ tgt' = [tgt EXCEPT ![t] = w]

(* noteToolCall: the tools in flight change, so the newest title may too. *)
Change(w) ==
    /\ changes < MaxChanges
    /\ changes' = changes + 1
    /\ want' = w
    /\ Settle(w)
    \* a timer set now starts steady; every other one stays steady only if w is its target
    /\ steady' = [t \in Timers |->
                    IF made' # made /\ t = made' THEN TRUE ELSE steady[t] /\ tgt[t] = w]
    /\ UNCHANGED <<shown, firing, badShow, forgets>>

(* forgetTools: a turn begins or ends; nothing in flight, thinking. *)
Forget ==
    /\ forgets < MaxForgets
    /\ forgets' = forgets + 1
    /\ want' = "" /\ shown' = "" /\ target' = ""
    /\ armed' = armed \ {cur}
    /\ cur' = 0
    /\ steady' = [t \in Timers |-> steady[t] /\ tgt[t] = ""]
    /\ UNCHANGED <<gen, firing, tgt, badShow, changes, made>>

(* toolSettle passes: timer t fires, and its showTool starts. *)
Fire(t) ==
    /\ t \in armed
    /\ armed' = armed \ {t}
    /\ firing' = firing \cup {t}
    /\ UNCHANGED <<want, shown, target, cur, gen, tgt, steady, badShow,
                   changes, forgets, made>>

(* showTool takes the lock. *)
Show(t) ==
    /\ t \in firing
    /\ firing' = firing \ {t}
    /\ IF want = target /\ want # shown /\ (~Fixed \/ t = gen)
       THEN /\ shown' = want
            /\ cur' = 0
            /\ badShow' = (badShow \/ ~steady[t])
       ELSE UNCHANGED <<shown, cur, badShow>>
    /\ UNCHANGED <<want, target, gen, armed, tgt, steady, changes, forgets, made>>

Next ==
    \/ \E w \in Titles : Change(w)
    \/ Forget
    \/ \E t \in Timers : Fire(t) \/ Show(t)

Spec == Init /\ [][Next]_vars
          /\ WF_vars(\E t \in Timers : Fire(t))
          /\ WF_vars(\E t \in Timers : Show(t))

(***************************************************************************)
(* What must hold.                                                         *)
(***************************************************************************)

(* A title goes on the record only once it has held for toolSettle, so a   *)
(* tool that ends at once, or a title that flickers back, never shows.     *)
OnlySettledShows == ~badShow

(* Once the tools stop changing, the record says the newest one. *)
RecordCatchesUp == <>[](shown = want)
=============================================================================
