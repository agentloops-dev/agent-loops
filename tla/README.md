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

## Configs and results

TLC 2.16 with 1 worker in `eclipse-temurin:21-jre` (colima, Apple silicon), 2026-12-08. The
whole `check.sh` run takes about 5 s, including Java startup.

| Config | Expect | Result | Generated | Distinct | Depth |
| --- | --- | --- | ---: | ---: | ---: |
| `KeepAwakeBugLostRenewal` | `KeptWhileAsked` violated | violated, 5-state trace | 24 | 21 | 5 |
| `KeepAwakeFixed` | pass | no error | 141 | 93 | 11 |
| `RunningToolBugStaleShow` | `OnlySettledShows` violated | violated, 5-state trace | 180 | 118 | 5 |
| `RunningToolFixed` | pass | no error | 5544 | 2226 | 13 |

Bounds: KeepAwake has 3 asks, 1 `letSleep` and 4 timer fires. RunningTool has the titles
`""`, `ls` and `git`, 4 changes and 1 `forgetTools`.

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
