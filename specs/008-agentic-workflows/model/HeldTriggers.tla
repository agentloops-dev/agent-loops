---------------------------- MODULE HeldTriggers ----------------------------
EXTENDS Naturals, FiniteSets

\* Held workflow triggers, approval and Run Now (#9310, epic #9304). One workflow in
\* Go/internal/agentsd: its file's digest as the daemon last scanned it (a version), the
\* approved digest, Turn On and Turn Off, its held fire and its queue (workflowState in
\* workflows.json), the fires that goroutines carry to fire(), the run in progress (an agent
\* run, or a labelled workflow's broadcast), and a daemon that can restart.
\*
\* "closed" is the hold: the workflow's hours are closed or its cooldown has not passed.
\* fire() refuses a fire that is not by hand in the order of refusalLocked: off, awaiting
\* approval, outside its hours or cooling down, then busy.

CONSTANTS
    ReleaseDropsBeforeRefusal, \* TRUE: before #6104, releaseQueued let go of a held fire that fire() then refused as awaiting approval (#6035)
    OffCheckEndsByHandRuns,    \* TRUE: before #7896, endBroadcastsOfStoppedWorkflows ended a Run Now with triggers off (#7884)
    ReleaseKeepsHeld,          \* TRUE: the proposed fix of #9727, the record keeps a released fire until fire() starts it
    MaxVersion,                \* the file versions (edits are MaxVersion - 1)
    MaxTriggers,               \* the events that fire the workflow
    MaxRestarts,               \* the daemon's restarts
    MaxRunNow,                 \* the person's Run Now
    QueueLimit                 \* workflowQueueLimit (10 in the code)

VARIABLES
    version,   \* the digest of the file as the daemon last scanned it
    approved,  \* ApprovedDigest: 0 is none
    enabled,   \* triggers on (Turn On) or off (Turn Off)
    closed,    \* the hours are closed, or the cooldown has not passed
    labelled,  \* the workflow sends a broadcast (a labelled workflow), not an agent
    held,      \* HeldFire
    queued,    \* len(QueuedFires)
    fires,     \* the fires on their way to fire(): "event", and "held" or "queue" from releaseQueued
    run,       \* the run in progress
    up,        \* the daemon runs
    triggers, restarts, runNows,
    owed,          \* ghost: the fires that were held or queued and have not run or been turned off
    lost,          \* ghost: a held or queued fire was let go of with no run and no Turn Off
    takenAwaiting, \* ghost: releaseQueued let go of a held or queued fire while the file awaited approval
    pauseEnded     \* ghost: the off check ended a run that Run Now started with triggers off

vars == <<version, approved, enabled, closed, labelled, held, queued, fires, run, up,
          triggers, restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

NoRun == [on |-> FALSE, digest |-> 0, hand |-> FALSE, offStart |-> FALSE]
Runs == [on : BOOLEAN, digest : 0..MaxVersion, hand : BOOLEAN, offStart : BOOLEAN]
Kinds == {"event", "held", "queue"}
Kept == {"held", "queue"}

TypeOK ==
    /\ version \in 1..MaxVersion /\ approved \in 0..MaxVersion
    /\ enabled \in BOOLEAN /\ closed \in BOOLEAN /\ labelled \in BOOLEAN
    /\ held \in BOOLEAN /\ queued \in 0..QueueLimit + 1
    /\ fires \subseteq Kinds /\ run \in Runs /\ up \in BOOLEAN
    /\ owed \in 0..MaxTriggers
    /\ lost \in BOOLEAN /\ takenAwaiting \in BOOLEAN /\ pauseEnded \in BOOLEAN

Init ==
    /\ version = 1 /\ approved = 1
    /\ enabled \in BOOLEAN /\ closed \in BOOLEAN /\ labelled \in BOOLEAN
    /\ held = FALSE /\ queued = 0 /\ fires = {} /\ run = NoRun /\ up = TRUE
    /\ triggers = 0 /\ restarts = 0 /\ runNows = 0
    /\ owed = 0 /\ lost = FALSE /\ takenAwaiting = FALSE /\ pauseEnded = FALSE

Awaiting == version # approved

Started(hand) == [on |-> TRUE, digest |-> version, hand |-> hand, offStart |-> ~enabled]

\* fireWorkflows: an event that a trigger matches. fire() runs in a goroutine.
Trigger ==
    /\ up /\ triggers < MaxTriggers /\ "event" \notin fires
    /\ fires' = fires \cup {"event"} /\ triggers' = triggers + 1
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, run, up,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* refusalLocked for a fire that is not by hand.
Refusal(k) ==
    CASE ~enabled -> "off"
      [] Awaiting -> "awaiting"
      [] closed -> "hours"
      [] run.on \/ (queued > 0 /\ k # "queue") -> "busy"
      [] OTHER -> "none"

\* The record's held fire or queue entry that fire k came from. With ReleaseKeepsHeld it is
\* still in the record: it goes when the run starts.
FromRecord(k) == ReleaseKeepsHeld /\ k \in Kept
Gone(k) == FromRecord(k) /\ IF k = "held" THEN ~held ELSE queued = 0
Taken(k) ==
    /\ held' = (IF FromRecord(k) /\ k = "held" THEN FALSE ELSE held)
    /\ queued' = (IF FromRecord(k) /\ k = "queue" THEN queued - 1 ELSE queued)

\* fire(): weighed under workflowMu, then a run (with w := f.wf, the version it weighed), or
\* holdRefusedFireLocked: Queued goes to the queue (to its front from the queue),
\* OutsideHours and CoolingDown to the one held fire, and any other refusal is dropped.
Fire(k) ==
    /\ up /\ k \in fires /\ fires' = fires \ {k}
    /\ LET r == IF Gone(k) THEN "gone" ELSE Refusal(k) IN
       CASE r = "gone" ->
              \* With the fix: Turn Off refused its record entry meanwhile.
              UNCHANGED <<run, held, queued, owed, lost>>
         [] r = "none" ->
              /\ run' = Started(FALSE) /\ Taken(k)
              /\ owed' = (IF k \in Kept THEN owed - 1 ELSE owed)
              /\ UNCHANGED lost
         [] r = "off" ->
              /\ run' = run
              /\ held' = (IF FromRecord(k) THEN FALSE ELSE held)
              /\ queued' = (IF FromRecord(k) THEN 0 ELSE queued)
              /\ owed' = (IF k \in Kept THEN owed - 1 ELSE owed)
              /\ UNCHANGED lost
         [] r = "awaiting" ->
              \* Kept in the record with the fix; else dropped, and a held one is lost.
              /\ UNCHANGED <<run, held, queued, owed>>
              /\ lost' = (lost \/ (k \in Kept /\ ~ReleaseKeepsHeld))
         [] r = "hours" ->
              /\ run' = run /\ UNCHANGED lost
              /\ IF FromRecord(k)
                 THEN UNCHANGED <<held, queued, owed>>
                 ELSE /\ held' = TRUE /\ queued' = queued
                      \* One held fire: a second one held is the same fire.
                      /\ owed' = (IF held THEN (IF k \in Kept THEN owed - 1 ELSE owed)
                                  ELSE (IF k \in Kept THEN owed ELSE owed + 1))
         [] r = "busy" ->
              /\ run' = run /\ UNCHANGED lost
              /\ IF FromRecord(k)
                 THEN UNCHANGED <<held, queued, owed>>
                 ELSE IF k = "queue" \/ queued < QueueLimit
                      THEN /\ queued' = queued + 1 /\ held' = held
                           /\ owed' = (IF k \in Kept THEN owed ELSE owed + 1)
                      ELSE \* QueueFull: refused by a limit and said, so not owed.
                           /\ UNCHANGED <<held, queued>>
                           /\ owed' = (IF k \in Kept THEN owed - 1 ELSE owed)
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, up, triggers, restarts, runNows,
                   takenAwaiting, pauseEnded>>

\* releaseQueued, from the clock (with no run in progress) or as a run ends: drop all when
\* off; keep all while the file awaits approval (#6104); else one queued fire, or the held
\* fire when its hold has cleared. Without ReleaseKeepsHeld it is taken out of the record and
\* saved before the goroutine's fire() weighs it.
Release ==
    /\ up /\ ~run.on
    /\ IF ~enabled
       THEN /\ held' = FALSE /\ queued' = 0
            /\ UNCHANGED <<fires, owed, takenAwaiting>>
       ELSE IF Awaiting /\ ~ReleaseDropsBeforeRefusal
       THEN UNCHANGED <<held, queued, fires, owed, takenAwaiting>>
       ELSE LET k == IF queued > 0 THEN "queue"
                     ELSE IF held /\ ~closed THEN "held" ELSE "none"
            IN IF k = "none" \/ k \in fires
               THEN UNCHANGED <<held, queued, fires, owed, takenAwaiting>>
               ELSE /\ fires' = fires \cup {k}
                    /\ held' = (IF k = "held" /\ ~ReleaseKeepsHeld THEN FALSE ELSE held)
                    /\ queued' = (IF k = "queue" /\ ~ReleaseKeepsHeld THEN queued - 1 ELSE queued)
                    /\ takenAwaiting' = (takenAwaiting \/ Awaiting)
                    /\ UNCHANGED owed
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, run, up, triggers, restarts, runNows,
                   lost, pauseEnded>>

\* runWorkflow: Run now calls fire() at once, by hand. It skips the hours, the cooldown and
\* the off state, but not approval or a run in progress. It does not write the file.
RunNow ==
    /\ up /\ runNows < MaxRunNow /\ runNows' = runNows + 1
    /\ run' = IF Awaiting \/ run.on THEN run ELSE Started(TRUE)
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, fires, up, triggers,
                   restarts, owed, lost, takenAwaiting, pauseEnded>>

\* The agent's turn ends (workflowRunFinished), or the broadcast ends (End Now, its until:).
RunEnds ==
    /\ up /\ run.on /\ run' = NoRun
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, fires, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* The file changes and the daemon scans it: its digest is new, and it awaits approval.
EditFile ==
    /\ version < MaxVersion /\ version' = version + 1
    /\ UNCHANGED <<approved, enabled, closed, labelled, held, queued, fires, run, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* approveWorkflow refuses a digest that is not the file's now, so the person approves the
\* version the daemon has.
Approve ==
    /\ up /\ Awaiting /\ approved' = version
    /\ UNCHANGED <<version, enabled, closed, labelled, held, queued, fires, run, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* enableWorkflow(false): the held fire and the queue are refused, and the workflow's
\* broadcasts end (endedByOff), Run Now's too.
TurnOff ==
    /\ up /\ enabled' = FALSE /\ held' = FALSE /\ queued' = 0
    /\ run' = IF labelled THEN NoRun ELSE run
    \* A fire on its way to fire() is refused there as off. With the fix it is gone with its
    \* record entry.
    /\ owed' = IF ReleaseKeepsHeld THEN 0 ELSE Cardinality(fires \cap Kept)
    /\ UNCHANGED <<version, approved, closed, labelled, fires, up, triggers, restarts, runNows,
                   lost, takenAwaiting, pauseEnded>>

TurnOn ==
    /\ up /\ ~enabled /\ enabled' = TRUE
    /\ UNCHANGED <<version, approved, closed, labelled, held, queued, fires, run, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* endBroadcastsOfStoppedWorkflows: a labelled workflow that is off ends its broadcasts,
\* except one started with triggers off (StartedWithTriggersOff, #7896).
OffCheck ==
    /\ up
    /\ IF labelled /\ run.on /\ ~enabled /\ (~run.offStart \/ OffCheckEndsByHandRuns)
       THEN /\ run' = NoRun /\ pauseEnded' = (pauseEnded \/ run.offStart)
       ELSE UNCHANGED <<run, pauseEnded>>
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, fires, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting>>

\* The hours open or close, or the cooldown passes or begins.
Open ==
    /\ closed /\ closed' = FALSE
    /\ UNCHANGED <<version, approved, enabled, labelled, held, queued, fires, run, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>
Close ==
    /\ ~closed /\ closed' = TRUE
    /\ UNCHANGED <<version, approved, enabled, labelled, held, queued, fires, run, up, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

\* The daemon stops: the goroutines and their fires go. workflows.json keeps the held fire,
\* the queue and the approval; restoreRuns keeps a run whose agent works, and a broadcast is
\* kept in its file.
Crash ==
    /\ up /\ restarts < MaxRestarts /\ up' = FALSE /\ restarts' = restarts + 1 /\ fires' = {}
    /\ lost' = (lost \/ (~ReleaseKeepsHeld /\ fires \cap Kept # {}))
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, run, triggers,
                   runNows, owed, takenAwaiting, pauseEnded>>
Start ==
    /\ ~up /\ up' = TRUE
    /\ UNCHANGED <<version, approved, enabled, closed, labelled, held, queued, fires, run, triggers,
                   restarts, runNows, owed, lost, takenAwaiting, pauseEnded>>

Next ==
    \/ Trigger \/ \E k \in Kinds : Fire(k) \/ Release \/ RunNow \/ RunEnds
    \/ EditFile \/ Approve \/ TurnOff \/ TurnOn \/ OffCheck \/ Open \/ Close \/ Crash \/ Start

Spec == Init /\ [][Next]_vars

\* The assumptions of HeldProceeds: the daemon weighs its fires, releases what is held and
\* starts again after a stop, and each run ends.
FairSpec ==
    /\ Spec
    /\ \A k \in Kinds : WF_vars(Fire(k))
    /\ WF_vars(Release) /\ WF_vars(RunEnds) /\ WF_vars(Start)

-----------------------------------------------------------------------------
\* Safety.

\* Every run starts with the approved version, and runs the version it weighed. fire()
\* checks the approval and takes w := f.wf under one hold of workflowMu.
RunsApproved == [][run'.on /\ ~run.on => run'.digest = approved /\ run'.digest = version]_vars

\* releaseQueued lets go of no held or queued fire while the file awaits approval (#6104).
HeldNotLost == ~takenAwaiting

\* No held or queued fire goes with no run, except by Turn Off or a limit.
HeldKept == ~lost

\* Run Now does not turn the triggers on, and the off check does not end a run that Run Now
\* started with the triggers off. Turn Off ends it (TurnOff, and TurnOffEnds).
RunNowKeepsOff == ~pauseEnded
RunNowLeavesOff == [][RunNow => enabled' = enabled]_vars
TurnOffEnds == [][TurnOff => ~(labelled /\ run'.on)]_vars

-----------------------------------------------------------------------------
\* Progress.

\* The hold has cleared and stays clear: the daemon runs, the hours are open (the cooldown
\* has passed), and the file's version is approved, with no edit after it.
Settled == up /\ ~closed /\ ~Awaiting

\* With weak fairness on fire(), releaseQueued, the end of a run and the daemon's start: when
\* the hold clears for good, every held or queued fire runs (or Turn Off refuses it).
HeldProceeds == <>[]Settled => <>[](owed = 0)
=============================================================================
