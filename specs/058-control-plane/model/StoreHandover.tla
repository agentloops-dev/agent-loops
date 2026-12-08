--------------------------- MODULE StoreHandover ---------------------------
\* Move the control plane to another machine (controlmove.go's runMove, the
\* handover methods in handover.go, #4255, #7394): the old copy asks the machine
\* to start an empty copy that receives, freezes, copies its store into it, has
\* it take over (handover/take), then sends members on to it (changeEndpoints,
\* then the forwarding mark). Each copy can crash once and start again on its
\* own store. The handover link can drop the answer to handover/take after the
\* new copy has taken over.
\*
\* Constants:
\*   SameAddress  the new copy answers at the old copy's address, so the old
\*                one does not forward ("This one stays frozen").
\*   Fixed        the fix of #8167, as the code is now: the old copy writes a
\*                durable "handing over" mark before handover/take; with that
\*                mark, a restart or a failed take stays frozen and asks the new
\*                copy whether it took over (and has it refuse a later take when
\*                it did not). A receiving copy serves only records it took: with
\*                copied records it did not take, it receives again.
\*   NoFreeze     a deliberately broken variant: the old copy copies its store
\*                while it still takes writes.
EXTENDS Naturals

CONSTANTS SameAddress, Fixed, NoFreeze

VARIABLES old, new, drv, copied, took, takeReq, takeReply, endpointsNew,
          mark, handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed

vars == <<old, new, drv, copied, took, takeReq, takeReply, endpointsNew,
          mark, handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* old: serving, frozen, forwarding or down. new: absent, receiving, serving,
\* refused (it will not start) or down. drv is runMove, in the old copy's
\* memory: idle, receiving, frozen, copied, taking, taken, endpoints, checking
\* (Fixed), done or failed.
Init ==
    /\ old = "serving" /\ new = "absent" /\ drv = "idle"
    /\ copied = FALSE /\ took = FALSE
    /\ takeReq = FALSE /\ takeReply = "none"
    /\ endpointsNew = FALSE /\ mark = FALSE
    /\ handing = FALSE /\ refuseTake = FALSE
    /\ wroteAfterCopy = FALSE
    /\ oldCrashed = FALSE /\ newCrashed = FALSE

OldUp == old # "down"

\* The old copy is serving and not frozen for a handover.
UnfreezeOld == IF old = "frozen" THEN "serving" ELSE old

\* moveReceive: the machine starts an empty copy with --receive.
Receive ==
    /\ OldUp /\ drv = "idle" /\ old = "serving"
    /\ drv' = "receiving" /\ new' = "receiving"
    /\ UNCHANGED <<old, copied, took, takeReq, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* moveDial found it receiving and empty; setFrozen(true).
Freeze ==
    /\ OldUp /\ drv = "receiving" /\ new = "receiving" /\ old = "serving"
    /\ drv' = "frozen"
    /\ old' = IF NoFreeze THEN "serving" ELSE "frozen"
    /\ UNCHANGED <<new, copied, took, takeReq, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* copyStoreReporting: the old store's records go to the new copy's store.
Copy ==
    /\ OldUp /\ drv = "frozen" /\ new = "receiving"
    /\ drv' = "copied" /\ copied' = TRUE
    /\ UNCHANGED <<old, new, took, takeReq, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* A step on the link fails because the new copy is not there: moveFailed,
\* with unfreeze from the copy on.
StepFails ==
    /\ OldUp /\ drv \in {"receiving", "frozen"} /\ new # "receiving"
    /\ drv' = "failed"
    /\ old' = IF drv = "frozen" THEN UnfreezeOld ELSE old
    /\ UNCHANGED <<new, copied, took, takeReq, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* link.Call("handover/take"); Fixed writes its mark first, in the same step.
SendTake ==
    /\ OldUp /\ drv = "copied"
    /\ drv' = "taking" /\ takeReq' = TRUE
    /\ handing' = Fixed
    /\ UNCHANGED <<old, new, copied, took, takeReply, endpointsNew, mark,
                   refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* handoverTake at the new copy: takeUp, its own endpoint, serving.
Take ==
    /\ takeReq /\ new = "receiving" /\ copied
    /\ takeReq' = FALSE
    /\ IF refuseTake
       THEN /\ takeReply' = "error" /\ UNCHANGED <<new, took>>
       ELSE /\ new' = "serving" /\ took' = TRUE /\ takeReply' = "ok"
    /\ UNCHANGED <<old, drv, copied, endpointsNew, mark, handing, refuseTake,
                   wroteAfterCopy, oldCrashed, newCrashed>>

\* The take never gets there (the new copy is down) or its answer is lost.
DropTake ==
    /\ takeReq /\ new # "receiving"
    /\ takeReq' = FALSE
    /\ UNCHANGED <<old, new, drv, copied, took, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

LoseTakeReply ==
    /\ takeReply # "none"
    /\ takeReply' = "none"
    /\ UNCHANGED <<old, new, drv, copied, took, takeReq, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* The old copy hears how the take went, or gives up on it.
TakeAnswered ==
    /\ OldUp /\ drv = "taking"
    /\ \/ takeReply = "ok" /\ drv' = "taken" /\ UNCHANGED old
       \/ /\ (takeReply = "error" \/ (takeReply = "none" /\ ~takeReq))
          \* "The new copy did not take over": moveFailed(unfreeze = true).
          /\ IF Fixed
             THEN drv' = "checking" /\ UNCHANGED old
             ELSE drv' = "failed" /\ old' = UnfreezeOld
    /\ takeReply' = "none"
    /\ UNCHANGED <<new, copied, took, takeReq, endpointsNew, mark, handing,
                   refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* forwardTo: changeEndpoints, then the phase, then markForwarding. With the
\* same address, nothing more: "This one stays frozen."
SetEndpoints ==
    /\ OldUp /\ drv = "taken"
    /\ IF SameAddress
       THEN drv' = "done" /\ UNCHANGED <<old, endpointsNew>>
       ELSE drv' = "endpoints" /\ endpointsNew' = TRUE /\ old' = "forwarding"
    /\ UNCHANGED <<new, copied, took, takeReq, takeReply, mark, handing,
                   refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

MarkForwarding ==
    /\ OldUp /\ drv = "endpoints"
    /\ drv' = "done" /\ mark' = TRUE
    /\ UNCHANGED <<old, new, copied, took, takeReq, takeReply, endpointsNew,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

\* Fixed only: handover/status from the new copy, and a refusal of any later
\* take when it has not taken over. The handing mark stays while the new copy
\* serves: only the forwarding mark, or nothing with the same address, ends it.
Check ==
    /\ OldUp /\ drv = "checking" /\ new \in {"receiving", "serving"}
    /\ IF took
       THEN drv' = "taken" /\ UNCHANGED <<old, refuseTake, handing>>
       ELSE /\ drv' = "failed" /\ refuseTake' = TRUE /\ old' = "serving"
            /\ handing' = FALSE
    /\ UNCHANGED <<new, copied, took, takeReq, takeReply, endpointsNew, mark,
                   wroteAfterCopy, oldCrashed, newCrashed>>

\* A member's write that the old copy accepts.
WriteOld ==
    /\ old = "serving"
    /\ wroteAfterCopy' = (wroteAfterCopy \/ copied)
    /\ UNCHANGED <<old, new, drv, copied, took, takeReq, takeReply,
                   endpointsNew, mark, handing, refuseTake, oldCrashed,
                   newCrashed>>

CrashOld ==
    /\ OldUp /\ ~oldCrashed
    /\ old' = "down" /\ oldCrashed' = TRUE
    /\ drv' = IF drv \in {"done", "failed", "idle"} THEN drv ELSE "failed"
    /\ takeReply' = "none"
    /\ UNCHANGED <<new, copied, took, takeReq, endpointsNew, mark, handing,
                   refuseTake, wroteAfterCopy, newCrashed>>

\* takeUpStore, then resumeForwardingIfMarked. Fixed: a handing mark keeps it
\* frozen until it has asked the new copy.
RestartOld ==
    /\ old = "down"
    /\ CASE mark -> old' = "forwarding" /\ UNCHANGED drv
         [] Fixed /\ handing -> old' = "frozen" /\ drv' = "checking"
         [] OTHER -> old' = "serving" /\ UNCHANGED drv
    /\ UNCHANGED <<new, copied, took, takeReq, takeReply, endpointsNew, mark,
                   handing, refuseTake, wroteAfterCopy, oldCrashed, newCrashed>>

CrashNew ==
    /\ new \in {"receiving", "serving"} /\ ~newCrashed
    /\ new' = "down" /\ newCrashed' = TRUE
    /\ UNCHANGED <<old, drv, copied, took, takeReq, takeReply, endpointsNew,
                   mark, handing, refuseTake, wroteAfterCopy, oldCrashed>>

\* startReceiving: an empty store receives; a store it took serves; copied
\* records whose first endpoint is not its own refuse to start, but with the
\* same address they serve. Fixed serves only records it took, and receives
\* again with records it did not take.
RestartNew ==
    /\ new = "down"
    /\ new' = CASE ~copied -> "receiving"
                [] took -> "serving"
                [] Fixed -> "receiving"
                [] SameAddress -> "serving"
                [] OTHER -> "refused"
    /\ UNCHANGED <<old, drv, copied, took, takeReq, takeReply, endpointsNew,
                   mark, handing, refuseTake, wroteAfterCopy, oldCrashed,
                   newCrashed>>

Next ==
    \/ Receive \/ Freeze \/ Copy \/ StepFails \/ SendTake \/ Take \/ DropTake
    \/ LoseTakeReply \/ TakeAnswered \/ SetEndpoints \/ MarkForwarding \/ Check
    \/ WriteOld \/ CrashOld \/ RestartOld \/ CrashNew \/ RestartNew

Spec == Init /\ [][Next]_vars

\* One store copy wins: at most one copy serves.
OneServes == ~(old = "serving" /\ new = "serving")

\* No write lands in the old store after the copy read it, once the new copy
\* has taken over: such a write is lost to every member that follows.
NoLostWrite == ~(wroteAfterCopy /\ took)

=============================================================================
