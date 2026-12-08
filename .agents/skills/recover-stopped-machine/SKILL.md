---
name: recover-stopped-machine
description: Recover a machine that its provider stopped (#8712) - a spot reclaim or a crash - by starting it again once with start_machine, waiting until its host is back, and checking that the sessions that ran there carry on. A stop that a person, an agent or an idle stop asked for is left alone. When the machine does not come back, or was stopped again soon after a restart, call need_user_help and end. Use when the Recover a stopped machine workflow runs on machine.stopped with by provider, or when Alex asks to bring back a machine that stopped.
---

# Recover a stopped machine

This is the method of the Recover a stopped machine workflow
(`.agents/workflows/recover-stopped-machine.md`). The workflow starts it on `machine.stopped`
with `by: provider` ([Events](../../../docs/reference/events.md#machine-lifecycle)). A person
or an agent can also follow it by hand.

## Rules for the whole run

- **Only a machine that its provider stopped alone.** `by: provider` means that no agent's
  tool call stopped it. It does not mean that nobody asked: a stop from the window, the web
  page, or after the machine was idle is also `by: provider`. Step 2 tells them apart. Never
  start a machine that a person, an agent or an idle stop stopped.
- **One start per machine in 6 hours.** When an earlier run started this machine in the last
  6 hours and the provider stopped it again, do not start it again: ask for help (step 6). A
  spot machine that the provider takes back again and again must not loop and spend money
  and tokens.
- **Change nothing else on the person's account.** Never `make_machine`, `delete_machine` or
  `stop_machine`. Never change a machine provider, a machine's size, a set-up script or a
  secret. Those are the person's.
- **Do not do the sessions' work.** You check that each session carries on; you do not
  continue its task, start a new session for it, or move it. `move_session` moves only you or
  a session you started, and only from a running machine, so it cannot take work off a
  machine that does not come back.
- **No code, no branch, no issue.** This run brings a machine back, not the product. When it
  looks like a bug in Dragon Rider, say so in the help you ask for.
- **Ask once per machine and stop.** When an earlier run asked for help about the same
  machine and the same stop, do not ask again.

## 1. What stopped

The note at the end of the prompt names the event: `machine`, `host` and `by`. With no event
(**Run now**, or by hand), start from `list_machines`.

Read the earlier runs of this workflow: `list_sessions`, the sessions labelled
`machine-recovery`, and `read_session` on the last two. Keep what they did for each machine
and when: started it, asked for help, or left it.

## 2. Who stopped it

Run `list_machines`. For each machine that is `stopped` (or `stopping`, `off`, `terminated`,
`deallocated`: a provider's word for down):

- Its line says **`stopped by … through Dragon Rider`**: a person (the window or the web
  page), an agent, or Dragon Rider after the machine was idle asked for the stop. Leave it.
- Its line says nothing about who stopped it: its provider stopped it alone (a spot reclaim,
  a crash, the provider's own console). It goes on the list.
- It is running again, or gone from the list: somebody else dealt with it. Leave it.

For each machine on the list, look at the earlier runs (step 1):

- An earlier run **started it in the last 6 hours**: it stopped again. Go to step 6 for it,
  and say that the provider stopped it again after a restart.
- An earlier run **asked for help** about this machine and this stop: drop it from the list.
- Otherwise go on to step 3 for it.

A control plane that restarted after the stop has forgotten who asked for it, so a stop
from the window can then show nothing. That is rare, and the person sees the start in the
report.

With nothing on the list, report (step 7) and end.

## 3. Start it again, once

```text
start_machine(host: <machine>, description: "…")
```

- `… is running already.`: somebody started it. Go on to step 4.
- An error (the provider has no capacity for a spot machine, a quota, a refused call): do not
  try again. Go to step 6 with the provider's answer, word for word.

## 4. Wait until it is back

Its host is back when it connects: `list_machines` says `host <name>, online`. A restart
raises no `machine.ready` (a machine's set-up runs once), so look at `list_machines` every 5
minutes, and wake early when the machine stops again or its set-up fails:

```text
wait_for_event(events: ["machine.stopped", "machine.setup_failed"],
               where: {"machine": "<machine>"}, until_minutes: 5)
```

- No event in 5 minutes: run `list_machines`. Its host `online`: go on to step 5. Still
  starting: wait again, up to 30 minutes from the start. Not online after 30 minutes: step 6,
  with its state.
- `machine.stopped`: it stopped again. Do not start it again: step 6.
- `machine.setup_failed`: the **Fix machine set-up** workflow takes it. Do not retry the
  set-up. Say so in the report (step 7) and go on to the next machine.

## 5. The sessions that ran there

Run `list_sessions`. The sessions on the machine say `On <machine>, in <folder>`. Dragon
Rider picks up, by itself, a session whose turn the stop cut off, once its host is back. For
each session on the machine that was working when it stopped:

- **Working, or resuming:** it carries on. Nothing to do.
- **Waiting** (on a question, a lease, an event, or a person): it carries on when that comes.
  Nothing to do.
- **Stopped, cut off by the stop, and not picked up** after 5 minutes: wake it with
  `message_session`: "Your machine <machine> was stopped by its provider and started again by
  the Recover a stopped machine workflow. Check the state of your work (branch, pull request,
  leases) and carry on from where you were." A session that another session started takes
  messages only from its starter: send that message to the starter instead, naming the
  session.
- **Done, archived, or stopped by a person** before the machine stopped: leave it.

When `list_sessions` says the machine is not reached, run `list_machines` again: the host
went down again. Go to step 6.

## 6. Ask for help, and end

Call `need_user_help` once for each machine that did not come back, unless an earlier run
already asked about this machine and this stop (step 2). Say:

- the machine and its provider,
- that its provider stopped it, and when the event came,
- what you did (started it once, waited how long) and what came of it: the provider's answer
  or the machine's state, word for word,
- the sessions that were on it, with their branches: their work that was not pushed is on
  the machine's disk, and comes back only with the machine,
- what you think the person must do: start it when the provider has capacity again, choose
  a size or a region that is not spot, or make a new machine and start the sessions there.

Then end your turn. You do not start it again.

## 7. Report

End with one line for each machine: `<machine>: started again, <n> sessions carry on`,
`left (stopped by <who> through Dragon Rider)`, `left (Fix machine set-up takes it)`,
`asked for help (<why>)`, or `left (an earlier run asked)`. The next run reads these lines
(step 1).
