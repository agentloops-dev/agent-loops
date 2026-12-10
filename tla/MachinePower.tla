---------------------------- MODULE MachinePower ----------------------------
(***************************************************************************)
(* The power state of one machine and its lifecycle events (#9011, epic    *)
(* #9008): Go/internal/agentsd/machineevents.go and workspacetools.go.     *)
(*                                                                         *)
(* The provider says the machine's state. People (the window, the web      *)
(* page), idle stop and the provider itself change it; agents change it    *)
(* with start_machine, stop_machine and delete_machine. Two raisers give   *)
(* machine.started, machine.stopped and machine.deleted:                   *)
(*   - the daemon that made an agent's call raises its event at once;      *)
(*   - the lifecycle watcher, on the daemon that holds the producer lease, *)
(*     compares each machine list with its last look.                      *)
(* The bus keeps one copy of an event id. The id is the machine, the type  *)
(* and a key: the machine's id for deleted, and for a start or a stop the  *)
(* 5-minute window it was asked or seen in. A daemon also drops a start or *)
(* a stop when its own log has the same type for the machine "lately"      *)
(* (machineAlreadyRaised, 10 minutes: this window or the one before).      *)
(*                                                                         *)
(* machine.created is left out: its key is the machine's id, which both    *)
(* raisers have, so it cannot be raised twice or lost by a window. The     *)
(* machine exists and runs at the start. Time is the window number.        *)
(*                                                                         *)
(* Fixed = TRUE is the code since #9032 (power generations). The bug       *)
(* configs keep Fixed = FALSE, the code before that. TerminatedDeletes     *)
(* = TRUE is #9033, also the code: terminated begins deleted, not a stop,  *)
(* and nothing is raised for the machine after its deleted (deleted covers *)
(* changes that were not raised yet). Fixed begins deleted at terminated   *)
(* too:                                                                    *)
(*   - the control plane counts the machine's power changes (gen): each    *)
(*     call and each list reads the provider's state, and a change of      *)
(*     class (up or down; "failed" and other words are neither) adds one;  *)
(*   - an event's key is the gen of its change, so both raisers give the   *)
(*     same id in any window, and no "lately" check is needed;             *)
(*   - a caller raises only when its call made a change;                   *)
(*   - the watcher raises one event for each gen since its last look, so   *)
(*     a stop and a start between two looks give two events;               *)
(*   - the producer lease keeps the last look, so a new holder goes on     *)
(*     from it.                                                            *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS
    Fixed,       \* TRUE: power generations, the code since #9032
    TerminatedDeletes, \* TRUE: terminated begins deleted, and nothing follows (#9033)
    Daemons,     \* the person's daemons: callers, and holders of the watcher's lease
    MaxSteps,    \* how many starts, stops, deletes and reclaims
    MaxWindow,   \* the last 5-minute window
    MaxHandovers, \* how many times the watcher's lease moves
    Actors,      \* who starts and stops: daemons (an agent's call there), "person", "idle"
    Deletes,     \* TRUE: the machine can be deleted
    Reclaims,    \* TRUE: the provider can stop the machine on its own
    Polled,      \* TRUE: the watcher looks between any two changes (a slow person)
    StartsFail   \* TRUE: the provider can end a start in "failed"

People == {"person", "idle"}          \* the window or web page, and idle stop: no caller event
Nil == "nil"

\* The key of deleted: the machine's id. A window and a gen are never below 0.
MachineKey == -1

Up == {"starting", "running"}
Down == {"stopping", "stopped", "terminated"}
States == Up \cup Down \cup {"failed", "gone"}

\* machinePower: up (1), down (-1), or neither (0): "failed", or a word it does not know.
Class(s) == IF s \in Up THEN 1 ELSE IF s \in Down THEN -1 ELSE 0

\* gen 0 is the running machine; the class of a change alternates from there.
GenType(g) == IF g % 2 = 1 THEN "stopped" ELSE "started"

VARIABLES
    power,      \* the provider's state of the machine
    window,     \* the 5-minute window now
    holder,     \* the daemon that holds the watcher's producer lease
    last,       \* per daemon: the state at its watcher's last look, or Nil
    lastGen,    \* per daemon: the gen at its last look (Fixed), or -1
    gen,        \* the control plane's count of power changes (Fixed)
    cpClass,    \* the class the control plane saw last (Fixed)
    bus,        \* the events on the bus, one per id, in order
    realClass,  \* ghost: the machine's class, leaving "neither" out
    want,       \* ghost: how many real power changes of each type
    steps, handovers,
    fresh,      \* the holder looked after the last change
    done        \* the run ended at a quiet point: NoneLost is checked

vars == <<power, window, holder, last, lastGen, gen, cpClass, bus, realClass, want, steps,
          handovers, fresh, done>>

Types == {"started", "stopped", "deleted"}

Event == [type: Types, key: Int, by: Daemons, w: 0..MaxWindow]

TypeOK ==
    /\ power \in States
    /\ window \in 0..MaxWindow
    /\ holder \in Daemons
    /\ last \in [Daemons -> States \cup {Nil}]
    /\ \A e \in {bus[i] : i \in 1..Len(bus)} : e \in Event

Init ==
    /\ power = "running"
    /\ window = 0
    /\ holder \in Daemons
    /\ last = [d \in Daemons |-> IF d = holder THEN "running" ELSE Nil]
    /\ lastGen = [d \in Daemons |-> IF d = holder THEN 0 ELSE -1]
    /\ gen = 0
    /\ cpClass = 1
    /\ bus = <<>>
    /\ realClass = 1
    /\ want = [t \in Types |-> 0]
    /\ steps = 0
    /\ handovers = 0
    /\ fresh = TRUE
    /\ done = FALSE

-----------------------------------------------------------------------------
(* Raising.                                                                *)

\* The bus has this id already.
OnBus(b, t, k) == \E i \in 1..Len(b) : b[i].type = t /\ b[i].key = k

\* machineEventRaised: the id is in this daemon's log, or (today) the daemon raised the same
\* type for this machine lately.
Raised(b, d, t, k) ==
    \/ OnBus(b, t, k)
    \/ /\ ~Fixed
       /\ t \in {"started", "stopped"}
       /\ \E i \in 1..Len(b) : b[i].by = d /\ b[i].type = t /\ window - b[i].w <= 1

Deleted(b) == \E i \in 1..Len(b) : b[i].type = "deleted"

Raise(b, d, t, k) ==
    IF Raised(b, d, t, k) \/ ((Fixed \/ TerminatedDeletes) /\ Deleted(b))
    THEN b
    ELSE Append(b, [type |-> t, key |-> k, by |-> d, w |-> window])

RECURSIVE RaiseAll(_, _, _)
RaiseAll(b, d, list) ==
    IF list = <<>> THEN b ELSE RaiseAll(Raise(b, d, Head(list)[1], Head(list)[2]), d, Tail(list))

\* The control plane reads the provider's state (Fixed): a change of class adds one to gen.
SeenGen(s) == IF Class(s) # 0 /\ Class(s) # cpClass THEN gen + 1 ELSE gen
SeenClass(s) == IF Class(s) # 0 THEN Class(s) ELSE cpClass

\* The ghost count of real changes: a change of class, leaving "neither" out.
Count(s) ==
    /\ realClass' = IF Class(s) # 0 THEN Class(s) ELSE realClass
    /\ want' = [t \in Types |->
                  want[t] + (IF t = "started" /\ Class(s) = 1 /\ realClass = -1 THEN 1
                             ELSE IF t = "stopped" /\ Class(s) = -1 /\ realClass = 1 /\ s # "terminated" THEN 1
                             ELSE IF t = "deleted" /\ s = "terminated" THEN 1 ELSE 0)]

-----------------------------------------------------------------------------
(* Changes.                                                                *)

\* A call through the control plane takes the machine to `to`: it reads the state first.
Call(to) ==
    /\ power' = to
    /\ LET g == SeenGen(power) IN
       LET c == SeenClass(power) IN
         /\ gen' = IF Class(to) # 0 /\ Class(to) # c THEN g + 1 ELSE g
         /\ cpClass' = IF Class(to) # 0 THEN Class(to) ELSE c
    /\ Count(to)

\* A change by a person, an agent or the provider. With Polled, only after a look.
Changed == /\ steps' = steps + 1 /\ fresh' = FALSE /\ done' = done
Can == steps < MaxSteps /\ (Polled => fresh)

\* The caller's event: today keyed by the window, and raised whenever the call is taken;
\* fixed keyed by the call's gen, and raised only when the call made a change.
CallerRaises(d, t) ==
    bus' = IF Fixed
           THEN IF gen' # SeenGen(power) THEN Raise(bus, d, t, gen') ELSE bus
           ELSE Raise(bus, d, t, window)

\* machines/start (providers.begin): refused while the machine stops; a second start while it
\* starts joins the first. start_machine raises started unless the answer says "online"
\* (running), so an agent's start that joins another start raises started again.
Start(who) ==
    /\ Can /\ who # "idle"
    /\ IF who \in Daemons THEN power \in {"stopped", "failed", "starting"}
                          ELSE power \in {"stopped", "failed"}
    /\ Call(IF power \in {"stopped", "failed"} THEN "starting" ELSE power)
    /\ IF who \in Daemons THEN CallerRaises(who, "started") ELSE UNCHANGED bus
    /\ Changed
    /\ UNCHANGED <<window, holder, last, lastGen, handovers>>

\* stop_machine, Stop in the window, idle stop: refused while the machine starts.
Stop(who) ==
    /\ Can
    /\ power = "running"
    /\ Call("stopping")
    /\ IF who \in Daemons THEN CallerRaises(who, "stopped") ELSE UNCHANGED bus
    /\ Changed
    /\ UNCHANGED <<window, holder, last, lastGen, handovers>>

\* delete_machine raises deleted with the machine's id; the provider shows "terminated"
\* before the machine leaves its list.
Delete(who) ==
    /\ Deletes /\ Can
    /\ power \notin {"terminated", "gone"}
    /\ Call("terminated")
    /\ bus' = IF who \in Daemons THEN Raise(bus, who, "deleted", MachineKey) ELSE bus
    /\ Changed
    /\ UNCHANGED <<window, holder, last, lastGen, handovers>>

\* The provider stops the machine on its own (a spot reclaim): the control plane does not
\* see it until it next reads the state.
Reclaim ==
    /\ Reclaims /\ Can
    /\ power = "running"
    /\ power' = "stopped"
    /\ Count("stopped")
    /\ Changed
    /\ UNCHANGED <<window, holder, last, lastGen, gen, cpClass, bus, handovers>>

\* The provider finishes a change, or a start fails.
Settle ==
    /\ \/ power = "starting" /\ power' \in IF StartsFail THEN {"running", "failed"} ELSE {"running"}
       \/ power = "stopping" /\ power' = "stopped"
       \/ power = "terminated" /\ power' = "gone"
    /\ Count(power')
    /\ fresh' = FALSE
    /\ UNCHANGED <<window, holder, last, lastGen, gen, cpClass, bus, steps, handovers, done>>

Tick ==
    /\ window < MaxWindow
    /\ window' = window + 1
    /\ UNCHANGED <<power, holder, last, lastGen, gen, cpClass, bus, realClass, want, steps,
                   handovers, fresh, done>>

\* The producer lease moves to another daemon (the holder stopped, or its lease ran out).
\* The fixed watcher keeps both the last row and the power key (#9088).
KeepRows == Fixed
DropRows == FALSE
Handover(d) ==
    /\ handovers < MaxHandovers
    /\ d # holder
    /\ holder' = d
    /\ last' = [e \in Daemons |-> IF e = d /\ KeepRows THEN last[holder] ELSE Nil]
    /\ lastGen' = [e \in Daemons |-> IF e = d /\ Fixed THEN lastGen[holder] ELSE -1]
    /\ handovers' = handovers + 1
    /\ fresh' = FALSE
    /\ UNCHANGED <<power, window, gen, cpClass, bus, realClass, want, steps, done>>

-----------------------------------------------------------------------------
(* The lifecycle watcher's look (lookAtMachines, lifecycleChanges).         *)

\* Today: compare the state with the last look's.
TodayList(was, now) ==
    IF was = Nil THEN <<>>
    ELSE IF TerminatedDeletes /\ now = "terminated" THEN <<<<"deleted", MachineKey>>>>
    ELSE IF now = "gone" THEN (IF was \in {"gone", "failed"} THEN <<>> ELSE <<<<"deleted", MachineKey>>>>)
    ELSE IF Class(was) = -1 /\ Class(now) = 1 THEN <<<<"started", window>>>>
    ELSE IF Class(was) = 1 /\ Class(now) = -1 THEN <<<<"stopped", window>>>>
    ELSE <<>>

\* Fixed: one event for each gen since the last look; deleted ends the machine.
RECURSIVE Gens(_, _)
Gens(from, to) == IF from > to THEN <<>> ELSE <<<<GenType(from), from>>>> \o Gens(from + 1, to)

FixedList(was, from, to, now) ==
    IF now = "gone" THEN (IF was \in {Nil, "gone"} THEN <<>> ELSE <<<<"deleted", MachineKey>>>>)
    ELSE IF now = "terminated" THEN <<<<"deleted", MachineKey>>>>
    ELSE IF from < 0 THEN <<>>
    ELSE Gens(from + 1, to)

Look ==
    /\ power # "gone" \/ last[holder] # "gone"
    /\ LET g == IF power = "gone" THEN gen ELSE SeenGen(power) IN
         /\ gen' = g
         /\ cpClass' = IF power = "gone" THEN cpClass ELSE SeenClass(power)
         /\ bus' = RaiseAll(bus, holder,
                     IF Fixed THEN FixedList(last[holder], lastGen[holder], g, power)
                              ELSE TodayList(last[holder], power))
         /\ lastGen' = [lastGen EXCEPT ![holder] = g]
    /\ last' = [last EXCEPT ![holder] = power]
    /\ fresh' = TRUE
    /\ UNCHANGED <<power, window, holder, realClass, want, steps, handovers, done>>

\* A quiet point after a look: nothing is on its way.
End ==
    /\ ~done
    /\ fresh
    /\ power \in {"running", "stopped", "failed", "gone"}
    /\ done' = TRUE
    /\ UNCHANGED <<power, window, holder, last, lastGen, gen, cpClass, bus, realClass, want,
                   steps, handovers, fresh>>

Next ==
    \/ done /\ UNCHANGED vars
    \/ ~done /\
       \/ \E who \in Actors : Start(who) \/ Stop(who) \/ Delete(who)
       \/ Reclaim \/ Settle \/ Tick \/ Look
       \/ \E d \in Daemons : Handover(d)
       \/ End

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Checks.                                                                 *)

Got(t) == Cardinality({i \in 1..Len(bus) : bus[i].type = t})

\* Each power change gives at most one event, whichever raiser sees it first.
AtMostOne == \A t \in Types : Got(t) <= want[t]

\* deleted is the last event of a machine.
DeletedLast == \A i \in 1..Len(bus) : bus[i].type = "deleted" => i = Len(bus)

\* At a quiet point, each power change has its event. A deleted machine's deleted covers the
\* changes that were not raised before it.
NoneLost ==
    done => IF power = "gone" THEN Got("deleted") = 1
            ELSE \A t \in Types : Got(t) >= want[t]
=============================================================================
