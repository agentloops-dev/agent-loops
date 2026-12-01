--------------------------- MODULE AutopilotLane ---------------------------
EXTENDS Naturals, FiniteSets

\* One folder, two ready issues that nothing else takes, one run of the loop at
\* a time (autopilotrun.go, autopilotlanes.go, autopilotpause.go). The flags
\* choose the Go behaviour (FALSE) or a fix (TRUE) for each defect found.
CONSTANTS Items,           \* the issues a lane can start for
          Limit,           \* the folder's running-helper limit
          PrLimit,         \* the folder's open-PR limit
          TakenBySession,  \* the loop skips an issue that has a live session
          CountsOwnLanes,  \* the loop's limit count includes its own lanes
          CheckAtomic,     \* the limit is checked again where the session is made
          LanesHonourPause,\* a lane start reads the recorded main pause
          RepairRow,       \* a run writes the started row an interrupted run lost
          Quiet            \* no other starter, no red main (progress runs)

VARIABLES sess,      \* live sessions of the loop's lanes, by issue (agent record)
          other,     \* live sessions that other starters made (count)
          row,       \* the lane's row in autopilot-status.json
          mainPause, \* the "main" row of the status is paused
          mainRed,   \* main has been red for too long (the forge, not saved)
          done,      \* the issue's work has merged
          prs,       \* open pull requests
          pc,        \* the loop's place in a run (memory)
          pick,      \* the issue the run chose (memory)
          up, crashes

vars == <<sess, other, row, mainPause, mainRed, done, prs, pc, pick, up, crashes>>

RECURSIVE SumOf(_)
SumOf(S) == IF S = {} THEN 0 ELSE LET x == CHOOSE x \in S : TRUE IN sess[x] + SumOf(S \ {x})
Own == SumOf(Items)
Running == Own + other
Seen == other + (IF CountsOwnLanes THEN Own ELSE 0)
Room == Seen < Limit /\ prs < PrLimit
Ready(i) == ~done[i] /\ (sess[i] = 0 \/ ~TakenBySession)

Init ==
    /\ sess = [i \in Items |-> 0] /\ other = 0
    /\ row = [i \in Items |-> "none"] /\ mainPause = FALSE /\ mainRed = FALSE
    /\ done = [i \in Items |-> FALSE] /\ prs = 0
    /\ pc = "idle" /\ pick = "none" /\ up = TRUE /\ crashes = 0

\* ---- the loop (one goroutine) ----

\* A run reads main first. Leads read the result; lanes do not (Go).
Wake ==
    /\ up /\ pc = "idle"
    /\ mainPause' = mainRed
    /\ pc' = "read"
    \* The fix: the run first writes the started row an interrupted run lost.
    /\ row' = [i \in Items |-> IF RepairRow /\ sess[i] > 0 THEN "started" ELSE row[i]]
    /\ UNCHANGED <<sess, other, mainRed, done, prs, pick, up, crashes>>

\* The top ready issue, and whether the room has a place for it.
Choose(i) ==
    /\ up /\ pc = "read" /\ Ready(i)
    /\ IF Room /\ (~LanesHonourPause \/ ~mainPause)
       THEN /\ pc' = "checked" /\ pick' = i /\ row' = row
       ELSE /\ pc' = "idle" /\ pick' = "none"
            /\ row' = [row EXCEPT ![i] = "waiting"]
    /\ UNCHANGED <<sess, other, mainPause, mainRed, done, prs, up, crashes>>

NothingReady ==
    /\ up /\ pc = "read" /\ \A i \in Items : ~Ready(i)
    /\ pc' = "idle"
    /\ UNCHANGED <<sess, other, row, mainPause, mainRed, done, prs, pick, up, crashes>>

\* startFor makes the session and saves its record: durable at once.
StartSession ==
    /\ up /\ pc = "checked"
    /\ (~CheckAtomic \/ (Running < Limit /\ (~LanesHonourPause \/ ~mainPause)))
    /\ sess' = [sess EXCEPT ![pick] = @ + 1]
    /\ pc' = "started"
    /\ UNCHANGED <<other, row, mainPause, mainRed, done, prs, pick, up, crashes>>

