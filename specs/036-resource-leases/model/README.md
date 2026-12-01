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
| Faithful | Both invariants hold (exit 0). Not re-run since the #8031 fix; see below. | n/a | n/a | n/a | n/a | n/a |
| Broken | `NoSilentExpiry` violated (exit 12) | 13 | 13 | 5 | 5 | 0.57 s |
| Progress | Exclusive ownership and at most one turn pass. Progress after restart: not re-run since the #8031 fix; see below. | 102 | 72 | 0 | 11 | 0.59 s |

**Faithful expiry trace (fixed, #8031).** The holder releases the resource and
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
| `TakePrompt`, `SendPrompt` | [`takeTurnWords` and `promptRuntime`](../../../Go/internal/agentsd/turns.go#L825) remove the queued prompt in an agent record write, then send it to the runtime. |
| `Crash`, `Reload` | [Daemon startup](../../../Go/internal/agentsd/daemon.go#L324) loads the event log without running its matches again. [`resumeEventWaits`](../../../Go/internal/agentsd/eventwaits.go#L1763) can signal the queue when the ending wait still has its resume prompt. |
| `Reconcile` | [`reconcileLineWaits`](../../../Go/internal/agentsd/leasewaits.go#L94) loads the lease book. If the open wait is for a resource the agent already holds, `wakeSavedGrant` wakes it as a grant would: it uses the grant event already in the log, or raises it, and `wakeWait` ends the wait and queues one resume prompt in one write (#8031). |
| `Expire` | [`lapse` and the timer in `leasesChanged`](../../../Go/internal/agentsd/leases.go#L297) remove the expired holder and save the lease book. Reconciliation arms this timer when it finds the orphaned wait. |

## Scope

The model assumes successful durable writes, a single matching wait, a
schedulable agent and no competing prompts. It collapses event position
reservation and log bookkeeping into the grant append. It excludes enrollment
crashes, grant expiry while the daemon is down, wait deadlines, cancellation,
and the wake path for an agent with no matching wait. Queue consumption and
the runtime send are separate steps so a crash can lose in-memory work between
them.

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
bug. The model, trace and validator now expect the fixed behaviour, and TLC
has not been re-run in this change (the author's machine had no Java). The
Go test result is recorded in the PR; run `validate-trace.sh` to refresh this
table.

On macOS with Java 21.0.13.1, TLC 2.16 (revision `cdddf55`) ran with one
worker. These are elapsed times, including Java startup. The Go command
took 19.29 s including compilation. The test itself took 0.06 s.

| Check | Result | Distinct states | Elapsed |
| --- | --- | ---: | ---: |
| Bounded model | `NoSilentExpiry` failed at `Expire` (exit 12) | 23 | 0.73 s |
| Recorded Go trace | All observations admitted (exit 0) | 6 | 0.68 s |
| Invalid control | First disallowed action is `SendPrompt`, observation 6 (exit 11) | 6 | 0.68 s |
