----------------------------- MODULE LeaseQueue -----------------------------
\* The lease book with several resources, waiters, extension, expiry while the
\* daemon is down and the order of each line (#8041). LeaseHandoff models how
\* one grant wakes its waiter. This module leaves the waits out and models the
\* book, the lease timer and the daemon's restarts.
EXTENDS Naturals, Sequences, FiniteSets

\* ArmTimerOnLoad: reading the book arms the lease timer when a lease is held.
\* The other three flags are deliberate defects for the broken variants.
CONSTANTS ArmTimerOnLoad, ExtendPastLine, ReorderOnLoad, ServeOverCap, MaxCrashes

Agents == {"a1", "a2", "a3"}
\* "x" is an exclusive resource (a simulator, the screen). "y" is a capacity
\* resource with two places and a gate: the machine's level or the CI queue
\* can hold its next grant back (build, ci, capacity).
Resources == {"x", "y"}
Cap == [r \in Resources |-> IF r = "x" THEN 1 ELSE 2]
Gated == {"y"}

VARIABLES
    held,       \* durable: the holders of each resource
    line,       \* durable: each resource's line, in its order
    due,        \* time: holders whose ExpiresAt has passed
    spent,      \* time: holders whose GrantedAt + ceiling has passed
    gate,       \* environment: a gated resource may grant now
    daemon,     \* "up" or "down"
    loaded,     \* memory: the book was read since the daemon started
    timer,      \* memory: the lease timer is armed
    crashes,    \* bound on crashes
    shadow,     \* ghost: each line in the order its waiters joined it
    outOfOrder  \* ghost: a grant passed a waiter that joined earlier

vars == <<held, line, due, spent, gate, daemon, loaded, timer, crashes,
          shadow, outOfOrder>>

Range(s) == {s[i] : i \in 1..Len(s)}
Min(a, b) == IF a < b THEN a ELSE b
Without(s, S) == SelectSeq(s, LAMBDA x : x \notin S)
Reverse(s) == [i \in 1..Len(s) |-> s[Len(s) - i + 1]]
Open(r) == r \notin Gated \/ gate[r]
SomeHeld(h) == \E r \in Resources : h[r] # {}

Init ==
    /\ held = [r \in Resources |-> {}]
    /\ line = [r \in Resources |-> <<>>]
    /\ due = [r \in Resources |-> {}]
    /\ spent = [r \in Resources |-> {}]
    /\ gate = [r \in Gated |-> TRUE]
    /\ daemon = "up"
    /\ loaded = TRUE
    /\ timer = FALSE
    /\ crashes = 0
    /\ shadow = [r \in Resources |-> <<>>]
    /\ outOfOrder = FALSE

\* handOn: free places go to the head of the line while the gate is open.
Take(r, h, l, Rs) ==
    IF r \in Rs /\ Open(r) /\ Cardinality(h[r]) < Cap[r]
    THEN Min(Cap[r] - Cardinality(h[r]), Len(l[r]))
    ELSE 0
Granted(r, h, l, Rs) == Range(SubSeq(l[r], 1, Take(r, h, l, Rs)))
Grants(h, l, Rs) == UNION {Granted(r, h, l, Rs) : r \in Resources}

\* The book after handOn on Rs, from holders h and lines l.
HandOn(h, l, Rs) ==
    /\ held' = [r \in Resources |-> h[r] \cup Granted(r, h, l, Rs)]
    /\ line' = [r \in Resources |-> SubSeq(l[r], Take(r, h, l, Rs) + 1, Len(l[r]))]
    /\ shadow' = [r \in Resources |-> Without(shadow[r], Granted(r, h, l, Rs))]
    /\ outOfOrder' = \/ outOfOrder
                     \/ \E r \in Resources :
                          SubSeq(l[r], 1, Take(r, h, l, Rs))
                            # SubSeq(shadow[r], 1, Take(r, h, l, Rs))
    /\ due' = [r \in Resources |-> due[r] \cap h[r]]
    /\ spent' = [r \in Resources |-> spent[r] \cap h[r]]

\* loadLeases: the saved line, then lapse and handOn for every resource.
Lapsed == [r \in Resources |-> held[r] \ due[r]]
LoadedLine == [r \in Resources |-> IF ReorderOnLoad THEN Reverse(line[r]) ELSE line[r]]
LoadEvents == (\E r \in Resources : due[r] # {}) \/ Grants(Lapsed, LoadedLine, Resources) # {}

\* lease_resource. An agent in line asks again only to be told its place.
Ask(a, r) ==
    /\ daemon = "up" /\ loaded
    /\ a \notin Range(line[r])
    /\ IF a \in held[r]
       \* extendHeldLease: while others wait, not past GrantedAt + ceiling.
       THEN /\ due' = [due EXCEPT ![r] =
                         IF line[r] = <<>> \/ a \notin spent[r] \/ ExtendPastLine
                         THEN @ \ {a} ELSE @]
            /\ UNCHANGED <<held, line, spent, shadow, outOfOrder>>
       ELSE IF Cardinality(held[r]) < Cap[r] /\ line[r] = <<>> /\ Open(r)
       THEN /\ held' = [held EXCEPT ![r] = @ \cup {a}]
            /\ UNCHANGED <<line, due, spent, shadow, outOfOrder>>
       ELSE /\ line' = [line EXCEPT ![r] = Append(@, a)]
            /\ shadow' = [shadow EXCEPT ![r] = Append(@, a)]
            /\ UNCHANGED <<held, due, spent, outOfOrder>>
    /\ timer' = SomeHeld(held')
    /\ UNCHANGED <<gate, daemon, loaded, crashes>>

