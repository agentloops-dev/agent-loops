---------------------------- MODULE MachineRows ----------------------------
(***************************************************************************)
(* A client's row for one machine, from machine lists and host notes that  *)
(* come out of order (#9011, #8205): Web/src/model/hostNotes.ts and        *)
(* Packages/AgentsKit/Sources/AgentsKitCore/Sidebar/HostRowNotes.swift.    *)
(*                                                                         *)
(* The machine's state has a version: each change adds one. Each change    *)
(* sends a control/hostChanged note, and the notes come in order. A client *)
(* asks for machines/list (or machines/start) at any time; the daemon      *)
(* answers with the state when it serves the ask, and answers can come     *)
(* back in any order, before or after notes sent later.                    *)
(*                                                                         *)
(* Rule says what the client does with an answer:                          *)
(*   "always" before #8250 (#8205): the answer replaces the row;           *)
(*   "notes"  #8250: the answer replaces the row unless a note came after  *)
(*            the ask (a generation count of notes);                       *)
(*   "version" the proposed fix: each row carries its version (the power   *)
(*            gen of MachinePower.tla), and an older one never replaces a  *)
(*            newer one, from an answer or a note.                         *)
(***************************************************************************)
EXTENDS Naturals, Sequences

CONSTANTS
    Rule,        \* "always", "notes" or "version"
    MaxChanges,  \* how many changes of the machine
    MaxAsks      \* how many lists the client asks for

VARIABLES
    version,   \* the machine's state now, as a version
    notes,     \* notes on their way, in order: the version each says
    heard,     \* how many notes the client has heard (its generation)
    asks,      \* asks not served yet: the generation when asked
    answers,   \* answers on their way: generation when asked and the version served
    shown,     \* the version the client's row shows
    asked      \* how many asks so far

vars == <<version, notes, heard, asks, answers, shown, asked>>

Init ==
    /\ version = 0
    /\ notes = <<>>
    /\ heard = 0
    /\ asks = {}
    /\ answers = {}
    /\ shown = 0
    /\ asked = 0

Change ==
    /\ version < MaxChanges
    /\ version' = version + 1
    /\ notes' = Append(notes, version + 1)
    /\ UNCHANGED <<heard, asks, answers, shown, asked>>

Ask ==
    /\ asked < MaxAsks
    /\ asks' = asks \cup {[gen |-> heard, id |-> asked]}
    /\ asked' = asked + 1
    /\ UNCHANGED <<version, notes, heard, answers, shown>>

\* The daemon serves an ask with the state now.
Serve ==
    /\ \E a \in asks :
         /\ asks' = asks \ {a}
         /\ answers' = answers \cup {[gen |-> a.gen, id |-> a.id, v |-> version]}
    /\ UNCHANGED <<version, notes, heard, shown, asked>>

\* A note comes: the row takes it at once (with "version", only when it is not older).
Note ==
    /\ notes # <<>>
    /\ shown' = IF Rule = "version" /\ Head(notes) < shown THEN shown ELSE Head(notes)
    /\ notes' = Tail(notes)
    /\ heard' = heard + 1
    /\ UNCHANGED <<version, asks, answers, asked>>

Takes(a) ==
    CASE Rule = "always"  -> TRUE
      [] Rule = "notes"   -> heard <= a.gen
      [] Rule = "version" -> a.v >= shown

Answer ==
    /\ \E a \in answers :
         /\ answers' = answers \ {a}
         /\ shown' = IF Takes(a) THEN a.v ELSE shown
    /\ UNCHANGED <<version, notes, heard, asks, asked>>

Next == Change \/ Ask \/ Serve \/ Note \/ Answer

Spec == Init /\ [][Next]_vars

TypeOK ==
    /\ version \in 0..MaxChanges
    /\ shown \in 0..MaxChanges
    /\ heard \in 0..MaxChanges

\* An older list never replaces a newer state in a client (#8205).
NeverOlder == [][shown' >= shown]_shown

\* Once nothing is on its way, the row shows the machine's state.
Settled == (notes = <<>> /\ asks = {} /\ answers = {}) => shown = version
=============================================================================
