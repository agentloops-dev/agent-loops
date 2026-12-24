---
diataxis: reference
devices: [mac, iphone, ipad]
description: Every event the app records, what it carries, and where you can see them, wait for them and trigger on them.
---

# Events

An event is something that happened: an agent finished, a branch moved, the Mac woke up. The app records each one. This page lists them all.

The same names work in three places:

- an agent's `wait_for_event` tool, to be started again when one happens, or when its
  time limit of 1 minute to 24 hours runs out, which every wait has (see
  [Have an agent wait for something](../how-to/wait-for-something.md)),
- a workflow's `on:`, to start an agent when one happens (see
  [Workflow triggers and actions](workflows.md)),
- the **Events** page, where you read what happened.

## Names and filters

A name is a subject, a dot, and what happened: `branch.moved`. A subject followed by `.*`,
such as `agent.*`, matches every event of that subject.

Each event is described the way an MCP server describes its own (`events/list`): a name, a
description, an `inputSchema` and a `payloadSchema`, both JSON Schema. The tables below
give them as two columns:

- **Details** are the `payloadSchema`: what the event carries, shown on the Events page, in
  a woken agent's message and in a workflow agent's prompt. Every detail is text; one with
  fixed values, such as `outcome`, `reason`, `by`, `how` or `level`, lists them as an
  `enum`. An event about an agent also carries `agent_title`, its title, beside `agent`, its
  id, and a woken agent is told both under those names.
