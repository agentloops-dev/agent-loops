---
name: fix-machine-setup
description: Fix a machine whose set-up failed or is stuck (#8711, #9026) - read the failed or stuck step and its error, fix a cause an agent can fix (a full disk, a step that broke for a passing reason), run the step again once with retry_machine_setup, wait for machine.ready or machine.setup_failed, and when it fails again or the cause needs a person (a sign-in, the person's set-up script, a join that did not happen), call need_user_help and end. Never a third try. Use when the Fix machine set-up workflow runs on machine.setup_failed or machine.stuck, or when Alex asks to fix a machine's set-up.
---

# Fix machine set-up

This is the method of the Fix machine set-up workflow
(`.agents/workflows/fix-machine-setup.md`). The workflow starts it on `machine.setup_failed`
or `machine.stuck` ([Events](../../../docs/reference/events.md#machine-lifecycle)). A person or an agent can
also follow it by hand.

## Rules for the whole run

- **One retry per failure, never a third try.** You run a failed or stuck step again at most once.
  When that try fails too, you ask for help. One bad image or one wrong script must not loop
  and spend tokens (Decided in #8711).
- **Change nothing on the person's account.** Never `make_machine`, `delete_machine` or
  `stop_machine`. Never sign a runtime in, never write or change a set-up script, a machine
  provider or a secret. Those are the person's.
- **On the machine, only what step 3 names.** Over ssh (the Dragon Rider key, an address from
  `list_machines`) you read, and you free space only with the commands in step 3. You
  install, remove and restart nothing else.
- **No code, no branch, no issue.** This run fixes a machine, not the product. When the
  error looks like a bug in Dragon Rider, say so in the help you ask for.
- **Ask once per machine and step.** When an earlier run asked for help about the same
  machine and step, do not ask again.

## 1. What failed

The note at the end of the prompt names the event: `machine`, `host`, `step`, `error` (the
last 1,000 characters of the step's error) and `started_at`. With no event (**Run now**, or
by hand), start from `list_machines`.

Run `list_machines`. A machine whose set-up has a failed step says
`set-up failed at <step>: <error>`; one that already waits for a retry says
`set-up trying <step> again`; one with a stuck step says
`set-up stuck at <step> (<reason> since <time>): <detail>`. Make a list of every machine with a
failed or stuck step: the
workflow's cooldown holds the failures of other machines, so this run is for all of them.
A machine that is ready, or that already tries again, is not on the list.

Then read the earlier runs of this workflow: `list_sessions`, the sessions labelled
`machine-setup`, and `read_session` on the last two. For each machine on the list:

- An earlier run **asked for help** about this machine and step: drop it from the list.
- An earlier run **tried this step again** on this machine, and the failure is that try's:
  it is the second failure. Go to step 5 for it.
- Otherwise go on to step 2 for it.

## 2. Why it failed

Read the step and its error. The step ids and what fails them:

| Step | What it does | Can you fix it? |
| --- | --- | --- |
| `create` | The provider makes the machine. | No: the machine was never made. Ask for help (step 5). |
| `join` | The machine joins with its code. | No: a code that ran out, or a machine that did not boot, needs the person. Ask for help (step 5). |
| `install` | Dragon Rider is installed. | Disk full: yes (step 3). A download that failed: try again (step 4). |
| `compare` | The person compares the digits. | No: it waits for the person. Ask for help (step 5). |
| `runtimes` | The runtimes are installed. | Disk full: yes (step 3). A network or registry error: try again (step 4). |
| `projects` | The projects are cloned. | Disk full: yes (step 3). A network error: try again (step 4). Access refused: no (step 5). |
| `signIn` | Each runtime is signed in. | No: only the person's client signs a runtime in. Ask for help (step 5). |
| `smoke` | A first short session runs. | A runtime that timed out or was rate limited: try again (step 4). Otherwise no (step 5). |
| `root`, `user` | The person's set-up scripts run. | A passing error (a network fetch, an `apt` lock held by another install): try again (step 4). An error in the script itself: no (step 5). |

**Disk full** is an error that says `no space left on device`, `ENOSPC` or
`disk quota exceeded`. **A passing error** says timed out, connection reset or refused,
temporary failure, `429`, `502`, `503`, `504`, or that a lock is held. When the error is none
of these, or you cannot tell, do not guess: ask for help (step 5).

A **stuck** step (`machine.stuck`, or `set-up stuck at` in `list_machines`) has no error.
Go to step 2a for it.

## 2a. A stuck step: why it does not move

`machine.stuck` says `step`, `state`, `reason`, `since` and `detail` (#9026). A stuck step is
not a failure: a later report can still move it on. Find why it does not move before you do
anything:

- **On the machine** (only with an address in `list_machines`; read only), look at the host's
  log and its set-up state:

  ```sh
  ssh <user>@<address> 'tail -n 200 "${XDG_STATE_HOME:-$HOME/.local/state}/agents/logs/daemon.log"; find "$HOME" -maxdepth 3 -name setup-state.json -exec cat {} +; df -h / "$HOME"'
  ```

  `daemon.log` is the host's log; `setup-state.json`, in the Agents root, holds the set-up's
  checkpoint and the reports it has not sent yet. When the log shows the step still works (a download that
  moves, a clone that goes on), leave it: say so in the report (step 6) and do not retry.
- **By reason:**

  | `reason` | What it means | What you do |
  | --- | --- | --- |
  | `silent` | A running step said nothing for 30 minutes: its installer may hang, or it did not go on after a restart. | Disk full: step 3, then step 4. A hang or a passing error in the log: step 4. Otherwise step 5. |
  | `slower` | A running step is past 3 times its usual time. | When the log shows it still moves, leave it. Disk full: step 3. A hang or a passing error: step 4. Otherwise step 5. |
  | `needs-you` | The step waits for the person, such as `signIn` ("Waiting for you: Claude, Codex, Grok") or `compare`. | You cannot do it for them. Check that the person can see the step's card on the machine's set-up (#9006), then go to step 5 and tell them, in the words of `detail`, what to do. Do not retry. |
  | `waiting` | The steps before it are done, and it did not start: no retry is due or queued. | Step 4 once (`retry_machine_setup` with the step). When it refuses, step 5. |

## 3. Disk full: free space on the machine

Only when the machine has an address in `list_machines`. Connect with the Dragon Rider key
and look:

```sh
ssh <user>@<address> 'df -h / "$HOME"'
```

Free space with these commands only, those that exist there, and nothing else:

```sh
ssh <user>@<address> 'sudo -n apt-get clean 2>/dev/null; rm -rf "$HOME/.cache/go-build" "$HOME/.npm/_cacache" "$HOME/.cache/pip" "$HOME/.cache/uv"; df -h / "$HOME"'
```

When less than 2 GB is free after that, you cannot fix it: ask for help (step 5) and say how
much is free. A bigger disk is the person's choice. With no address, or when ssh is refused,
ask for help.

## 4. Try the step again, once

```text
retry_machine_setup(host: <machine>, step: <step>, description: "…")
```

Then check the result on that machine. Use the machine name from `list_machines`:

```text
wait_for_event(events: ["machine.ready", "machine.setup_failed", "machine.stuck"],
               where: {"machine": "<machine>"}, check_machine_setup: true,
               until_minutes: 60)
```

The call reads current set-up state before it waits. It can report a result that
arrived while the wait needed permission.

- Current state is ready, or `machine.ready` arrives: go on to the next machine,
  or step 6.
- Current state is failed, or `machine.setup_failed` arrives: go to step 5 once.
  Use the reported step and error. Do not retry.
- `machine.stuck` arrives for the same step again: go to step 5 once. Do not retry.
- No event in 60 minutes: call the same wait once more. It checks the state again
  before it waits. If it times out again, check `list_machines` and report the
  current state. Ask for help only if set-up failed.
- `retry_machine_setup` refuses (the machine has not joined, or the control plane is older
  than the tool): go to step 5, and say what it said.

## 5. Ask for help, and end

Call `need_user_help` once for each machine still on the list, unless an earlier run already
asked about this machine and step (step 1). Say:

- the machine and its provider,
- the step and what it does (from step 2),
- the end of its error, word for word,
- what you did (freed space, tried once again) and what came of it,
- what you think the person must do: sign the runtime in on the machine's set-up, approve
  its digits, fix the set-up script, give the machine a bigger disk, or delete it and make it
  again.

Then end your turn. You do not try again.

## 6. Report

End with one line for each machine: `<machine> <step>: ready after one retry`,
`asked for help (<why>)`, or `left (an earlier run asked)`. The next run reads these lines
(step 1).
