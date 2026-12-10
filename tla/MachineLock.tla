--------------------------- MODULE MachineLock -----------------------------
(***************************************************************************)
(* A machine joins its person's machine lock, and the Approve card (#9010,  *)
(* epic #9008): Go/internal/controlplane/lockjoins.go, pendingjoin.go and   *)
(* machinesetup.go.                                                         *)
(*                                                                         *)
(* A machine enrols with a pending join code (pendingJoin). The code is     *)
(* fresh until a key claims it (claimPendingJoin): the same key may claim   *)
(* it again, and another key is refused, so one code admits one machine. A  *)
(* code that expires admits none.                                           *)
(*                                                                         *)
(* The control plane made the code for a machine it made (pendingJoin.      *)
(* Manual FALSE, storedCode.Made), so the machine's set-up keeps the digits *)
(* the control plane made from its token (storedSetup.Expect, #5359). A     *)
(* code a person pasted does not: a person compares for that machine.       *)
(*                                                                         *)
(* A machine whose set-up keeps Expect has a compare step that the control  *)
(* plane judges (storedSetup.compared): done when the host shows the same   *)
(* digits, failed when it shows others, or none. The machine joins its      *)
(* person's lock as a client does (machine/lockJoin, #3491): one            *)
(* lockJoinRecord in the store. The control plane tells it to the person's  *)
(* clients (control/lockJoinRequested) and lists it (lock/joinRequests). A  *)
(* signer answers with its nonce (lock/joinAnswer), the machine shows its   *)
(* own (machine/lockJoinReveal), and the signer whose nonce it is checks    *)
(* the commitment and signs addMachine (lock/add). The control plane marks  *)
(* the request approved when the lock grows (lockGrew), and signs nothing.  *)
(*                                                                         *)
(* Hold is #8345: a made machine that is approved without its person        *)
(* (approvedWithoutPerson: made, and the compare step has not failed) is    *)
(* held from the person while that step is not done. Mark is #5776: the     *)
(* request says compared once that step is done (madeAndCompared), and it   *)
(* is told again. Eager is a fix that is not the code: every made machine   *)
(* says compared at once, before its compare step.                          *)
(*                                                                         *)
(* The person's client shows the card for an open request it heard that is  *)
(* not compared; a compared machine it approves by itself (#5776). The      *)
(* person's actions (Enrol, PersonAnswers, PersonApproves) are the ones a   *)
(* person must do. Every other action happens on its own, so a quiet point  *)
(* (End) is a person who is away: the checks say what the machine and the   *)
(* control plane do with no person.                                         *)
(***************************************************************************)
EXTENDS Naturals

CONSTANTS
    Hold,   \* TRUE: #8345, a made machine is held from the person while it compares
    Mark,   \* TRUE: #5776, a done compare step marks the request compared
    Eager   \* TRUE: a fix that is not the code, every made machine is compared at once

Devices == {"one", "two"}   \* the person's signers that can answer

VARIABLES
    code,      \* the pending join code: "fresh", "claimed", "spent" or "expired"
    claim,     \* the key the code admitted: "none", "machine" or "other"
    machine,   \* the machine that enrolled: "none", "made" or "pasted"
    compare,   \* its compare step: "none", "running", "done" or "failed"
    digits,    \* ghost: the digits the host showed: "none", "match" or "other"
    request,   \* the lock join record: "none", "open" or "approved"
    nonce,     \* the signer's answer the record keeps: "none", "one" or "two"
    reveal,    \* what the machine showed: "none", "good" (its commitment) or "stale"
    knows,     \* what the person's client knows of the request: "none", "open" or "compared"
    byPerson,  \* the person approved it from the card
    done       \* the run ended at a quiet point: the person is away

vars == <<code, claim, machine, compare, digits, request, nonce, reveal, knows, byPerson, done>>

TypeOK ==
    /\ code \in {"fresh", "claimed", "spent", "expired"}
    /\ claim \in {"none", "machine", "other"}
    /\ machine \in {"none", "made", "pasted"}
    /\ compare \in {"none", "running", "done", "failed"}
    /\ digits \in {"none", "match", "other"}
    /\ request \in {"none", "open", "approved"}
    /\ nonce \in {"none"} \cup Devices
    /\ reveal \in {"none", "good", "stale"}
    /\ knows \in {"none", "open", "compared"}
    /\ byPerson \in BOOLEAN
    /\ done \in BOOLEAN

Init ==
    /\ code = "fresh"
    /\ claim = "none"
    /\ machine = "none"
    /\ compare = "none"
    /\ digits = "none"
    /\ request = "none"
    /\ nonce = "none"
    /\ reveal = "none"
    /\ knows = "none"
    /\ byPerson = FALSE
    /\ done = FALSE

------------------------------------------------------------------------------
(* What the code decides from the state.                                    *)

\* The control plane made this machine: its set-up keeps Expect (#5359).
Made == machine = "made"

\* approvedWithoutPerson (#8345): made, and the compare step has not failed.
ApprovedWithoutPerson == Made /\ compare # "failed"

\* held (#8345): not told to the person while the compare step is not done.
Held == Hold /\ ApprovedWithoutPerson /\ compare # "done"

\* madeAndCompared (#5776), as the row says it: made, and the step is done. Eager is
\* a fix that is not the code: it says compared for every made machine.
ShowsCompared == (Eager /\ Made) \/ (Mark /\ Made /\ compare = "done")

\* The card a person's client shows: an open request it heard that is not compared, or
\* one whose reveal did not check (LockState.open, machineLock.show).
Card ==
    /\ request = "open"
    /\ \/ knows = "open"
       \/ knows = "compared" /\ reveal = "stale"

\* The machine waits for the person: it is not made, its compare step failed, or its
\* reveal did not check.
WaitsForPerson ==
    \/ ~Made
    \/ compare = "failed"
    \/ reveal = "stale"

------------------------------------------------------------------------------
(* The person.                                                              *)

\* A provider made the machine, and it enrols with that code: Expect is kept.
EnrolMade ==
    /\ code = "fresh" /\ claim = "none" /\ machine = "none"
    /\ machine' = "made"
    /\ code' = "claimed" /\ claim' = "machine"
    /\ UNCHANGED <<compare, digits, request, nonce, reveal, knows, byPerson, done>>

\* A person pasted the code: no Expect, so a person compares digits.
EnrolPasted ==
    /\ code = "fresh" /\ claim = "none" /\ machine = "none"
    /\ machine' = "pasted"
    /\ code' = "claimed" /\ claim' = "machine"
    /\ UNCHANGED <<compare, digits, request, nonce, reveal, knows, byPerson, done>>

\* Compare Digits on the card: this device's nonce (lock/joinAnswer).
PersonAnswers(d) ==
    /\ Card
    /\ nonce = "none"
    /\ nonce' = d
    /\ UNCHANGED <<code, claim, machine, compare, digits, request, reveal, knows, byPerson, done>>

\* Approve on the card: the person checked the digits, and this device signs addMachine.
PersonApproves(d) ==
    /\ Card
    /\ nonce = d
    /\ reveal = "good"
    /\ request' = "approved"
    /\ byPerson' = TRUE
    /\ UNCHANGED <<code, claim, machine, compare, digits, nonce, reveal, knows, done>>

------------------------------------------------------------------------------
(* The machine and the control plane, on their own.                         *)

\* The host runs the compare step.
BeginCompare ==
    /\ Made /\ compare = "none"
    /\ compare' = "running"
    /\ UNCHANGED <<code, claim, machine, digits, request, nonce, reveal, knows, byPerson, done>>

\* The host shows the digits the control plane made: the step is done (#5359).
ReportsMatch ==
    /\ Made /\ compare = "running"
    /\ compare' = "done"
    /\ digits' = "match"
    /\ UNCHANGED <<code, claim, machine, request, nonce, reveal, knows, byPerson, done>>

\* The host shows other digits, or none: the step failed (#5359).
ReportsOther ==
    /\ Made /\ compare = "running"
    /\ compare' = "failed"
    /\ digits' = "other"
    /\ UNCHANGED <<code, claim, machine, request, nonce, reveal, knows, byPerson, done>>

\* Another key claims the code first: the code is spent, and a machine cannot enrol.
OtherClaims ==
    /\ code = "fresh" /\ claim = "none"
    /\ code' = "spent" /\ claim' = "other"
    /\ UNCHANGED <<machine, compare, digits, request, nonce, reveal, knows, byPerson, done>>

\* The code expires before any key claims it.
Expire ==
    /\ code = "fresh" /\ claim = "none"
    /\ code' = "expired"
    /\ UNCHANGED <<claim, machine, compare, digits, request, nonce, reveal, knows, byPerson, done>>

\* The machine asks to join its person's lock (machine/lockJoin).
Ask ==
    /\ machine # "none"
    /\ request = "none"
    /\ request' = "open"
    /\ UNCHANGED <<code, claim, machine, compare, digits, nonce, reveal, knows, byPerson, done>>

\* The person's client hears the request: a note (control/lockJoinRequested) or a list
\* answer (lock/joinRequests). A held request is not told. A compared machine's row says
\* so, and the client keeps it. A client that knows the row already hears nothing new.
Hear ==
    /\ request = "open"
    /\ ~Held
    /\ LET next == IF knows = "compared" \/ ShowsCompared THEN "compared" ELSE "open"
       IN /\ knows # next
          /\ knows' = next
    /\ UNCHANGED <<code, claim, machine, compare, digits, request, nonce, reveal, byPerson, done>>

\* A signer answers by itself for a compared machine (#5776).
AutoAnswer(d) ==
    /\ request = "open"
    /\ knows = "compared"
    /\ nonce = "none"
    /\ nonce' = d
    /\ UNCHANGED <<code, claim, machine, compare, digits, request, reveal, knows, byPerson, done>>

\* The machine shows the nonce it committed to, or another one (a stale one).
Reveal ==
    /\ request = "open"
    /\ nonce # "none"
    /\ reveal = "none"
    /\ reveal' \in {"good", "stale"}
    /\ UNCHANGED <<code, claim, machine, compare, digits, request, nonce, knows, byPerson, done>>

\* The signer whose nonce it is signs addMachine for a compared machine, with no person.
SignerAdds(d) ==
    /\ request = "open"
    /\ knows = "compared"
    /\ nonce = d
    /\ reveal = "good"
    /\ request' = "approved"
    /\ UNCHANGED <<code, claim, machine, compare, digits, nonce, reveal, knows, byPerson, done>>

------------------------------------------------------------------------------
(* Quiet points.                                                            *)

\* What happens with no person: the machine's set-up, its ask, and the clients that
\* listen and approve a compared machine.
Auto ==
    \/ BeginCompare \/ ReportsMatch \/ ReportsOther
    \/ OtherClaims \/ Expire
    \/ Ask \/ Hear \/ Reveal
    \/ \E d \in Devices : AutoAnswer(d) \/ SignerAdds(d)

End ==
    /\ ~done
    /\ ~ENABLED Auto
    /\ done' = TRUE
    /\ UNCHANGED <<code, claim, machine, compare, digits, request, nonce, reveal, knows, byPerson>>

Next ==
    \/ done /\ UNCHANGED vars
    \/ ~done /\ (EnrolMade \/ EnrolPasted
                  \/ \E d \in Devices : PersonAnswers(d) \/ PersonApproves(d)
                  \/ Auto \/ End)

Spec == Init /\ [][Next]_vars

------------------------------------------------------------------------------
(* Checks.                                                                  *)

\* No Approve card for a machine that is approved without a person (#8345): the card
\* shows only when the machine waits for the person.
NoCard == Card => WaitsForPerson

\* A made machine whose digits matched does not wait for a person (#5776): once its
\* compare step is done, and its reveal checks, it is in the lock.
MatchedJoins ==
    done /\ Made /\ compare = "done" /\ reveal # "stale" => request = "approved"

\* Only the machine that was made joins the lock without its person (#5359): its digits
\* matched, and it showed the nonce it committed to.
OnlyMatched ==
    request = "approved" /\ ~byPerson => Made /\ compare = "done" /\ reveal = "good"

\* A reveal that does not check the commitment never approves (#5819): the signer, or
\* the person, approves only digits made from the machine's own nonce.
StaleNeverApproves == request = "approved" => byPerson \/ reveal = "good"

\* A join is answered once: the record's nonce, once set, never changes.
AnsweredOnce == [][nonce # "none" => nonce' = nonce]_nonce

\* The machine shows its nonce once: a second reveal changes nothing.
RevealedOnce == [][reveal # "none" => reveal' = reveal]_reveal

\* One code admits one machine (pendingjoin.go, claimPendingJoin): once a key claims it,
\* no other key claims it.
OneKeyClaims == [][claim # "none" => claim' = claim]_claim

\* A code another key claimed, or one that expired, admits no machine.
StaleCodeAdmitsNobody == code \in {"spent", "expired"} => machine = "none"
=============================================================================
