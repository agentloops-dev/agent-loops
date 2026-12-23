# A session's status over time

This model covers what a session's record says as it lives, and the three readings
of it: the card's `StatusShape`, the sidebar's `AgentGroup` and the daemon's own `Group`
(#8229, epic #8227). It starts from the mapping that #8228 fixed in
`Packages/AgentsKit/Tests/AgentsKitTests/Fixtures/web/status/agreement.json` (every combination
of state, report, `outcomeAsked`, event wait, `endedReason`, `continueWhenBack` and
`isComingBack`): that file says what each reading gives for a record. The model adds what
the file cannot: which records a session reaches, in which order, and whether a person
or the daemon can always take it out of one.

A session starts (queued or starting) and runs. It asks a question and gets the answer. A turn
ends, with or without a report, with an event wait left open (also one only the person can
settle), cancelled or not. The app asks how it went when a turn left no report. A wait's
event or deadline, or a block's end, starts it again. It is stopped (by the person, the agent
or an admin), fails (an error, or a spent allowance), waits for its allowance and goes on when
it is back, or is archived. The daemon can crash once and restart: what was working is stopped
with the daemon and picked up, and the app shows it as "coming back" until the pick-up lands.

## Run the checks

Use Java 11 or later and the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
(TLC 2.16, `cdddf55`, the pin of `specs/5897-autopilot/model/`). From this directory:

```sh
work=$(mktemp -d)
curl -fL https://github.com/tlaplus/tlaplus/releases/download/v1.7.1/tla2tools.jar -o "$work/tla2tools.jar"
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$work/tla2tools.jar" | shasum -a 256 -c
# Continue only if the checksum check prints OK.
for config in Fixed Person Current Progress Card Count Broken; do
  java -XX:+UseParallelGC -cp "$work/tla2tools.jar" tlc2.TLC -workers 1 \
    -metadir "$work/$config" -config "$config.cfg" SessionStatus.tla
done
for config in TurnsFixed TurnsCurrent StopCancel LateYields LateDefer Late9091 Archive8388; do
  java -XX:+UseParallelGC -cp "$work/tla2tools.jar" tlc2.TLC -workers 1 \
    -metadir "$work/$config" -config "$config.cfg" TurnOwnership.tla
done
```

`validate-trace.sh` runs all of these, and the daemon traces below.

## Bounds

