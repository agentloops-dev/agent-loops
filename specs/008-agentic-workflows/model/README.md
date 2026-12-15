# Held workflow triggers and Run Now

This model covers one workflow's held fires, its approval and Run Now (#9310, epic #9304). A fire that the workflow's hours or cooldown refuse is held. A fire that a run in progress refuses is queued. A change to the file awaits the person's approval. The person can turn the triggers off and on, and can press Run Now. The daemon can restart. The code is in `Go/internal/agentsd`:

- `workflowruns.go`: `fireWorkflows` (`:133`), `refusalLocked` (`:261`) and `refusalOfStateLocked` (`:293`), `fire` (`:429`; the refusal at `:474` and `w := f.wf` at `:497` in one hold of `workflowMu`), `holdRefusedFireLocked` (`:513`), `workflowRunFinished` (`:936`), `releaseQueued` (`:993`; it keeps the holds while the file awaits approval at `:1021-1027`, the fix of #6035), `runWorkflow` (`:1056`, `byHand`), the clock's release (`scheduleDueOfFileLocked` `:1181-1185`, `workflowTickAct` `:1244-1249`) and `restoreRuns` (`:1307`).
- `workflows.go`: `approvalOf` (`:517`), `enableWorkflow` (`:1020`; Turn Off refuses the holds in `enableWorkflowRecordOffLocked` `:1105-1119` and ends the broadcasts at `:1070-1077`) and `approveWorkflow` (`:1394`, which refuses a stale digest).
- `workflowfile.go`: `workflowDigest` (`:181`). `workflowtool.go`: an agent's write (`:562`).
- `broadcasts.go`: `startBroadcast` (`:300`, `StartedWithTriggersOff`). `broadcastend.go`: `endBroadcastsOfStoppedWorkflows` (`:288`).

"Pause" in #9310 is the Turn Off state (the triggers are off). The regression of #7896 is about the built-in Pause workflow: Run Now on it while its triggers are off.

## Run the checks

From the repository root, with the repository's Go toolchain, Java 11 or later, and `shasum` (or `sha256sum`):

```sh
specs/008-agentic-workflows/model/validate-trace.sh
```

The script downloads the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1) and checks its checksum. Set `TLA2TOOLS_JAR` to use a local copy, and `JAVA` to use a `java` that is not on `PATH`. `tla/check.sh` runs this script in CI (`.github/workflows/tla.yml`).

## Bounds

- 1 workflow, 2 file versions (1 edit), 2 events that fire it, 1 Run Now and 1 restart.
- 1 held fire. The queue limit is 1 (`workflowQueueLimit` is 10 in the code). A fire from the queue that a run refuses goes back to its front, so the queue can hold 2.
- `closed` is the hold: the hours are closed, or the cooldown has not passed. The model does not tell them apart. A cooldown with a run in progress (`CoolingDown` with no time) is not modelled.
- The run is an agent run, or a labelled workflow's broadcast. `Init` tries both, with the triggers on and off and the hours open and closed.
- `EditFile` is a change to the file and the daemon's scan of it. `fire` reads the digest of its last scan, so a change that is not scanned yet does not count.
- The person approves the version that the daemon has: `approveWorkflow` refuses a digest that has changed.
- A restart loses the goroutines and the fires that they carry. `workflows.json` keeps the held fire, the queue and the approval. A run whose agent works, and a broadcast, carry on.

## Switches

The code on `main` is `ReleaseDropsBeforeRefusal = FALSE`, `OffCheckEndsByHandRuns = FALSE` and `ReleaseKeepsHeld = FALSE`.

| Switch | `TRUE` | `FALSE` |
| --- | --- | --- |
| `ReleaseDropsBeforeRefusal` | Before #6104: `releaseQueued` lets go of a held fire while the file awaits approval, and `fire` refuses it (#6035) | `releaseQueued` keeps the holds while the file awaits approval |
| `OffCheckEndsByHandRuns` | Before #7896: the off check ends a broadcast that Run Now started with the triggers off (#7884) | The off check leaves a broadcast with `StartedWithTriggersOff` |
| `ReleaseKeepsHeld` | The proposed fix of #9727: the record keeps a released fire until `fire` starts its run | The code: `releaseQueued` removes the fire and saves, then a goroutine calls `fire` |

## Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | Each variable has a value of its type. |
| `RunsApproved` | Every run starts with the approved version, and runs the version that `fire` weighed. This holds because `fire` checks the approval and takes `w := f.wf` in one hold of `workflowMu`. |
| `HeldNotLost` | `releaseQueued` lets go of no held or queued fire while the file awaits approval (#6104). |
| `HeldKept` | No held or queued fire goes with no run, except by Turn Off or by the queue limit. This is wider than `HeldNotLost`: it also covers the steps between `releaseQueued` and `fire`. |
| `RunNowKeepsOff` | The off check does not end a run that Run Now started with the triggers off. `RunNowLeavesOff`: Run Now does not change the triggers. `TurnOffEnds`: Turn Off ends the broadcast. |
| `HeldProceeds` | If the hold clears and stays clear (the daemon runs, the hours are open, the cooldown has passed, and the file's version is approved with no edit after it), every held or queued fire runs, or Turn Off refuses it. It uses weak fairness on `fire`, `releaseQueued`, the end of a run and the daemon's start. |

## Results

TLC 2.16 ran with one worker on macOS with Java 21. Each config takes at most 2 s. A violation stops at its first counterexample, so its count is for the search up to it. `validate-trace.sh` takes about 30 s, including the Go tests.

| Config | Behaviour | Verdict | Distinct states |
| --- | --- | --- | ---: |
| `Fixed` | The proposed fix of #9727 | `TypeOK`, `HeldNotLost`, `HeldKept`, `RunNowKeepsOff`, `RunsApproved`, `RunNowLeavesOff` and `TurnOffEnds` hold (exit 0) | 4744 |
| `Current` | The code on `main` | `TypeOK`, `HeldNotLost`, `RunNowKeepsOff`, `RunsApproved`, `RunNowLeavesOff` and `TurnOffEnds` hold (exit 0) | 6492 |
| `Progress` | The proposed fix of #9727 | `HeldProceeds` holds (exit 0) | 4744 |
| `Lost6035` | Before #6104 | `HeldNotLost` is violated (exit 12): #6035 | 1050 |
| `Pause7896` | Before #7896 | `RunNowKeepsOff` is violated (exit 12): #7884 | 60 |
| `EditRace9727` | The code on `main`, no restart | `HeldKept` is violated (exit 12): #9727 | 798 |
| `RestartRace9727` | The code on `main`, no edit | `HeldKept` is violated (exit 12): #9727 | 465 |
| `CurrentProgress` | The code on `main`, no edit | `HeldProceeds` is violated (exit 13): #9727 | 1624 |

On `main`, `HeldKept` and `HeldProceeds` fail only through #9727. For this reason `Current` does not check them.

### Defect

The model found one defect in the code on `main`. Each config keeps its counterexample. This PR does not fix the Go code.

- **#9727: a released held fire is lost if the file changes or the daemon stops before `fire` weighs it.** `releaseQueued` removes the held fire (or the queue's first fire) and saves the record, then a goroutine calls `fire`. If the file changes and is scanned in that gap, `fire` refuses the fire as awaiting approval, and `holdRefusedFireLocked` drops it. If the daemon stops in that gap, the fire is gone. The trace is `Trigger`, `Fire` (held), `Open`, `Release`, `EditFile`, `Fire` (refused), or `Release`, `Crash`.

### Progress assumptions

`HeldProceeds` assumes the following. The model states them in `FairSpec` and `Settled`:

- The daemon weighs each fire that it carries, releases what is held on its clock, and starts again after a stop (weak fairness on `Fire`, `Release` and `Start`).
- Each run ends (weak fairness on `RunEnds`).
- The hold clears and stays clear: the hours stay open, the cooldown has passed, and there is no edit after the last approval. The model bounds the events, Run Now and the restarts, so they end.

## Go traces

`Go/internal/agentsd/workflowtrace_test.go` drives the real daemon and logs a `TLC row <scenario> [...]` line after each step. Each row has the step (`op`), the file's version as the daemon scanned it, the approved version, triggers on or off, the hours closed, a labelled workflow, the held fire, the queue, a run or broadcast in progress, and whether that broadcast began with the triggers off. The test calls each step itself (a clock tick, a scan, the off check), so no sleep orders them. `validate-trace.sh` writes each scenario's rows to `RecordedWorkflowTrace.tla`, and `WorkflowTrace.tla` replays them. Before each row, the daemon and the world can take up to three steps of their own. The row's own step is the action that its `op` names.

Turn On and Turn Off write the file as the person's own save: the digest is new, and it stays approved. The model keeps the version, so `WorkflowTrace.tla` compares only whether the file awaits approval.

| Test | History | Rows | Rejected by |
| --- | --- | --- | --- |
| `TestWorkflowHeldApprovalTrace` | The steps of `TestAFireOutsideHoursIsHeld`: an event outside the hours is held, Run now runs and ends, the file changes so that the hours open, two ticks and a restart come before its approval, and the held fire runs once it is approved. | `held`, `runnow`, `end`, `edit`, `tick`, `tick`, `restart`, `approve`, `run` | `TraceLost6035` at the first `tick` |
| `TestWorkflowRunNowOffTrace` | The steps of `TestRunNowWithTriggersOff`: Run Now on Pause with the triggers off, the off check, Turn On, then Turn Off. | `runnow`, `offcheck`, `turnon`, `turnoff` | `TracePause7896` at `offcheck` |

`Trace` (the code on `main`) admits every row of each scenario. Each faulty trace config reaches the row before the race and cannot reach the race's row.

## Scope

The model does not cover these:

- More than one workflow, the folder's limit of approved workflows, and the user scope's approval in the user's folder.
- Archive, a denied digest, an unreadable `workflows.json` (nothing is approved), and a file that goes.
- A bot's workflows (`runs-on:`, the control plane, the spend cap) and a team's runs.
- Schedules that came due while the Mac was away (`MissedWhileClosed`), and the chain depth.
- An event fire in flight at a restart. It is lost with its goroutine, but it was never held.
- A file edit that turns the triggers off. Only Turn Off does that in the model.
