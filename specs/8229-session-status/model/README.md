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

| Run | Rows | `TraceFixed` (the daemon with #8323 fixed) | `Trace` (before #8323) |
| --- | --- | --- | --- |
| `lifecycle`: start, finish, archive | 3 | Admitted (last row reached) | n/a |
| `allowance`: start, spent allowance, wait, continue | 4 | Admitted (last row reached) | Rejected at row 2 (the old model says `stopped` and the trace says Needs you) |
| `restart`: working, crash, restart | 3 | Admitted | n/a |