\* release_resource: the place goes to this resource's line.
Release(a, r) ==
    /\ daemon = "up" /\ loaded /\ a \in held[r]
    /\ HandOn([held EXCEPT ![r] = @ \ {a}], line, {r})
    /\ timer' = SomeHeld(held')
    /\ UNCHANGED <<gate, daemon, loaded, crashes>>

\* The timer in leasesChanged: lapse ends what ran out and hands it on.
Lapse ==
    /\ daemon = "up" /\ loaded /\ timer
    /\ \E r \in Resources : due[r] # {}
    /\ HandOn(Lapsed, line, Resources)
    /\ timer' = SomeHeld(held')
    /\ UNCHANGED <<gate, daemon, loaded, crashes>>

\* serveCapacityLine: one grant a look while the gate is open.
Serve(r) ==
    /\ daemon = "up" /\ loaded /\ r \in Gated /\ gate[r]
    /\ line[r] # <<>>
    /\ Cardinality(held[r]) < Cap[r] \/ ServeOverCap
    /\ held' = [held EXCEPT ![r] = @ \cup {Head(line[r])}]
    /\ line' = [line EXCEPT ![r] = Tail(@)]
    /\ shadow' = [shadow EXCEPT ![r] = Without(@, {Head(line[r])})]
    /\ outOfOrder' = (outOfOrder \/ Head(line[r]) # Head(shadow[r]))
    /\ timer' = TRUE
    /\ UNCHANGED <<due, spent, gate, daemon, loaded, crashes>>

\* A resources/snapshot or other call that reads the book first after a start.
LoadByCall ==
    /\ daemon = "up" /\ ~loaded
    /\ HandOn(Lapsed, LoadedLine, Resources)
    /\ loaded' = TRUE
    /\ timer' = (ArmTimerOnLoad \/ LoadEvents) /\ SomeHeld(held')
    /\ UNCHANGED <<gate, daemon, crashes>>

\* Startup and reconcileLineWaits. The book is read only when a line wait is
\* open: every agent in a line has one. leasesChanged runs only for an agent
\* that the load granted while its wait was open (an orphan).
Start ==
    /\ daemon = "down"
    /\ daemon' = "up"
    /\ IF \E r \in Resources : line[r] # <<>>
       THEN /\ HandOn(Lapsed, LoadedLine, Resources)
            /\ loaded' = TRUE
            /\ timer' = /\ ArmTimerOnLoad \/ Grants(Lapsed, LoadedLine, Resources) # {}
                        /\ SomeHeld(held')
       ELSE /\ loaded' = FALSE
            /\ timer' = FALSE
            /\ UNCHANGED <<held, line, due, spent, shadow, outOfOrder>>
    /\ UNCHANGED <<gate, crashes>>

Crash ==
    /\ daemon = "up" /\ crashes < MaxCrashes
    /\ daemon' = "down"
    /\ loaded' = FALSE
    /\ timer' = FALSE
    /\ crashes' = crashes + 1
    /\ UNCHANGED <<held, line, due, spent, gate, shadow, outOfOrder>>

\* Time passes in every daemon state, so a lease can run out while it is down.
TickDue(a, r) ==
    /\ a \in held[r] \ due[r]
    /\ due' = [due EXCEPT ![r] = @ \cup {a}]
    /\ UNCHANGED <<held, line, spent, gate, daemon, loaded, timer, crashes,
                    shadow, outOfOrder>>

TickSpent(a, r) ==
    /\ a \in held[r] \ spent[r]
    /\ spent' = [spent EXCEPT ![r] = @ \cup {a}]
    /\ UNCHANGED <<held, line, due, gate, daemon, loaded, timer, crashes,
                    shadow, outOfOrder>>

CloseGate(r) ==
    /\ gate[r]
    /\ gate' = [gate EXCEPT ![r] = FALSE]
    /\ UNCHANGED <<held, line, due, spent, daemon, loaded, timer, crashes,
                    shadow, outOfOrder>>

OpenGate(r) ==
    /\ ~gate[r]
    /\ gate' = [gate EXCEPT ![r] = TRUE]
    /\ UNCHANGED <<held, line, due, spent, daemon, loaded, timer, crashes,
                    shadow, outOfOrder>>

Next ==
    \/ \E a \in Agents, r \in Resources :
          Ask(a, r) \/ Release(a, r) \/ TickDue(a, r) \/ TickSpent(a, r)
    \/ \E r \in Gated : Serve(r) \/ CloseGate(r) \/ OpenGate(r)
    \/ Lapse \/ LoadByCall \/ Start \/ Crash

\* Agents ask, release and extend at will: a holder may never let go. The
\* daemon's own steps, time and an open gate are fair. Serve is strongly fair,
\* so a gate that keeps closing still lets the line through.
Spec ==
    /\ Init /\ [][Next]_vars
    /\ WF_vars(Lapse) /\ WF_vars(Start)
    /\ \A a \in Agents, r \in Resources :
          WF_vars(TickDue(a, r)) /\ WF_vars(TickSpent(a, r))
    /\ \A r \in Gated : WF_vars(OpenGate(r)) /\ SF_vars(Serve(r))

\* Exclusive ownership of "x", and "y" never over its places.
WithinPlaces == \A r \in Resources : Cardinality(held[r]) <= Cap[r]
OneRole == \A r \in Resources :
              /\ held[r] \cap Range(line[r]) = {}
              /\ Len(line[r]) = Cardinality(Range(line[r]))
              /\ due[r] \subseteq held[r] /\ spent[r] \subseteq held[r]
\* Each grant from a line goes to the waiter that joined it first, across restarts.
InOrder == ~outOfOrder
NoStarvation == \A a \in Agents, r \in Resources :
                    (a \in Range(line[r])) ~> (a \in held[r])

=============================================================================
