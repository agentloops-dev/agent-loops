----------------------------- MODULE SetupSteps -----------------------------
(***************************************************************************)
(* The machine set-up step protocol (#9009, epic #9008).                    *)
(*                                                                         *)
(* The host runs the steps and writes each report to its queue             *)
(* (hostsetup/reportqueue.go). agentsd sends the queue in order to the     *)
(* control plane (agentsd/setupforward.go). A line stays in the queue until *)
(* the control plane answers it. The control plane keeps the set-up record *)
(* (controlplane/machinesetup.go: report, acceptAttempt, mark, retry,      *)
(* retryNext). A person or an agent asks for Try Again or a targeted retry. *)
(* The host takes a queued retry when no installer holds the lock          *)
(* (agentsd/setupwork.go, hostsetup/tryagain.go).                          *)
(*                                                                         *)
(* The record has three steps: join (a made machine, with its deadline,     *)
(* #6581), runtimes (installs each runtime: some, none or all, with         *)
(* backoff, #8307) and signIn (waits for keys, then for the person, #9006).*)
(* Go's `waits` keeps only the steps a record has, so in this record        *)
(* runtimes waits for nothing and signIn waits for runtimes.               *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS
    Fixed9006,    \* TRUE: retry keeps a sign-in step that waits (#9027)
    Fixed9077,    \* TRUE: a fix shape for #9077 (not in the code): a step that waits for its own
                  \* scheduled retry takes its attempt's reports
    Fixed9083,    \* TRUE: a retry kept while its attempt ran stays queued when that attempt fails
    Retries,      \* what a person may ask: "TryAgain" and step names (targeted)
    MaxRetries,   \* how many retries a person asks
    MaxCrashes,   \* how many times the installer is killed
    MaxLost,      \* how many answers to a sent report are lost (the line is sent again)
    MaxBackoffs,  \* how many times runtimes waits to try a download again
    MaxOffline,   \* how many times the host goes offline
    MaxQueue      \* queue lines before compaction; at least the number of steps

Order == <<"join", "runtimes", "signIn">>
Steps == {"join", "runtimes", "signIn"}
Index == [s \in Steps |-> CHOOSE i \in 1..3 : Order[i] = s]
Waits == [s \in Steps |-> IF s = "signIn" THEN {"runtimes"} ELSE {}]
WaitsOn(a, b) == b \in Waits[a]  \* transitive in Go; one level is all this record has
Runtimes == {"claude", "codex"}
MaxAttempt == 1 + MaxRetries
States == {"waiting", "running", "needsYou", "done", "failed"}

Max(a, b) == IF a > b THEN a ELSE b
Least(S) == CHOOSE i \in S : \A j \in S : i <= j

VARIABLES
    hSt, hAtt, hGot,       \* the host's own record (setup-state.json); runtimes installed per attempt
    runner, phase,         \* the step a process with the installer lock runs, and where it is
    joined, expired,       \* the host joined; the join code expired (deadline)
    online, queue,         \* the uplink; the unsent lines of setup-reports.jsonl
    cp,                    \* the control plane's record
    pending,               \* ghost: a retry was asked for the step and has not run yet
    retries, crashes, lost, backoffs, offline

vars == <<hSt, hAtt, hGot, runner, phase, joined, expired, online, queue, cp, pending,
          retries, crashes, lost, backoffs, offline>>

Report == [step : Steps, st : States, att : 0..MaxAttempt, next : 0..MaxBackoffs,
           inst : SUBSET Runtimes]
CP == [st : [Steps -> States], att : [Steps -> 0..MaxAttempt], retry : [Steps -> BOOLEAN],
       kept : [Steps -> BOOLEAN],
       now : [Steps -> BOOLEAN], next : [Steps -> 0..MaxBackoffs], inst : SUBSET Runtimes,
       ready : BOOLEAN, targeted : BOOLEAN]

TypeOK ==
    /\ hSt \in [Steps -> States] /\ hAtt \in [Steps -> 0..MaxAttempt]
    /\ hGot \in [1..MaxAttempt -> SUBSET Runtimes]
    /\ runner \in Steps \cup {"none"} /\ phase \in {"work", "backoff", "person"}
    /\ joined \in BOOLEAN /\ expired \in BOOLEAN /\ online \in BOOLEAN
    /\ queue \in Seq(Report) /\ Len(queue) <= MaxQueue
    /\ cp \in CP
    /\ pending \in [Steps -> BOOLEAN]

Init ==
    /\ hSt = [s \in Steps |-> "waiting"] /\ hAtt = [s \in Steps |-> 0]
    /\ hGot = [a \in 1..MaxAttempt |-> {}]
    /\ runner = "none" /\ phase = "work"
    /\ joined = FALSE /\ expired = FALSE /\ online = FALSE
    /\ queue = <<>>
    /\ cp = [st |-> [s \in Steps |-> "waiting"], att |-> [s \in Steps |-> 0],
             retry |-> [s \in Steps |-> FALSE], kept |-> [s \in Steps |-> FALSE],
             now |-> [s \in Steps |-> FALSE],
             next |-> [s \in Steps |-> 0], inst |-> {}, ready |-> FALSE, targeted |-> FALSE]
    /\ pending = [s \in Steps |-> FALSE]
    /\ retries = 0 /\ crashes = 0 /\ lost = 0 /\ backoffs = 0 /\ offline = 0

-----------------------------------------------------------------------------
(* The control plane: storedSetup.report and what it calls.                 *)

CanStart(c, s) == \A w \in Waits[s] : c.st[w] = "done"
AllDone(c) == \A s \in Steps : c.st[s] = "done"
AnyFailed(c) == \E s \in Steps : c.st[s] = "failed"

\* mark: RetryNow stays only for the same scheduled retry; NextAttemptAt is the report's.
Mark(c, r) ==
    LET s == r.step IN
    [c EXCEPT !.now[s] = IF r.st = "waiting" /\ r.next # 0 /\ c.next[s] = r.next THEN @ ELSE FALSE,
              !.next[s] = IF r.st = "waiting" THEN r.next ELSE 0,
              !.inst = IF s = "runtimes" THEN r.inst ELSE @]

Out(kind, c) == [kind |-> kind, cp |-> c]

\* After acceptAttempt said yes.
Accepted(c, r) ==
    LET s == r.step IN
    IF c.st[s] = r.st THEN Out("progress", Mark(c, r))
    ELSE IF c.st[s] = "done" THEN Out("refuse", c)                          \* "done already"
    ELSE IF r.st = "waiting" /\ r.att = 0 THEN Out("refuse", c)              \* "made to wait again by Try Again"
    ELSE IF r.st \in {"running", "needsYou", "done"} /\
            ( (r.att = 0 /\ AnyFailed(c) /\ ~(r.st = "done" /\ c.st[s] # "waiting"))
              \/ ~CanStart(c, s) ) THEN Out("refuse", c)                    \* "cannot be ... before"
    ELSE LET ends == r.st \in {"done", "failed"}
             keep == Fixed9083 /\ r.st = "failed" /\ c.kept[s]  \* #9083
             c1 == [Mark(c, r) EXCEPT !.st[s] = r.st,
                        !.retry[s] = IF ends /\ ~keep THEN FALSE ELSE @,
                        !.kept[s] = IF ends THEN FALSE ELSE @]
         IN Out("apply", [c1 EXCEPT !.ready = IF AllDone(c1) THEN TRUE ELSE @])

Apply(c, r) ==
    LET s == r.step
        a == Max(1, r.att)
        cur == Max(1, c.att[s])
    IN
    IF c.retry[s] /\ ~CanStart(c, s) THEN Out("ignore", c)
    ELSE IF r.att # 0 /\ a < cur THEN Out("ignore", c)
    ELSE IF c.retry[s] /\ c.st[s] = "waiting" /\ c.att[s] # 0 /\ a <= c.att[s] /\ ~c.now[s]
            /\ ~(Fixed9077 /\ c.next[s] # 0)
         THEN Out("ignore", c)
    ELSE IF a <= cur /\ r.att # 0 /\ (c.st[s] = "done" \/ (c.st[s] = "failed" /\ c.att[s] # 0))
         THEN Out("ignore", c)
    ELSE IF a > cur
         THEN Accepted([c EXCEPT !.st[s] = "waiting", !.att[s] = a, !.now[s] = FALSE, !.kept[s] = FALSE,
                                 !.next[s] = 0, !.inst = IF s = "runtimes" THEN {} ELSE @,
                                 !.ready = FALSE], r)
    ELSE Accepted(IF r.att # 0 THEN [c EXCEPT !.att[s] = a] ELSE c, r)

\* storedSetup.retry. sel = "" is Try Again (the first failed step and every step after it).
DoRetry(c, sel, keepUpstreamSignIn) ==
    LET chosen == IF sel = "" THEN Order[Least({i \in 1..3 : c.st[Order[i]] = "failed"})] ELSE sel
        Touch(t) == IF sel = "" THEN Index[t] >= Index[chosen] ELSE t = chosen \/ WaitsOn(t, chosen)
        Kept(t) == (t = chosen \/ (keepUpstreamSignIn /\ sel # "")) /\
                   Fixed9006 /\ t = "signIn" /\ c.st[t] \in {"running", "needsYou"}
        Wake(t) == t = chosen /\ c.next[t] # 0
    IN [c EXCEPT
          !.st = [t \in Steps |-> IF Touch(t) /\ ~Wake(t) /\ ~Kept(t) THEN "waiting" ELSE c.st[t]],
          !.retry = [t \in Steps |-> IF Touch(t) THEN TRUE ELSE c.retry[t]],
          !.kept = [t \in Steps |-> IF Kept(t) THEN TRUE ELSE IF Touch(t) THEN FALSE ELSE c.kept[t]],
          !.now = [t \in Steps |-> IF Wake(t) THEN TRUE
                                   ELSE IF Touch(t) /\ ~Kept(t) THEN FALSE ELSE c.now[t]],
          !.next = [t \in Steps |-> IF Touch(t) /\ ~Wake(t) /\ ~Kept(t) THEN 0 ELSE c.next[t]],
          !.inst = IF Touch("runtimes") /\ ~Wake("runtimes") THEN {} ELSE @,
          !.ready = FALSE,
          !.targeted = (sel # "")]

Touched(c, sel) ==
    LET chosen == IF sel = "" THEN Order[Least({i \in 1..3 : c.st[Order[i]] = "failed"})] ELSE sel
    IN {t \in Steps : IF sel = "" THEN Index[t] >= Index[chosen] ELSE t = chosen \/ WaitsOn(t, chosen)}

\* storedSetup.retryNext: the step the host is asked to run, or "none".
RetryNext(c) ==
    LET ok == {i \in 1..3 : LET t == Order[i] IN
                 c.retry[t] /\ c.st[t] # "done" /\ (c.next[t] = 0 \/ c.now[t]) /\ CanStart(c, t)}
    IN IF (~c.targeted /\ AnyFailed(c)) \/ ok = {} THEN "none" ELSE Order[Least(ok)]

\* The ghost: the retry ran when the control plane takes a report of the step running, waiting for
\* the person or done, or of a newer attempt (compaction can drop a running line).
Ran(c, r, o) ==
    [t \in Steps |-> IF t = r.step /\ o.kind \in {"apply", "progress"} /\
                        (r.st \in {"running", "needsYou", "done"} \/ r.att > c.att[t])
                     THEN FALSE ELSE pending[t]]

-----------------------------------------------------------------------------
(* The host.                                                                *)

\* compactReports: over the limit, drop the oldest line whose step has a later one (running
\* lines first). With MaxQueue >= the number of steps there always is one.
Victim(q, r) ==
    LET later(i) == q[i].step = r.step \/ \E j \in i + 1..Len(q) : q[j].step = q[i].step
        cands == {i \in 1..Len(q) : later(i)}
        runs == {i \in cands : q[i].st = "running"}
    IN IF runs # {} THEN Least(runs) ELSE Least(cands)
Enq(q, r) ==
    IF Len(q) < MaxQueue THEN Append(q, r)
    ELSE LET v == Victim(q, r) IN Append(SubSeq(q, 1, v - 1) \o SubSeq(q, v + 1, Len(q)), r)

\* recordReport: the host's record, then the queue.
Say(s, st, a, nx, inst) ==
    /\ hSt' = [hSt EXCEPT ![s] = st]
    /\ hAtt' = [hAtt EXCEPT ![s] = a]
    /\ queue' = Enq(queue, [step |-> s, st |-> st, att |-> a, next |-> nx, inst |-> inst])

Counters == <<retries, crashes, lost, backoffs, offline>>

\* The host joins with its code; the forwarder's prelude says join done with no attempt.
HostJoin ==
    /\ ~joined /\ ~expired
    /\ joined' = TRUE /\ online' = TRUE
    /\ hSt' = [hSt EXCEPT !["join"] = "done"] /\ hAtt' = [hAtt EXCEPT !["join"] = 1]
    /\ queue' = Enq(queue, [step |-> "join", st |-> "done", att |-> 0, next |-> 0, inst |-> {}])
    /\ UNCHANGED <<hGot, runner, phase, expired, cp, pending, Counters>>

\* The installer, a resume after a restart (resume.go) or Continue runs the next step in order.
\* An interrupted step goes on at its attempt.
AutoRun(s) ==
    /\ joined /\ runner = "none" /\ s # "join"
    /\ hSt[s] \notin {"done", "failed"}
    /\ \A t \in Steps : Index[t] < Index[s] => hSt[t] = "done"
    /\ ~\E t \in Steps : hSt[t] = "failed"
    /\ runner' = s /\ phase' = "work"
    /\ Say(s, "running", Max(1, hAtt[s]), 0, {})
    /\ UNCHANGED <<hGot, joined, expired, online, cp, pending, Counters>>

\* continueSetup asks machine/setupWork; RetryStep runs the step at a new attempt.
RetryRun(s) ==
    /\ joined /\ online /\ runner = "none" /\ s # "join"
    /\ RetryNext(cp) = s /\ hAtt[s] < MaxAttempt
    /\ runner' = s /\ phase' = "work"
    /\ Say(s, "running", Max(1, hAtt[s]) + 1, 0, {})
    /\ UNCHANGED <<hGot, joined, expired, online, cp, pending, Counters>>

\* installRuntimes: done with the ones that installed (a warning names the others), failed
\* when none did.
RuntimesEnd(got) ==
    /\ runner = "runtimes" /\ phase = "work"
    /\ IF got = {} THEN Say("runtimes", "failed", hAtt["runtimes"], 0, {})
                   ELSE Say("runtimes", "done", hAtt["runtimes"], 0, got)
    /\ hGot' = [hGot EXCEPT ![hAtt["runtimes"]] = got]
    /\ runner' = "none"
    /\ UNCHANGED <<phase, joined, expired, online, cp, pending, Counters>>

RuntimesBackoff ==
    /\ runner = "runtimes" /\ phase = "work" /\ backoffs < MaxBackoffs
    /\ backoffs' = backoffs + 1 /\ phase' = "backoff"
    /\ Say("runtimes", "waiting", hAtt["runtimes"], backoffs + 1, {})
    /\ UNCHANGED <<hGot, runner, joined, expired, online, cp, pending, retries, crashes, lost, offline>>

\* The timer, or the marker a woken retry writes (WakeScheduledRetry): the same attempt goes on.
BackoffEnds ==
    /\ runner = "runtimes" /\ phase = "backoff"
    /\ phase' = "work"
    /\ Say("runtimes", "running", hAtt["runtimes"], 0, {})
    /\ UNCHANGED <<hGot, runner, joined, expired, online, cp, pending, Counters>>

\* SignIn: running while it looks for keys, needs-you after KeyWait, done or failed after 24 h.
SignInAsk ==
    /\ runner = "signIn" /\ phase = "work"
    /\ phase' = "person"
    /\ Say("signIn", "needsYou", hAtt["signIn"], 0, {})
    /\ UNCHANGED <<hGot, runner, joined, expired, online, cp, pending, Counters>>

SignInEnd(ok) ==
    /\ runner = "signIn"
    /\ ok \/ phase = "person"
    /\ Say("signIn", IF ok THEN "done" ELSE "failed", hAtt["signIn"], 0, {})
    /\ runner' = "none"
    /\ UNCHANGED <<hGot, phase, joined, expired, online, cp, pending, Counters>>

\* The installer is killed: its record keeps the step as it was.
Crash ==
    /\ runner # "none" /\ crashes < MaxCrashes
    /\ runner' = "none" /\ crashes' = crashes + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, phase, joined, expired, online, queue, cp, pending,
                   retries, lost, backoffs, offline>>

GoOffline ==
    /\ joined /\ online /\ offline < MaxOffline
    /\ online' = FALSE /\ offline' = offline + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, queue, cp, pending,
                   retries, crashes, lost, backoffs>>

GoOnline ==
    /\ joined /\ ~online /\ online' = TRUE
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, queue, cp, pending, Counters>>

\* forwardSetupReportLines: the first line goes; a refusal keeps it at the head.
Deliver ==
    /\ online /\ queue # <<>>
    /\ LET o == Apply(cp, Head(queue)) IN
         /\ o.kind # "refuse"
         /\ cp' = o.cp
         /\ pending' = Ran(cp, Head(queue), o)
    /\ queue' = Tail(queue)
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, online, Counters>>

\* The control plane takes the line, and its answer is lost: the line is sent again.
DeliverAnswerLost ==
    /\ online /\ queue # <<>> /\ lost < MaxLost
    /\ LET o == Apply(cp, Head(queue)) IN
         /\ o.kind # "refuse"
         /\ cp' = o.cp
         /\ pending' = Ran(cp, Head(queue), o)
    /\ lost' = lost + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, online, queue,
                   retries, crashes, backoffs, offline>>

-----------------------------------------------------------------------------
(* People, agents and the provider.                                         *)

TryAgain ==
    /\ "TryAgain" \in Retries /\ retries < MaxRetries
    /\ AnyFailed(cp) /\ cp.st["join"] # "failed"  \* a join past its code is pendingjoin.go's
    /\ cp' = DoRetry(cp, "", FALSE)
    /\ pending' = [t \in Steps |-> pending[t] \/ t \in Touched(cp, "")]
    /\ retries' = retries + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, online, queue,
                   crashes, lost, backoffs, offline>>

TargetedRetry(s) ==
    /\ s \in Retries /\ retries < MaxRetries
    /\ cp' = DoRetry(cp, s, FALSE)
    /\ pending' = [t \in Steps |-> pending[t] \/ t \in Touched(cp, s)]
    /\ retries' = retries + 1
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, expired, online, queue,
                   crashes, lost, backoffs, offline>>

\* linkWhenJoined: the code expired before the host joined; the provider fails the join step.
JoinDeadline ==
    /\ ~joined /\ ~expired /\ cp.st["join"] \in {"waiting", "running"}
    /\ expired' = TRUE
    /\ cp' = Apply(cp, [step |-> "join", st |-> "failed", att |-> 0, next |-> 0, inst |-> {}]).cp
    /\ UNCHANGED <<hSt, hAtt, hGot, runner, phase, joined, online, queue, pending, Counters>>

Host ==
    \/ HostJoin
    \/ \E s \in Steps : AutoRun(s) \/ RetryRun(s)
    \/ \E got \in SUBSET Runtimes : RuntimesEnd(got)
    \/ RuntimesBackoff \/ BackoffEnds
    \/ SignInAsk \/ SignInEnd(TRUE) \/ SignInEnd(FALSE)
    \/ Crash \/ GoOffline \/ GoOnline
    \/ Deliver \/ DeliverAnswerLost

Next ==
    \/ Host
    \/ TryAgain \/ \E s \in Steps : TargetedRetry(s)
    \/ JoinDeadline

Fairness ==
    /\ WF_vars(HostJoin \/ JoinDeadline)
    /\ \A s \in Steps : WF_vars(AutoRun(s)) /\ WF_vars(RetryRun(s))
    /\ WF_vars(\E got \in SUBSET Runtimes : RuntimesEnd(got))
    /\ WF_vars(BackoffEnds)
    /\ WF_vars(SignInEnd(TRUE) \/ SignInEnd(FALSE))
    /\ WF_vars(GoOnline)
    /\ WF_vars(Deliver)

Spec == Init /\ [][Next]_vars /\ Fairness

-----------------------------------------------------------------------------
(* Checks (#9009).                                                          *)

\* The head of the queue is refused: no later report reaches the control plane.
Blocked == online /\ queue # <<>> /\ Apply(cp, Head(queue)).kind = "refuse"
QueueMoves == ~Blocked

\* A step that waits for the person on the host is needs-you on the control plane, once its
\* report is sent (#9006): the person sees the sign-in cards.
NeedsYouTold ==
    (runner = "signIn" /\ phase = "person" /\ ~\E i \in 1..Len(queue) : queue[i].step = "signIn")
        => cp.st["signIn"] = "needsYou"

\* Ready only when every step is done at the current attempt, and no retry waits.
ReadyOnlyWhenAllDone == cp.ready => \A s \in Steps : cp.st[s] = "done" /\ ~cp.retry[s]

\* The runtimes step says what its attempt installed; Ready needs at least one runtime.
InstalledTold ==
    /\ cp.st["runtimes"] = "done" => cp.inst = hGot[Max(1, cp.att["runtimes"])] /\ cp.inst # {}
    /\ cp.ready => cp.inst # {}

\* A made machine's join ends done or failed by its deadline (#6581).
JoinEnds == expired => cp.st["join"] \in {"done", "failed"}

\* A queued retry is run: the control plane takes a running or done report of the step (#7915).
\* A machine whose join code expired never joins, and runs nothing; a step whose prerequisite
\* failed waits for the next Try Again.
RetryHonoured ==
    \A s \in Steps : pending[s] ~> (~pending[s] \/ expired \/ \E w \in Waits[s] : cp.st[w] = "failed")

\* Weaker: a queued retry is run, or the step visibly ends (done, or failed with Try Again offered).
RetryEnds ==
    \A s \in Steps : pending[s] ~> (~pending[s] \/ expired \/ (\E w \in Waits[s] : cp.st[w] = "failed")
                                    \/ (cp.st[s] \in {"done", "failed"} /\ ~cp.retry[s]))

\* A done report is never lost: the control plane gets done, or a later attempt (#7619).
DoneDelivered ==
    \A s \in Steps, a \in 1..MaxAttempt :
        (hSt[s] = "done" /\ hAtt[s] = a)
            ~> ((cp.st[s] = "done" /\ Max(1, cp.att[s]) >= a) \/ cp.att[s] > a)

=============================================================================