One session, at most 3 turns that the person or the app starts (a question, a message, the
app's "how did it go"), at most one daemon crash. Resumptions (a wait's end, a block's end,
an allowance back, a pick-up) are not counted: they follow a turn that ended. `PersonQuiet`
turns off what only a person does (stop, message, archive, cancel a wait) for the progress runs.
The flags switch today's behaviour (`TRUE`) or the fix (`FALSE`) with
`UnaccountedNeedsEndTurn` (#8314) and `DaemonSpentIsStopped` (#8323), and `RearmOnRestart`
(`TRUE` is today's `resumeContinues`; `FALSE` is the deliberate break). `ByPerson` says a
person started the session (no starting agent): it then starts at once, never queued, also with
the project at its limits (#8341, #4580). Only a helper's start can begin queued.

## Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | Every record is one that the daemon could write (a question has no ending, a wait for an allowance belongs to a spent chat, "coming back" belongs to a chat stopped with the daemon), and has a group and a shape. |
| `OneGroup` | A session is in one group, and the daemon's `Group` (its counts) is the one the app's `AgentGroup` shows. |
| `ShapeMatchesGroup` | The card and the sidebar agree (`agree` of the fixture), except by design: a chat coming back, and a turn that answers the app's question. |
| `NoFalseDone` | Nothing is Done (`finished`) while it has a question, a wait for an event, a person or a block, or was asked how it went and said nothing; in the sidebar and in the daemon's count. |
| `NoStuckNeedsYou` | Every time a session is under Needs you, it leaves: the person answers, writes or archives, a wait for the person ends at its deadline, a stopped daemon restarts. Also no state, apart from archived, has no way on (TLC's deadlock check). |
| `PersonNeverQueued` | A session that a person started is never queued (#8341): the ledger gives it its places at once, past the working and total limits, and never refuses it for a full queue. |
| `AllowanceWaitResumes` | A chat that waits for its allowance goes on, also across a daemon restart. |

## Results

TLC ran with one worker on Linux with Java 21 (about 1 s each). A violation stops at its
first counterexample, so its counts are those of the search up to it.

| Configuration | Daemon behaviour | Verdict | Generated | Distinct | Depth |
| --- | --- | --- | ---: | ---: | ---: |
| `Fixed` | #8314 and #8323 fixed | `TypeOK`, `OneGroup`, `ShapeMatchesGroup`, `NoFalseDone`, `NoStuckNeedsYou` hold (exit 0) | 3262 | 1167 | 11 |
| `Person` | `Fixed`, started by a person | `TypeOK`, `OneGroup`, `ShapeMatchesGroup`, `NoFalseDone`, `PersonNeverQueued`, `NoStuckNeedsYou` hold (exit 0) | 3253 | 1163 | 11 |
| `Current` | as the code is | `TypeOK`, `NoFalseDone`, `NoStuckNeedsYou` hold (exit 0) | 3262 | 1167 | 11 |
| `Progress` | as the code is, no person | `AllowanceWaitResumes` holds (exit 0) | 1645 | 803 | 14 |
| `Card` | as the code is | `ShapeMatchesGroup` violated (exit 12): #8314 | 251 | 160 | 5 |
| `Count` | as the code is | `OneGroup` violated (exit 12): #8323 | 44 | 40 | 3 |
| `Broken` | a restart arms no timer | `AllowanceWaitResumes` violated (exit 13) | 1645 | 814 | n/a |

`Broken` is the deliberately broken variant (`RearmOnRestart = FALSE`). It shows that
`resumeContinues` (it arms the waits kept on records after a restart), not luck, keeps a chat
from waiting for ever: the crash loses the timer and the record still says it waits.

### Defects

| Bug | Counterexample | Config |
| --- | --- | --- |
| #8314 (known, from #8228) A finished session with no report, asked how it went, whose ending is not `endTurn`, is Needs you in the sidebar and Done on its card | Run, Finish (no report, `endTurn`), AskOutcome, Finish (no report, `cancelled`) | `Card` |
| #8323 The daemon's `Group` counts a spent allowance as stopped and ignores `continueWhenBack`, where `AgentGroup` says Needs you, and Waiting | Run, Fail (`allowanceSpent`) | `Count` |

`Current` and `Card` model #8314 as it is today (`UnaccountedNeedsEndTurn = TRUE`); `Fixed` has
the card follow the group. No property fails for any other reason: no session is stuck under
Needs you, none is Done while it needs something, and an allowance wait survives a restart.

## Map to the code

| Model | Source |
| --- | --- |
| `state`, `report`, `asked`, `wait`, `ended`, `allow` | The `Agent` record: `state`, `report.outcome`, `outcomeAsked`, `eventWait` (`ending`, `forPerson`), `endedReason`, `continueWhenBack`. |
| `GroupOf` | [`AgentGroup.init(for:…)`](../../../Packages/AgentsKit/Sources/AgentsKitCore/Model/AgentGroup.swift) and `settled`. |
| `ShapeOf` | [`StatusShape.init(state:…)`](../../../Packages/AgentsKit/Sources/AgentsKitCore/UI/StatusShape.swift) and `Agent.endingIsUnaccountedFor` (`UnaccountedNeedsEndTurn`). |
| `DaemonGroupOf` | [`Group`](../../../Go/internal/agentsd/group.go) (`DaemonSpentIsStopped`). |
| `Run`, `Ask`, `Answer`, `Finish` | `live.run` and `live.turn` in `turns.go` (`end`, `endAnsweredTurn`) and `elicitations.go` (`moveIf` between running and waitingOnUser). |
| `AskOutcome`, `NewTurn` | The app's question about how it went, and a message; `turns.go` clears the report and the question for a new turn. |
| `WaitFires`, `BlockClears` | `eventwaits.go` (`matchWaits`, `waitDeadlinesPassed`; `specs/042-events-and-waiting/model`) and `blocks.go`. |
| `Stop`, `Fail`, `Archive` | `agents/stop`, `endFailedPrompt`, `agents/archive`. |
| `WaitForAllowance`, `AllowanceBack`, `CancelContinue` | [`continuewhenback.go`](../../../Go/internal/agentsd/continuewhenback.go): `waitForAllowance`, `armContinue` and `continueNow`, `cancelContinue`. |
| `Crash`, `Restart`, `PickUp` | [`recovery.go`](../../../Go/internal/agentsd/recovery.go) (`recoverStopLeftAgent`, `daemonGone`), `resumeContinues`, and the app's `isComingBack`. |

## Scope

The model leaves out: the report's block (what it names) and a waiting report with nothing to
watch (the fixture's `waitingOnNothing`), the unread mark, a request to archive, helper
limits beyond a queued start, several turns' prompts queued at once, a person who is not the
connected one, a second daemon, and the account and cost-limit stops (they end `stopped` with
another reason, which is `needsAttention` as `runtimeError` is). It assumes successful
durable writes. The card's words (`StatusShape.words`) are not modelled, only its shape.

## Turn ownership (#9308)

`TurnOwnership.tla` models who has the session's turn in the daemon: the run loop, which sends
one queued prompt at a time, the runtime's own cycles (#4323), work that the runtime begins as
its prompt is answered (noted late, #4568), and the callbacks that end a turn from another
goroutine. `SessionStatus.tla` says what a record reads as. This module says which turn a reply
or a callback can end.

Decided: the turn rules are a module of their own beside `SessionStatus.tla`, not more
variables in it, because they do not read the report, the wait or the groups, and fifteen more
variables would multiply the state space of every existing check. The rows of every trace carry
`turn`, `owner` and `late` beside the eight fields of the session record. Alex can overrule.

### State and actions

| Model | Source (`Go/internal/agentsd`) |
| --- | --- |
| `rec` | `Agent.state` |
| `queue` | `Agent.queuedPrompts` (one slot) |
| `rl` | The run loop's place: `idle` (`l.running` is false), `loop`, `reset` (`resetForTurn`), `taken` (`takeTurnWords`), `prompting`, `answered`, `returned` |
| `seq`, `inTurn`, `unprompted`, `answered`, `late`, `session` | `l.turnSeq`, `l.inTurn`, `l.unprompted`, `l.answered`, `l.late`, `l.session` |
| `lateDefer` | The deferred `beginLate` of a run loop that has returned and not yet run it |
| `work` | The runtime works on a cycle of its own |
| `inflight` | Callbacks in flight, each with the turn id it was made for: `quiet` (`armQuiet` → `quietEnded(gen)`), `cancel` (`live.cancel` → `endUnprompted`), `again` (`cancelAgain`) |
| `Owner` | `prompt`, `runtime` or `none`, from `inTurn` and `unprompted` |

| Action | Source |
| --- | --- |
| `QueuePrompt`, `Kick`, `Loop` | `agents/prompt`, `live.kick` (`turns.go:726`), `live.run` (`:783`, `beginLate` deferred at `:797`) |
| `Loop` (reset), `TakeWords` | `resetForTurn` (`:965`: `turnSeq++`, clears `unprompted`, `answered`, `late`), `takeTurnWords` (`:1003`) and `nextTurn` (`:739`) |
| `GoRunning` | The `turnGoesRunning` hook (`daemon.go:25-27`, `turns.go:916`) and the re-read after it (`:921-926`) |
| `Answer`, `Return`, `EndReply` | `PromptThen`'s callback sets `answered` (`:1224-1227`), the `promptAnswered` hold (`:1233`), `endAnsweredTurn` (`:1371`) → `d.end` (`:1554`) |
| `BeginLate` | `beginLate` (`unprompted.go:113-121`) |
| `RuntimeBegins` | `beginWork` (`turns.go:1905`, `unprompted.go:53`), `beginUnpromptedSaying` (`:60-97`), `noteLateLocked` (`:105-109`) |
| `CycleEnds` | The cycle's `usage_update` with `_claude/origin` → `cycleEnded` (`turns.go:2098`, `unprompted.go:125`), or no result (the quiet timer ends it) |
| `Callback` | `quietEnded` (`unprompted.go:144-158`), `live.cancel`'s `endUnprompted` (`turns.go:2379-2396`), `cancelAgain` (`:2452-2476`) |
| `Stop`, `Archive`, `Unarchive` | `agents/stop`, `agents/archive` (saved first, then `halt`), unarchive (`editAgentRecord` with `mayUnarchive`, `turns.go:260-305`) |
| `Crash` | The daemon stops and starts again: a new `live` (`turnSeq` 0, no timers), the runtime gone, a working record stopped |
| `EndAs` | `d.end` keeps an archived session archived (`endArchivedTurn`, `turns.go:1573`, `:1616`) |

`d.end` does not compare `turnSeq`. The model makes the assumption explicit: a prompt's reply is
ended by the run loop that sent it (`EndReply` runs only at the loop's own place), and the loop
sends one prompt at a time (`TypeOK`: a loop turn is in flight from `reset` to its end, and a
turn of the runtime's own only outside it). With that, no reply can end a newer turn; TLC finds
none. The callbacks that run on other goroutines are where turns can mix, and two of them do
(below).

### Bounds

At most 3 prompts and runtime cycles together (`MaxTurns`), 2 callbacks in flight from stops
(`MaxCallbacks`; quiet timers are bounded by the turns), one queued prompt, one archive by the
person, at most one daemon restart (`MaxCrashes`). The turn ids reach 5.

### Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | One turn at a time: a turn of the run loop and a turn of the runtime's own never overlap. |
| `OldCallbackHarmless` | A callback made for an older turn changes nothing of a newer one. |
| `RuntimeTurnKept` | When the runtime works on a cycle of its own and no run loop holds the runtime, the cycle is a turn (begun at once, by `beginLate`, or taken over by a prompt), unless the session is archived. A turn stopped before its answer is left out (Scope). |
| `ArchivedStays` | No step but Unarchive takes a session out of the archive. |
| `QueuedPromptRuns` | With weak fairness on the run loop, the runtime and the callbacks, a queued prompt is taken, unless the session is archived. |

### Results

TLC ran with one worker on macOS with Java 21 (1 to 2 s each).

| Configuration | Daemon behaviour | Verdict | Generated | Distinct | Depth |
| --- | --- | --- | ---: | ---: | ---: |
| `TurnsFixed` | with the fixes of #9721 and #9722 | `TypeOK`, `OldCallbackHarmless`, `RuntimeTurnKept`, `ArchivedStays`, `QueuedPromptRuns` hold (exit 0) | 22350 | 6577 | 30 |
| `TurnsCurrent` | as the code is | `TypeOK`, `ArchivedStays`, `QueuedPromptRuns` hold (exit 0) | 35940 | 9565 | 29 |
| `StopCancel` | as the code is | `OldCallbackHarmless` violated (exit 12): #9721 | 3793 | 1541 | 13 |
| `LateYields` | as the code is, #9721 fixed | `TypeOK`, `RuntimeTurnKept` hold (exit 0) | 35138 | 9305 | 29 |
| `LateDefer` | before #9722's fix, #9721 fixed | `RuntimeTurnKept` violated (exit 12): #9722 | 11408 | 3883 | 16 |
| `Late9091` | before #9102 | `RuntimeTurnKept` violated (exit 12): #9091 | 1411 | 634 | 11 |
| `Archive8388` | before #8395 | `ArchivedStays` violated (exit 13): #8388 | 49 | 35 | 6 |

### Defects

| Bug | Counterexample | Config |
| --- | --- | --- |
| #9721 (new) A stop's `endUnprompted` can end a newer turn the runtime began | An unprompted turn; Stop writes `session/cancel`; the cycle's result ends that turn; the runtime begins a new cycle (a new turn); the stop's `endUnprompted` ends the new turn | `StopCancel` (`CancelChecksTurn = FALSE`) |
| #9722 (fixed: `beginLate` leaves the note while a run loop runs) An old run loop's deferred `beginLate` can drop a cycle noted late in the next loop's turn | Loop A returns, its `beginLate` not yet run; a kick starts loop B, whose prompt is answered; the runtime's cycle is noted late; A's `beginLate` clears `late` and is refused; B's finds nothing | `LateDefer` (`BeginLateYields = FALSE`) |
| #9091 (fixed by #9102) A cycle that begins as the prompt is answered is dropped | The answer comes, the cycle begins before `answered` is set, or after `inTurn` is cleared while the loop still runs; nothing notes it | `Late9091` (`NoteLateNeedsAnswered = TRUE`) |
| #8388 (fixed by #8395) A turn's move to running undoes an archive | The turn takes its prompt; the archive is saved; the turn goes running | `Archive8388` (`MoveMayUnarchive = TRUE`) |

#9722 is fixed in the code (`BeginLateYields = TRUE`): `beginLate` reads the note and
`l.running` in one hold of `l.mu`, and leaves the note to the run loop that runs. #9721 is
not fixed: `TurnsCurrent` keeps the code as it is, and `TurnsFixed` shows that the fix
named in that bug is enough in the model.

### Scope

The model leaves out: what a turn says (its report), cards and forms (#9309), held prompts
(policy, limits, sign-in), a runtime that dies (`endUnprompted` after `<-s.Done()`, guarded by
`l.session == s`), the cancel of a prompt's turn before it reaches the runtime (`stopEarly`,
`l.stopped`), and an archive's `halt` cancelling a prompt turn's context (the turn's own steps
end it, and `d.end` keeps the archive). A cycle that begins just after a turn was stopped
before its answer (`cut`) is not noted late, because `answered` is false; the cycle's next words
begin a turn. This is by design (the person stopped the work), so `RuntimeTurnKept` leaves it out.
A runtime cycle is one update, the worst case: in the code each later word or tool call calls
`beginWork` again.

## Check the daemon's records

From the repository root, with the repository's Go toolchain, Java 11 or later and `shasum`
(or `sha256sum`):

```sh
specs/8229-session-status/model/validate-trace.sh
```

`TestSessionStatusLifecycleTrace`, `TestSessionStatusAllowanceTrace` and
`TestSessionStatusRestartTrace` drive the real daemon with the fake runtime and log the record
after each step, with the daemon's `Group(a)`. The validator replays the rows against
`SessionTrace.tla`: the model reaches each row's record and group in at most three steps.

Every row also has `turn` (`l.turnSeq`), `owner` and `late`.
`TestSessionStatusLateCycleTrace` (#9091) and `TestSessionStatusArchiveRaceTrace` (#8388) order
their races with test hooks, not sleeps: the `promptAnswered` hold (`turns.go:1233`) waits until
the cycle is noted late, and the `turnGoesRunning` hook archives the session. `TurnTrace.tla`
replays them: between two rows the daemon and the runtime take up to six steps, the person does
only what the row says the test did, and the rows written in the hook are matched at the hook's
place (`taken`).

| Run | Rows | `TraceFixed` (the daemon with #8323 fixed) | `Trace` (before #8323) |
| --- | --- | --- | --- |
| `lifecycle`: start, finish, archive | 3 | Admitted (last row reached) | n/a |
| `allowance`: start, spent allowance, wait, continue | 4 | Admitted (last row reached) | Rejected at row 2 (the old model says `stopped` and the trace says Needs you) |
| `restart`: working, crash, restart | 3 | Admitted | n/a |

| Run | Rows | `TurnTrace` (the code) | Before the fix |
| --- | --- | --- | --- |
| `late`: the prompt's turn waits for its runtime, the cycle noted late, the cycle's own turn, its end | 4 | Admitted | `TurnTraceLate9091`: admitted. The test cannot see whether the cycle's first words came before or after `answered` was set inside the answer gate, so the run fits the old code too. `Late9091` shows the bug. |
| `archive`: finished, the next turn takes its prompt (in the hook), archived in the hook, the turn over | 4 | Admitted | `TurnTraceArchive8388`: rejected at row 4: the old turn goes running and the session leaves the archive |

Decided: the `late` run is not made to fail on the model before #9102, because the order that
matters is inside the SDK's answer gate, which no test hook sees; the `archive` run is the one
that a model before its fix rejects at a named row. Alex can overrule.