- **Filter by** is the `inputSchema`: what a wait's `where` or the keys under a trigger can
  narrow the event by. Only a few events take any:
  - `branch` on `branch.moved`, for example `branch: agents/fix-640` for one branch. It is
    raised only for a branch an agent works on, never the default branch (#702), and a wait
    on the default branch is refused: wait for the `github` server's `pr.merged` instead;
  - `why` on `person.away` and `person.back`: `locked` or `idle`;
  - `request` and `kind` on `request.opened`, `request.answered` and
    `request.dropped`: a request's id, or `decide`, `secret` or `step` (#3863);
  - an MCP server's event's own, which the server checks (see
    [Events from MCP servers](#events-from-mcp-servers)).

Nothing else narrows an event: not `agent`, `labels`, `outcome` or any other detail of an
agent event, nor a drop box arrival's, a lease's, the disk's, a cost's or a server's.

- **A list means any of them.** `branch: [main, develop]` matches either. A list of one is
  the same as the value on its own.
- **Filters are checked against the `inputSchema`** by the same checker as an MCP server's
  event's, so the sentences read alike. Any other key is an error naming what the event
  takes: *branch.moved takes branch; "to" is not one of its arguments.* For an agent event
  it says how to wait for particular agents instead: *agent.finished takes no arguments;
  "outcome" is not one of its arguments. To wait for particular agents, use agent.ended with agent.* A workflow file with one is unreadable, and says so, rather than firing for
  every event of its kind.
- **A wrong value is an error too**: *person.away: why is one of locked, idle, not asleep.*
  `branch` takes any value.
- **A wait already waiting** when this changed keeps matching as it was written.

### What an agent can wait on

An unknown event name is refused, and the refusal names the events that are offered: the
app's, then each of the folder's MCP servers' that it offers by poll. The workflow tool's
description carries the app's part of the same list.

Serving the app's own events over `events/poll` from the app's MCP endpoint, so any MCP
client could subscribe to them, would be possible in this shape; it is not done.

An agent can wait for its own folder's events and for this Mac's. It cannot wait for
another folder's events. To wait for particular sessions, it waits on `agent.ended` with `agent`, which reaches every
session of the project, on every machine. To
resume at a time, it waits on `time.reached` alone, with `until_minutes` (#4843). It is a
marker, not an event: nothing raises it on the bus, so the wait ends at its deadline and
the agent is told the time has come. A list with `time.reached` and other events is
refused, since every wait already ends at its deadline, and a workflow trigger refuses it:
a schedule runs at a time.

## Agents

All are about agents in the same folder. Only `agent.ended` takes a filter: `agent`, the
sessions to wait for (#3799). Each shows:

- `agent`, the agent's id;
- `labels`, the agent's labels;
- `runtime`, its runtime: `claude`, `codex`, `grok` and the others this version knows;
- `started_by`: `person` (you, on the Mac, the phone or the web page), `workflow` (a workflow
  started it or resumes it), or `agent` (another agent started it as its helper).

These describe the agent as it was when the event happened. A label added later doesn't change
an event already on the log.

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `agent.started` | — | agent | An agent started working. |
| `agent.finished` | — | agent, outcome, afterwards | An agent ended a turn having done its work. `afterwards` is `archive_requested` when the turn ends waiting for you to approve archiving it, `archived` when the session is archived as the turn ends, else `stay`. `outcome` is `done`, `nothing_to_do`, `needs_answer` or `waiting` (#1916 removed `partly_done` and `stuck`). |
| `agent.asked_permission` | — | agent, request, tool | An agent is asking for permission. `request` is the card's id and `tool` the tool call's title: the session that started it can answer it with `answer_permission` (#5440). |
| `agent.permission_answered` | — | agent, by, by_title, answer, request, tool | The session that started an agent (`by`, titled `by_title`) answered that agent's permission card with `answer_permission` (#5440). `answer` is `allow` (once) or `deny`. |
| `agent.asked_form` | — | agent | An agent raised a form to fill in. |
| `agent.waiting` | — | agent, waiting_on | An agent ended its turn waiting on something. When `waiting_on` names agents, the agent resumes by itself when they end or its wait's time limit comes. See [Statuses and groups](statuses.md). |
| `agent.stopped` | — | agent, by | An agent was stopped before finishing. `by` is `you`, `admin` (an admin in the Console, #2435), `cost_limit` or `unknown`. |
| `agent.failed` | — | agent, reason | An agent ended in an error. `reason` is `allowance_spent`, `rate_limited`, `process_died`, `sign_in_refused`, `runtime_error`, `sandbox_failed`, `max_tokens`, `max_turn_requests`, `refusal`, `daemon_gone`, `stopped_by_agent` or `unrecognised`. |
| `agent.ended` | agent | agent, how | An agent ended: it finished its turn, was stopped, or failed. `how` is `done`, `nothing_to_do`, `needs_answer`, `stopped` or `failed`; a turn that ends waiting is not raised. A wait on it names the sessions in `agent`, by id or exact title, or sets `any: true`, and waits on it alone; it reaches every session of the project, on every machine, and wakes when all have ended or, with `wake_on: any`, at the first. One that has already ended answers at once. See [Wait for sessions](../how-to/wait-for-something.md#wait-for-sessions). |
| `agent.archive_requested` | — | agent, outcome | An agent's turn ended after `archive_session`, and its session waits for you to approve archiving it. `outcome` is its last report's, when it made one. |
| `agent.messaged` | — | agent, from, from_title | An agent was sent a message by another agent with `message_session`. `agent` is the one it was sent to; `from` is the sender's id and `from_title` its title. |
| `agent.background_ended` | — | agent, commands, count, after_restart | The background commands an agent left running after its turn all ended (#4577): a dev server, a build or a watcher that its runtime runs in a process group of its own, or a terminal it asked for. `commands` names them (at most four), `count` says how many. Only that agent's own wait wakes on it, so an agent that ends its turn on a background build waits with `wait_for_event` on `agent.background_ended` and is started again when it ends. Looked at every 30 s. Not raised for processes that end within a turn, nor on Claude, which starts itself again when its command ends; a wait on it there, or with nothing running in the background, is refused. After an Dragon Rider restart the processes that outlived their runtime are watched again, and the event has `after_restart` `true`; a Claude session with no wait open is then sent a prompt, as its runtime would have started itself. |
| `agent.archived` | — | agent, by, outcome | An agent was archived. `by` is `you`, or `agent` when the agent that started it archived it with `archive_session`. `outcome` is its last report's, when it made one. |
| `agent.deleted` | — | agent, because | An archived agent was deleted with its conversation. `because` is `age` or `person`. |

## Folders

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `folder.idle` | — | agents, finished, waiting, waiting_on_you, stopped, failed, since, ids | Every agent in this folder has stopped working. Raised once, a minute after the last agent stops, when none has started since. `agents` is how many worked since the folder was last quiet, and `ids` their ids, comma-separated. `finished`, `waiting`, `waiting_on_you`, `stopped` and `failed` count how each of those stands now. `since` is when the first of them started. |

An agent asking for permission is not working, so it does not hold `folder.idle` back: it
is counted under `waiting_on_you`. The agent a workflow on `folder.idle` (or `folder.*`)
runs, and any helper it starts, is not counted as work, so the clean-up finishing does not
raise `folder.idle` again. A busy period is kept in memory: a restart of the app starts
counting again from the next agent that works.

## Workflows

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `workflow.ran` | — | workflow, agent | A workflow started an agent. An `agent: labelled` workflow starts none (#6954): its event has `broadcast`, `deliver`, `told`, `told_sessions`, `next_turn`, `not_told` and `ends_at` instead of `agent`. See [Send to labelled sessions](workflows.md#send-to-labelled-sessions). |
| `workflow.completed` | — | workflow, agent, outcome | A workflow's run finished. `outcome` is its agent's report's, when it made one. An `agent: labelled` workflow's broadcast that ends has no `agent` (#6955): `broadcast`, `ended_by` (`event`, `time`, `off`, `archived` or `state`), `read` and `match`. |
| `workflow.refused` | — | workflow, reason | A workflow did not run, and why. `reason` is `run_in_flight`, `queue_full`, `chain_too_deep`, `archived`, `over_limit`, `unreadable`, `trigger_not_supported`, `agent_unavailable`, `no_triggering_agent`, `missed_while_closed`, `folder_gone`, `day_limit_reached`, `setting_refused` or `awaiting_approval`. |

## Branches

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `branch.moved` | branch, any | branch, from, to | A branch an agent works on moved; never the default branch. A wait names the branch or sets `any: true` (#3797). |

## Builds

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `ci.slowed` | repo, workflow, job | repo, workflow, job, branch, first_slow_run, first_slow_run_url, last_fast_run, last_fast_run_url, median_before, median_after, score | A job's run time on the default branch stepped up (#5200). The machine's daemon finds it in its build timings, with the per-job change finder of `Go/internal/citimings`. `first_slow_run` and `last_fast_run` are `ci-run` refs, as `github:run:owner/name#123`; `median_before` and `median_after` are the job's run time in seconds on each side; `repo` is `owner/name`. Raised once for each change, in each folder that pushes to the repository, and only for a change whose first slow run is at most 7 days old. A job that got faster sends nothing, and so does a longer wait for a runner or a turn: that is load, not a commit. Each machine that watches the repository finds the same change with the same envelope id (`<first_slow_run>@ci.slowed/<workflow>/<job>`), so the bus keeps one copy. GitHub only, as the build timings are. |

## Follow-on commits

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `followon.rising` | repo | repo, current, baseline, prs, baseline_prs, window | Follow-on commits per merged PR (the Activity ▸ Follow-on commits report, #10090) in the folder's repository grew (#10094). `current` is the mean over the last 7 days, `baseline` the mean over the 28 days before them, and `prs` and `baseline_prs` count the merged PRs in each; `repo` is `owner/name`. Raised when `current` is more than 25% above `baseline` with at least 20 PRs in each window, once per crossing: it is not raised again until `followon.steady` comes. The daemon looks once a day, a few minutes after it starts and then every 24 hours, from the same lineage ledger as the report. A window with too few PRs changes nothing. |
| `followon.steady` | repo | repo, current, baseline, prs, baseline_prs, window | The figure of a folder that was rising came back to within 10% of its baseline, so a figure that hovers at the 25% line does not flap (as `machine.disk_ok` does). |

The numbers are the folder's, in `.agents/folder.json`: `"followOnTrend": {"risePercent": 25, "steadyPercent": 10, "recentDays": 7, "baselineDays": 28, "minPRs": 20}`. A key that is missing or not a positive number takes its default; a steady line at or over the rise line is set to half of it; windows longer than the 90 days the ledger keeps go back to 7 and 83. The only thing kept is which folders are rising, in `<root>/follow-on/state.json`. `.agents/workflows/follow-on-rising.md` is an example workflow on `followon.rising`, off until you turn it on.

## Autopilot

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `autopilot.started` | ref | ref, session | Autopilot started a lane for an issue in this folder (#5898, #10152). `ref` is the issue, `session` the session it started. |
| `autopilot.paused` | ref | ref, reason | Autopilot stopped starting work in this folder. `ref` is `main`; `reason` says how long main has been red. |
| `autopilot.resumed` | ref | ref, reason | `ref` was paused and is not now. `reason` is what was cleared. |

The setting is `Folder.autopilot`, chosen with `autopilot/set`. The mode is `off` or a minimum
priority (`urgent`, `high`, `medium`, `none`, `low`, `lowest`). Absent is `off`, and legacy
`on` reads as `lowest`. `autopilot/status` returns the normalized mode. The setting also has a
label filter, `labels` (#10152): Autopilot takes an issue that has any one of them, in any case;
an empty or absent list takes every issue. `autopilot/set` with no `labels` keeps the folder's
list; at most 20 labels of at most 100 bytes each.

Each run, Autopilot reads `forge/next` and starts one lane, a Software Engineer session in Approve
for me, for the top ready issue that has no session, at or above the minimum priority and with
one of the labels. It starts no lead: there are no epics, and an issue's parent changes nothing.
`autopilot/status` gives the mode, the labels, when Autopilot last looked (`lastRunAt`) and at
most 100 rows, one for each issue it passed: `kind` (`lane`; `lead` only in an older daemon's
rows), `state` (`started`, `waiting` or `paused`), `reason` and `since`. A row waits for one of
`limit running`, `limit open-prs`, `capacity near`, `capacity full`, `main red`, `on hold`,
`no priority` (an issue with no priority never starts, #10209), `mode <minimum priority>`, `one lane a run` or `start failed: …`. A run drops the waiting rows of
issues it no longer sees. The daemon keeps the rows in `autopilot-status.json`, a bounded small
file (the newest 100 rows of each folder, 90 days). With the mode off there are no rows.
`autopilot/resume { folder, ref }` drops a paused row, raises `autopilot.resumed` with the reason it cleared and wakes the loop (#5905); a `ref` that is not paused is left as it is.
Autopilot pauses itself when main goes bad (#5902). Main red for more than 60 minutes (the newest `ci.yml` runs on the default branch fail) pauses the row `main`: nothing new starts in the folder until main is green. The pause posts one notice, on the folder's newest session, with the reason. It does not restart leads or pause epics over budget any more (#10152).

## Files

`file.added` and `file.removed` are about files in the folder (#3795). A wait or a trigger
on them names the files it watches in `paths`: a list of globs relative to the folder,
such as `reports/*.csv`. `*` stays in one folder; `**` reaches into folders, as in
`docs/**/*.md`. A wait or a trigger without `paths` is refused, and so is a glob that starts
with `/` or goes up with `..`.

Each folder's drop box, the folder `.agents/dropbox/` in it, has no event of its own
(#3796): a file put there is a `file.added`, which a wait or a trigger watches with paths
such as `.agents/dropbox/review/**`. See [Hand files to a workflow](../how-to/hand-files-to-a-workflow.md).

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `file.added` | paths (required) | paths, count | Files the globs match appeared: made, copied, pulled or moved in. |
| `file.removed` | paths (required) | paths, count | Files the globs match went: deleted or moved away. |

- **Only watched paths.** The daemon keeps the globs of the running waits and the turned-on
  workflow triggers of each folder. A change to a file that no glob matches is dropped
  before anything is written to the event log, so a folder with no such wait or trigger
  writes nothing.
- **Added and removed only.** A move is both: the old path is removed and the new one is
  added. A file written over under the same name raises nothing. A file still being
  written is added once, after it stays as it is for 600 ms.
- **One event for many files.** Every file that comes (or goes) in one look is one event.
  `paths` is a JSON list of them, relative to the folder, sorted, at most 100; `count` is
  how many there were. A wait matches when one of the listed paths matches one of its
  globs.
- **Left out.** The files the folder's watch leaves out: `.git`, `.agents/worktrees` and
  build output (`node_modules`, `.build`, `build`, `DerivedData`, `target`, `dist`).
  `.gitignore` is not read: the glob says which files matter.
- **From when it watches.** The files there when a wait starts, or when a workflow is read
  or turned on, are not added.
- **This machine.** A file event stays on the machine whose folder it is.

## This Mac

These belong to the machine the host runs on, not to a folder. Any agent can wait for them.

`mac.sleep`, `mac.wake`, `person.away` and `person.back` are raised only on a Mac: a Linux
server has nothing that hears them. On a server, a `wait_for_event` naming only these is
refused, one naming them with others says so in its answer, and `manage_workflows` says so
when it writes or lists a workflow that triggers on them. The disk and capacity events fire on both, so
they are `machine.`.

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `lease.granted` | — | resource, agent, and from the line waited_seconds, priority | An agent was given a lease. One given it from the line also says how long it waited and its priority then (`high`, `medium`, `low` or `none`), so the wait of a low-priority session can be measured (#5848). A `wait_for_event` on it (or on `lease.*`) must name a session ID in `agent`, or it is refused (#8927); a workflow trigger need not. See [Leases on shared resources](../explanation/leases.md). |
| `lease.released` | — | resource, how | A lease was given back, ended or ran out. `how` is `released`, `ended` or `expired`. |
| `mac.sleep` | — | | The Mac is going to sleep. Mac only. |
| `mac.wake` | — | | The Mac woke up. Mac only. |
| `machine.disk_low` | — | volume, free_bytes, free_percent, level, threshold, worktrees | Free space on a volume holding the Dragon Rider root, a folder or a worktree fell below its threshold. `level` is `low` (below 10% of the disk) or `critical` (below 1%, where commands start failing); Folder Settings ▸ Disk Space moves both. `threshold` is the line it fell below, in bytes. `worktrees` names the largest worktrees on the volume and their sizes, measured within a budget, so `over` means at least. Raised once per crossing; falling further from low to critical is a second crossing. The window shows a strip across the top while it lasts. On a Linux server the volume is called "This server’s disk". |
| `machine.disk_ok` | — | volume, free_bytes, free_percent, threshold | Free space on a volume that was low or critical climbed back to the ok line: the low line plus 10 percentage points of the disk (20% at the default 10% line, 60% at a 50% one; #6953), so a volume that hovers at the low line does not flap. A critical volume goes back to low only at the low line, and that is not an event. `threshold` is the ok line, in bytes. The disk's notice in Needs you goes at the same line. The machine's disk status shows the current reading against the configured low and critical lines. |
| `machine.busy` | — | level, signal, load_per_core, memory_pressure, swap_used_percent | The machine is near or at capacity (#4578). `level` is `near` (load per core above 2.0) or `full` (load per core above 3.0, or memory pressure `critical`); `signal` is what put it there: `load` or `memory_pressure`. Memory pressure `warn` and swap are reported but give no level: on macOS both stay high when the machine is not busy (#4583). Load per core is the 1-minute load average over the cores; memory pressure is the kernel's (macOS `kern.memorystatus_vm_pressure_level`, Linux PSI). Looked at every 15 s. Raised as the level leaves `ok`, not when it goes from near to full. `machine/usage` carries the same signals and the level as `capacity`. |
| `machine.ok` | — | was, load_per_core, memory_pressure, swap_used_percent | The machine that was near or at capacity is `ok` again: every signal was under its line for two looks in a row, and the load under 1.5 per core, well under the 2.0 where `machine.busy` starts (#6953), so it does not flap. `was` is `near` or `full`. |
| `person.away` | why | why | You locked the screen or stepped away for 5 minutes. `why` is `locked` or `idle`. Mac only. |
| `person.back` | why | why | You unlocked the screen or came back. `why` is `locked` or `idle`. Mac only. |
| `cost.limit_reached` | — | limit, agent | A spending limit was reached. When it is an agent's, it also carries `labels`, `runtime` and `started_by`. See [Settings and the Resources page](settings.md). |
| `cost.allowance_low` | runtime, account | runtime, account, left, resets_at, reason | Less than 10% remains (`low`), or the weekly pace shows that it will run out before reset (`on_course`). |
| `cost.allowance_ok` | runtime, account | runtime, account, left, resets_at | A new reading shows at least 20% left. If there is a forecast, it must put exhaustion past the reset by at least 10% of the time left in the window. |
| `cost.allowance_out` | runtime, account | runtime, account, until, retry_after, reason | A runtime's allowance ran out, its credit was used up, or it failed. `until` is the time the provider gave, when it gave one; `retry_after` is when the app next checks it. See [Keep going when a runtime runs out](../how-to/keep-going-when-a-runtime-runs-out.md). |
| `cost.allowance_back` | runtime, account | runtime, account, how | A runtime is back: `check` (the app's check passed), `person` (Mark available), `worked` (a turn on it worked), `time` (a rate limit's wait passed) or `another host` (a server said so). |
| `account.read` | — | service, address, machine, agent | `manage_accounts` read an outside account: a `get`, or a `list` filtered to its service (#4157). A `list` with no service reads no account. Never a value of the account. |
| `account.changed` | — | service, address, machine, agent, change | `manage_accounts` added an account (`change` is `added`), put one in another's place (`edited`), or took one out (`removed`, #5253). |
| `secret.read` | — | name, machine, agent, use, place | agentsd gave a session a secret (#4156). `use` is `fill` (`fill_secret`; `place` is the field's domain), `ci` (`set_ci_secret`; `owner/repo`), `mcp` (an HTTP MCP server's header or url, filled by agentsd on each request; the server's name) or `env` (given at the session's start: its own secrets as variables, `place` is `session`, and each MCP server's `${NAME}`, the server's name) or `command` (`agents-secret NAME`, #4178; `place` is `agents-secret`, or `terminal` with no agent for a call with no session's grant that a person allowed, #4179). Never the value or its hint. Every value is sealed in `~/.agents-secrets/sealed.json`, which only agentsd opens, so each read goes through agentsd and is recorded. |
| `secret.denied` | — | name, machine, agent, use, place | A person denied a use of a secret with Ask before use. |
| `secret.changed` | — | name, machine, change, agent | A secret was set (`change` is `added`), replaced (`replaced`) or removed (`removed`) on this machine: in Settings ▸ You ▸ Secrets, by `ask_secret`, or as a session's own. `agent` is there for a session's own secret. |
| `server.offline` | — | server | A server's connection dropped. Raised once, while the Dragon Rider window is open. |
| `server.online` | — | server | A server that was offline is back. Raised once, while the Dragon Rider window is open. |
| `system.restarted` | — | reason, down_since, down_for, down_for_text | Dragon Rider started again, on a Mac or a server. `reason` is `stopped` (a clean stop was recorded), `crashed` (it was alive and never said it stopped) or `first_start` (nothing was recorded). `down_since` is when it stopped or was last alive; `down_for` is the gap in seconds and `down_for_text` in words ("3 min", or "unknown"). See [Restarts](#restarts). |

For all four allowance events, `account` is the added account's ID or `sign-in` for the
runtime's own sign-in. `left` is a fraction from 0 to 1. `resets_at` is the provider's
reset time, when given. A low credential emits one warning until all its low windows
recover. The daemon keeps this state across restarts.

### Machine lifecycle

These say what happened to one of your machines at a machine provider (#8710): made, ready,
failed or stuck in its set-up, started, stopped, deleted, or asking to join. Any agent on any of your
machines can wait for them, and a workflow can trigger on them. Each one has a `machine`
filter: `where: {"machine": "machine-3"}`. `machine.created`, `machine.started`,
`machine.stopped` and `machine.deleted` also have a `by` filter (#8712): `by: provider`
hears changes observed at the provider. For `machine.stopped`, `by: person` hears
stops requested from the Mac window or web page.

The **Fix machine set-up** workflow (`.agents/workflows/fix-machine-setup.md`, #8711) runs on
`machine.setup_failed` and `machine.stuck` (#9026): it runs the failed or stuck step again
once with `retry_machine_setup`, and asks for help when that fails too or the step waits for
the person. The **Recover a stopped machine** workflow
(`.agents/workflows/recover-stopped-machine.md`, #8712) runs on `machine.stopped` with
`by: provider`: when the provider stopped the machine alone (a spot reclaim, a crash), it
starts it again once, waits until its host is back, and checks that its sessions carry on;
when it does not come back, it asks for help.

| Event | Filter by | Details | What it means |
| --- | --- | --- | --- |
| `machine.created` | machine, by | machine, id, provider, size, addresses, by, agent, change | A provider made a machine: `make_machine`, a pool, the window or the web page. `id` is the provider's id for it. `size` is the size the make asked for, when its options name one (only from `make_machine`). `addresses` are its public addresses, comma-separated, when the provider has them. A make that failed is no machine and raises nothing. |
| `machine.ready` | machine | machine, host, seconds, change | The machine's set-up is done: every step ended and it joined. `seconds` is the time from the start of the set-up to ready. |
| `machine.setup_failed` | machine | machine, host, step, error, started_at, change | A set-up step failed: its make, its join, an install, a compare, a sign-in or a set-up script. `step` is the step's id (`create`, `join`, `install`, `compare`, `runtimes`, `projects`, `signIn`, `smoke`, `root`, `user`). `error` is the last 1,000 characters of the step's error. `started_at` is when that attempt of the step started: a retry that fails again is a new event. |
| `machine.stuck` | machine | machine, host, step, state, reason, since, started_at, detail, change | A set-up step does not move. `reason` says why: `silent`, a running step said nothing for 30 minutes while its machine was online (#9034; its installer may hang, or it did not go on after a restart; create, join and sign-in are never silent, they have their own waits); `slower`, a running step is past 3 times its median time ("Slower than usual", #9026); `needs-you`, a step waited for the person for more than 30 minutes, such as a sign-in (#9026); `waiting`, a step did not start 30 minutes after the steps before it were done, with no retry due or queued (#9026). `state` is the step's state, `detail` its words (for `needs-you`, what it waits for). `since` is the step's last report (`silent`), its start (`slower`, `needs-you`) or the end of the steps before it (`waiting`). It is not an end: a later report moves the set-up on (then `machine.ready` or `machine.setup_failed`), and **Try Again** or `retry_machine_setup` runs the step again. Each stall is one event: a new silence, attempt or state is a new one. |
| `machine.started` | machine, by | machine, host, by, agent, change | The machine was started: `start_machine`, or the provider started it. |
| `machine.stopped` | machine, by | machine, host, by, agent, change | The machine was stopped by `stop_machine`, from the Mac window or web page, or at the provider. |
| `machine.deleted` | machine, by | machine, id, host, by, agent, change | The machine was deleted: `delete_machine`, the provider reported it terminated, or it went from its provider's list (a pool, the window, the provider's console). This is the last event for that machine. Deleting the row of a make that failed raises nothing. |
| `machine.join_requested` | machine | machine, who, kind, change | A machine asks to join your lock, and waits until you approve it on one of your devices. `who` is the name it asks with; `kind` is the kind of client. |

- **`by`** is `agent` when an agent's tool call made the change, with `agent` naming that
  agent ("Claude (fix-login)"), or `provider` when the watcher saw a change that no call on
  that machine made. A stop from the window or web page carries `by: person`,
  including after a control-plane restart. To tell a stop
  that a person or Dragon Rider asked for from one the provider made alone, `list_machines`
  says `stopped by <who> through Dragon Rider` on a machine whose last stop went through the
  control plane (a person's client, an agent, or an idle stop; #8712). The control plane keeps
  that until the machine connects again or a start begins, and forgets it when it restarts.
- **Two sources.** The control plane cannot raise an event (each event is raised by a machine
  and sealed, [Sealed data](#the-bus)), and a machine that does not boot or is deleted cannot
  raise its own. So:
  1. **The caller.** The daemon that runs `make_machine`, `start_machine`, `stop_machine` or
     `delete_machine` raises the event when the control plane says it is done.
  2. **The watcher.** One of your machines holds the producer lease `machines-lifecycle`
     (as for server polls, [The bus](#the-bus)). Every 30 seconds it reads your machines
     (`machines/forAgent`; the control plane keeps what each provider says a new machine could be for 5 minutes, so the watcher does not ask a slow provider every time)
     and compares them with its last look. It raises what changed: a new or a gone machine,
     a state that went from stopped to running or back, a set-up step that failed, a set-up
     that got to ready. A new holder reads the prior machine rows and power keys from the
     lease note. If a machine left its provider's list during handover, the new holder raises
     its deletion (#9088). A note from an older watcher or a note too small for the rows
     carries only power keys. A control plane without
     `events.leases/1` has no watcher, so only the caller's events come.
  3. **The machine that asks to join** raises `machine.join_requested` itself, once per
     request. It is in no lock yet, so the other machines get its envelope only.
- **One id from both.** The id is `agents:machine:#<machine>@<event>/<change>`, where
  `change` (also in the details) is the provider's id for the machine (`created`,
  `deleted`), the start time of the set-up (`ready`), the step and its start time
  (`setup_failed`), the join request (`join_requested`), or, for `started` and `stopped`, the
  5-minute window (UTC) in which the change was asked for or seen: the provider gives no time
  for the change. The bus keeps the first copy of an id, so the caller's and the watcher's
  copies are one event. A start that the caller asks for in one window and the watcher sees in
  the next can be kept twice. On one machine, the watcher does not raise what the caller
  raised there in the last 10 minutes.
- **The subject and topic** are the machine the event is about
  (`agents:machine:#machine-3`, topic `machine-3`), not the machine that raised it: the
  `producer` says that one.

## Requests

What an agent asks a person for (#3863, spec 3862): an `ask_question`, `ask_secret` or
`hand_to_person`. The daemon keeps each one in `<root>/requests/<id>.json`, so a restart
does not lose it, and keeps an ended one for 14 days (at most 1,000 records). A session joins
a request with `wait_for_event` on `request.answered` and `request.dropped`, `where:
{request: <id>}`; every session that waits on it wakes when it ends. A session whose turn has
ended and that waits only on requests (or on a wait for the person) holds no running place.

A GitHub item that asks the person for something is a request too (#3865): an issue labelled
`alex-todo` (a step) or `needs-account` (an account), with its `## What Alex does` checklist,
and an open, non-draft pull request with a review requested from the person (an approval,
#5803), with its `## Screenshots`. The daemon sweeps every 5 minutes. Answered in the app, the
answer goes to GitHub as the person: a ticked line ticks the issue's line; the last one
removes the label, unassigns the person and says so in a comment; an approval is only the
person's review of the pull request's head commit, Approve or Request changes with the note,
and sets no label. The person's own pull request, which GitHub does not let them review, is
refused: "You opened this pull request, so you cannot approve it."
A label changed on GitHub opens or ends an issue's request at the next sweep; a pull
request's ends when GitHub no longer lists the review as requested from the person, with
their review as its answer (`approve`, `changes` or `commented`). A lane waits on its approval
with `where: {pr: <n>}`; the answer in the app is `approve: <note>` or `changes: <note>`.

When the host upgrades, requests that were in Later return to Needs You with their
original IDs and waiters. Older clients receive a method-not-found error if they try
to use Later.

| Event | Filter by | Details | Meaning |
|---|---|---|---|
| `request.opened` | request, kind, pr, issue | request, kind, source, title, agent, pr or issue, url | An agent in this folder asked a person for something. |
| `request.answered` | request, kind, pr, issue | request, kind, source, title, agent, pr or issue, url, answer, answered_by | A request was answered. `answer` is a summary, never a secret's value. |
| `request.dropped` | request, kind, pr, issue | request, kind, source, title, agent, pr or issue, url, why | A request ended with no answer. `why` is `askerEnded`, `folderArchived`, `forgeClosed`, `restarted`, `byPerson` or `expired` (open for 90 days). |

## Restarts

A daemon that stops, crashes or is updated keeps what it can. It writes `alive.json` in the
Agents root once a minute, and its time when it stops cleanly (also when launchd stops it).
The next start works out from it how long nothing was running, and raises
`system.restarted`. A workflow can trigger `on: system.restarted`; a missed schedule is still
not run later.

What is had again after a restart:

- **Waits** are kept. A deadline that passed while it was down ends the wait as timed out; a
  wake queued and not sent is sent once.
- **Events from MCP servers** (`pr.merged`, `checks.failed`, …) continue from the cursor in
  `mcp-events.json`, once each.
- **`branch.moved`** compares the saved tips with the branches now.
- **The disk** and **the person** are looked at again. A crossing or a return that happened
  in the gap is raised then, with the detail `noticed: after_restart`.
- **The workflow queue** is kept.

What is not: events that happen once and that only the daemon sees, such as `agent.*`,
`lease.*`, `workflow.*`, `mac.sleep` and `mac.wake`. Nothing recorded them. `server.*` is told
by the Dragon Rider window, and a change while the daemon was down is not told again.

An agent whose wait was open over a restart is not woken only to be told. At its next wake,
by its event or its time limit, the wake says when Dragon Rider restarted, for how long it was down,
and which of the events it waits on may be missing, so it can check the state itself (the
branch or the pull request). A wait only on events that are had again says
that they were caught up. To be woken by the restart itself, wait on `system.restarted`.

## The envelope

Every event, the app's own and every MCP server's, has the same envelope: the
[CloudEvents 1.0](https://cloudevents.io) JSON format, with two extensions, `provider` and
`topic` (#4728, spec `specs/4724-event-bus/spec.md`). `events/list` returns it, and
`events.jsonl` keeps it.

```json
{
  "specversion": "1.0",
  "id":       "github:pr:alexec/agents#4702@pr.commented/2457",
  "type":     "pr.commented",
  "provider": "github",
  "topic":    "alexec/agents",
  "subject":  "github:pr:alexec/agents#4702",
  "source":   "github:alexec/agents",
  "time":     "2026-11-11T17:02:11Z",
  "producer": "agents:machine:#mac-mini",
  "data":     { "number": 4702 }
}
```

| Field | What it is |
| --- | --- |
| `id` | The event's ref: the subject's ref, `@`, the type, and, when the same type can happen again to that thing, `/` and the provider's key for this one. It comes from the provider's data only, never from the machine or the clock, so two machines that hear the same happening make the same id. |
| `type` | The event's name, `noun.verbed`. |
| `provider` | Who it is about: `github`, `jira`, `slack` and so on; `agents` for the app's own. |
| `topic` | The provider's space, in lower case: a repo's full name, a Jira project, a Slack channel. |
| `subject` | The ref of the thing it happened to (`provider:type:topic#id`). |
| `source` | `provider:topic`. |
| `time` | When it happened, in RFC 3339: the provider's own time when it says one. |
| `producer` | The machine that raised it, as `agents:machine:#<machine>`. Not part of the id. |
| `data` | What it carries: an MCP server's event data, or the app's own event's details. |

- **The app's own events** have the provider `agents`. Their topic is the folder's project
  for `agent.*`, `workflow.*`, `request.*`, `branch.*`, `folder.*`, `file.*` and
  `cost.limit_reached`, and the machine for `machine.*`, `mac.*`, `person.*`, `lease.*`,
  `server.*`, `system.*` and `cost.allowance_*`. Their subject is the session
  (`agents:session:<project>#<agent>`), the workflow, the request, the branch, the folder,
  the lease (`agents:lease:<machine>#<resource>`), the server or the machine
  (`agents:machine:#<machine>`). Only the machine that raises one has it, so its key is the
  event's position on that machine. The [machine lifecycle](#machine-lifecycle) events are about
  another machine: their subject and topic are that machine, and their key comes from the
  change, so the same on every machine (#8710).
- **An MCP server's event** takes its subject and key from the server, which says them in
  `events/poll` beside each event's `eventId`, as `subject` (a ref in the full form) and
  `key`. A server that says none, or a subject that is not a ref, gets the provider
  `server:<name>`, no topic and no subject, and its `eventId` as the key:
  `server:ci@build.done/evt-9`. The subjects and keys of this folder's servers are in
  [Subjects and keys](#subjects-and-keys).
- **The details stay for one release.** `name`, `details`, `position`, `scope` and the rest
  are still there, so a reader of the old shape works. An event recorded before the
  envelope gets one when the log is read, with no subject for a server's event.
- **A repo that moved has one name (#4957).** When a repo's owner moves (such as
  `alexec/agents` to `agentloops-dev/agents`), a wait, a trigger or a lineage node that
  names the old owner matches an event that names the new one, and the other way. A
  minute or two after it starts and then once a day, the daemon asks GitHub
  `GET /repos/<repo>` for each GitHub repo its folders and its lineage name. When the
  `full_name` in the answer is another name, it keeps the alias in `repo-aliases.json` in
  its root for 90 days, then asks again when a folder or the lineage still names the old
  repo. The subject, the topic, a `repo` or `project` in `where`, and lineage's nodes
  are then read by the new name. No file is written again for the move.

## The bus

Every machine puts the events it records on its person's bus, on the control plane (#4729,
spec `specs/4724-event-bus/spec.md`, "The bus"). The Mac download runs the same code on the
Mac's own control plane.

- **Publish.** About a second after an event is new, the machine sends its envelope
  (`bus/publish`, at most 100 at a time): the id, type, provider, topic, subject, source,
  time and producer. Never the details, and never `data` in clear: the control plane reads
  only refs, names and times.
- **Sealed data (#4825).** The machine seals `data` (at most 256 KB) with HPKE to each other
  machine of its person's lock, to the sealing key the lock names, with its own signature
  inside (`sealed` on `BusEvent`). The control plane keeps the copies in the bus log, gives
  each machine its own copy only, and opens none; it cannot make one up, as a machine takes
  data only signed by a machine of its lock. A machine opens its copy and records it as the
  event's `data`. A machine that joined after the event, a machine with no lock, and data
  over 256 KB get the envelope only.
- **Dedupe.** The control plane keeps the first copy of each `id` and drops a later one,
  from any machine, with a create-if-absent write in its store, so several copies of the
  control plane agree. It counts what it drops (`agents_control_bus_events_total`, by
  `result`: `kept`, `dropped`, `delivered`).
- **The bus log** is the last 100,000 envelopes (with their sealed data) of each person's bus,
  at most 1 GiB and 90 days of them, for dedupe and the Events page; the hourly sweep deletes
  the older ones, and removing the person deletes them all (#6671). A person's client
  reads it with `bus/log` (#4732), which `events/log` replaces for the Events page (#10379):
  envelopes only, without the sealed data, newest first, at
  most 500 at a time (100 by default), narrowed by `provider`, `type` (a name or `noun.*`)
  and `topic`; `next` is where the next page back starts (`before`). It reads at most 2,000
  envelopes per call, so a narrow filter can answer with few events and a `next`.
- **`events/log` (#10379)** is what the Events page reads. It merges two logs, newest first by
  time, in one page: the project event log (`v1/project-events/`; the projects the person owns,
  or every project for an admin; the connector events, with the connection's provider and the
  project as the topic) and the old bus log's envelopes that the 90-day sweep has not aged
  out. Each entry from the old bus log is marked `older`, and the web page says "old log" on
  its row. Nothing is dropped: an envelope in `v1/bus/` shows until the sweep deletes it. It
  has the same narrowing, page size and `next` as `bus/log`, and gives no data.
- **Deliver.** A machine says its subscriptions (`bus/subscribe`: `provider`, `type`, a name
  or `noun.*`, `topics` and `subject`) to the copy that holds it, again after each connect
  and a short time after each change. `wait_for_event` and a workflow's `on:` make them
  ([Subscribe by provider, topic and subject](#subscribe-by-provider-topic-and-subject)).
  A new event goes at once (`bus/deliver`) to each other machine of the person with a
  subscription that matches it. That machine records it in its own log once (an id it
  already has is dropped) and never publishes it again.
- **Producer leases (#4731).** Only one of a person's machines polls each server's poll: a
  folder's project, the server's name, the event and its filters, hashed (`poll` on the
  envelope), so the same on every machine. Before each poll the machine asks for the poll's
  lease, or renews it (`bus/lease`); the lease lasts 5 minutes from the last renewal. The
  holder polls; another machine stands by: it does not poll, and the control plane delivers
  it each event of that poll, which it records as its own subscription's, so its waits wake.
  The holder lets its leases go when its Mac goes to sleep, a subscription ends or stops, or
  agentsd stops, so another machine takes over at its next poll (10 seconds to 5 minutes);
  one that goes offline loses them after 5 minutes. A machine that takes over polls from
  now: what happened in between is missed. A folder with no project, or a control plane
  without `events.leases/1`, has no lease. Until the bus carries `data` (#4825), only a
  subscription that waits alone hold stands by: one that a workflow or Archive when merged
  holds needs the event's data, so it always polls, and takes the lease when it is free.
- **Wanted polls (#8311).** A machine whose server cannot poll there, as it wants a sign-in
  (a cloud machine with no GitHub sign-in), does not stop a wait at once. When only waits
  hold the subscription, it lets its lease go and asks the control plane for another machine
  to make the poll (`bus/want`), every 30 seconds. It stands by on the poll and never takes
  its lease. The control plane tells the person's other machines what is wanted
  (`bus/wanted`); a machine with a folder of the same project and a server of the same name
  polls it, and its events wake the wait as for any stand-by. When no machine holds the poll
  for 5 asks in a row (about 2.5 minutes), the wait ends: "no other machine of yours polls
  it". Every 10 asks the machine tries a poll of its own again. A control plane without
  `events.relay/1` has no wants. Spec: `specs/8311-forge-events-on-every-machine/spec.md`.
- **Best effort.** Usually once, sometimes never, rarely twice. There is no resend and no
  backfill: an event sent while the control link is down is not sent later, and a machine
  that is not connected misses what is delivered meanwhile. A consumer treats an event as
  a hint and reads the subject's state now.

## Subscribe by provider, topic and subject

`wait_for_event` and a workflow's `on:` take four keys beside the type (#4730):

| Key | Value | What it does |
| --- | --- | --- |
| `provider` | One provider: `github`, `gitlab`, `jira`, `linear`, `slack`, `agents` and so on | Only events of that provider. |
| `topic` | One topic, or a list (any of them) | Only events about that topic: a repo's full name, a Jira project, a Slack channel ([Topics](#the-envelope)). Lower case. |
| `subject` | A ref, in the full form, such as `github:pr:alexec/agents#4702` | Only events about that one thing. The plain way to say "this pull request" on any machine. |
| `debounce` | A time from `1s` to `1h`, such as `30s` or `2m`, or a number of seconds | A burst of matching events on one subject and type is held that long from the first, and delivered once: the last one, with how many came. |

- **The bus.** A wait or a trigger with `provider`, `topic` or `subject` matches on the
  event's envelope, and also hears the events of the person's other machines: the machine
  sends it as a subscription on [the bus](#the-bus). An event made on machine B wakes a
  session on machine A.
- **A bare type means what it means now.** With none of the three, `pr.merged` hears this
  folder's servers and the app, on this machine only. `server:` still names one MCP server
  by its `mcp.json` name.
- **`where` and the bus.** An event from another machine has its envelope only, so a wait
  or a trigger that has `where` (a server's or the app's own keys, such as `pr: 4702`) is
  not woken by one: name the thing in `subject` instead. On its own machine `where` works
  as before.
- **A forge's server here** is asked for what `subject` and `topic` name when `where` does
  not: `subject: github:pr:alexec/agents#4702` subscribes this folder's GitHub server with
  `repo: alexec/agents` and `pr: 4702`. A server here that cannot give the event is said
  in the wait's answer, not refused: the wait then hears other machines only.
- **Debounce is best effort.** It is done on the machine that has the wait or the workflow,
  so it covers that machine's own events too. A restart drops what it holds.
- **`type`** is the word in the tools and the workflow files. `name` is read the same way
  for one release.
- **Every event says its ref.** A woken agent's message and a workflow agent's prompt say
  the event's ref (`id`) and its subject, and that it is a hint: read the subject's state
  now before acting on it, and make doing it twice harmless. A wait that times out says to
  check the state now rather than take no event as nothing happened.

```yaml
on:
  - type: pr.merged
    provider: github
    topic: alexec/agents
  - type: issue.created
    provider: jira
    topic: abc
    debounce: 30s
```

## No custom events

Agents do not raise events of their own. The `publish_event` tool and the `custom.` events it
raised were removed (#639). A wait on a `custom.` name is refused, saying why, and a workflow
whose `on:` names one does not run: its page says what is wrong. To wait for another agent,
wait on `agent.ended` with `agent`. A `custom.` event already on the log still shows, with the
agent that published it.

## Events from MCP servers

An MCP server can offer events of its own, such as `checks.failed` or `pr.merged`. The app
asks for them the way the MCP events draft (`experimental-ext-triggers-events`) describes,
in poll mode, and only for servers whose `initialize` declares the `events` capability. See
[Start a workflow from an MCP event](../how-to/start-a-workflow-from-an-mcp-event.md).

- **Names.** A server's event is `noun.verbed`, lowercase, with no prefix, the same shape as
  the app's own. A name in the app's catalogue is always the app's. A server's event whose
  noun is one of the app's subjects (`agent`, `folder`, `workflow`, `branch`, `lease`,
  `mac`, `machine`, `person`, `cost`, `server`, `custom`) is refused, so a server can never
  pose as the app.
- **Which servers.** The servers a folder's agents get: the folder's `.agents/mcp.json`
  once approved, your `~/.agents/mcp.json`, and plugins. A trigger without `server:` hears
  every one that offers the name; `server:` narrows it. A local (stdio) server is run by the
  app, as its own copy, to ask for events.
- **Filters are the server's.** The keys under a trigger are sent to the server as the
  subscription's arguments, checked against the event's own filter schema. A list is a list
  argument, not "any of".
- **Asked for while something listens.** Only for workflows that are on, not archived,
  approved, and run on this Mac or server, and for agents' open waits. Two workflows, or a
  workflow and a wait, with the same server, event and filters share one subscription. It
  ends when the last of them goes.
- **Pace.** As often as the server asks, but never more than every 10 seconds, and at least
  every 5 minutes; every 30 seconds when it doesn't say. Each subscription is asked on its
  own, so a slow server never holds another up.
- **Once each.** Each event is recorded once, by the server's event id, and runs each
  workflow that heard it once, across restarts. The app keeps where each subscription has
  got to in `mcp-events.json` in its own folder.
- **Starts from now.** A new subscription, or one whose filters changed, skips events from
  before it.
- **Missed events.** When the app was away longer than the server keeps events, the
  trigger's line says **Events may have been missed since …**, and the next event carries a
  `missed_since` detail. The events it did get still run.
- **Data is data.** The event's data is passed to the agent after the workflow's prompt,
  in a fenced block, marked as coming from the server and not from you. Data over 256 KB is
  cut, and the event says so.
- **Push and webhook** delivery are not taken yet. An event offered only that way is shown
  as not supported.

A server's event carries:

| Detail | What it is |
| --- | --- |
| `server` | The server it came from, by its name in `mcp.json` |
| `event` | Its name, such as `checks.failed` |
| `subscription` | The subscription's key: a digest of the server, the event and its filters |
| `mcp_event_id` | The server's id for it |
| `time` | When the server says it happened |
| `payload` | The event's data, as compact JSON, at most 256 KB |
| `payload_cut` | `true` when the data was cut |
| `missed_since` | On the first event after a gap, when events may have been missed from |
| `sender_channel`, `sender_identity` | On a channel message: who sent it (#1762) |
| `sender_user`, `sender_name` | On a channel message: the person its sender is linked to |

A server's event that carries `sender` is a channel message. It is raised only when its
sender is linked to a person, and an email only with an aligned DKIM pass. See
[Channels](channels.md).

A wait on a server's event, such as `checks.failed` or `checks.*`, is a subscription, as a
trigger is:

- **Checked when it is made.** The name is checked against what the folder's servers offer
  (`events/list`). If none offers it, the wait is refused, saying what each one does offer:
  *No server here offers pr.merge. github offers checks.failed, pr.merged.*
- **`where` is the server's.** Its keys are the subscription's arguments, sent to the server
  and checked against the event's filter schema, as a trigger's are: *github's pr.merged takes
  branch, pr, repo; "sha" is not one of its arguments.* They are not matched against the event's details.
  `server:` narrows it to the servers named.
- **One `where` for several events.** When a wait names several of a server's events, each
  event gets only the keys it takes. So `issue.closed` gets `issue` and `pr.merged` gets
  `fixes`, in one wait. A key that none of them takes is refused. A key that two of them
  take goes to both: `branch` on `pr.merged` means a PR *from* that branch.
- **It names what it waits for** (#3797). This applies to a wait on an event about one
  thing, on a server whose event takes `any`: today the `github`, `forgejo`, `gitlab`,
  `bitbucket`, `azuredevops` and `azureboards` servers (#3821). The wait names the thing, or it sets `any: true` to wake on every one. A wait
  that does neither is refused, with the words that say what to set: *github's pr.merged:
  Name the PR (`pr`, `branch`, `fixes` or `mine`), or set `any: true` to wake on every PR
  in the repo.* `any` is about *which* ones. It is not `anyone`, which is about *who*.
  Workflow triggers are not checked: a trigger on every merge is the usual trigger, and a
  person reads it in its file.

  | Event | Names it with | `any: true` |
  | --- | --- | --- |
  | `pr.merged`, `pr.closed`, `pr.conflicted`, `pr.blocked`, `pr.commented`, `pr.reviewed`, `pr.labelled`, `pr.unlabelled`, `review.posted`, `review.comment` | `pr`, `branch`, `fixes` or `mine` | yes |
  | `checks.failed`, `checks.passed` | `pr`, `branch`, `fixes` or `mine` | yes |
  | `run.completed` | `run`, `branch`, `workflow` or `pipeline` (Azure DevOps) | yes |
  | `issue.closed`, `issue.commented`, `issue.labelled`, `issue.parented` | `issue`, `label` or `parent` | yes |
  | `branch.moved` (the app's) | `branch` | yes |

  `issue.parented` (#5945) is named by `parent` or `label`; the `parent` filter also narrows `issue.opened`, `issue.labelled`, `issue.commented` and `issue.closed` to the sub-issues of one issue. `pr.opened` and `issue.opened` are not checked, because a wait on a new one cannot name
  it. `issue.assigned` and `review.requested` are not checked, because they are only the
  connected account's. Only the keys that a server offers are named: GitHub's
  `pr.commented` has no `branch`. `fixes` is a list of issues, `"#12"` (the repo's own) or
  `"owner/repo#12"` (`"group/project#12"` on GitLab, `"workspace/name#12"` on Bitbucket,
  only `"#12"`, a work item, on Azure DevOps). It matches a PR whose body closes one of
  them, so a lead can wait on a child's PR before the PR exists. `issue` takes one number
  or a list (on Azure Boards, a work item's id as a string, `"12"`, or a list of them).
  `mine` is the connected account's own PRs, merged or closed ones too. Every PR's payload
  carries its `fixes`.
- **It subscribes for as long as it waits**, from now, sharing a workflow's subscription
  when they ask for the same thing. When it is answered, times out or is cancelled, the
  subscription ends unless a workflow or another wait still holds it. A restart keeps it.
- **A server that can't be reached, or isn't approved yet,** is a warning, not a refusal:
  the wait subscribes once the server can be asked.

The wait's answer and its line under **Waiting now** say which servers it subscribed to:
**Waiting for pr.merged on github (repo alexec/Agents)**.

Each workflow page shows a line for each server its event triggers hear, on the Mac, the
iPhone and iPad and the web page: when it was last asked and when the last event came, or
why not (**Can't reach github**, the server no longer offers the event, refused it, or doesn't
take the filters).

### Blocked pull requests

`pr.blocked` (#5321) fires when an open pull request goes into a state where it cannot
merge until its author does something. A lane or a lead can wait on `pr.blocked`,
`pr.merged` and `pr.closed`, and that covers every case. `checks.failed`, `pr.conflicted`
and `pr.reviewed` stay as they are.

- **When.** The PR goes from not blocked to blocked, or its head commit or its set of
  reasons changes. It never fires twice for the same head and the same reasons: a rerun that
  fails again on the same head is not a new event, and neither is a forge that is still
  working out whether the PR can merge.
- **Not a reason.** A check that still runs; a draft; a PR with a review requested from a
  person (#5803; on GitHub, not only as a code owner), or one that waits for a person's review
  (GitHub's rule for changes not made by a person). These
  need a person or time, not the author.
- **Payload.** `pr`, `headSha`, `blockedAt`, and `reasons`, in this order, one or more of:

  | Reason | What it means | More data |
  | --- | --- | --- |
  | `conflict` | The PR conflicts with its base. | |
  | `required_check_failed` | A check that the base's rule requires failed on the head. A check that is not required (as `docs-check`) is not counted. | `failedChecks`: each one's `name` and `url` |
  | `changes_requested` | A reviewer asked for changes. | `reviewUrl` |
  | `automerge_disabled` | The forge turned auto-merge off. A PR that never had it on is not blocked. | |
  | `behind` | The base's rule wants the branch up to date with its base, and it is not. Only under that rule. | |
- **Filters.** The same as `pr.conflicted`: `repo` (`project` on GitLab), `branch`, `pr`,
  `fixes`, `anyone`, `mine`, `any`.
- **What each forge reads.** Each forge reads the reasons it can see in its list of open
  pull requests:

  | Server | Reasons it reads | From |
  | --- | --- | --- |
  | `github` | all five | `mergeable`, `mergeStateStatus` (`BEHIND`), `reviewDecision`, the last auto-merge event of the timeline, and the head's checks against the required checks of the base's rulesets and branch protection, in one GraphQL query |
  | `gitlab` | `conflict`, `required_check_failed` (the head pipeline), `changes_requested`, `behind` | `detailed_merge_status`, one reason at a time |
  | `azuredevops` | `conflict`, `changes_requested`, `required_check_failed` | `mergeStatus`, a reviewer's vote of *waiting for author* or *rejected*, and the newest build of a pipeline or status of a context at the head that failed (every one: a branch policy's required builds are not read) |
  | `forgejo` | `conflict` | the same read as `pr.conflicted` |
  | `bitbucket` | `conflict`, `required_check_failed`, `changes_requested` | the same read as `pr.conflicted`, a FAILED status at the head (every status: the API does not say which the merge checks require), and a participant whose state is `changes_requested` |

### Deploys

The `github` server sends `deploy.started`, `deploy.succeeded` and `deploy.failed` (#5240)
from GitHub's Deployments: GitHub records one for each job with `environment:`, so no CI
change is needed. Each event is a Deployment's change of state, once for each Deployment:
`queued` or `in_progress` is started, `success` is succeeded, `failure` or `error` is failed.
GitHub's `waiting` is `deploy.waiting`'s, and its `inactive` is not read: in a repo whose jobs
share an environment, it does not mean "replaced". The details are the wire's `DeployEvent`
(`docs/explanation/deploys.md`): the repo is the component, the environment and its tier the
target, the sha the version's one artifact, named by the run's `v*` tag when it ran on one, and
the url the job's. `deploy.failed`'s `outcome` is `cancelled` when its job was cancelled, else
`failed`. `environment`, `tier` (`production` for GitHub's production environment, or one named
`production` or `prod`) and `component` (the repo) filter them. The id is the deploy's ref and
the event, `github:deploy:<owner/repo>#<deployment id>@deploy.succeeded`, from GitHub's data
only, so two machines make the same id.

The `gitlab`, `azuredevops` and `bitbucket` servers send the same three events in the same
shape (#5244), from each forge's own record of a job that deploys, so no CI change is needed
there either. GitLab and Bitbucket keep only a deployment's state now, so a deployment that
started and ended between two polls sends both, each at its own time:

| Server | Read | started | succeeded | failed (`outcome`) | tier | not read |
| --- | --- | --- | --- | --- | --- | --- |
| `gitlab` | `deployments` updated since the cursor | `running` (the job's start) | `success` | `failed`, `canceled` (`cancelled`) | GitLab's own `tier` (GitLab guesses it from the name) | `created` (the job has not started and may still be `blocked`), `blocked` (`deploy.waiting`'s), `skipped` |
| `azuredevops` | the project's environments (20) and each one's newest deployment records (25); a record's build, once its event is sent, for the commit and the tag | a record with a start | `succeeded`, `succeededWithIssues` | `failed`, `canceled` (`cancelled`) | by the environment's name (Azure DevOps has none) | `skipped`, `abandoned`; a record of another repository's build |
| `bitbucket` | the newest 50 `deployments` and the `environments` | `IN_PROGRESS` | `COMPLETED`, `SUCCESSFUL` | `FAILED`, `STOPPED` (`cancelled`) | the environment's type: Test, Staging, Production | `UNDEPLOYED` |

The project or repository is the component. Azure DevOps's pipeline and stage are the target's
`labels`. Bitbucket's version has no name: its deployment does not say the run's tag. Forgejo
has no deployments: it has none of these events.

### Subjects and keys

What each of this folder's MCP servers says of its events' envelope (#4728). The topic is
in lower case; the id keeps its case. "Poll time" is for an event about a state (in
conflict, opened, assigned) that has no time or id of its own: its key is when the poll saw
it, so two machines can make two ids for one change.

| Server | Events | Subject | Key |
| --- | --- | --- | --- |
| `github` | `issue.*` | `github:issue:<owner/repo>#<n>` | the activity's id |
| `github` | `pr.labelled`, `pr.unlabelled`, `pr.commented`, `pr.reviewed`, `review.comment` | `github:pr:<owner/repo>#<n>` | the label activity's, comment's or review's id |
| `github` | `checks.failed`, `checks.passed` | the run's PR, or the run (`github:run:…#<run id>`) when it names none | the head commit, or the run's attempt |
| `github` | `run.completed`, `deploy.waiting` | `github:run:<owner/repo>#<run id>` | the attempt (and the environments) |
| `github` | `deploy.started`, `deploy.succeeded`, `deploy.failed` | `github:deploy:<owner/repo>#<deployment id>` | none: each is sent once for a Deployment |
| `github` | `pr.merged` / `pr.closed` | the PR | none / the close time |
| `github`, `gitlab`, `forgejo`, `bitbucket`, `azuredevops` | `pr.blocked` | the PR (the merge request on GitLab) | the head commit and the reasons, as `<sha>:conflict,behind` |
| `github` | `pr.conflicted` and the other states | the PR, or the issue for `issue.assigned` | the review for `review.posted`, else the poll time |
| `gitlab` | `issue.*`, `review.comment`, `pr.commented`, `pr.merged`, `pr.closed`, states | `gitlab:issue:` or `gitlab:mr:<group/project>#<n>` | as `github` |
| `gitlab` | `checks.failed`, `checks.passed` | `gitlab:pipeline:<group/project>#<pipeline id>` | the pipeline's update time |
| `gitlab` | `pr.reviewed` | `gitlab:mr:<group/project>#<n>` | the person and the state, as `dev:approved` |
| `gitlab` | `run.completed`, `deploy.waiting` | `gitlab:pipeline:<group/project>#<pipeline id>` | the update time, or the blocked deployments |
| `gitlab`, `azuredevops`, `bitbucket` | `deploy.started`, `deploy.succeeded`, `deploy.failed` | `<server>:deploy:<repo>#<deployment id>` (Bitbucket's uuid, Azure DevOps's record id) | none: each is sent once for a deployment |
| `forgejo`, `bitbucket` | `issue.*`, `review.comment`, `pr.merged`, `pr.closed`, states | `<server>:issue:` or `<server>:pr:<owner/repo>#<n>` | as `github` |
| `forgejo`, `bitbucket` | `checks.failed` | the PR | the head commit and the time |
| `bitbucket` | `checks.passed` | the PR | the head commit, the status's key and its time |
| `bitbucket` | `pr.commented` | `bitbucket:pr:<workspace/name>#<n>` | the comment's id |
| `bitbucket` | `pr.reviewed` | `bitbucket:pr:<workspace/name>#<n>` | the participant and the state, as `dev:approved` |
| `bitbucket` | `run.completed` | `bitbucket:run:<workspace/name>#<build number>` | the finish time |
| `forgejo` | `run.completed` | `forgejo:run:<owner/repo>#<run number>` | the finish time |
| `azuredevops` | PR events, `checks.*` | `azuredevops:pr:<org/project/repo>#<n>` | the thread and comment, or the head commit and the time |
| `azuredevops` | `pr.reviewed` | `azuredevops:pr:<org/project/repo>#<n>` | the reviewer and the state, as `dev@acme.test:approved` |
| `azuredevops` | `run.completed`, `deploy.waiting` | `azuredevops:run:<org/project/repo>#<build id>` | the finish time, or the environments |
| `azureboards` | `issue.*` | `azureboards:issue:<org/project>#<id>` | none for `issue.opened`; else the activity's id |
| `jira` | `issue.*` | `jira:issue:<project>#<KEY-n>` | none for `issue.opened`; else the comment, label or change's id (`issue.closed`: the status move's) |
| `linear` | `issue.*` | `linear:issue:<team>#<ENG-n>` | none for `issue.opened`; else the comment, label or history entry's id |
| `sentry` | `health.issue_new` / `health.issue_regressed` | `sentry:issue:<org/project>#<id>` | none / the regression's time |
| `betterstack` | `health.incident_*` | `betterstack:incident:<team>#<id>` | none |
| `slack` | `message.received`, `question.answered` | `slack:message:<team/channel>#<ts>` (the question's for an answer) | none |
| `googlechat` | message and answer events | `googlechat:message:spaces/<space>#<message>` | none |
| `whatsapp` | message and answer events | `whatsapp:message:<phone number id>#<wamid>` | none |
| `email` | `email.received` | `email:message:<mailbox>#<Message-ID>` | none |

### Calls to the forge and its rate limit

Each forge server (`github`, `gitlab`, `bitbucket`, `forgejo`, `azuredevops`, `azureboards`,
`jira`, `linear`) counts its calls to the forge's API by caller (#6164): `event <name>` for an
event's poll, `tool <name>` for a tool call, and `other` for the rest. Every 10 minutes with
calls, the server writes one line to its log in `mcp-logs/`, as:

```text
api calls: github, 312 in 10m0s: event pr.blocked graphql 20; event pr.merged core 20 (18 unchanged); tool show_pull_request core 3; budget: core 4210 of 5000 left, full again in 41m; graphql 900 of 5000 left, full again in 12m
```

`unchanged` are the calls answered 304, which GitHub does not count against a budget;
`refused` are the calls answered 403 or 429. The budget is what the forge last said in its
headers (GitHub's and Azure DevOps' `X-RateLimit-*`, GitLab's and Forgejo's `RateLimit-*`,
Linear's `X-RateLimit-Requests-*`); a forge that sends none has no budget part. The budget is
the account's, so it falls for every machine and tool that uses the same account, not only
this server's calls. When a budget goes under a fifth, the log says so once:
`api calls: github graphql budget low: 900 of 5000 left, full again in 12m`.

Each answer to `events/poll` also carries the budgets, as `budgets`: a list of `resource`,
`limit`, `remaining`, `resetAt` (when the forge said) and `at`, the times in RFC 3339
(#6179). The daemon keeps the newest of each server's entry, in memory only, and shows them:
on the server's `mcp/health` row as `budgets` (`MCPAPIBudget`), and to an agent in
`manage_connectors` list, as `[API budget graphql: 900 of 5000 left, full again in 12 min]`.
A server that no event subscription polls has none to show.

## The Events page

The Mac has no Events page (#10025): its events still drive waits and workflows, the host
still records them and the audit history, and the Remote and the web page show them.

The web page's Events (Status ▸ Events) shows every event, newest first, grouped by day:
every host's log, the project event log and the old bus log (`events/log`, #10379), the provider, type and topic menus, the ref under each
row, and **Copy ref** in a row's sheet.

On the iPhone and iPad, **Events** is a row under the folder list. It shows the same rows
and details, filtered by one menu. It has no subject capsules, no **Copy as trigger** and
no **Waiting now**.

## Audit: who did what

The Events page has two panes, **Events** and **Audit**, on the Remote and the web page
(#996; the Mac's went with its Events page, #10025). **Audit** shows what was done through the control plane, newest first by day.
It is read only.

- **Each entry** shows the time, what was done ("Stopped an agent"), who did it and with
  which client ("Local owner · MacBook Pro"), on which machine, and the call with what it
  acted on (`agents/stop · <agent>`).
- **The control plane writes the actor itself.** It uses the client it knows the call came
  from. It ignores an actor that a client puts in its request. It also gives the actor to
  the host when it opens the client's channel (`ChannelOpen.actor`). Once the client opens a
  checked channel (`lock/hello`), the host takes the client's id and name from its lock entry
  instead, and refuses the channel when the two ids differ (#3543).
- **The host writes it into `events.jsonl` (#1751).** An event that a person's call
  raised carries that channel's actor as `actor`, and its detail shows a **By** row on all
  three clients: `agent.started` from `agents/start`, `agent.stopped` from `agents/stop`,
  `agent.archived` from `agents/archive`, `agent.deleted` from `agents/delete`,
  `server.offline` and `server.online`, and an event raised by hand. What an agent, a
  workflow or the machine does has no actor, and neither does a call over `daemon.sock`.
  Answering a card raises no event, so it is only in the audit. The same event from two
  people is two events, not one with a count.
- **What is kept**: start, stop, archive or delete an agent or session; answer an approval,
  permission, question or sandbox card; change a setting, a cost limit or a folder's
  limits; approve, deny, run, turn on or off, or delete a workflow; approve a plugin; add,
  approve or remove an MCP server, a skill or a marketplace; add or delete a folder;
  pair, forget or remove a client or a machine; change a
  machine provider. Reads, prompts and presence are not kept. An entry is written when
  the control plane passes the call on, so a call that the host refuses is kept too.
- **An agent's reads and changes of an outside account** (#4157): `manage_accounts` tells the
  control plane of each, and it keeps "Listed accounts", "Added an account" or "Changed an
  account", with the account's service and address as the target and the machine's person as
  who did it. A `list` with no service is not kept.
- **An agent's reads of a secret, and its changes** (#4156): agentsd tells the control plane
  of each (`machine/secretOps`), and it keeps "Read a secret", "Denied a secret's use", "Added
  a secret", "Replaced a secret" or "Removed a secret", with the target `NAME · use · place`
  (`GITHUB_TOKEN · fill · github.com`) and the machine's person and the machine as who did it.
  Reads are kept at most once per secret, session, place and minute, with the count
  (`· 12 times`). A person's Set and Remove in Settings ▸ You ▸ Secrets are their own entries ("Set a
  secret", "Removed a secret", `user/setSecret` and `user/removeSecret`). Never a value. An
  operation stays in `secret-ops-pending.json` on the machine, with an `id`, until the control
  plane answers (#6464): a stop, or a send that failed, loses none. The machine sends what waits
  each time its link comes up, and again a minute after a failed send. The file keeps
  1,000 operations, for 90 days at most: the oldest goes first, with a log line, and the audit
  never has it (#6721). The control plane keeps an `id` it has kept
  already only once (it remembers the last 20,000, in memory). Each
  machine also keeps each secret's last operation in `secret-ops.json`, for the names it holds,
  and a removed secret's goes with it. It sends that last operation, and the hint of each copy
  (the last 4 of a value of 16 characters or more, or of a card's number), with what it holds
  (`machine/secretOps`, `held`; #4158). The control plane keeps both in memory only and puts
  them on the person's own rows (`user/secretNames`: `hint`, `lastOp`, `created`,
  `backedUp`). The store never has a hint.
- **How long**: 90 days by default. An admin picks 30, 60 or 90 days in the pane
  (`control/setAuditDays`, 1 to 90; for a longer copy, use a [sink](#sinks)); the menu marks the time set now. The control
  plane's hourly sweep deletes older entries, by day. It also keeps at most 1,000,000 entries,
  and deletes the oldest over that, even when they are newer than the days set (#6755). A shorter time asks first, with how
  many days (and, when every entry is loaded, how many entries) it deletes, and the sweep
  keeps the older days for one more day: choose the longer time again in that day and
  nothing is lost (#2067).
- **Whose** (an admin only): Everyone, or one person's entries (`audit/list` with `user`).
- **Export** saves the entries shown as CSV or as JSON lines (`audit/export`, at most
  50,000). On the Mac and the Remote, **Export…** is a menu with the two; the web page has
  **Export CSV** and **Export JSON lines**. Console ▸ Audit on the web page is the same pane
  (#2087).
- **Who sees what**: an admin sees every entry and a member sees only their own. Until
  people (#994) are built, a control plane has one person, the local owner. That person is
  the admin, and every client belongs to them.

Entries are stored in the control plane's store under `v1/events/<day>/`, one file each of at
most 16 KiB: a longer text in an entry is cut.
The methods are `audit/list`, `audit/export` and `control/setAuditDays`.

### The hash chain

Each entry is in a **chain** (#1001). Each copy of the control plane links the entries it
writes. An entry carries `chain` (the copy), `seq` (its place, from 1 when the copy
starts) and `prev` (the SHA-256 of the stored entry before it). Each hour, and when a day
ends, the copy writes a **seal** for the day under `v1/audit-seals/<day>/<copy>.json`: the
chain's last place and its hash. Seals go with their day's entries.

`agents-control audit verify` reads every entry and seal in the store. It says which
entry was changed and which were removed, and exits 1 when it finds any. A day that the
sweep deleted is not a removal, nor are the first entries of the oldest day, which go when
the store is over its count (#6755). Entries written before the chain are counted, not checked.

The chain shows a change. It does not stop one: a person who can write the store can also
write a new chain. To keep a copy out of their reach, send the entries to a sink.

### Sinks

An admin sends each entry to a **sink** as it is written, in Console ▸ Audit ▸ Sinks on the
web page (#1001). Up to 4 sinks:

- **Syslog:** `tcp://host:port` or `tls://host:port`. Each entry is an RFC 5424 message
  (facility 13, log audit; severity 6; app `agents-control`; the copy's id as its process;
  message id `audit`), framed by its length as RFC 6587 says.
- **HTTP:** an `https://` address (`http://` only on the same machine). Each POST carries up
  to 500 entries as JSON lines (`application/x-ndjson`), with an optional bearer token.
  The control plane keeps the token sealed, as it keeps an org route's key, and never shows
  it again: leave it empty to keep it.

Each line is `{"key": …, "hash": …, "entry": …}`: the entry, its key in the store, and the
hash it has in its chain, so the SIEM can follow each chain by itself. Each copy of the
control plane sends the entries it writes. Each sink has a queue of 10,000 entries: when a
sink is down, entries wait there and go when it is back. When the queue is full, the oldest
go, and the next line says how many (`"dropped": N`). The pane shows, for each sink, when it
last sent, how many wait, how many were dropped and the last failure.

The methods are `audit/sinks` and `audit/setSinks`, an admin's only. The sinks are kept in
the store under `v1/audit-sinks.json`.

## See also

- [Have an agent wait for something](../how-to/wait-for-something.md)
- [Hand files to a workflow](../how-to/hand-files-to-a-workflow.md)
- [Set up a workflow](../how-to/set-up-a-workflow.md)
- [Workflow triggers and actions](workflows.md)
- [Tools the app gives agents](agent-tools.md)
- [Statuses and groups](statuses.md)