\* autopilotNote writes the started row and raises autopilot.started.
Note ==
    /\ up /\ pc = "started"
    /\ row' = [row EXCEPT ![pick] = "started"]
    /\ pc' = "idle" /\ pick' = "none"
    /\ UNCHANGED <<sess, other, mainPause, mainRed, done, prs, up, crashes>>

\* One whole run with no crash inside it: Wake, Choose, StartSession and Note.
\* The Go trace test samples the state after each run (LaneTrace.tla).
Run(i) ==
    /\ up /\ pc = "idle" /\ ~mainRed /\ Ready(i) /\ Room /\ (~LanesHonourPause \/ ~mainPause)
    /\ sess' = [sess EXCEPT ![i] = @ + 1]
    /\ row' = [row EXCEPT ![i] = "started"]
    /\ UNCHANGED <<other, mainPause, mainRed, done, prs, pc, pick, up, crashes>>

\* ---- the daemon ----

Crash ==
    /\ up /\ crashes < 1
    /\ up' = FALSE /\ crashes' = crashes + 1
    /\ pc' = "idle" /\ pick' = "none"
    /\ UNCHANGED <<sess, other, row, mainPause, mainRed, done, prs>>

Restart ==
    /\ ~up /\ up' = TRUE
    /\ UNCHANGED <<sess, other, row, mainPause, mainRed, done, prs, pc, pick, crashes>>

\* ---- the world ----

\* start_session checks the limit and reserves its place in one step.
OtherStart ==
    /\ ~Quiet /\ Running < Limit /\ other < Limit
    /\ other' = other + 1
    /\ UNCHANGED <<sess, row, mainPause, mainRed, done, prs, pc, pick, up, crashes>>

OtherEnd ==
    /\ ~Quiet /\ other > 0
    /\ other' = other - 1
    /\ UNCHANGED <<sess, row, mainPause, mainRed, done, prs, pc, pick, up, crashes>>

FlipRed ==
    /\ ~Quiet
    /\ mainRed' = ~mainRed
    /\ UNCHANGED <<sess, other, row, mainPause, done, prs, pc, pick, up, crashes>>

OpenPR(i) ==
    /\ ~Quiet /\ sess[i] > 0 /\ ~done[i] /\ prs < PrLimit
    /\ prs' = prs + 1
    /\ UNCHANGED <<sess, other, row, mainPause, mainRed, done, pc, pick, up, crashes>>

\* The PR merges: the issue is done and the lane's session is archived.
Merge(i) ==
    /\ ~Quiet /\ sess[i] > 0 /\ prs > 0 /\ ~done[i]
    /\ done' = [done EXCEPT ![i] = TRUE]
    /\ sess' = [sess EXCEPT ![i] = 0]
    /\ prs' = prs - 1
    /\ UNCHANGED <<other, row, mainPause, mainRed, pc, pick, up, crashes>>

Next ==
    \/ Wake \/ NothingReady \/ StartSession \/ Note \/ Crash \/ Restart
    \/ OtherStart \/ OtherEnd \/ FlipRed
    \/ \E i \in Items : Choose(i) \/ OpenPR(i) \/ Merge(i)

Spec ==
    /\ Init /\ [][Next]_vars
    /\ WF_vars(Wake) /\ WF_vars(StartSession) /\ WF_vars(Note)
    /\ WF_vars(Restart) /\ WF_vars(NothingReady)
    /\ \A i \in Items : WF_vars(Choose(i))

\* ---- what must hold ----
NoDoubleStart == \A i \in Items : sess[i] <= 1
LimitHolds == Running <= Limit
\* A lane never starts while the recorded pause on main stands.
PauseHolds == [][\A i \in Items : sess'[i] > sess[i] => ~mainPause]_vars
\* An issue whose lane is running says so, once the loop runs again.
StatusTells == \A i \in Items : (sess[i] > 0 /\ up) ~> (row[i] = "started" \/ sess[i] = 0)
\* A ready issue with room is never lost to a restart.
ReadyStarts == (\E i \in Items : Ready(i)) ~> (\E i \in Items : sess[i] > 0 \/ done[i])

=============================================================================
