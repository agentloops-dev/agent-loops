# Lease handoff across daemon restart

This model starts with one resource, one holder and one live agent in line.
The line entry and its event wait are already on disk. The holder gives up
the resource once. The daemon can crash once, restart once and receive one
duplicate delivery of an appended grant. A turn counts when the daemon sends
the grant's prompt to the runtime.

## Run the checks

Use Java 11 or later and the official [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
(TLC 2.16, revision `cdddf55`). From this directory, run:

```sh
work=$(mktemp -d)
curl -fL https://github.com/tlaplus/tlaplus/releases/download/v1.7.1/tla2tools.jar -o "$work/tla2tools.jar"
printf '9416f74257aa50f250776db34964db7ec99e9883  %s\n' "$work/tla2tools.jar" | shasum -a 1 -c
# Continue only if the checksum check prints OK.
for config in Faithful Broken Progress; do
  time java -XX:+UseParallelGC -cp "$work/tla2tools.jar" tlc2.TLC -workers 1 \
    -metadir "$work/$config" -config "$config.cfg" LeaseHandoff.tla
done
```

## Results

TLC ran with one worker on macOS with Java 21. The elapsed times include
Java startup. The expiry checks stopped at their first violation. The progress
run checked both safety invariants over the full reachable graph before it
reported a temporal violation.

| Configuration | Verdict | Generated | Distinct | States left | Depth | Elapsed |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Faithful | `NoSilentExpiry` holds (exit 0) since the #8161 fix | 87 | 56 | 0 | 11 | 0.5 s |
| Broken | `NoSilentExpiry` violated (exit 12) | 13 | 13 | 5 | 5 | 0.57 s |
| Progress | Exclusive ownership, at most one turn and progress after restart pass (exit 0), since the #8161 fix | 87 | 56 | 0 | 11 | 0.5 s |

**Faithful expiry trace (fixed, #8161, found in #8041).** The waiter's resume
prompt is queued and the queue takes it. The daemon stops before the prompt
reaches the runtime. Before the fix, `takeTurnWords` saved the queue without the
prompt and a later write made the agent Running: a stop between the two left an
empty queue, a matched wait and an agent that recovery did not pick up, and the
lease expired with zero turns. Now the take writes the agent Running in the same
write, so `TakePrompt`'s `taken` survives `Crash`, and `Reload` picks the agent
up: its restart words wake it as the taken prompt would have. The Faithful and
Progress checks pass. The Faithful and Progress times are from TLC in a
container (Java 21, colima), not the machine of the first runs.

**Reconciliation trace (fixed, #8031).** The holder releases the resource and
the lease book records the waiter as the new holder. The daemon crashes before
it appends the grant event. After reload, the waiter holds the lease and has an
open wait. Reconciliation now appends the grant event (or finds the one already
logged), ends the wait as matched and queues its resume prompt once. The waiter
takes one turn before the lease expires. Before the fix, reconciliation cleared
the wait silently and the lease expired with zero turns.

**Broken expiry trace.** The daemon records the handoff and appends the grant
event. The changed `MatchGrant` action marks the wait as matched and drops the
resume prompt. The waiter has no prompt to run. The lease expires with zero
turns without a crash.

**Progress trace.** The grant event reaches the log before the daemon crashes
but has yet to match the wait. Startup reads the log and clears the wait during
reconciliation. Even an injected duplicate delivery after startup finds the
wait cleared. The lease expires and the system can remain in that state.

## Map to the Go code

| Model step | Source and state change |
| --- | --- |
| Initial state | [`leaseResource`](../../../Go/internal/agentsd/leasecalls.go) saves the line in the lease book before [`openLineWait`](../../../Go/internal/agentsd/leasewaits.go) writes the matching wait to the agent record. |
| `Handoff` | [`releaseResource`](../../../Go/internal/agentsd/leasecalls.go) removes the holder. [`handOn` and `grantNext`](../../../Go/internal/agentsd/leases.go#L262) remove the waiter from the line and add the new lease. `leasesChanged` saves both changes to `leases.json` before `settle` publishes the grant. |
| `AppendGrant` | [`settle`](../../../Go/internal/agentsd/leases.go#L389) calls [`raiseLeaseEvent`](../../../Go/internal/agentsd/events.go#L886). `raiseEnveloped` appends the grant to the host log before it calls `matchWaits`. |
| `MatchGrant`, `ReplayGrant` | [`matchWaits` and `wakeWait`](../../../Go/internal/agentsd/eventwaits.go#L1523) end the wait and append its resume prompt in one agent record write. A duplicate can update the pending prompt's text after a match. It cannot enqueue a second one through the same wait. The replay input repeats delivery to `matchWaits`. |
| `Kick` | [`sendEventResume`](../../../Go/internal/agentsd/eventwaits.go#L1622) checks that the agent can run and signals its queue. The signal is in memory. |
| `TakePrompt`, `SendPrompt` | [`takeTurnWords` and `promptRuntime`](../../../Go/internal/agentsd/turns.go) remove the queued prompt and write the agent Running in one agent record write (#8161), then send it to the runtime. |
| `Crash`, `Reload` | [Daemon startup](../../../Go/internal/agentsd/daemon.go#L324) loads the event log without running its matches again. [`resumeEventWaits`](../../../Go/internal/agentsd/eventwaits.go#L1763) can signal the queue when the ending wait still has its resume prompt. [`recoverLeftWorking` and `pickUp`](../../../Go/internal/agentsd/recovery.go) queue the restart words for an agent left Running, which a taken prompt leaves it (#8161). |
| `Reconcile` | [`reconcileLineWaits`](../../../Go/internal/agentsd/leasewaits.go#L94) loads the lease book. If the open wait is for a resource the agent already holds, `wakeSavedGrant` wakes it as a grant would: it uses the grant event already in the log, or raises it, and `wakeWait` ends the wait and queues one resume prompt in one write (#8031). |
| `Expire` | [`lapse` and the timer in `leasesChanged`](../../../Go/internal/agentsd/leases.go#L297) remove the expired holder and save the lease book. `loadLeases` aims this timer whenever it reads the book (#8160). |

## Scope

The model assumes successful durable writes, a single matching wait, a
schedulable agent and no competing prompts. It collapses event position
reservation and log bookkeeping into the grant append. It excludes enrollment
crashes, grant expiry while the daemon is down, wait deadlines, cancellation,
and the wake path for an agent with no matching wait. Queue consumption and
the runtime send are separate steps, so a crash can come between them; the
consumption is saved with the agent's Running state, so recovery picks it up.

Weak fairness requires each continuously enabled handoff, recovery, scheduling
or expiry step to run. A crash and a replay are optional. The expiry step gives
an available wake path time to finish, so a failure shows a lost wake even
without a timer race. Progress after restart requires a turn once the daemon
is back and stays up. These bounds describe one handoff. They do not establish
the same properties for other resources or daemon operations.

## Check the Go restart trace

From the repository root, run this command with the repository's Go toolchain,
Java 11 or later, and `shasum` on the path. The script downloads the pinned
TLC release into a temporary directory. Set `TLA2TOOLS_JAR` to a local copy
to run without downloading it. The script checks the SHA-256 in both cases.

```sh
specs/036-resource-leases/model/validate-trace.sh
```

The race-enabled test runs two daemon instances in succession on one scratch
store. It calls the same save phase as `resources/end` and stops the first
daemon before the publish phase receives the in-memory grant. It starts the
second daemon normally and runs the lease timer's expiry work at the saved
deadline. This simulates the interruption at a fixed point in the handoff.
The test does not kill an operating system process or wait for a timer.

| Go observation | Model action |
| --- | --- |
| The first agent holds the resource. The second agent is in line and has an open wait. | `Init` |
| The saved book shows the second agent as the sole holder. Its line entry is gone. Its wait is still open and its grant has no event position. | `Handoff` |
| The test stops the daemon and discards the unpublished events. The book still shows the grant and the wait remains open. | `Crash` |
| Startup reloads the lease. It raises the grant event, ends the wait as matched and queues one resume prompt. | `Reload`, then `Reconcile`. The test samples the state after both actions. |
| The queue takes the prompt and the fake runtime receives it once. | `SendPrompt` (the model's `Kick` and `TakePrompt` happen between rows) |
| The saved lease expires after that one turn. | `Expire` |

The test logs the resource, agent and wait IDs, grant times, event positions,
queued prompts and all ACP prompt deliveries. The validator maps the two agent
IDs to model roles. It checks ownership, line membership, wait state, grant
event count, prompt queue length and the count of ACP deliveries at each
recorded step. Counting all deliveries also exposes repeated sends in this
single-wait fixture.

The bounded model run checks for silent expiry. The trace run checks whether
the same model admits the observed steps and checks exclusive ownership and
at most one turn along that path. The invalid control appends a second
`SendPrompt` after the observed expiry. TLC must reject
that step after accepting the entire recorded prefix.

The missing wake was in Go's startup reconciliation (#8031): for an agent that
holds the resource and still has its open line wait, `reconcileLineWaits` used
to call `endWait` with quiet cancellation, so no resume prompt was queued. It
now calls `wakeSavedGrant`, and the recorded trace has the rows `Init`,
`Handoff`, `Crash`, `Reconcile`, `SendPrompt`, `Expire`, with one ACP delivery.
The Go test fails if there is not exactly one.

### Recorded results (before the #8031 fix)

These numbers are from the first run, when the model and Go still had the
bug. #8041 re-ran the script; its results are in "The lease queue" below.

On macOS with Java 21.0.13.1, TLC 2.16 (revision `cdddf55`) ran with one
worker. These are elapsed times, including Java startup. The Go command
took 19.29 s including compilation. The test itself took 0.06 s.

| Check | Result | Distinct states | Elapsed |
| --- | --- | ---: | ---: |
| Bounded model | `NoSilentExpiry` failed at `Expire` (exit 12) | 23 | 0.73 s |
| Recorded Go trace | All observations admitted (exit 0) | 6 | 0.68 s |
| Invalid control | First disallowed action is `SendPrompt`, observation 6 (exit 11) | 6 | 0.68 s |

## The lease queue (#8041)

`LeaseQueue.tla` widens the model from one handoff to the lease book. It
leaves out the waits and wakes, which `LeaseHandoff` models, and models the
book, the lease timer and restarts.

### Bounds

- Three agents, `a1`, `a2` and `a3`.
- Two resources: `x` has one place (a simulator, the screen); `y` has two
  places and a gate, which stands for the machine's level or the CI queue
  holding a grant back (`build`, `ci`, `capacity`).
- One crash (`MaxCrashes = 1`; the trace uses 2). Agents ask, extend and
  release at will, and may never release.
- Time is two flags for each holder: `due` (its `ExpiresAt` has passed) and
  `spent` (its `GrantedAt` plus the ceiling has passed). Both can turn true
  while the daemon is down.
- The line is first come, first served. Priority, `by`, kept places (#4041),
  leaving the line, wait deadlines and a wait without its place are left out.

### Properties

| Property | Kind | Says |
| --- | --- | --- |
| `WithinPlaces` | invariant | No resource has more holders than places: `x` is exclusive, `y` never over two. |
| `OneRole` | invariant | No agent both holds a resource and waits for it, a line has no agent twice, and only holders are `due` or `spent`. |
| `InOrder` | invariant | Each grant from a line goes to the waiter that joined it first, across restarts. A ghost copy of each line (`shadow`) keeps the order of joining. |
| `NoStarvation` | liveness | Each agent in a line gets the resource. Time, the timer, startup and an open gate are weakly fair; serving a gated line is strongly fair. |

### Configurations

| Configuration | Changes | Verdict | Generated | Distinct | Depth | Elapsed |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| `QueueFaithful` | Go today: `ArmTimerOnLoad` since the #8160 fix | all hold (exit 0) | 587,677 | 64,538 | 16 | 53 s (TLC time, Linux container) |
| `QueueFixed` | `ArmTimerOnLoad`: reading the book arms the timer | all hold (exit 0) | 587,677 | 64,538 | 16 | 1 min 20 s |
| `QueueBrokenExtend` | fixed, and an extension ignores the line's ceiling | `NoStarvation` violated (exit 13) | 31,699 | 7,850 | n/a | 3.7 s |
| `QueueBrokenOrder` | fixed, and loading the book reverses each line | `InOrder` violated (exit 12) | 10,069 | 3,022 | 7 | 0.77 s |
| `QueueBrokenPlaces` | fixed, and the capacity line is served when full | `WithinPlaces` violated (exit 12) | 2,213 | 847 | 5 | 0.69 s |

TLC 2.16 (`cdddf55`), one worker, Java 21.0.13.1 on macOS. Elapsed times include
Java startup.

**The defect (#8160, fixed).** `a1` holds `x` and `a2` waits in its line. The
daemon stops before anything runs out. At startup `reconcileLineWaits` reads
the book for `a2`'s open wait, but `lapse` ends nothing and grants nothing, so
there is no orphan and `leasesChanged` does not run: no timer was armed.
`a1`'s lease ran out and `Lapse` was never enabled. `a2` waited until some
other lease call armed the timer. Before the fix, `QueueFaithful`
(`ArmTimerOnLoad = FALSE`) found this: `NoStarvation` violated (exit 13),
39,949 generated, 9,793 distinct states, 3.7 s. Now `loadLeases` aims the
timer each time it reads the book, so `QueueFaithful` sets `ArmTimerOnLoad`
and is the same as `QueueFixed`.

**The broken variants.** An extension that ignores the line lets a holder keep
the resource for ever. A load that reorders a line grants out of order. A
capacity line served when full puts three holders on `y`.

### Map to the Go code

| Model step | Source |
| --- | --- |
| `Ask` | [`leaseResource`](../../../Go/internal/agentsd/leasecalls.go): extend (`extendHeldLease`, capped at `GrantedAt` plus the ceiling while a line waits), grant when free with an empty line and no capacity hold, else `joinLine`. `leasesChanged` arms the timer. |
| `Release` | [`releaseResource`](../../../Go/internal/agentsd/leasecalls.go): `handOn` for that resource. |
| `Lapse` | The timer in [`leasesChanged`](../../../Go/internal/agentsd/leases.go) runs `lapse`, which ends what ran out and runs `handOn` on every resource. |
| `Serve` | [`serveCapacityLine`](../../../Go/internal/agentsd/leasecapacity.go): one grant a look while the level is ok. `heldByCapacity` and `ciHeld` are the gate. |
| `LoadByCall` | A first call after a start that reads the book (`resourcesSnapshotNow`); `loadLeases` runs `lapse` and aims the timer. |
| `Start` | [`reconcileLineWaits`](../../../Go/internal/agentsd/leasewaits.go): reads the book only when a line wait is open; `loadLeases` aims the timer, and `leasesChanged` runs for an orphan. |
| `Crash` | The in-memory book and `leaseTick` are lost; `leases.json` stays. |
| `TickDue`, `TickSpent` | The wall clock passing `ExpiresAt` and `GrantedAt` plus the ceiling. |

### Trace check

`TestLeaseQueueTrace` (`Go/internal/agentsd/leasequeuetrace_test.go`) runs the
real daemon on a scratch store: `a1` leases `x`, `a2` and `a3` join its line,
`a1` and `a2` take both places of `y`. The daemon stops, `a1`'s saved deadline
moves into the past (time passing while down), and the next start gives `x`
to `a2` with `a3` next. Releases hand `x` to `a3` and free a place of `y`. Then
`a1` joins `x`'s line and the daemon stops and starts again with nothing run
out: the last row records the timer armed for `a3`'s lease (#8160; before the
fix, `d.leaseTick` was nil there, and the test now fails if it is). Each row
has the saved holders and lines of both resources and whether the timer is
armed. `QueueTrace.tla` replays the rows: 14 distinct states, under 1 s,
exit 0. The invalid control adds the timer handing `x` to `a1` before `a3`'s
lease has run out. TLC rejects it after the recorded prefix, at step 14
(exit 11).

`validate-trace.sh` runs both Go trace tests and all the checks above. With a
local copy of the jar and a Java runtime:

```sh
TLA2TOOLS_JAR=/path/to/tla2tools.jar specs/036-resource-leases/model/validate-trace.sh
```

`Faithful` expects exit 0 since the #8161 fix.
