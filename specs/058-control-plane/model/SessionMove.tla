---------------------------- MODULE SessionMove ----------------------------
\* move_session and Move to Machine… (#3717, #3790, #4641): one session moves
\* from this machine (the source) to another machine (the target), through the
\* control plane's machines/sendFolder relay. The source sends the branch, lets
\* its runtime go, sends the session's export with agents/moveIn, and deletes its
\* own record (letGo) only when the target answers. The source can crash once.
\* The target can go offline once and come back. The relay can lose a request or
\* an answer, and the source gives up after the relay's patience.
\*
\* Constants:
\*   Carry       the session was working, so the target starts it again.
\*   Fixed       the fix proposed in the bug: the source keeps a durable move
\*               mark from agents/moveIn until it knows the result, refuses
\*               prompts while the mark stands, and on a lost answer or a
\*               restart asks the target whether it has the session (and has
\*               it refuse a late agents/moveIn when it does not).
\*   RefusePrompts  the fix of #8166, in the code: the source refuses prompts
\*               (and holds what is queued) while its move is under way. Fixed
\*               needs it.
\*   LetGoFirst  a deliberately broken variant: the source deletes its record
\*               before the target has the session.
EXTENDS Naturals

CONSTANTS Carry, Fixed, RefusePrompts, LetGoFirst

VARIABLES srcHas, dstHas, srcRun, dstRun, src, dst, pc, req, reply, mark,
          cancelled, srcCrashed, dstWentOffline

vars == <<srcHas, dstHas, srcRun, dstRun, src, dst, pc, req, reply, mark,
          cancelled, srcCrashed, dstWentOffline>>

\* pc is the source's move, in memory (movingthere.go's moves.by):
\*   idle, sending (the branch), released (the runtime let go), asked
\*   (agents/moveIn sent), checking (Fixed only), done, failed ("It stays here").
Init ==
    /\ srcHas = TRUE /\ dstHas = FALSE
    /\ srcRun = Carry /\ dstRun = FALSE
    /\ src = "up" /\ dst = "online"
    /\ pc = "idle"
    /\ req = "none" /\ reply = "none"
    /\ mark = FALSE /\ cancelled = FALSE
    /\ srcCrashed = FALSE /\ dstWentOffline = FALSE

SrcUp == src = "up"

\* beginMove, then stopHelper when it was working.
Begin ==
    /\ SrcUp /\ pc = "idle" /\ srcHas /\ dst = "online"
    /\ pc' = "sending"
    /\ srcRun' = FALSE
    /\ UNCHANGED <<srcHas, dstHas, dstRun, src, dst, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* packThere sends the branch; then releaseRuntime, dropLeases and endWait.
SendBranch ==
    /\ SrcUp /\ pc = "sending" /\ dst = "online"
    /\ pc' = "released"
    /\ srcRun' = FALSE
    /\ UNCHANGED <<srcHas, dstHas, dstRun, src, dst, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

BranchFails ==
    /\ SrcUp /\ pc = "sending" /\ dst = "offline"
    /\ pc' = "failed"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, src, dst, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* exportForMove, then askSend with MoveIn.
Ask ==
    /\ SrcUp /\ pc = "released"
    /\ pc' = "asked"
    /\ req' = "sent"
    /\ mark' = Fixed
    /\ srcHas' = IF LetGoFirst THEN FALSE ELSE srcHas
    /\ UNCHANGED <<dstHas, srcRun, dstRun, src, dst, reply, cancelled,
                   srcCrashed, dstWentOffline>>

\* The target's agents/moveIn: restoreArchive with the same id, then the
\* carry-on prompt. A second one finds the id there and refuses.
Deliver ==
    /\ req = "sent" /\ dst = "online"
    /\ req' = "none"
    /\ IF dstHas \/ cancelled
       THEN /\ reply' = "refused" /\ UNCHANGED <<dstHas, dstRun>>
       ELSE /\ dstHas' = TRUE /\ dstRun' = Carry /\ reply' = "ok"
    /\ UNCHANGED <<srcHas, srcRun, src, dst, pc, mark, cancelled, srcCrashed,
                   dstWentOffline>>

\* "Only an online machine takes it; nothing of a send is kept."
DropRequest ==
    /\ req = "sent" /\ dst = "offline"
    /\ req' = "none"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, src, dst, pc, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* The answer does not come back: the link drops, or the relay's minute ends.
LoseReply ==
    /\ reply # "none"
    /\ reply' = "none"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, src, dst, pc, req, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* deliverPeer gives nil: "<machine> did not answer." The request can still
