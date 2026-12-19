------------------------------ MODULE CardRaces ------------------------------
EXTENDS Naturals, Sequences, FiniteSets

\* Question and permission card races (#9309, epic #9304). One session, two clients and
\* two request ids. Id 1 is the first card. Id 2 is the card asked after id 1 ended or
\* after the stop. A card is a permission (live.Permission, turns.go) or a form
\* (live.Elicitation, holdForm, showForm, elicitations.go). The clients answer what they show.
\* The runtime can withdraw one form (ElicitationComplete), and the person can stop the turn
\* once (live.cancel). The runtime ends the stopped turn when it likes, with no
\* $/cancel_request, so the context of a held call is never done.

CONSTANTS
    Clients,
    \* Before #6378: the permission's wake calls setState(Running), not moveIf (#6367).
    WakeSetsRunning,
    \* Since #6477: the lost-form path refuses a form that the daemon still holds (#6475).
    LostFormSkipsHeld,
    \* Since #6832 (#8497, #8703): a withdraw before the form is said waits for it.
    WithdrawWaitsForShown,
    \* Since #9724: a permission moves Running to WaitingOnUser with moveIf, as a form does.
    AskMovesIf,
    \* Since #9724: a permission asked after the stop of its turn (l.stopCame) gets the
    \* stop's answer at once, and no card.
    StopAnswersAsk,
    \* The proposed fix of #9725: the stop leaves a form not said yet to showForm, as a withdraw does.
    CloseWaitsForShown

Ids == {1, 2}
Kinds == {"perm", "form"}
Phases == {"idle", "asked", "open", "taken", "woken", "ended"}
States == {"running", "waiting", "stopped"}

VARIABLES
    st,        \* the session's state: running, waitingOnUser, stopped
    turn,      \* "on", "stopping" (live.cancel ran) or "off" (the stopped turn ended)
    turns,     \* turns begun: a new turn after the stop is the second
    stops,     \* stops pressed
    kind,      \* id -> "none", "perm" or "form"
    ph,        \* id -> the daemon's call: idle, asked, open (in pending or elicitations),
               \*       taken (an answer has it, not ended yet), woken (permission only), ended
    shown,     \* id -> the card was said to every client (pe.shown for a form)
    rec,       \* id -> the form's request record: none, open, answered, dropped
    held,      \* id -> requests.held: the daemon holds the form's call
    wd,        \* id -> pe.withdrawn: a withdraw waits for the form to be said
    early,     \* live.completedEarly: forms withdrawn before they were held
    pans,      \* id -> what went into pp.answer: none, option, stop
    msgs,      \* client -> the card notifications on their way, in order
    cards,     \* client -> the cards it shows
    sent,      \* <<client, id>> answers sent
    inflight,  \* <<client, id>> answers the daemon has not read yet
    answers,   \* id -> answers recorded in the transcript
    replies,   \* id -> answers given to the runtime (its call's reply, or a prompt)
    got,       \* id -> the ids of the answers that answered it
    wdr        \* id -> the runtime withdrew it

vars == <<st, turn, turns, stops, kind, ph, shown, rec, held, wd, early, pans, msgs, cards,
          sent, inflight, answers, replies, got, wdr>>
reqVars == <<kind, ph, shown, rec, held, wd, early, pans>>
clientVars == <<msgs, cards, sent, inflight>>
tallyVars == <<answers, replies, got, wdr>>

TypeOK ==
    /\ st \in States
    /\ turn \in {"on", "stopping", "off"}
    /\ turns \in 1..2 /\ stops \in 0..1
    /\ kind \in [Ids -> {"none"} \cup Kinds]
    /\ ph \in [Ids -> Phases]
    /\ shown \in [Ids -> BOOLEAN] /\ held \in [Ids -> BOOLEAN] /\ wd \in [Ids -> BOOLEAN]
    /\ rec \in [Ids -> {"none", "open", "answered", "dropped"}]
    /\ early \subseteq Ids
    /\ pans \in [Ids -> {"none", "option", "stop"}]
    /\ msgs \in [Clients -> Seq({"up", "down"} \X Ids)]
    /\ cards \in [Clients -> SUBSET Ids]
    /\ sent \subseteq Clients \X Ids /\ inflight \subseteq sent
    /\ answers \in [Ids -> Nat] /\ replies \in [Ids -> Nat]
    /\ got \in [Ids -> SUBSET Ids] /\ wdr \in [Ids -> BOOLEAN]

Init ==
    /\ st = "running" /\ turn = "on" /\ turns = 1 /\ stops = 0
    /\ kind = [i \in Ids |-> "none"] /\ ph = [i \in Ids |-> "idle"]
    /\ shown = [i \in Ids |-> FALSE] /\ rec = [i \in Ids |-> "none"]
    /\ held = [i \in Ids |-> FALSE] /\ wd = [i \in Ids |-> FALSE] /\ early = {}
    /\ pans = [i \in Ids |-> "none"]
    /\ msgs = [c \in Clients |-> <<>>] /\ cards = [c \in Clients |-> {}]
    /\ sent = {} /\ inflight = {}
    /\ answers = [i \in Ids |-> 0] /\ replies = [i \in Ids |-> 0]
    /\ got = [i \in Ids |-> {}] /\ wdr = [i \in Ids |-> FALSE]

\* BroadcastIn: every client hears it, after what it heard before.
Bcast(d, i) == msgs' = [c \in Clients |-> Append(msgs[c], <<d, i>>)]
\* moveIf (elicitations.go): the test and the move are one change.
MoveIf(from, to) == IF st = from THEN to ELSE st
Set(f, i, v) == [f EXCEPT ![i] = v]

\* ---------------------------------------------------------------- the runtime asks
\* The runtime's call reaches the daemon. Id 2 is the next request, after id 1 ended or the
\* stop. The runtime asks only in its turn, also one the daemon has just stopped.
Ask(i, k) ==
    /\ ph[i] = "idle" /\ turn # "off"
    /\ i = 2 => (ph[1] = "ended" \/ stops = 1)
    /\ kind' = Set(kind, i, k) /\ ph' = Set(ph, i, "asked")
    /\ UNCHANGED <<st, turn, turns, stops, shown, rec, held, wd, early, pans, clientVars, tallyVars>>

\* ---------------------------------------------------------------- a permission card
\* live.Permission puts the card in l.pending. Since #9724 a stop that came first
\* (l.stopCame: live.cancel ran in this turn, and no new turn began) answers it there: the
\* call ends with the stop's "", and no card is recorded or said.
PermRegister(i) ==
    /\ kind[i] = "perm" /\ ph[i] = "asked"
    /\ IF StopAnswersAsk /\ turn # "on"
       THEN ph' = Set(ph, i, "ended") /\ pans' = Set(pans, i, "stop")
       ELSE ph' = Set(ph, i, "open") /\ UNCHANGED pans
    /\ UNCHANGED <<st, turn, turns, stops, kind, shown, rec, held, wd, early, clientVars, tallyVars>>

\* Then it records the ask, sets the session waiting on the person and says the card.
\* Before #9724 the code called setState(WaitingOnUser); AskMovesIf is moveIf(Running, WaitingOnUser).
PermShow(i) ==
    /\ kind[i] = "perm" /\ ph[i] \in {"open", "taken"} /\ ~shown[i]
    /\ st' = IF AskMovesIf THEN MoveIf("running", "waiting") ELSE "waiting"
    /\ shown' = Set(shown, i, TRUE) /\ Bcast("up", i)
    /\ UNCHANGED <<turn, turns, stops, kind, ph, rec, held, wd, early, pans, cards, sent, inflight, tallyVars>>

\* answerAs: the first answer fills pp.answer. A second tap, or an answer after the stop's "",
\* changes nothing; an answer to a card no longer in l.pending is refused.
PermAnswer(c, i) ==
    /\ <<c, i>> \in inflight /\ kind[i] = "perm"
    /\ inflight' = inflight \ {<<c, i>>}
    /\ IF ph[i] = "open"
       THEN /\ ph' = Set(ph, i, "taken") /\ pans' = Set(pans, i, "option")
            /\ got' = Set(got, i, got[i] \cup {i})
       ELSE UNCHANGED <<ph, pans, got>>
    /\ UNCHANGED <<st, turn, turns, stops, kind, shown, rec, held, wd, early, msgs, cards, sent,
                   answers, replies, wdr>>

\* The call wakes: the card leaves l.pending, an option is recorded, the card goes down.
PermWake(i) ==
    /\ kind[i] = "perm" /\ ph[i] = "taken" /\ shown[i]
    /\ ph' = Set(ph, i, "woken")
    /\ answers' = IF pans[i] = "option" THEN Set(answers, i, answers[i] + 1) ELSE answers
    /\ Bcast("down", i)
    /\ UNCHANGED <<st, turn, turns, stops, kind, shown, rec, held, wd, early, pans, cards, sent,
                   inflight, replies, got, wdr>>

\* permissionLetGo's move, maybe late (DelayedWake): moveIf(WaitingOnUser, Running), or
\* setState(Running) before #6378. Then the runtime has its reply.
PermMove(i) ==
    /\ ph[i] = "woken"
    /\ ph' = Set(ph, i, "ended")
    /\ st' = IF WakeSetsRunning THEN "running" ELSE MoveIf("waiting", "running")
    /\ replies' = IF pans[i] = "option" THEN Set(replies, i, replies[i] + 1) ELSE replies
    /\ UNCHANGED <<turn, turns, stops, kind, shown, rec, held, wd, early, pans, clientVars,
                   answers, got, wdr>>

\* ---------------------------------------------------------------- a form
\* showForm's first half: moveIf(Running, WaitingOnUser), then under l.mu the form goes in
\* l.elicitations with its open request, held (holdFormRequest).
FormRegister(i) ==
    /\ kind[i] = "form" /\ ph[i] = "asked"
    /\ st' = MoveIf("running", "waiting")
    /\ ph' = Set(ph, i, "open") /\ rec' = Set(rec, i, "open") /\ held' = Set(held, i, TRUE)
    /\ UNCHANGED <<turn, turns, stops, kind, shown, wd, early, pans, clientVars, tallyVars>>

\* showForm's second half: it says the form, then marks it shown. A withdraw that came
\* before (pe.withdrawn, or completedEarly) is now carried out (WithdrawDown).
FormShow(i) ==
    /\ kind[i] = "form" /\ ph[i] \notin {"idle", "asked"} /\ ~shown[i]
    /\ Bcast("up", i) /\ shown' = Set(shown, i, TRUE)
    /\ wd' = Set(wd, i, wd[i] \/ (WithdrawWaitsForShown /\ i \in early))
    /\ early' = early \ {i}
    /\ UNCHANGED <<st, turn, turns, stops, kind, ph, rec, held, pans, cards, sent, inflight, tallyVars>>

\* ElicitationComplete on a form it finds: moveIf(WaitingOnUser, Running), take, drop the
\* request, the runtime hears cancel, the form goes down. A form already taken is not found.
Complete(i) ==
    IF ph[i] = "open"
    THEN /\ st' = MoveIf("waiting", "running")
         /\ ph' = Set(ph, i, "ended") /\ rec' = Set(rec, i, "dropped") /\ held' = Set(held, i, FALSE)
         /\ Bcast("down", i)
    ELSE UNCHANGED <<st, ph, rec, held, msgs>>

\* The runtime withdraws its form (one withdraw in all).
Withdraw(i) ==
    /\ \A j \in Ids : ~wdr[j]
    /\ kind[i] = "form" /\ ph[i] \in {"asked", "open"}
    /\ wdr' = Set(wdr, i, TRUE)
    /\ CASE ph[i] = "asked" ->
              \* Not held yet: completedEarly, which showForm finishes. Before #6832 it is lost.
              /\ early' = IF WithdrawWaitsForShown THEN early \cup {i} ELSE early
              /\ UNCHANGED <<st, ph, rec, held, wd, msgs>>
         [] ~shown[i] /\ WithdrawWaitsForShown ->
              /\ wd' = Set(wd, i, TRUE) /\ UNCHANGED <<st, ph, rec, held, early, msgs>>
         [] OTHER -> Complete(i) /\ UNCHANGED <<wd, early>>
    /\ UNCHANGED <<turn, turns, stops, kind, shown, pans, cards, sent, inflight, answers, replies, got>>

\* showForm's own ElicitationComplete, after it said the form.
WithdrawDown(i) ==
    /\ kind[i] = "form" /\ shown[i] /\ wd[i]
    /\ wd' = Set(wd, i, FALSE) /\ Complete(i)
    /\ UNCHANGED <<turn, turns, stops, kind, shown, early, pans, cards, sent, inflight, tallyVars>>

\* answerElicitation finds the form in l.elicitations and takes it.
FormTake(c, i) ==
    /\ <<c, i>> \in inflight /\ kind[i] = "form" /\ ph[i] = "open"
    /\ inflight' = inflight \ {<<c, i>>} /\ ph' = Set(ph, i, "taken")
    /\ got' = Set(got, i, got[i] \cup {i})
    /\ UNCHANGED <<st, turn, turns, stops, kind, shown, rec, held, wd, early, pans, msgs, cards,
                   sent, answers, replies, wdr>>

\* answerTaken ends the request (its "ended" is not read), then the answer is recorded,
\* moveIf(WaitingOnUser, Running), the form goes down and the runtime hears the answer.
FormEnd(i) ==
    /\ kind[i] = "form" /\ ph[i] = "taken"
    /\ ph' = Set(ph, i, "ended")
    /\ rec' = IF rec[i] = "open" THEN Set(rec, i, "answered") ELSE rec
    /\ held' = Set(held, i, FALSE)
    /\ answers' = Set(answers, i, answers[i] + 1) /\ replies' = Set(replies, i, replies[i] + 1)
    /\ st' = MoveIf("waiting", "running") /\ Bcast("down", i)
    /\ UNCHANGED <<turn, turns, stops, kind, shown, wd, early, pans, cards, sent, inflight, got, wdr>>

\* An answer that finds no live form: a lost form's (answerLostForm) when its request is
\* open. Since #6477 a form still held is refused. Else answerFormRequest ends the request,
\* the answer is recorded, the card goes down and the session is prompted with it.
FormOther(c, i) ==
    /\ <<c, i>> \in inflight /\ kind[i] = "form" /\ ph[i] # "open"
    /\ inflight' = inflight \ {<<c, i>>}
    /\ IF rec[i] = "open" /\ ~(LostFormSkipsHeld /\ held[i])
       THEN /\ rec' = Set(rec, i, "answered") /\ held' = Set(held, i, FALSE)
            /\ answers' = Set(answers, i, answers[i] + 1) /\ replies' = Set(replies, i, replies[i] + 1)
            /\ got' = Set(got, i, got[i] \cup {i}) /\ Bcast("down", i)
       ELSE UNCHANGED <<rec, held, answers, replies, got, msgs>>
    /\ UNCHANGED <<st, turn, turns, stops, kind, ph, shown, wd, early, pans, cards, sent, wdr>>

\* ---------------------------------------------------------------- the stop
\* live.cancel: closeForms(false) drops every held form and takes it down, then "" goes into
\* each permission's pp.answer that is empty. The state does not move here. A form that
\* showForm has held but not said yet is dropped too, and its down can reach the clients
\* before showForm's up (#9725).
Closed == {i \in Ids : ph[i] = "open" /\ kind[i] = "form" /\ (shown[i] \/ ~CloseWaitsForShown)}
Unsaid == {i \in Ids : ph[i] = "open" /\ kind[i] = "form" /\ ~shown[i] /\ CloseWaitsForShown}
Downs == SelectSeq(<<<<"down", 1>>, <<"down", 2>>>>, LAMBDA m : m[2] \in Closed)
Stop ==
    /\ stops = 0 /\ turn = "on"
    /\ stops' = 1 /\ turn' = "stopping"
    /\ ph' = [i \in Ids |-> CASE i \in Closed -> "ended"
                              [] ph[i] = "open" /\ kind[i] = "perm" -> "taken"
                              [] OTHER -> ph[i]]
    /\ pans' = [i \in Ids |-> IF ph[i] = "open" /\ kind[i] = "perm" THEN "stop" ELSE pans[i]]
    /\ rec' = [i \in Ids |-> IF i \in Closed THEN "dropped" ELSE rec[i]]
    /\ held' = [i \in Ids |-> IF i \in Closed THEN FALSE ELSE held[i]]
    /\ wd' = [i \in Ids |-> wd[i] \/ i \in Unsaid]
    /\ msgs' = [c \in Clients |-> msgs[c] \o Downs]
    /\ UNCHANGED <<st, turns, kind, shown, early, cards, sent, inflight, tallyVars>>

\* The runtime ends the stopped turn: the session is stopped.
TurnEnd ==
    /\ turn = "stopping"
    /\ turn' = "off" /\ st' = "stopped"
    /\ UNCHANGED <<turns, stops, reqVars, clientVars, tallyVars>>

\* The person's next prompt begins a new turn (NewRequest asks in it).
NewTurn ==
    /\ turn = "off" /\ turns = 1
    /\ turn' = "on" /\ turns' = 2 /\ st' = "running"
    /\ UNCHANGED <<stops, reqVars, clientVars, tallyVars>>

\* ---------------------------------------------------------------- the clients
Deliver(c) ==
    /\ msgs[c] # <<>>
    /\ LET m == Head(msgs[c]) IN
         cards' = [cards EXCEPT ![c] = IF m[1] = "up" THEN @ \cup {m[2]} ELSE @ \ {m[2]}]
    /\ msgs' = [msgs EXCEPT ![c] = Tail(@)]
    /\ UNCHANGED <<st, turn, turns, stops, reqVars, sent, inflight, tallyVars>>

\* A client answers a card it shows, once.
Send(c, i) ==
    /\ i \in cards[c] /\ <<c, i>> \notin sent
    /\ sent' = sent \cup {<<c, i>>} /\ inflight' = inflight \cup {<<c, i>>}
    /\ UNCHANGED <<st, turn, turns, stops, reqVars, msgs, cards, tallyVars>>

\* ---------------------------------------------------------------- the spec
Daemon(i) ==
    \/ PermRegister(i) \/ PermShow(i) \/ PermWake(i) \/ PermMove(i)
    \/ FormRegister(i) \/ FormShow(i) \/ WithdrawDown(i) \/ FormEnd(i)

Next ==
    \/ \E i \in Ids : \E k \in Kinds : Ask(i, k)
    \/ \E i \in Ids : Daemon(i) \/ Withdraw(i)
    \/ \E c \in Clients, i \in Ids : PermAnswer(c, i) \/ FormTake(c, i) \/ FormOther(c, i) \/ Send(c, i)
    \/ \E c \in Clients : Deliver(c)
    \/ Stop \/ TurnEnd \/ NewTurn

Spec == Init /\ [][Next]_vars

\* The daemon's own steps and the clients' reads are fair; people, the runtime's asks and
\* withdraws are not.
Fairness ==
    /\ \A i \in Ids : WF_vars(Daemon(i))
    /\ \A c \in Clients : WF_vars(Deliver(c))
    /\ WF_vars(TurnEnd)
FairSpec == Spec /\ Fairness

\* ---------------------------------------------------------------- the properties
Quiet == \A c \in Clients : msgs[c] = <<>>
Waits(i) == ph[i] \in {"open", "taken", "woken"}

\* At most one answer per request is recorded and given to the runtime.
OneAnswer == \A i \in Ids : answers[i] <= 1 /\ replies[i] <= 1

\* An answer to id A never answers request B.
NoStaleAnswer == \A i \in Ids : got[i] \subseteq {i}

\* After the stop's turn ends, nothing moves the session out of stopped but a new turn.
StoppedStaysStopped == turn = "off" => st = "stopped"

\* After the stopped turn has ended, no permission waits for an answer: the stop answered
\* each one, the cards asked before it and those asked after it.
StoppedAsksNothing == turn = "off" => \A i \in Ids : ~(kind[i] = "perm" /\ ph[i] = "open")

\* Once a withdrawn form has ended and the clients heard all, no client shows it, and the
\* session does not wait on the person for it.
WithdrawnGone ==
    \A i \in Ids : (wdr[i] /\ ph[i] = "ended" /\ Quiet) =>
        /\ \A c \in Clients : i \notin cards[c]
        /\ (turn = "on" /\ st = "waiting") => \E j \in Ids \ {i} : Waits(j)

\* Once the clients heard all, each card they show is one the daemon still waits on.
CardsGone == Quiet => \A c \in Clients : \A i \in cards[c] : Waits(i)

\* Progress: every withdrawn form is taken down on every client.
WithdrawEnds == \A i \in Ids : wdr[i] ~> (ph[i] = "ended" /\ \A c \in Clients : i \notin cards[c])

=============================================================================
