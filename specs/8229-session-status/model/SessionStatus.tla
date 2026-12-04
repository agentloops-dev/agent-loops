---------------------------- MODULE SessionStatus ----------------------------
EXTENDS Naturals

\* One session's status over time (#8229, epic #8227): the record the daemon keeps
\* (state, report, outcomeAsked, event wait, endedReason, continueWhenBack), the card's
\* StatusShape, the sidebar's AgentGroup, and the daemon's own Group (group.go) that counts
\* the folder's badge. The row of Packages/AgentsKit/Tests/AgentsKitTests/Fixtures/web/status/
\* agreement.json (#8228) fixed the mapping; this adds the order of events. The flags choose
\* today's behaviour (TRUE for the first three) or the fix.
CONSTANTS UnaccountedNeedsEndTurn, \* StatusShape's "finished without saying how" needs endTurn (#8314)
          DaemonSpentIsStopped,    \* the daemon's Group puts a spent allowance under stopped
          RearmOnRestart,          \* a restart arms the waits kept on records (resumeContinues)
          PersonQuiet,             \* the person does nothing (progress runs)
          MaxTurns,                \* turns that the person or the app starts
          ByPerson,                \* a person started it (no starting agent): never queued (#8341)
          MaxCrashes

VARIABLES state,   \* Agent.state
          report,  \* Agent.report's outcome ("waiting" is a block that names agents or a time)
          asked,   \* Agent.outcomeAsked
          wait,    \* Agent.eventWait: none, open, forPerson, ended
          ended,   \* Agent.endedReason
          allow,   \* Agent.continueWhenBack is set
          armed,   \* the daemon holds a timer for it (memory, lost in a crash)
          back,    \* the app's isComingBack: a restart's pick-up has not landed
          up,      \* the daemon runs
          turns, crashes

vars == <<state, report, asked, wait, ended, allow, armed, back, up, turns, crashes>>

States == {"starting", "running", "waitingOnUser", "finished", "stopped", "archived", "queued"}
Reports == {"none", "done", "needsAnswer", "waiting", "nothingToDo"}
Waits == {"none", "open", "forPerson", "ended"}
Endings == {"none", "endTurn", "cancelled", "stoppedByAgent", "stoppedByAdmin",
            "allowanceSpent", "runtimeError", "daemonGone"}
Deliberate == {"cancelled", "stoppedByAgent", "stoppedByAdmin"}
Groups == {"needsAttention", "waiting", "running", "finished", "stopped", "archived"}
Shapes == {"working", "needsYou", "waiting", "done", "stopped"}

\* --- The three readings of a record ------------------------------------------------

Settled(wants, rp, wt) ==
    IF wants THEN "needsAttention"
    ELSE IF rp = "waiting" \/ wt \in {"open", "forPerson"} THEN "waiting"
    ELSE "finished"

\* AgentGroup.init(for:...), the sidebar.
GroupOf(st, rp, ak, wt, en, al) ==
    LET wants == rp = "needsAnswer" \/ wt = "forPerson"
    IN CASE st = "starting" -> "running"
         [] st = "waitingOnUser" -> "needsAttention"
         [] st = "running" -> IF ak THEN Settled(wants \/ rp = "none", rp, wt) ELSE "running"
         [] st = "finished" -> Settled(wants \/ (ak /\ rp = "none"), rp, wt)
         [] st = "stopped" -> IF al THEN "waiting"
                              ELSE IF en \in Deliberate THEN "stopped" ELSE "needsAttention"
         [] st = "archived" -> "archived"
         [] st = "queued" -> "waiting"

\* Group(a) in Go/internal/agentsd/group.go: the daemon's counts, the badge, the attention
\* list and archive requests. It ignores continueWhenBack and puts a spent allowance
\* under stopped.
DaemonGroupOf(st, rp, ak, wt, en, al) ==
    IF st = "stopped"
    THEN IF DaemonSpentIsStopped
         THEN IF en \in Deliberate \union {"allowanceSpent"} THEN "stopped" ELSE "needsAttention"
         ELSE GroupOf(st, rp, ak, wt, en, al)
    ELSE GroupOf(st, rp, ak, wt, en, al)

\* StatusShape.init(row:isComingBack:), the card.
ShapeOf(st, rp, ak, wt, en, al, bk) ==
    LET unaccounted == rp = "none" /\ ak /\ (en = "endTurn" \/ ~UnaccountedNeedsEndTurn)
    IN IF bk THEN "working"
       ELSE CASE st \in {"starting", "running"} -> "working"
              [] st = "waitingOnUser" -> "needsYou"
              [] st = "finished" ->
                   IF unaccounted \/ rp = "needsAnswer" \/ wt = "forPerson" THEN "needsYou"
                   ELSE IF rp = "waiting" \/ wt = "open" THEN "waiting"
                   ELSE "done"
              [] st = "stopped" ->
                   IF al THEN "waiting"
                   ELSE IF en \notin Deliberate THEN "needsYou" ELSE "stopped"
              [] st = "archived" -> "stopped"
              [] st = "queued" -> "waiting"

Agrees(shape, group) ==
    CASE shape = "done" -> group = "finished"
      [] shape = "needsYou" -> group = "needsAttention"
      [] shape = "stopped" -> group \in {"stopped", "archived"}
      [] shape = "waiting" -> group = "waiting"
      [] shape = "working" -> group = "running"

Group == GroupOf(state, report, asked, wait, ended, allow)
DaemonGroup == DaemonGroupOf(state, report, asked, wait, ended, allow)
Shape == ShapeOf(state, report, asked, wait, ended, allow, back)

\* --- Actions -----------------------------------------------------------------------

\* A person's start takes its places at once, also past the limits; only a helper's start
\* (an agent, a lead, Autopilot, a workflow) waits in the queue (#8341, #4580).
Init == /\ state \in IF ByPerson THEN {"starting"} ELSE {"starting", "queued"}
        /\ report = "none" /\ asked = FALSE /\ wait = "none" /\ ended = "none"
        /\ allow = FALSE /\ armed = FALSE /\ back = FALSE /\ up = TRUE
        /\ turns = 0 /\ crashes = 0

Turn == turns < MaxTurns /\ turns' = turns + 1

Dequeue == /\ up /\ state = "queued" /\ state' = "starting"
           /\ UNCHANGED <<report, asked, wait, ended, allow, armed, back, up, turns, crashes>>

Run == /\ up /\ state = "starting" /\ state' = "running"
       /\ UNCHANGED <<report, asked, wait, ended, allow, armed, back, up, turns, crashes>>

\* A question mid-turn holds the runtime.
Ask == /\ up /\ state = "running" /\ Turn /\ state' = "waitingOnUser"
       /\ UNCHANGED <<report, asked, wait, ended, allow, armed, back, up, crashes>>

Answer == /\ up /\ state = "waitingOnUser" /\ state' = "running"
          /\ UNCHANGED <<report, asked, wait, ended, allow, armed, back, up, turns, crashes>>

\* A turn ends: with a report or none, an event wait left open, and endTurn or cancelled.
Finish == /\ up /\ state = "running"
          /\ \E r \in Reports, e \in {"endTurn", "cancelled"}, w \in {"none", "open", "forPerson"} :
                /\ state' = "finished" /\ report' = r /\ ended' = e /\ wait' = w
          /\ UNCHANGED <<asked, allow, armed, back, up, turns, crashes>>

\* The app asks how it went, when a finished turn left no report (turns.go clears both
\* the report and the question for the next turn).
AskOutcome == /\ up /\ state = "finished" /\ report = "none" /\ ~asked /\ wait \in {"none", "ended"}
              /\ Turn /\ state' = "running" /\ asked' = TRUE /\ ended' = "none"
              /\ UNCHANGED <<report, wait, allow, armed, back, up, crashes>>

\* The person writes in a finished or stopped chat: a new turn, nothing carried over.
NewTurn == /\ ~PersonQuiet /\ up /\ state \in {"finished", "stopped"} /\ Turn
           /\ state' = "running" /\ report' = "none" /\ asked' = FALSE /\ wait' = "none"
           /\ ended' = "none" /\ allow' = FALSE /\ armed' = FALSE /\ back' = FALSE
           /\ UNCHANGED <<up, crashes>>

\* The wait's event arrives or its deadline passes: the agent is started again.
WaitFires == /\ up /\ state = "finished" /\ wait \in {"open", "forPerson"}
             /\ state' = "running" /\ wait' = "ended" /\ report' = "none" /\ asked' = FALSE
             /\ ended' = "none"
             /\ UNCHANGED <<allow, armed, back, up, turns, crashes>>

\* A block that names agents or a time clears: the agent is started again.
BlockClears == /\ up /\ state = "finished" /\ report = "waiting" /\ wait \in {"none", "ended"}
               /\ state' = "running" /\ report' = "none" /\ asked' = FALSE /\ ended' = "none"
               /\ UNCHANGED <<wait, allow, armed, back, up, turns, crashes>>

Stop == /\ ~PersonQuiet /\ up /\ state \in {"starting", "running", "waitingOnUser"}
        /\ \E e \in Deliberate : state' = "stopped" /\ ended' = e
        /\ wait' = "none" /\ allow' = FALSE /\ armed' = FALSE
        /\ UNCHANGED <<report, asked, back, up, turns, crashes>>

Fail == /\ up /\ state = "running"
        /\ \E e \in {"runtimeError", "allowanceSpent"} : state' = "stopped" /\ ended' = e
        /\ UNCHANGED <<report, asked, wait, allow, armed, back, up, turns, crashes>>

\* agents/continueWhenBack, or a helper that continues by itself (#1859, #1918).
WaitForAllowance == /\ up /\ state = "stopped" /\ ended = "allowanceSpent" /\ ~allow
                    /\ allow' = TRUE /\ armed' = TRUE
                    /\ UNCHANGED <<state, report, asked, wait, ended, back, up, turns, crashes>>

\* The provider's reset time, or the runtime marked available: continueNow queues the prompt.
AllowanceBack == /\ up /\ allow /\ armed /\ state = "stopped"
                 /\ state' = "running" /\ ended' = "none" /\ allow' = FALSE /\ armed' = FALSE
                 /\ UNCHANGED <<report, asked, wait, back, up, turns, crashes>>

CancelContinue == /\ ~PersonQuiet /\ allow /\ allow' = FALSE /\ armed' = FALSE
                  /\ UNCHANGED <<state, report, asked, wait, ended, back, up, turns, crashes>>

Archive == /\ ~PersonQuiet /\ up /\ state \in {"finished", "stopped"} /\ state' = "archived"
           /\ wait' = "none" /\ allow' = FALSE /\ armed' = FALSE /\ back' = FALSE
           /\ UNCHANGED <<report, asked, ended, up, turns, crashes>>

Crash == /\ up /\ crashes < MaxCrashes /\ up' = FALSE /\ crashes' = crashes + 1 /\ armed' = FALSE
         /\ UNCHANGED <<state, report, asked, wait, ended, allow, back, turns>>

\* recovery.go: what was working is stopped with the daemon and is to be picked up;
\* resumeContinues arms the waits kept on records.
Restart == /\ ~up /\ up' = TRUE
           /\ IF state \in {"starting", "running", "waitingOnUser"}
              THEN state' = "stopped" /\ ended' = "daemonGone" /\ back' = TRUE
              ELSE UNCHANGED <<state, ended, back>>
           /\ armed' = (RearmOnRestart /\ allow)
           /\ UNCHANGED <<report, asked, wait, allow, turns, crashes>>

PickUp == /\ up /\ state = "stopped" /\ ended = "daemonGone" /\ back
          /\ state' = "running" /\ ended' = "none" /\ back' = FALSE
          /\ UNCHANGED <<report, asked, wait, allow, armed, up, turns, crashes>>

Terminal == state = "archived" /\ UNCHANGED vars

Next == Dequeue \/ Run \/ Ask \/ Answer \/ Finish \/ AskOutcome \/ NewTurn \/ WaitFires
        \/ BlockClears \/ Stop \/ Fail \/ WaitForAllowance \/ AllowanceBack \/ CancelContinue
        \/ Archive \/ Crash \/ Restart \/ PickUp \/ Terminal

\* The app and the daemon do their part, and a person who is there answers, writes or archives.
Fairness == /\ WF_vars(Dequeue) /\ WF_vars(Run) /\ WF_vars(Finish) /\ WF_vars(WaitFires)
            /\ WF_vars(BlockClears) /\ WF_vars(AllowanceBack) /\ WF_vars(Restart)
            /\ WF_vars(PickUp) /\ WF_vars(Answer) /\ WF_vars(NewTurn \/ Archive)

Spec == Init /\ [][Next]_vars /\ Fairness

\* --- Properties --------------------------------------------------------------------

TypeOK == /\ state \in States /\ report \in Reports /\ asked \in BOOLEAN /\ wait \in Waits
          /\ ended \in Endings /\ allow \in BOOLEAN /\ armed \in BOOLEAN /\ back \in BOOLEAN
          /\ up \in BOOLEAN
          \* A record the daemon could write: a question holds the runtime, and a wait for an
          \* allowance belongs to a chat that it spent.
          /\ (state = "waitingOnUser" => ended = "none")
          /\ (allow => state = "stopped" /\ ended = "allowanceSpent")
          /\ (armed => allow)
          /\ (back => state = "stopped" /\ ended = "daemonGone")
          /\ Group \in Groups /\ Shape \in Shapes

\* A person's session is never queued: it starts at once, even with the project at its
\* limits (#8341).
PersonNeverQueued == ByPerson => state # "queued"

\* A session is in one group, and the daemon counts it in the one the app shows.
OneGroup == DaemonGroup = Group

\* The card and the sidebar agree, except where they differ by design (agreement.json's
\* byDesign): a chat coming back shows the spinner, and a turn that answers the app's
\* question keeps the sidebar where it was.
ShapeMatchesGroup == (~back /\ ~(state = "running" /\ asked)) => Agrees(Shape, Group)

\* Nothing is Done while it asks, waits for a person, waits for an event or a block, was
\* asked how it went and said nothing, or is being brought back; in the sidebar and in the
\* daemon's count.
NoFalseDone ==
    \A g \in {Group, DaemonGroup} :
        g = "finished" => /\ state = "finished" /\ report # "needsAnswer" /\ report # "waiting"
                          /\ wait \notin {"open", "forPerson"} /\ ~(asked /\ report = "none")

\* Whatever needs the person is left: they answer, write or archive, a wait for them ends
\* at its deadline, and the daemon starts again.
NoStuckNeedsYou == [](Group = "needsAttention" => <>(Group # "needsAttention"))

\* A chat that waits for its allowance goes on (or the person took the wait away), also
\* across a daemon restart.
AllowanceWaitResumes == (state = "stopped" /\ allow) ~> (state = "running" \/ ~allow)

==============================================================================