\* be applied there afterwards.
Timeout ==
    /\ SrcUp /\ pc = "asked" /\ reply = "none"
    /\ pc' = IF Fixed THEN "checking" ELSE "failed"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, src, dst, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* The answer: letGo on ok; endMove's "It stays here" on a refusal.
Answer ==
    /\ SrcUp /\ pc = "asked" /\ reply # "none"
    /\ reply' = "none"
    /\ IF reply = "ok"
       THEN /\ srcHas' = FALSE /\ srcRun' = FALSE /\ pc' = "done" /\ mark' = FALSE
       ELSE /\ pc' = IF Fixed THEN "checking" ELSE "failed"
            /\ UNCHANGED <<srcHas, srcRun, mark>>
    /\ UNCHANGED <<dstHas, dstRun, src, dst, req, cancelled, srcCrashed,
                   dstWentOffline>>

\* Fixed only: one call to the target that says whether it has the session,
\* and makes it refuse a later agents/moveIn of it when it does not.
Check ==
    /\ SrcUp /\ pc = "checking" /\ dst = "online"
    /\ mark' = FALSE
    /\ IF dstHas
       THEN /\ srcHas' = FALSE /\ srcRun' = FALSE /\ pc' = "done"
            /\ UNCHANGED cancelled
       ELSE /\ cancelled' = TRUE /\ pc' = "failed"
            /\ UNCHANGED <<srcHas, srcRun>>
    /\ UNCHANGED <<dstHas, dstRun, src, dst, req, reply, srcCrashed,
                   dstWentOffline>>

\* The source's daemon stops: the move and the runtime were in memory.
CrashSource ==
    /\ SrcUp /\ ~srcCrashed
    /\ src' = "down" /\ srcCrashed' = TRUE
    /\ srcRun' = FALSE
    /\ reply' = "none"
    /\ UNCHANGED <<srcHas, dstHas, dstRun, dst, pc, req, mark, cancelled,
                   dstWentOffline>>

\* The record is on disk, so the session is listed again. Only Fixed remembers
\* the move.
RestartSource ==
    /\ src = "down"
    /\ src' = "up"
    /\ pc' = CASE Fixed /\ mark -> "checking"
               [] pc \in {"idle", "done"} -> pc
               [] OTHER -> "failed"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, dst, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

TargetOffline ==
    /\ dst = "online" /\ ~dstWentOffline
    /\ dst' = "offline" /\ dstWentOffline' = TRUE
    /\ dstRun' = FALSE
    /\ UNCHANGED <<srcHas, dstHas, srcRun, src, pc, req, reply, mark,
                   cancelled, srcCrashed>>

TargetOnline ==
    /\ dst = "offline"
    /\ dst' = "online"
    /\ UNCHANGED <<srcHas, dstHas, srcRun, dstRun, src, pc, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

\* A prompt from the person or message_session. RefusePrompts refuses it while a
\* move is under way (moves.by); Fixed refuses it also while the mark stands.
PromptHere ==
    /\ SrcUp /\ srcHas /\ ~srcRun
    /\ ~(RefusePrompts /\ pc \in {"sending", "released", "asked", "checking"})
    /\ ~(Fixed /\ mark)
    /\ srcRun' = TRUE
    /\ UNCHANGED <<srcHas, dstHas, dstRun, src, dst, pc, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

PromptThere ==
    /\ dst = "online" /\ dstHas /\ ~dstRun
    /\ dstRun' = TRUE
    /\ UNCHANGED <<srcHas, dstHas, srcRun, src, dst, pc, req, reply, mark,
                   cancelled, srcCrashed, dstWentOffline>>

Next ==
    \/ Begin \/ SendBranch \/ BranchFails \/ Ask \/ Deliver \/ DropRequest
    \/ LoseReply \/ Timeout \/ Answer \/ Check
    \/ CrashSource \/ RestartSource \/ TargetOffline \/ TargetOnline
    \/ PromptHere \/ PromptThere

Spec == Init /\ [][Next]_vars

\* The session is on a machine, or on its way to one.
NeverLost == srcHas \/ dstHas \/ req = "sent"

\* Both machines list it only while the source knows that it moves.
OneHome == (srcHas /\ dstHas) => (mark \/ pc = "asked")

\* It never runs on two machines at once.
OneRunner == ~(srcRun /\ dstRun)

\* It never runs on two machines at once while the source's move is under way.
\* RefusePrompts gives this; only Fixed gives OneRunner after a lost answer.
OneRunnerWhileMoving ==
    (pc \in {"sending", "released", "asked", "checking"}) => ~(srcRun /\ dstRun)

=============================================================================
