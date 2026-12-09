# TLA+ models of the Go concurrent code

These models check races in the daemon's Go code that no other model covers (#8912).
For each model, one config keeps the bug that TLC found and one config has the fix.
CI runs them all with `tla/check.sh` (`.github/workflows/tla.yml`).

## Run the checks

```sh
tla/check.sh                                   # every config, as CI does
tla/run.sh KeepAwake.tla KeepAwakeFixed.cfg    # one config
```

`run.sh` uses the official TLA+ tools release
[v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1) (TLC 2.16, `cdddf55`). It
checks the jar's SHA-1 and keeps it in `~/.cache/tla`. With Java on the `PATH`, as in CI,
TLC runs there. With no local Java, it runs in a temporary container
(`docker run --rm eclipse-temurin:21-jre`). Java is never installed. TLC runs with
`-deadlock`, because each model ends when its bounds are spent.

Each `.cfg` has an `expect:` line. `pass` means TLC must find no error. Any other value is
the line that TLC must print, such as `Invariant KeptWhileAsked is violated`. `check.sh`
fails when a `pass` config finds an error, or when a bug config no longer finds its bug.

## The models

### KeepAwake: the codespace keep-awake lease

`Go/internal/agentsd/keepawake.go` (#4637). The control plane asks this machine to keep
a codespace awake every few minutes. The first ask starts an ssh session and a lease timer
(`time.AfterFunc`). Each later ask resets the timer. When the timer fires, its callback ends
the session under the `awake` lock. `letSleep` and `forget` end the session at once.

- **Covers:** one codespace, its sessions, the lease timer (fire, `Reset`, `Stop`), the
  callback that waits for the lock, `keepAwake`, and `letSleep`. `forget` is `letSleep`
  for each codespace.
- **Leaves out:** the ssh session's own retries (they run on its context, which the end
  cancels), the provider's token, and wall-clock time. A timer fires only when a lease has
  passed since the last ask, so a fire stands for "no ask for one lease".
- **Checks:** `KeptWhileAsked` (an ask inside its lease keeps the codespace awake),
  `OneSession`, `HeldEnds` (a held session always has a timer or a callback that ends it),
  and `CallbacksRun`.

**The bug (fixed).** The timer fires and its callback waits for the lock. The control plane
asks again: `keepAwake` resets the timer and returns. Then the callback takes the lock and
ends the session that the ask had just renewed. The codespace can go to sleep while the
control plane thinks it is kept awake. TLC's trace: `KeepAwake`, `Fire`, `KeepAwake`,
`Callback`.

**The fix.** Each ask writes the session's deadline (`until`). The callback
(`leaseEnded`) checks the deadline and removes the session under one lock. Before the
deadline, it sets the timer for the time that is left. Go test:
`TestARenewalBetweenTheFireAndItsCallbackKeepsTheSession`.

### RunningTool: the sidebar's running tool

