--------------------------- MODULE ProjectAdmission ---------------------------
EXTENDS Naturals, FiniteSets

\* Project session admission (#9306): two hosts, one project, and its ledger
\* (Go/internal/sessionadmission). A token is one start: the host uses the session's ID as
\* its token (admissionStartID), so a token names one session. A host writes the start's
\* intent file, then asks the ledger for its places. A reply can be lost, a host can crash
\* and restart, and it asks again with the same token. A person can cancel a start that
\* waits. See README.md for the map to the code.

CONSTANTS
    NTokens,          \* starts in the run; tokens are 1..NTokens
    Persons,          \* the tokens that a person started (Override)
    Total,            \* Limits.Total
    MaxReceipts,      \* maxReceipts: starts in the receipt window
    MaxLost,          \* requests or replies lost
    MaxCrashes,       \* host crashes
    \* Behaviour switches. TRUE, FALSE, FALSE, FALSE is the code on main.
    OverrideCountsInTotal,      \* FALSE: a person's claim is not counted at the total (#8784)
    WorkingWakesWriteReceipts,  \* TRUE: each wake writes a receipt in the window (#8356)
    CancelReleasesCommit,       \* TRUE: a cancel after a commit gives the claim back (#9306's fix)
    CancelMovesIntentFirst      \* TRUE: the host moves the intent to cancels/ before it calls

Tokens == 1..NTokens
Hosts == {"A", "B"}
\* Odd tokens belong to host A, even ones to host B.
Owner(t) == IF t % 2 = 1 THEN "A" ELSE "B"

Kinds == {"none", "start", "cancelled"}
HostStates == {"new", "pending", "running", "ended", "refused", "cancelled"}
Results == {"", "admitted", "refused", "wait", "receipts", "stale", "ok", "lost"}
NoCall == [op |-> "none", tok |-> 0, hold |-> FALSE, res |-> ""]
Calls == [op: {"none", "reserve", "cancel"}, tok: 0..NTokens, hold: BOOLEAN, res: Results]

VARIABLES
    \* The ledger record (Record).
    claims,     \* Sessions: the tokens that hold a total place
    pend,       \* Starts: pending starts that wait for a hold
    rcpt,       \* Receipts: token -> "none", "start" or "cancelled"
    wakes,      \* receipts that wakes wrote in the window (only with WorkingWakesWriteReceipts)
    \* Each host.
    up,         \* the daemon runs
    call,       \* the one admission call in flight (the admission mutex)
    hst,        \* token -> what its host knows; "pending" = the intent file in starts/
    kept,       \* tokens whose cancel waits in cancels/ to be sent again
    \* Bounds and history.
    lost, crashes,
    accepted,   \* tokens whose cancel the ledger accepted
    started,    \* token -> how many sessions the host started for it
    lateStart,  \* a session started after the ledger accepted its cancel
    claimsMade, \* token -> how many claims the ledger wrote for it
    breach      \* an agent's start was admitted at or past the total

ledger == <<claims, pend, rcpt, wakes>>
hosts == <<up, call, hst, kept>>
ghosts == <<lost, crashes, accepted, started, lateStart, claimsMade, breach>>
vars == <<ledger, hosts, ghosts>>

\* startsInWindow: each session with a start or cancel receipt counts once. Before #8356 each
\* wake wrote a receipt of its own and counted too.
Window == Cardinality({t \in Tokens : rcpt[t] # "none"}) + wakes

\* The count at the total. Before #8800 a person's sessions did not count (#8784).
Count == IF OverrideCountsInTotal THEN Cardinality(claims) ELSE Cardinality(claims \ Persons)

TypeOK ==
    /\ claims \subseteq Tokens /\ pend \subseteq Tokens
    /\ rcpt \in [Tokens -> Kinds] /\ wakes \in 0..MaxReceipts
    /\ up \in [Hosts -> BOOLEAN] /\ call \in [Hosts -> Calls]
    /\ hst \in [Tokens -> HostStates] /\ kept \subseteq Tokens
    /\ lost \in 0..MaxLost /\ crashes \in 0..MaxCrashes
    /\ accepted \subseteq Tokens /\ started \in [Tokens -> 0..2] /\ claimsMade \in [Tokens -> 0..2]
    /\ lateStart \in BOOLEAN /\ breach \in BOOLEAN

Init ==
    /\ claims = {} /\ pend = {} /\ rcpt = [t \in Tokens |-> "none"] /\ wakes = 0
    /\ up = [h \in Hosts |-> TRUE] /\ call = [h \in Hosts |-> NoCall]
    /\ hst = [t \in Tokens |-> "new"] /\ kept = {}
    /\ lost = 0 /\ crashes = 0 /\ accepted = {} /\ started = [t \in Tokens |-> 0]
    /\ lateStart = FALSE /\ claimsMade = [t \in Tokens |-> 0] /\ breach = FALSE

Free(h) == up[h] /\ call[h] = NoCall
Send(h, op, t, hold) == call' = [call EXCEPT ![h] = [op |-> op, tok |-> t, hold |-> hold, res |-> ""]]

\* ---- The host (Go/internal/agentsd/admissionstarts.go, admissionrpc.go) ----

\* reserveStart: write the intent, then reserve. An agent's start may wait for a hold
\* (machine capacity or a workflow); a person's start never does (Override, no Queue).
Request(t) ==
    LET h == Owner(t) IN
    /\ hst[t] = "new" /\ Free(h)
    /\ \E hold \in IF t \in Persons THEN {FALSE} ELSE BOOLEAN :
        Send(h, "reserve", t, hold)
    /\ hst' = [hst EXCEPT ![t] = "pending"]
    /\ UNCHANGED <<ledger, up, kept, ghosts>>

\* retryAdmissionStart and syncAdmission: ask again with the same token. A hold has ended
\* by the retry (the bound on holds).
Retry(t) ==
    LET h == Owner(t) IN
    /\ hst[t] = "pending" /\ Free(h)
    /\ Send(h, "reserve", t, FALSE)
    /\ UNCHANGED <<ledger, up, hst, kept, ghosts>>

\* cancelAdmissionStart: a person stops or archives a start that has no session yet. The code
\* calls the ledger first and removes the intent after the answer. The fix moves the intent
\* to cancels/ first, so a crash during the call leaves no intent that asks again.
Cancel(t) ==
    LET h == Owner(t) IN
    /\ hst[t] = "pending" /\ Free(h)
    /\ Send(h, "cancel", t, FALSE)
    /\ IF CancelMovesIntentFirst
          THEN hst' = [hst EXCEPT ![t] = "cancelled"] /\ kept' = kept \cup {t}
          ELSE UNCHANGED <<hst, kept>>
    /\ UNCHANGED <<ledger, up, ghosts>>

\* sendAdmissionCancels: a cancel kept in cancels/ goes again.
Resend(t) ==
    LET h == Owner(t) IN
    /\ t \in kept /\ Free(h)
    /\ Send(h, "cancel", t, FALSE)
    /\ UNCHANGED <<ledger, up, hst, kept, ghosts>>

\* The host reads the ledger's answer (or no answer: LinkLost).
Answer(h) ==
    LET c == call[h]
        t == c.tok
    IN
    /\ up[h] /\ c # NoCall /\ c.res # ""
    /\ call' = [call EXCEPT ![h] = NoCall]
    /\ IF c.op = "reserve" THEN
          /\ hst[t] = "pending"
          /\ CASE c.res = "admitted" ->
                    \* saveAdmittedStart: the session is saved and the intent goes.
                    /\ hst' = [hst EXCEPT ![t] = "running"]
                    /\ started' = [started EXCEPT ![t] = @ + 1]
                    /\ lateStart' = (lateStart \/ t \in accepted)
               [] c.res = "refused" ->
                    \* unreservedStart: refused at the total, the intent goes.
                    /\ hst' = [hst EXCEPT ![t] = "refused"] /\ UNCHANGED <<started, lateStart>>
               [] OTHER ->
                    \* A wait, a full receipt window, a stale answer, or no answer: the intent stays.
                    UNCHANGED <<hst, started, lateStart>>
          /\ UNCHANGED kept
       ELSE IF t \in kept THEN
          \* A kept cancel: forget it once the ledger answers.
          /\ kept' = IF c.res = "lost" THEN kept ELSE kept \ {t}
          /\ UNCHANGED <<hst, started, lateStart>>
       ELSE
          \* No answer: keepAdmissionCancel moves the intent to cancels/. Either way the intent
          \* leaves starts/, so nothing asks for the start again.
          /\ hst' = [hst EXCEPT ![t] = "cancelled"]
          /\ kept' = IF c.res = "lost" THEN kept \cup {t} ELSE kept
          /\ UNCHANGED <<started, lateStart>>
    /\ UNCHANGED <<ledger, up, lost, crashes, accepted, claimsMade, breach>>

\* The control link drops the request before the ledger reads it, or the reply after.
Lose(h) ==
    /\ lost < MaxLost /\ up[h] /\ call[h] # NoCall /\ call[h].res # "lost"
    /\ call' = [call EXCEPT ![h].res = "lost"]
    /\ lost' = lost + 1
    /\ UNCHANGED <<ledger, up, hst, kept, crashes, accepted, started, lateStart, claimsMade, breach>>

\* The daemon stops. Files stay: intents, kept cancels and sessions. The call in flight is
\* gone, whether or not the ledger had written it.
Crash(h) ==
    /\ crashes < MaxCrashes /\ up[h]
    /\ up' = [up EXCEPT ![h] = FALSE] /\ call' = [call EXCEPT ![h] = NoCall]
    /\ crashes' = crashes + 1
    /\ UNCHANGED <<ledger, hst, kept, lost, accepted, started, lateStart, claimsMade, breach>>

Restart(h) ==
    /\ ~up[h]
    /\ up' = [up EXCEPT ![h] = TRUE]
    /\ UNCHANGED <<ledger, call, hst, kept, ghosts>>

\* ---- The ledger (Go/internal/sessionadmission/admission.go) ----

Reply(h, res) == call' = [call EXCEPT ![h].res = res]

\* setClaim: a full window refuses a new start; else the claim, the receipt, no pending start.
Admit(h, t) ==
    IF Window >= MaxReceipts THEN
        /\ Reply(h, "receipts") /\ UNCHANGED <<claims, pend, rcpt, claimsMade, breach>>
    ELSE
        /\ claims' = claims \cup {t} /\ pend' = pend \ {t}
        /\ rcpt' = [rcpt EXCEPT ![t] = "start"]
        /\ claimsMade' = [claimsMade EXCEPT ![t] = @ + 1]
        /\ breach' = (breach \/ (t \notin Persons /\ Cardinality(claims) >= Total))
        /\ Reply(h, "admitted")

\* Reserve: a receipt answers a retry (Receipt.replay); else waitForPlaces, keepOrRefuse
\* and setClaim.
LedgerReserve(h) ==
    LET c == call[h]
        t == c.tok
    IN
    /\ c.op = "reserve" /\ c.res = ""
    /\ IF rcpt[t] # "none" THEN
          /\ Reply(h, IF rcpt[t] = "start" /\ t \in claims THEN "admitted" ELSE "stale")
          /\ UNCHANGED <<claims, pend, rcpt, claimsMade, breach>>
       ELSE IF t \in claims THEN
          \* req.Total == exists: a claim whose receipt aged out.
          /\ Reply(h, "stale") /\ UNCHANGED <<claims, pend, rcpt, claimsMade, breach>>
       ELSE IF t \in Persons THEN
          Admit(h, t)
       ELSE IF Count >= Total THEN
          \* ErrTotal: refused, and a pending start from before is dropped.
          /\ pend' = pend \ {t} /\ Reply(h, "refused")
          /\ UNCHANGED <<claims, rcpt, claimsMade, breach>>
       ELSE IF c.hold THEN
          \* keepPendingStart: ErrMachine or ErrWorkflow.
          /\ pend' = pend \cup {t} /\ Reply(h, "wait")
          /\ UNCHANGED <<claims, rcpt, claimsMade, breach>>
       ELSE
          Admit(h, t)
    /\ UNCHANGED <<wakes, up, hst, kept, lost, crashes, accepted, started, lateStart>>

\* CancelStart. A pending start goes, with a cancelled receipt while the window has room
\* (#8344). With no pending start it answers nil and changes nothing, also when the start
\* was committed and its reply was lost: the case that #9306 checks.
LedgerCancel(h) ==
    LET c == call[h]
        t == c.tok
    IN
    /\ c.op = "cancel" /\ c.res = ""
    /\ IF t \in pend THEN
          /\ pend' = pend \ {t}
          /\ rcpt' = IF Window < MaxReceipts THEN [rcpt EXCEPT ![t] = "cancelled"] ELSE rcpt
          /\ UNCHANGED claims
       ELSE IF CancelReleasesCommit /\ t \in claims THEN
          \* The fix: the host has no session for the token (it checked under its mutex), so the
          \* claim whose total token is this one goes, and its receipt says cancelled. Its
          \* receipt may have aged out while the cancel waited in cancels/.
          /\ claims' = claims \ {t}
          /\ rcpt' = [rcpt EXCEPT ![t] = "cancelled"]
          /\ UNCHANGED pend
       ELSE
          UNCHANGED <<claims, pend, rcpt>>
    /\ accepted' = accepted \cup {t}
    /\ Reply(h, "ok")
    /\ UNCHANGED <<wakes, up, hst, kept, lost, crashes, started, lateStart, claimsMade, breach>>

\* A running session's wait wakes and takes its working place again with a new token. Since
\* #8356 its working receipt is not a start and does not count, so the ledger's window does
\* not change. Before, each wake wrote a receipt in the window, and a full window refused it.
Wake(t) ==
    /\ hst[t] = "running" /\ up[Owner(t)]
    /\ IF WorkingWakesWriteReceipts THEN Window < MaxReceipts /\ wakes' = wakes + 1 ELSE UNCHANGED wakes
    /\ UNCHANGED <<claims, pend, rcpt, hosts, ghosts>>

\* The session ends and reconcileAdmission gives its total place back.
Release(t) ==
    /\ hst[t] = "running" /\ up[Owner(t)]
    /\ claims' = claims \ {t} /\ hst' = [hst EXCEPT ![t] = "ended"]
    /\ UNCHANGED <<pend, rcpt, wakes, up, call, kept, ghosts>>

\* pruneReceipts: a receipt ages out after retryWindow (24 h). A host with the intent asks
\* again within that time, so the receipt of a start that the host still holds stays.
Prune(t) ==
    /\ rcpt[t] # "none" /\ hst[t] # "pending"
    /\ rcpt' = [rcpt EXCEPT ![t] = "none"]
    /\ UNCHANGED <<claims, pend, wakes, hosts, ghosts>>

PruneWake ==
    /\ wakes > 0
    /\ wakes' = wakes - 1
    /\ UNCHANGED <<claims, pend, rcpt, hosts, ghosts>>

HostStep(h) == Answer(h) \/ Lose(h) \/ Crash(h) \/ Restart(h)
LedgerStep(h) == LedgerReserve(h) \/ LedgerCancel(h)
TokenStep(t) == Request(t) \/ Retry(t) \/ Cancel(t) \/ Resend(t) \/ Wake(t) \/ Release(t) \/ Prune(t)

Next ==
    \/ \E h \in Hosts : HostStep(h) \/ LedgerStep(h)
    \/ \E t \in Tokens : TokenStep(t)
    \/ PruneWake

\* The ledger answers, the host reads the answer and restarts, a waiting start asks again,
\* a kept cancel goes again, and receipts age out. Nothing makes a person cancel, a request
\* get lost, a host crash, a session end or a wait wake.
Fairness ==
    /\ \A h \in Hosts : WF_vars(LedgerStep(h)) /\ WF_vars(Answer(h)) /\ WF_vars(Restart(h))
    /\ \A t \in Tokens : WF_vars(Retry(t)) /\ WF_vars(Resend(t)) /\ WF_vars(Prune(t))
    /\ WF_vars(PruneWake)

Spec == Init /\ [][Next]_vars /\ Fairness

\* ---- Properties ----

\* One token makes at most one claim and at most one session, over every replay and restart.
NoSecondSession == \A t \in Tokens : started[t] <= 1 /\ claimsMade[t] <= 1

\* Once the ledger accepts a cancel for a token, no session starts for it.
CancelHolds == ~lateStart

\* An agent's start is never admitted with the project at its total.
AgentStartsInTotal == ~breach

\* A person's session holds a claim, so the next agent start counts it.
OverrideCounts == \A t \in Persons : hst[t] = "running" => t \in claims

\* Every claim belongs to a start that its host still holds (an intent or a session), or to
\* a cancel that the host will send again. Else the total place is never given back.
PlacesHeld == \A t \in claims : hst[t] \in {"pending", "running"} \/ t \in kept

\* Every start that waits ends: admitted, refused or cancelled.
RetryEnds == \A t \in Tokens : hst[t] = "pending" ~> hst[t] \in {"running", "ended", "refused", "cancelled"}

=============================================================================
