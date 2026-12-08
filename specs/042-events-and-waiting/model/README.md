# Event waits and matching (#8040)

This model widens the lease model of #7890 (`specs/036-resource-leases/model/`)
to event waits. Two agents each have one open wait that matches every event.
A third agent has no wait. Up to two events are raised. Each wait can reach its
deadline once and be cancelled once. The daemon can crash once and restart once.
A wait's call can be parked (the agent's turn waits in `wait_for_event`) or
already answered by its hold (the turn has ended).

The model counts wakes. A wake is an answer to a parked call or a resume prompt
queued in the agent's record. The model does not send queued prompts; the lease
model checks that part.

## Properties

| Name | Kind | Meaning |
| --- | --- | --- |
| `AtMostOneWake` | invariant | One wait wakes its agent at most once. |
| `NoStrayWake` | invariant | An agent with no matching wait is never woken. |
| `NoWakeAfterCancel` | invariant | A wait that a cancel said it stopped does not also wake the agent. |
| `EventEndsWait` | temporal | A logged event ends every open wait that it matches, without help from the deadline. |

Three constants select the variant:

- `AtomicEnd`: the fix for [#8156](https://github.com/agentloops-dev/agent-loops/issues/8156). Each write ends the wait only when the record still shows it open. Go has it: `endOpenWait` checks the record in the write, so the configurations as Go is set it to `TRUE`.
- `RematchOnStart`: the fix for [#8157](https://github.com/agentloops-dev/agent-loops/issues/8157). Startup matches each open wait against the logged events. Go has it: `resumeEventWaits` calls `rematchWait`, so the configurations as Go is set it to `TRUE`, and only `Progress` keeps the code before the fix.
- `DropEndCheck`: the deliberately broken variant. A match ignores that the wait has ended.

## Run the checks

Use Java 11 or later and the official [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
(TLC 2.16, revision `cdddf55`), as for the lease model. From the repository
root, run:

```sh
specs/042-events-and-waiting/model/validate-trace.sh
```

The script downloads the pinned jar and checks its SHA-256. Set
`TLA2TOOLS_JAR` to use a local copy. The script runs the Go traces, then every
configuration below, and fails when a verdict is not the expected one.

## Results

On macOS with Java 21.0.13.1 (Temurin), TLC ran with one worker. The elapsed
times include Java startup.

| Configuration | Variant | Verdict | Distinct states | Depth | Elapsed |
| --- | --- | --- | ---: | ---: | ---: |
| `Faithful` | as Go is (`AtomicEnd`, `RematchOnStart`) | all invariants hold (exit 0) | 1,121,280 | 25 | 15 s* |
| `Race` | as Go is (`AtomicEnd`, `RematchOnStart`) | `AtMostOneWake` holds (exit 0) | 1,121,280 | 25 | 15 s* |
| `Progress` | before #8157 (`AtomicEnd`), one event | `EventEndsWait` violated (exit 13) | 21,662 | n/a | 2 s* |
| `Fixed` | `AtomicEnd`, `RematchOnStart` | all invariants hold (exit 0) | 1,121,280 | 25 | 18.6 s |
| `FixedProgress` | `AtomicEnd`, `RematchOnStart`, one event | `EventEndsWait` holds (exit 0) | 21,482 | 18 | 3.9 s |
| `Broken` | fixed, with `DropEndCheck` | `AtMostOneWake` violated (exit 12) | 1,650 | 6 | 0.8 s |

\* Run again after the #8157 fix, in the `eclipse-temurin:21-jre` container
(Java 21, arm64 Linux) with the same jar. The time is TLC's own "Finished in",
without Java startup.

**Doubled wake (#8156, fixed).** Before the fix (`AtomicEnd = FALSE`), TLC
found this at depth 6. The event is logged and `matchWaits` reads the wait as
open. The deadline timer reads it as open too, ends it as timed out and queues
a prompt. `matchWaits` then writes on its older read. It ends the wait as
matched and queues a second prompt. The agent takes two turns. With the fix,
the write of `matchWaits` finds the wait timed out and changes nothing.

**Wake after cancel (#8156, fixed).** Before the fix, TLC found this at depth
5. The deadline timer and `endWait` both read the open wait. The time-out
queues its prompt, then `endWait` clears the wait and reports "Stopped
waiting". The prompt stays in the queue, so the agent runs after the cancel.
With the fix, `endWait` writes only over an open wait, so it says nothing
stopped and the time-out wakes the agent once.

**Lost wake (`Progress`, #8157, fixed).** Before the fix, the event is logged
and the daemon crashes before `matchWaits` runs. Startup does not match the log
again, so the wait stays open until its deadline. The model makes no deadline
fair, so the wait stays open for ever. With the fix, startup wakes the wait on
the first logged event after its `From` (and before its deadline) with a
queued prompt.

**Broken variant.** With both fixes on, a match that writes over an ended wait
queues a second prompt after a time-out. TLC finds it at depth 6.

## Map to the Go code

| Model step | Source and state change |
| --- | --- |
| `Init` | [`waitForEvent`](../../../Go/internal/agentsd/eventwaits.go) parks the call in `openWaits`, then writes `EventWait` to the agent record. After [`eventHoldReached`](../../../Go/internal/agentsd/eventwaits.go) the record still shows the open wait and no call is parked. |
| `Raise` | [`logEvent`](../../../Go/internal/agentsd/events.go), the first half of `raiseEnveloped`, appends to `events.jsonl` under `eventMu`. `raiseEnveloped` then calls `matchWaits` with no lock held. |
| `MatchRead` | [`matchWaits`](../../../Go/internal/agentsd/eventwaits.go) reads `Store.LiveAgents()` and checks `w.Ending == nil`. |
| `MatchWrite` | [`wakeWait`](../../../Go/internal/agentsd/eventwaits.go) calls `endOpenWait`: in one record write, and only when the record still shows the wait open, it takes a parked call under `waitMu` and clears the wait, else writes the matched ending and its resume prompt. A wait that it read as ended gets only new words in its prompt (`countExtraWakeMatch`). |
| `DeadlineRead`, `DeadlineWrite` | [`waitDeadlinesPassed`](../../../Go/internal/agentsd/eventwaits.go) reads `LiveAgents()` and calls `endWaitWithNoMatch`, which, through `endOpenWait`, answers a parked call or writes the timed-out ending and its prompt. The timer is a `jobFunc` on its own goroutine. |
| `CancelRead`, `CancelWrite` | [`endWait`](../../../Go/internal/agentsd/eventwaits.go) (from `cancel_wait` and `events/cancelWait`) checks `Ending == nil`, then `endOpenWait` clears `EventWait` only when it is still open, and a parked call hears why it ended. |
| `Crash` | The host stops. Calls in `openWaits`, matchWaits' work and timers are lost. Records and `events.jsonl` stay. |
| `Reload` | [`loadEvents`](../../../Go/internal/agentsd/events.go) reads the log. [`resumeEventWaits`](../../../Go/internal/agentsd/eventwaits.go) sends queued wakes, calls `rematchWait` for each open wait (the first logged event that `matchWaits` would wake it on, through `wakeWait`, as a queued prompt), and then ends passed deadlines. |

With `AtomicEnd`, each `*Write` checks the record it changes (`StillOpen`). That
is the code as it is since #8156: `wakeWait`, `endWaitWithNoMatch` and `endWait`
end the wait through `endOpenWait`, whose edit runs under `agentMu` and goes on
only when `EventWait` has the same `ID` and no `Ending`. Before #8156 each wrote
what its read saw, with no check in the write (`AtomicEnd = FALSE`).

Broadcasts (`broadcasts.go`, `broadcastend.go`) are outside the model.
`saveBroadcastEnds` checks `EndedAt` inside the locked write, so an `until:`
event and the `for:` time cannot both end one broadcast. A host stop between an
event's append and `fireWorkflows` leaves the broadcast active until its `for:`
time, the same class of gap as #8157. Steer and wake broadcasts send prompts to
agents that have no wait, and the next-turn mode queues nothing; this model's
`Idle` agent checks only that matching never wakes an agent with no wait.

## Scope

The model assumes durable, atomic record writes and a schedulable agent.
It treats a debounce hold, server events, `agent.ended` blocks and the look back
of a new wait (`eventWaitHitNow`) as out of scope. Every event matches every
wait. The model has one wait per agent and does not model a new wait that
replaces an old one. `Fixed` uses two events. The temporal checks use one
event to keep the graph small.

Weak fairness covers `matchWaits`, the second half of a deadline or a cancel,
and startup. Raising an event, a deadline, a cancel and a crash may never
happen.

## Check the Go traces

`validate-trace.sh` runs `TestEventWaitRaceTrace` and
`TestEventWaitRestartTrace` (`Go/internal/agentsd/eventwaittrace_test.go`)
with `-race`. Each test calls the real functions in an order that the daemon's
goroutines can take, without sleeps or signals. A copy of the agent record
stands in for matchWaits' snapshot. `logEvent` is the half of
`raiseEnveloped` that runs before `matchWaits`. `waitDeadlinesPassed` runs at a
clock past the deadline. The fake runtime attaches only after the last row,
so each row sees the record's queue as it is.

| Go observation | Model action |
| --- | --- |
| Race: an open wait, no call | `Init` |
| The event is in the log | `Raise` |
| A copy of the record, as matchWaits reads it | `MatchRead` |
| `waitDeadlinesPassed`: timed out, one prompt | `DeadlineWrite` (with `DeadlineRead` before it) |
| `wakeWait` on the copy: still timed out, one prompt | `MatchWrite` |
| Restart: an open wait, no call | `Init` |
| The event is in the log | `Raise` |
| The host stops | `Crash` |
| A second host starts on the store: the wait is matched, one prompt | `Reload` |

`EventTrace.tla` checks each recorded run against the model. `Trace.cfg` (the
model as Go is) must admit every row. `TraceFixed.cfg` (both fixes) must stop
where Go differs from the fix. Since the #8156 fix it admits every row of the
race; before it, it stopped at `MatchWrite` (row 5). Since the #8157 fix it
admits every row of the restart; before it, it stopped at `Reload` (row 4). Each test then lets the runtime run and counts the turns: one time-out
turn in the race, and one turn for the event after the restart. When a bug is fixed,
its test changes to expect the fixed behaviour.

| Check | Result | Distinct states |
| --- | --- | ---: |
| Race trace, as Go is | All rows admitted (exit 0) | 6 |
| Race trace, fixed | All rows admitted (exit 0) | 6 |
| Restart trace, as Go is | All rows admitted (exit 0) | 4 |
| Restart trace, fixed | All rows admitted (exit 0) | 4 |

The two Go tests passed 20 of 20 runs with `-race -count=20`.