`Go/internal/agentsd/runningtool.go` (#1902, #2046). `Agent.RunningTool` shows the newest
open tool's title, or thinking. A change goes on the record only after it has held for
`toolSettle`. Each change sets one timer aimed at the new target and stops the timer before
it. When the timer fires, `showTool` puts the title on the record if it is still the target.

- **Covers:** the newest title (`want`), the record (`shown`), the target, the timers
  (set, stopped, fired), the `showTool` calls that wait for the lock, and `forgetTools`.
- **Leaves out:** `markHold`, because it only makes a wait longer, and the list of open
  tools below the newest one, which only changes `want`. Time is not a number:
  `steady[t]` says whether `want` has been timer `t`'s target all the time since `t` was set.
- **Checks:** `OnlySettledShows` (a title goes on the record only after it has held for
  `toolSettle`) and `RecordCatchesUp` (once the tools stop changing, the record shows the
  newest one).

**The bug (fixed).** Timer 1, aimed at `ls`, fires, and its `showTool` waits for the lock.
Then `git` begins: timer 2 is set and aimed at `git`. Stopping timer 1 cannot stop the
`showTool` that already started. That stale `showTool` then finds that `want` equals the new
target and shows `git` at once, before `git` has held for `toolSettle`. TLC's trace:
`Change(ls)`, `Fire(1)`, `Change(git)`, `Show(1)`.

**The fix.** Each timer has a number (`gen`). `showTool` does nothing unless its number is
the newest one, and `forgetTools` keeps the number. Go test: `TestAStaleShowToolShowsNothing`.

### MachinePower: power state and lifecycle events

`Go/internal/agentsd/machineevents.go` and `workspacetools.go` (#8710, #9011, epic #9008).
The provider says the machine's state. A person (the window or the web page), idle stop, the
provider (a spot reclaim) and agents (`start_machine`, `stop_machine`, `delete_machine`) change
it. Two raisers give `machine.started`, `machine.stopped` and `machine.deleted`: the daemon that
made an agent's call, at once, and the lifecycle watcher on the daemon that holds the producer
lease, which compares each machine list with its last look. The bus keeps one copy of an id.

- **Covers:** the provider's states (`starting`, `running`, `stopping`, `stopped`, `failed`,
  `terminated`, gone), the control plane's rules for a start or a stop that runs
  (`providers.begin`: a second start joins, a stop is refused while it starts), the two
  raisers, the event ids (the 5-minute window for a start or a stop, the machine's id for
  deleted), the "lately" check (`machineAlreadyRaised`), and the lease moving between two
  daemons.
- **Leaves out:** `machine.created` (its key is the machine's id, which both raisers have),
  `ready` and `setup_failed` (MachineStartup), and more than one machine. Time is the window
  number.
- **Checks:** `AtMostOne` (each power change gives at most one event, whichever raiser sees it
  first), `NoneLost` (at a quiet point after a look, each change has its event; a machine's
  `deleted` covers the changes not raised before it), `DeletedLast`.
- **Constants:** `Actors` (who starts and stops), `Deletes`, `Reclaims`, `StartsFail` and
  `Polled` (the watcher looks between any two changes) choose what each bug config may do,
  so that each finds its own counterexample.

**The bugs (`Fixed = FALSE`).** These are the code before #9032. #9033 was `terminated` counted as a stop; the code is `TerminatedDeletes`. `MachinePowerBugStopAfterDelete` keeps the old rule, so TLC still finds that trace.

| Config | Check | TLC's trace |
| --- | --- | --- |
| `MachinePowerBugTwice` | `AtMostOne` | An agent on b stops the machine in window 0 (key 0); the watcher on a sees it in window 1 (key 1). The ids differ and "lately" reads only a's own log: two `stopped`. |
| `MachinePowerBugBetweenLooks` | `NoneLost` | A person stops and starts the machine between two looks: the watcher sees `running` twice and raises nothing. |
| `MachinePowerBugLately` | `NoneLost` | An agent on a stops it, a person starts it, a person stops it again within 10 minutes: a's own earlier `stopped` hides the new one. |
| `MachinePowerBugHandover` | `NoneLost` | A person stops it, and the lease moves to b before a looks. b's first look only remembers: no `stopped`. |
| `MachinePowerBugFailedStart` | `NoneLost` | A person starts a stopped machine and the start ends `failed`, which is neither up nor down: no `started`. |
| `MachinePowerBugStopAfterDelete` | `DeletedLast` | Before #9033. An agent deletes it (`deleted` at once); the watcher sees `terminated`, a down state, and raises `stopped` after `deleted`. |
| `MachinePowerTerminatedDeletes` | pass (`DeletedLast`) | #9033, the code. `terminated` begins `deleted`, and nothing follows it. The same bounds as the bug config. |

**The fix (`Fixed = TRUE`).** The control plane counts the machine's power changes
(a power generation): each call and each list reads the provider's state, and a change of class
(up or down) adds one. The key of a start or a stop is its generation, so both raisers give the
same id in any window, and the "lately" check goes. A caller raises only when its call made a
change. The watcher raises one event for each generation since its last look. The producer
lease keeps the last look (#9032). `terminated` begins `deleted`, and nothing follows `deleted` (#9033, `TerminatedDeletes`).

In the code (#9032): `Go/internal/controlplane/providers/power.go` keeps each provider's
power changes in the store (`v1/machine-power/`), so every copy of the control plane and a
restart give the same keys; rows carry them (`AgentMachinesMachine.power`), and a start or stop
answer the key its call made (`ControlMachine.powerChange`). The watcher keeps its last keys
with the lease (`BusLease.keep`, `BusProducerLease.kept`). A `terminated` row raises
`deleted`, and no start or stop (#9033). Go tests: `TestPowerChangesAreCountedOnceAcrossCallsCopiesAndRestarts`,
`TestPowerChangesGiveOneEventEachAcrossLooksAndHolders`,
`TestAStopByAnAgentAndTheWatchersLookGiveOneEvent` and
`TestProducerLeaseKeepsTheHoldersNoteAcrossAMove`. A start or stop call reads a machine's state from
the provider's last list, not at once: a list older than the last change is not used
(`MachinePower.at`).

### MachineStartup: set-up with no progress against power

`Go/internal/hostsetup`, `Go/internal/agentsd/setupforward.go` and
`Go/internal/controlplane/machinesetup.go` (#9011, the epic's
[clarification](https://github.com/agentloops-dev/agent-loops/issues/9008#issuecomment-7541578934)).
The set-up is one step. The installer is working (quick or slow: TLC tries both), hung (alive,
no progress) or gone (the machine stopped, and after a restart it did not resume). Its reports
wait in agentsd's queue and come late (after a patience, a retry or a restart). A report of an
older attempt, or onto a step that has failed, is dropped (`acceptAttempt`).

- **Covers:** progress, a hang, slow progress, late reports, Try Again, stop and start with or
  without a resume, and what the control plane does after a patience with no report (`Mode`).
- **Leaves out:** the other steps and their order (#9009 models them), and the power events
  (MachinePower checks them).
- **Checks:** `Told` (a running machine whose set-up can no longer move does not still say
  "running"), `NoWrongEnd` (the record ends in failed only when the host did not get to ready),
  `NoWrongFailure` (`setup_failed` only when the step failed, or the installer can never report).

| Config | Mode | Result |
| --- | --- | --- |
| `MachineStartupBugSilent` | `none` (today) | `Told` fails: the installer hangs; no step fails, so no event, and the set-up says "running" for ever. |
| `MachineStartupBugSilentRestart` | `none` (today) | `Told` fails: the machine stops during set-up and starts again; the installer does not resume. `stopped` and `started` come, and nothing after. |
| `MachineStartupFailDropsLate` | `fail` | `NoWrongEnd` fails: the deadline fails a slow host's step, and its later `ready` is dropped. |
| `MachineStartupFailLateWrong` | `failLate` | `NoWrongFailure` fails: the deadline raises `setup_failed` for a host that is still working. |
| `MachineStartupFailLateEnds` | `failLate` | passes `Told` and `NoWrongEnd`: the later report still counts (`ready` after `setup_failed`). |
| `MachineStartupStuck` | `stuck` | passes every check: a new state and event, not an end, that a later report or Try Again leaves. |

**What this says about `machine.stuck`.** A stop during set-up is told by `machine.stopped`:
the existing events cover it. A set-up with no progress on a running machine is told by
nothing today (#9034). With the existing states, a deadline that fails the step works only if
a later report of the same attempt still counts (`failLate`), and then a slow host gets a
`setup_failed` that was not true. Only a separate state (`stuck`) has no false failure, at the
cost of a new state in the wire, the shown status (#9012) and every client. The choice is
Alex's and the Product Owner's (#9034); the models are ready for either.

### MachineRows: a client's row from lists and notes out of order

`Web/src/model/hostNotes.ts` and `Packages/AgentsKit/Sources/AgentsKitCore/Sidebar/HostRowNotes.swift`
(#8205, #8250, #9011). Each change of the machine sends a `control/hostChanged` note; notes
come in order. A `machines/list` (or `machines/start`) answer is served with the state at that
time and can come before or after notes sent later.

- **Checks:** `NeverOlder` (an action property: the row's version never goes back) and
  `Settled` (once nothing is on its way, the row shows the machine's state).

| Config | Rule | Result |
| --- | --- | --- |
| `MachineRowsBug8205` | `always` (before #8250) | `NeverOlder` fails: a list asked before a note comes after it and puts the older row back (#8205). |
| `MachineRowsNotes` | `notes` (#8250, before #9035) | `NeverOlder` fails: a list answer with version 2 comes before note 1, and note 1 then puts version 1 back, until note 2 comes (#9035). Only when an answer can overtake a note. |
| `MachineRowsVersion` | `version` (#9035, today) | passes: rows and notes carry their version, and the client keeps the newest. The version is `seq`, the control plane's count of `control/hostChanged` notes, read with the row's state under one lock. A count from another run of the control plane (`seqFrom`) is not compared: that case, a restart or another copy, is not modelled. |

## Configs and results

TLC 2.16 with 1 worker in `eclipse-temurin:21-jre` (colima, Apple silicon), 2026-12-08. The
whole `check.sh` run takes about 5 s, including Java startup.

| Config | Expect | Result | Generated | Distinct | Depth |
| --- | --- | --- | ---: | ---: | ---: |
| `KeepAwakeBugLostRenewal` | `KeptWhileAsked` violated | violated, 5-state trace | 24 | 21 | 5 |
| `KeepAwakeFixed` | pass | no error | 141 | 93 | 11 |
| `RunningToolBugStaleShow` | `OnlySettledShows` violated | violated, 5-state trace | 180 | 118 | 5 |
| `RunningToolFixed` | pass | no error | 5544 | 2226 | 13 |
| `MachinePowerBugTwice` | `AtMostOne` violated | violated, 4-state trace | 61 | 39 | 4 |
| `MachinePowerBugBetweenLooks` | `NoneLost` violated | violated, 7-state trace | 247 | 117 | 7 |
| `MachinePowerBugLately` | `NoneLost` violated | violated, 11-state trace | 2387 | 1055 | 11 |
| `MachinePowerBugHandover` | `NoneLost` violated | violated, 6-state trace | 253 | 122 | 6 |
| `MachinePowerBugFailedStart` | `NoneLost` violated | violated, 8-state trace | 688 | 332 | 8 |
| `MachinePowerBugStopAfterDelete` | `DeletedLast` violated | violated, 3-state trace | 21 | 16 | 3 |
| `MachinePowerTerminatedDeletes` | pass | no error | 438 | 176 | 7 |
| `MachinePowerFixed` | pass | no error | 177166 | 50406 | 13 |
| `MachineStartupBugSilent` | `Told` violated | violated, 4-state trace | 27 | 24 | 4 |
| `MachineStartupBugSilentRestart` | `Told` violated | violated, 5-state trace | 44 | 37 | 5 |
| `MachineStartupFailDropsLate` | `NoWrongEnd` violated | violated, 6-state trace | 133 | 117 | 6 |
| `MachineStartupFailLateWrong` | `NoWrongFailure` violated | violated, 3-state trace | 16 | 15 | 3 |
| `MachineStartupFailLateEnds` | pass | no error | 2107 | 1427 | 14 |
| `MachineStartupStuck` | pass | no error | 3470 | 2453 | 14 |
| `MachineRowsBug8205` | `NeverOlder` violated | violated, 6-state trace | 117 | 81 | 6 |
| `MachineRowsNotes` | `NeverOlder` violated | violated, 7-state trace | 134 | 89 | 7 |
| `MachineRowsVersion` | pass | no error | 689 | 292 | 11 |

Bounds: KeepAwake has 3 asks, 1 `letSleep` and 4 timer fires. RunningTool has the titles
`""`, `ls` and `git`, 4 changes and 1 `forgetTools`. MachinePower has two daemons, 3 changes
(1 or 2 in the bug configs), windows 0 to 2 and at most 1 lease move. MachineStartup has 2
attempts and 2 power changes. MachineRows has 2 changes and 2 asks. The machine models add
about 40 s to `check.sh`, most of it TLC's start in a container for each config.

## Other models

These models are already under `specs/*/model` and are not modelled again here:
`036-resource-leases` (leases and the lease queue), `042-events-and-waiting` (event waits),
`058-control-plane` (session moves and store handovers), `5897-autopilot` (Autopilot) and
`8229-session-status` (a session's status over time). No CI job runs their configs yet:
[#8915](https://github.com/agentloops-dev/agent-loops/issues/8915) adds them.

Other concurrent Go code that was read and not modelled, because no race was found:
the uplink's told queue (`controllink/toldqueue.go`), the MCP events front
(`mcpevents/front.go`), the rolled log (`rolllog`), `folderchanged.go`, `deploysync.go`,
`live.go` and `requestdefer.go`.
