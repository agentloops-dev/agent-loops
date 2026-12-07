# Session moves and store handovers

Two models from epic #8038, issue #8043. They follow the pattern of the first model, in
`specs/036-resource-leases/model/` (#7890):

- `SessionMove.tla` models `move_session` and Move to Machine… (#3717, #3790, #4641).
  One session moves from the source machine to a target machine through the control
  plane's relay.
- `StoreHandover.tla` models how the control plane moves to another machine
  (`controlmove.go`, `handover.go`, #4255, #7394). The old copy freezes, copies its store
  into a new copy, and the new copy takes over. Then the old copy forwards members to the
  new copy.

Both models check what the issue asks for. A session never runs on two machines, and it
is never lost. One store copy always wins.

## Run the checks

You need Java 11 or later and the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
(TLC 2.16, `cdddf55`). This is the same pin as the earlier models. The spike #8032
decided against tlago. The script runs the two Go trace tests, then runs every check
below. It fails when a check does not give the result in the table.

```sh
specs/058-control-plane/model/validate-trace.sh
```

Set `TLA2TOOLS_JAR` to use a local copy of the jar, and `JAVA` to choose a `java`. The
script checks the jar's SHA-256 in both cases. To run one configuration:

```sh
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers 1 -config MoveFixed.cfg SessionMove.tla
```

## Bounds

**SessionMove.** One session moves once. The source daemon can crash once and start
again. The target can go offline once and come back. The relay can drop a request to
an offline target, and it can lose any answer. The source gives up on a lost answer
after the relay's patience, and a late request can still arrive at the target after
that. Prompts from the person or from `message_session` can come at any time, on
either machine. `Carry` says that the session was working, so the target starts it
again.

**StoreHandover.** There is one move. Each copy can crash once and start again on its
own store. The answer to `handover/take` can be lost after the new copy has taken
over. Members can write to the old copy whenever it serves. With `SameAddress`, the new
copy answers at the old copy's address, so the old copy does not forward.

Each model has a constant `Fixed` that turns on the fix that its bug proposes. The other
constants make the deliberately broken variants. `SessionMove` also has `RefusePrompts`,
the fix of #8166 that the code has now: the source refuses prompts and `message_session`
while its move is under way, and holds what is queued. Every configuration but
`MovePromptsNotRefused` turns it on. In `StoreHandover`, `Fixed` is the fix of #8167, and
the code has it now: every configuration but `StoreUnfixed` and `StoreUnfixedSameAddress`
turns it on.

## Properties

| Model | Name | Meaning |
| --- | --- | --- |
| SessionMove | `NeverLost` | The session is on a machine, or a request carries it to one. |
| SessionMove | `OneHome` | Both machines list the session only while the source knows that it moves. |
| SessionMove | `OneRunner` | The session never runs on two machines at the same time. |
| SessionMove | `OneRunnerWhileMoving` | The session never runs on two machines at the same time while the source's move is under way. |
| StoreHandover | `OneServes` | At most one copy serves. |
| StoreHandover | `NoLostWrite` | The old copy accepts no write after the copy read its store, once the new copy has taken over. |

## Results

TLC ran with one worker on macOS with Java 21. Each check took less than 1 s,
including Java startup. A violation stops at its first counterexample, so its counts
are the counts of the search up to that counterexample.

| Configuration | Model | What changes | Verdict | Generated | Distinct | Depth |
| --- | --- | --- | --- | ---: | ---: | ---: |
| `MoveFixed` | SessionMove | the fix | All three hold (exit 0) | 410 | 185 | 11 |
| `MoveNeverLost` | SessionMove | prompt guard only | `NeverLost` and `OneRunnerWhileMoving` hold (exit 0) | 325 | 148 | 10 |
| `MoveCurrent` | SessionMove | durable move mark and check | `NeverLost` and `OneHome` hold (exit 0) | 410 | 185 | 11 |
| `MoveRunsTwice` | SessionMove | durable move mark and check | `NeverLost` and `OneRunner` hold (exit 0) | 410 | 185 | 11 |
| `MovePromptsNotRefused` | SessionMove | `RefusePrompts` off, the code before #8166 | `OneRunnerWhileMoving` violated (exit 12) | 72 | 49 | 6 |
| `MoveBroken` | SessionMove | `LetGoFirst`: delete before the target has it | `NeverLost` violated (exit 12) | 62 | 48 | 6 |
| `StoreCurrent` | StoreHandover | none, as the code is (#8167 fixed) | Both hold (exit 0) | 311 | 148 | 13 |
| `StoreSameAddress` | StoreHandover | none, same address | Both hold (exit 0) | 276 | 130 | 12 |
| `StoreUnfixed` | StoreHandover | `Fixed` off, the code before #8167 | `OneServes` violated (exit 12) | 85 | 52 | 8 |
| `StoreUnfixedSameAddress` | StoreHandover | `Fixed` off, same address | `OneServes` violated (exit 12) | 85 | 52 | 8 |
| `StoreBroken` | StoreHandover | `NoFreeze`: copy while it takes writes | `NoLostWrite` violated (exit 12) | 73 | 41 | 7 |

### Counterexamples

**`MoveCurrent`, a lost answer (#8165, fixed).** The source sends the branch, lets the
runtime go and sends `agents/moveIn`. The relay's minute ends, and the source says
"did not answer … It stays here." Then the request arrives, and the target restores the
session and starts it again. Both machines list the session, and neither knows about the
other. A source crash between the target's answer and `letGo` gives the same state,
because the move was kept only in memory (`moves.by`). The source now saves a mark
before sending the request and keeps its prompt guard until the target confirms the
result. The target checks for the session and discards the upload if it has not arrived.

**`MovePromptsNotRefused`, a prompt during the move (#8166, fixed).** While
`agents/moveIn` is on its way, the target restores the working session and starts it
again. A prompt to the source (from the person or from `message_session`) starts its
runtime again too, so the session runs on both machines. The code now refuses the prompt
while the move is under way (`movingRefusal`), and the source's turn loop holds what is
queued until the move ends, so `MoveNeverLost` checks that `OneRunnerWhileMoving` holds.

**`MoveRunsTwice`, a prompt after a lost answer (#8165, fixed).** With prompts refused during
the move, the session could still run twice after the move ended: the target restores it and
starts it again, its answer is lost, and the source says "It stays here." A prompt to the
source is not refused then, because the source does not know that the target has it.
Only `Fixed` (the durable move mark and the check) refuses it.

**`MoveBroken`.** The source deletes its record and then sends `agents/moveIn`. The
target goes offline, and the relay drops the request. The session is on no machine.

**`StoreUnfixed` and `StoreUnfixedSameAddress`, a lost take (#8167, fixed).** The old copy
freezes and copies. The new copy takes over, and the answer to `handover/take` is lost.
`moveFailed` with `unfreeze` makes the old copy serve again, while the new copy also
serves. The trace check below reaches the same state in a different way: the old copy
stops after the take and before the forwarding mark is on disk. When the copy starts
again, `resumeForwardingIfMarked` finds no mark, so the copy serves. With the same
address there is never a mark ("This one stays frozen" is only in memory), so any
restart of the old copy after a move makes it serve. Also with the same address, a new
copy that restarts after the copy and before the take serves records that it did not
take (`startReceiving`).

The code now has the fix, so `StoreCurrent` and `StoreSameAddress` hold. Before
`handover/take`, the old copy writes a handing-over mark in its store
([`handing.go`](../../../Go/internal/controlplane/handing.go)). With the mark, a take with
no answer and a restart keep the old copy frozen. It asks the new copy
(`handover/status`) whether it took over. When the new copy still receives, the old copy
tells it to refuse a later take (`handover/refuse`), and only then serves again. The
forwarding mark ends the handing-over mark. With the same address, nothing ends it, so the
old copy stays frozen after a restart. The new copy writes a took mark when it takes over.
When it starts again with copied records and no took mark, it receives again and does not
serve.

**`StoreBroken`.** The old copy copies while it still serves. A member writes to the old
copy after the copy has read the store. The new copy takes over without that write.

## Map to the Go code

| Model step | Source and state change |
| --- | --- |
| `Begin` | [`beginMove`](../../../Go/internal/agentsd/movingthere.go) adds the move to `moves.by` (memory only). [`personMovesToMachine`](../../../Go/internal/agentsd/movesession.go) or `moveThere` stops a working helper. |
| `SendBranch`, `BranchFails` | [`moveSteps`](../../../Go/internal/agentsd/movesession.go) calls `packThere`, then `releaseRuntime`, `dropLeases` and `endWait`. |
| `Ask` | `exportForMove`, then save the move mark and call `askSend` with `MoveIn`. The control plane's [`sendFolder`](../../../Go/internal/controlplane/providers/sessionon.go) passes it on with one minute of patience. |
| `Deliver` | [`moveIn`](../../../Go/internal/agentsd/movesession.go) on the target: `restoreArchive` with the same id (`arrive`). A second request finds the id and refuses ("This machine has that session already"). With `CarryOn`, a prompt is queued. |
| `DropRequest`, `LoseReply`, `Timeout` | `deliverPeer` gives nil: "… did not answer." The source keeps the session paused. |
| `Answer` | On success, `letGo` deletes the record here (`Store.Delete`) and broadcasts `agent/removed`. On refusal, the source checks the target. |
| `Check` | `agents/moveResolve` checks for the record under the same lock as `moveIn` and discards the upload if absent. The source lets go on arrival or clears its mark on cancellation. |
| `CrashSource`, `RestartSource` | Startup restores the move from disk before it resumes queued turns, then checks the target. |
| `PromptHere`, `PromptThere` | A prompt to the session. With `RefusePrompts`, [`movingRefusal`](../../../Go/internal/agentsd/movingthere.go) refuses `agents/prompt`, `sendNow` and `message_session` while `moves.by` has the session, and the turn loop (`live.run`) holds what is queued until `endMove`. |
| `Receive` | [`runMove`](../../../Go/internal/controlplane/controlmove.go): `moveReceive` asks the machine to start an empty copy with `--receive`. |
| `Freeze`, `Copy`, `StepFails` | `setFrozen(true)` and `phaseFrozen` (memory only), then `copyStoreReporting`. `moveFailed(…, true)` unfreezes. |
| `SendTake`, `Take`, `TakeAnswered` | `markHanding`, then `link.Call("handover/take")`. [`handoverTake`](../../../Go/internal/controlplane/handover.go) runs `takeUp` and `setEndpoints` to its own address, writes the took mark, and serves. A refused copy takes nothing. An error goes to `Check`. |
| `Check` | [`settleTake`](../../../Go/internal/controlplane/handing.go): `handover/status`, and `handover/refuse` when the new copy still receives. The old copy stays frozen until the new copy answers. |
| `SetEndpoints`, `MarkForwarding` | `forwardTo`: `changeEndpoints` writes the settings, then the phase, then `markForwarding` writes the mark. With the same address there is no step. |
| `CrashOld`, `RestartOld` | Startup's `takeUpStore`, then [`resumeForwardingIfMarked`](../../../Go/internal/controlplane/handover.go) and `resumeHandingIfMarked`. With a handing-over mark, the copy stays frozen and goes to `Check`. Without either mark, it serves. |
| `CrashNew`, `RestartNew` | [`startReceiving`](../../../Go/internal/controlplane/service.go). With the took mark, the copy serves. With the receiving mark and no took mark, it receives again. A store from before the marks keeps the old rule: a copy of records whose first endpoint is not its own refuses to start, and with the same address it serves. |

## Scope

These models leave out the following:

- **`bring_back` and Bring Back from ‹host›** (`bringback.go`, `folderbringback.go`).
  They move git branches, not a session or a store. Each branch moves forward or nothing
  moves, under one lock per repository. No session or store state can fall between two
  writes there, so these models have no part for them.
- **`machinelock`.** The chain of signed entries is kept as records in the store. A
  handover copies the records byte for byte, so the models treat it as part of the
  store. Its own checks (forks, order and signatures) are not about crashes.
- **`hosted` copies** (`hosted/copies.go`). They run several copies over one bucket, and
  a move refuses to start while there are peers ("stop the other copies first"). A
  bucket move (`handover/mark`) has no copy to make.
- **The branch send itself.** The models do not include the bundle's parts, the
  `receive` step's checks, or the uncommitted changes. Each is one step that succeeds or
  fails before `agents/moveIn`.
- **Time.** Time is not modelled. A timeout is an action that can happen at any time
  after the request.

## Check the Go traces

`validate-trace.sh` runs two deterministic Go tests and replays the rows that they log
through the model. Each row names the model actions that Go took since the last row,
and gives what the test saw then. `MoveTrace.tla` and `StoreTrace.tla` apply the actions
in order and check each row's state.

**`TestSessionMoveLostAnswerTrace`** (`Go/internal/agentsd/sessionmovetrace_test.go`)
uses the `movingPair` rig of the move tests. Its relay makes `agents/moveIn` at the
target and then answers as the control plane does for a quiet machine: "pc did not
answer."

| Go observation | Model actions |
| --- | --- |
| The session is on the source only. | `Init` |
| The source checks the target after the lost reply. The target has the only record when the move ends. | `Begin`, `SendBranch`, `Ask`, `Deliver`, `LoseReply`, `Timeout`, `Check` |

**`TestControlMoveRestartTrace`** (`Go/internal/controlplane/controlmovetrace_test.go`)
uses the move rig. The old copy's store refuses the settings write after the take, so
`forwardTo` stops before `changeEndpoints` is on disk, as a crash at that point would.
Then the test starts the old copy again on its own store, at its own address. Since the
fix (#8167), the old copy finds its handing-over mark, stays frozen and forwards.

| Go observation | Model actions |
| --- | --- |
| The old copy serves. There is no new copy. | `Init` |
| The old copy is frozen. The new copy took over and serves. There is no mark, and no new endpoints in the old store. | `Receive`, `Freeze`, `Copy`, `SendTake`, `Take`, `TakeAnswered` |
| The old copy starts again, forwards to the new copy and writes the mark. The new copy serves. | `CrashOld`, `RestartOld`, `Check`, `SetEndpoints`, `MarkForwarding` |

The script runs these checks on the traces:

| Check | Expected result |
| --- | --- |
| `MoveTrace`, `StoreTrace` | The model admits every row (exit 0). |
| `MoveTraceInvalid`, `StoreTraceInvalid` | A row that cannot happen is appended. TLC must reject it after it accepts the recorded rows (deadlock, exit 11). |

The session trace checks `NeverLost` after a lost reply. The store trace checks
`OneServes` after the old copy restarts.
