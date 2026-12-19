---
diataxis: explanation
description: What Autopilot starts on its own, the limits it obeys and when it pauses.
---

# Autopilot

Ready work gets a lead with no press from a person. The person says what they want, the
Product Owner files it, and Autopilot starts it (#5897).

## The setting

Autopilot is a setting on the folder, beside the helper limits. It is `off` or a minimum
priority: `urgent`, `high`, `medium`, `none`, `low` or `lowest`, in that order. Absent is
`off`. Existing `high` settings keep a minimum of `high`, and legacy `on` reads as
`lowest`, which allows all priorities.
Set the mode on **Work ▸ Autopilot** on Mac or web (#8978): an Off/On switch, and when it is on, a
slider with six steps for the minimum priority, from Urgent to Lowest. A line under the slider says
what Autopilot starts ("Starts High and Urgent work"). The switch turns Autopilot on at Lowest, which
is all work. The slider writes the minimum when it stops moving. Turning it on from Off asks for
confirmation.
The page writes with `autopilot/set` and reads with `autopilot/status` (`docs/reference/events.md`,
"Autopilot"). The daemon of the folder runs the loop, so it works with no control plane.

## What it starts

Both passes use the effective priority from `forge/next`. A ready blocker can inherit
the ordering key of open work it blocks and qualify at the inherited priority.

When enabled, the daemon reads `forge/next` with `level: epic` and starts a
lead for the top open epic with no lead, as **Start lead** does: the lead prompt, the Lead
persona, the labels `#<n>` and `lead`, no worktree. It starts at most one lead for each run. A run happens when
the forge changes, a session ends, a machine comes back or a PR merges, and at least every
ten minutes. An epic below the minimum priority waits.

After the leads, it reads `forge/next` for issues and starts a lane (#5900) for the top row that
has no parent and that no standing epic's query takes (their leads start those, so two starters
never race): the Software Engineer persona, the labels `#<n>` and `lane`, the issue's own
prompt. The daemon knows a lane by its persona and no starter, and a lead by its Lead persona
or lead target, never by the `lane` or `lead` label (#9857); it still gives those labels only for
the clients that read them until #9860. At most one lane starts for each run, within the same limits and at or above
the minimum priority. An issue with `os:macos`, `os:linux` or `os:windows` starts on an online
machine with that OS, the project folder, the runtime and sufficient capacity. If no
machine meets those conditions, the issue waits. The `linux-ok` label gives Linux
preference. Without an OS requirement, Autopilot can start the lane on this machine
if the remote start fails. While main's pause
stands (the paused `main` row, #5902), it starts no lane either, and its row waits with
`main red`; a ready child of an epic whose row is paused gets no lane (#8111).

## Issue leads and the cutover (#8108)

A lead's link to its issue is a lead target record (#8105), not a label. Each machine of a
project brings its existing lead sessions in once: a session with the Lead persona (or, made
before #9857, the label `lead`) that works on an issue becomes that issue's lead, with the same session ID, runtime, links, queued work and
transcript. When every machine of the project has done this, the project cuts over. Until then
`work/start-lead` defers each start, and the old start paths work as before. A machine that is
offline holds the cutover, because its leads are not known.

After the cutover:

- Autopilot reads and restarts issue leads through the target records, and starts each one
  through `work/start-lead`'s reservation. Its readiness, limits, pauses, restart cap and budget
  rules do not change. A start by Autopilot and a start by hand get the same session.
- Autopilot leads only the issues it may lead. The epics in `forge/next` when the project cut
  over are imported with Autopilot on. After that, a person turns Autopilot on or off for one
  issue with `work/set-issue-lead-autopilot`. A label change does not add or remove an issue.
  A start by hand does not need this setting.
- An old start (Start lead from an older client, or any start with the Lead persona, or
  labelled `lead` by an older client, that works on an issue) goes through the same reservation. It gets the issue lead that is already there.
- When two sessions claim one issue, both sessions and their work stay. The issue gets no new
  start, and its Autopilot row waits with `lead to confirm`, until a person confirms one lead
  with `work/confirm-lead`.

Starting a lead again when it ends while its epic is open (#5901) and pausing an epic whose
work goes bad (#5902) are the next slices of the epic.

## Its limits

An epic `on hold` is never started. Because the order comes from the priority, the Product
Owner sets the priority with care.

### How Autopilot's starts are limited (#8555)

Autopilot starts a lead or a lane only when all of these are true:

- **The destination machine has room.** Its capacity level is `ok`. For a lead in a project
  that uses shared lead targets, Auto checks the online machines that have a project folder
  and can run the lead. That lets a lead start when the dispatch machine is busy. The
  destination checks its capacity again and reserves the issue's lead before it starts.
  If the destination loses capacity or becomes unavailable before it starts, Autopilot
  checks the remaining machines. When none has room, the row shows a capacity wait.
  Standalone folders use their own machine. The daemon measures capacity at startup and
  every 15 s.
- **The project is below its total.** The total is `helpers.mostNotArchived`, one number for
  the project (#8541). There is no working or pending limit. Where project admission governs,
  its ledger counts every session that is not archived. Elsewhere the folder's helper limits
  count the sessions started by sessions and Autopilot's lanes, and for Autopilot the leads
  count too. At the total the row waits with `limit running`.

Autopilot checks project space when it plans the run and again at start. Project admission
reserves a session place in the project ledger. A capacity refusal leaves the lead waiting
for a future Autopilot run. Other start errors show `start failed:` and the reason.

A session that is archived, or asked to be archived, holds no place and is never shown as
Running.

## What it says

Each epic that waits has a row in `autopilot/status` with the reason: `limit running`,
`capacity near`, `capacity full`, `on hold`, `blocked by #n`, `main red`,
`mode <minimum priority>` or `lead to confirm`.
Each start, pause and resume is an event: `autopilot.started`, `autopilot.paused` and
`autopilot.resumed`.

`autopilot/log` is the history (#8185): what each run started, paused, resumed or skipped, newest first.
Consecutive runs that start nothing for the same reason share one line. The line shows the
latest run time and the number of skips. The daemon keeps up to 200 run groups and 500 entries
per folder in `autopilot-log/`.
Work ▸ Autopilot links to **Autopilot activity**, which shows the history and the time of its last update.
Turning Autopilot off clears the status and leaves the log.

On the Mac, the Autopilot card shows the mode ("Autopilot: On, High and above") and offers **Resume** when Autopilot pauses work. Under it is one row per epic of that project only:
its place, title, detail, its state with the reason, and at most one fix. When an epic waits for
an item of another project, the row links to it (`ops#88 ↗`), and the link opens that project's
window at the item.
