# Autopilot lane starts, pauses and restarts

This model covers the loop in `autopilotrun.go`, `autopilotlanes.go`,
`autopilotpause.go` and `autopilot.go` (#8039, epic #8038). A lead start has the
same shape as a lane start, so one lane start stands for both. It starts with
two ready issues that no epic takes and one daemon. A run chooses the top ready
issue, checks the room, makes the session (`startFor`, a durable agent record)
and then writes the status row (`autopilotNote`, a second write). The daemon
can crash once between any two of those steps and restart. The world can start
other helpers, open and merge PRs and turn main red.

## Run the checks

Use Java 11 or later and the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
(TLC 2.16, `cdddf55`, the same pin as `specs/036-resource-leases/model/`). From this directory:

```sh
work=$(mktemp -d)
curl -fL https://github.com/tlaplus/tlaplus/releases/download/v1.7.1/tla2tools.jar -o "$work/tla2tools.jar"
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$work/tla2tools.jar" | shasum -a 256 -c
# Continue only if the checksum check prints OK.
for config in Fixed Progress Current OwnLanes Race Pause Status Broken; do
  java -XX:+UseParallelGC -cp "$work/tla2tools.jar" tlc2.TLC -workers 1 \
    -metadir "$work/$config" -config "$config.cfg" AutopilotLane.tla
done
```

## Bounds

Two issues (`a`, `b`), at most one crash, one limit of 1 running helper and 1
open PR (3 running in `Broken`), at most one other starter's session, and
`mainRed` that can flip at will. The configurations switch the Go behaviour
(`FALSE`) or a fix (`TRUE`) with the constants `CountsOwnLanes`, `CheckAtomic`,
`LanesHonourPause`, `RepairRow` and `TakenBySession`. `Quiet` turns off the
other starters, PRs and red main, for the progress runs.

## Properties

| Name | Meaning |
| --- | --- |
| `NoDoubleStart` | An issue has at most one live lane. A restart does not start it again. |
| `LimitHolds` | Live helpers never pass the limit. |
| `PauseHolds` | No lane starts while the recorded `main` pause stands, before or after a restart. |
| `ReadyStarts` | A ready issue with room is started, also after a crash and restart. |
| `StatusTells` | A running lane gets its `started` row once the loop runs again. |

## Results

TLC ran with one worker on Linux with Java 21 (`Current` again on macOS for #8113; about 1.5 s each, including
Java startup). A violation stops at its first counterexample, so its counts are
those of the search up to it.

| Configuration | Go behaviour changed from the fix | Verdict | Generated | Distinct | Depth |
| --- | --- | --- | ---: | ---: | ---: |
| `Fixed` | none (all four fixes) | Safety and `PauseHolds` hold (exit 0) | 4409 | 1348 | 21 |
| `Progress` | none, no other starters | `ReadyStarts`, `StatusTells` hold (exit 0) | 54 | 37 | 9 |
| `Current` | none, as the code is since #8113 | Safety and `PauseHolds` hold (exit 0) | 4409 | 1348 | 21 |
| `OwnLanes` | lanes not counted | `LimitHolds` violated (exit 12) | 41 | 30 | 8 |
| `Race` | check, then start | `LimitHolds` violated (exit 12) | 87 | 48 | 5 |
| `Pause` | lanes ignore the pause | `PauseHolds` violated (exit 13) | 123 | 65 | 5 |
| `Status` | no repair of the row | `StatusTells` violated (exit 13) | 60 | 43 | n/a |
| `Broken` | the loop ignores a live session | `NoDoubleStart` violated (exit 12) | 45 | 32 | 8 |

`Broken` is the deliberately broken variant (`TakenBySession = FALSE`). It shows
that the dedup, not luck, keeps a lane from starting twice. With the dedup
(`takenIssues` reads the saved agent record), no config finds a double start or
a lost ready lane across the crash. The crash falls between `startFor` and
`autopilotNote`, and the saved session is what the next run sees.

### Defects found

| Bug | Counterexample | Config |
| --- | --- | --- |
| #8110 Autopilot's own lanes are not counted in the folder's helper limits | Wake, Choose a, StartSession a, Note, Wake, Choose b, StartSession b | `OwnLanes` |
| #8111 Autopilot starts lanes while its main-red pause stands | FlipRed, Wake (writes the pause), Choose a, StartSession a | `Pause` |
| #8112 Autopilot's limit check and its start are not one step | Wake, Choose a, OtherStart, StartSession a | `Race` |
| #8113 A crash between Autopilot's start and its note leaves the status wrong | Wake, Choose a, StartSession a, Crash, Restart, then every run skips a | `Status` |

`Current` is today's Go: since #8110, #8111, #8112 and #8113 it sets `CountsOwnLanes`,
`LanesHonourPause`, `CheckAtomic` and `RepairRow` to `TRUE`, the same fixes as `Fixed`.
`TestAutopilotStartRechecksLimit` replays the `Race` counterexample
against the Go, `TestAutopilotLanesHonourMainPause` the `Pause` one (no lane
starts while the `main` row is paused), and `TestAutopilotRepairsALostStartedRow`
the `Status` one (the next lane run writes the lost `started` row).

## Map to the Go code

| Model step | Source |
| --- | --- |
| `Wake` | [`startAutopilot`](../../../Go/internal/agentsd/autopilotrun.go) and `autopilotMainCheck` (`autopilotMainRed` reads CI, then `autopilotPause` or `autopilotResume` writes the `main` row). |
| `Choose` | [`autopilotLanes`](../../../Go/internal/agentsd/autopilotlanes.go) takes the top row of `forge/next` that is not taken (`takenIssues` reads live sessions' `WorksOn` and labels) and reads `autopilotRoom.wait`, which waits with `main red` while the paused `main` row stands (`mainRed`, #8111). `autopilotStray` gives no lane to a child of an epic whose row is paused. |
| `StartSession` | `autopilotStartLane` calls `startWithinLimits`, which checks the folder's limits and reserves the place under `queueMu` (`CheckAtomic = TRUE`, #8112), then `startFor`, which saves the agent record. `helpersIn` counts the lane (#8110). |
| `Note` | `autopilotNote` rewrites `autopilot-status.json` and raises `autopilot.started`. |
| `Crash`, `Restart` | The loop's memory goes; `autopilot-status.json` and the agent records stay. Each lane run first calls `autopilotRepair`, which writes the `started` row (and `autopilot.started`, once) of each live lane that `isAutopilotLane` says Autopilot started and whose row does not name it (`RepairRow = TRUE`, #8113). A lead's restart is counted before its start, and taken back when the start fails, so a crash between them cannot pass the cap. |
| `OtherStart` | [`startSession`](../../../Go/internal/agentsd/helperstart.go) checks the limit and reserves its place before `startFor`. |
| `FlipRed`, `OpenPR`, `Merge` | The forge and CI. `autopilotOpenPRs` reads the PR count (-1 for an unread count holds nothing back). |

## Scope

The model leaves out: the lead start's budget, restart cap and dismissed state
(the same dedup shape, `leadOf`), the remote machine path (`autopilotMachineFor`),
the helper queue, event raising after each write, the notice that `autopilotPause`
posts in memory (a crash after the row and before the notice loses it, which is
minor), and a second daemon on the same folder. It assumes successful durable
writes and one run at a time (the loop is one goroutine). The two crash points
that matter are the ones checked: after `startFor`, and after the status write.

## Check the Go limit trace

From the repository root, with the repository's Go toolchain, Java 11 or later
and `shasum`:

```sh
specs/5897-autopilot/model/validate-trace.sh
```

`TestAutopilotLaneLimitTrace` runs `autopilotLanes` against a fake forge with six
ready issues and the default limit of five sessions that are not archived. It logs the
number of lanes and `helpersIn` after each run that started a lane. The
validator replays the rows against `LaneTrace.tla`:

| Check | Result | Distinct states |
| --- | --- | ---: |
| `Trace`: the five runs that started a lane | Admitted (exit 0) | |
| `TraceFixed`: the same runs with a sixth lane appended | Rejected (exit 11, `step = 6`) | |

Since #8110 `helpersIn` counts a lane that Autopilot starts (`isAutopilotLane`), so the
sixth run starts no lane and adds no row. The test checks that the limit still applies
after a lane ends its turn.
