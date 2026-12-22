---
diataxis: explanation
description: What Autopilot starts on its own, the limits it obeys and when it pauses.
---

# Autopilot

Ready work gets a lane with no press from a person. The person says what they want, the
Product Owner files it, and Autopilot starts it (#5897, #10152).

## The setting

Autopilot is a setting on the folder, beside the helper limits. It is `off` or a minimum
priority: `urgent`, `high`, `medium`, `none`, `low` or `lowest`, in that order. Absent is
`off`. Existing `high` settings keep a minimum of `high`, and legacy `on` reads as
`lowest`, which allows all priorities. The setting also has a label filter (#10152): a list of
labels, and an issue qualifies when it has any one of them. An empty list means every issue.
Set the mode on **Work ▸ Autopilot** on Mac or web (#8978): an Off/On switch, and when it is on, a
slider with six steps for the minimum priority, from Urgent to Lowest. A line under the slider says
what Autopilot starts ("Starts High and Urgent work"). The switch turns Autopilot on at Lowest, which
is all work. The slider writes the minimum when it stops moving. Turning it on from Off asks for
confirmation.
The page writes with `autopilot/set` and reads with `autopilot/status` (`docs/reference/events.md`,
"Autopilot"). The daemon of the folder runs the loop, so it works with no control plane.

## What it starts

Autopilot starts one lane, and only lanes, for each run (#10152). It reads `forge/next` and
starts a lane for the top ready issue that has no session, at or above the minimum priority and
with one of the filter's labels. `forge/next` gives the ready issues in one order: on hold last,
then priority, size, age and number. An issue with an open blocker is not ready, and a ready
blocker takes the priority of the work it blocks. An issue labelled `epic` is a group in the
forge, not work, and is left out. A sub-issue is like any other issue: its parent changes
nothing. A run happens when the forge changes, a session ends, a machine comes back or a PR
merges, and at least every ten minutes.

The lane runs in Approve for me with the issue's work ref and the issue's own prompt, and
Autopilot records that it started the lane (#10049). An issue with `os:macos`, `os:linux` or
`os:windows` starts on an online machine with that OS, the project folder, the runtime and sufficient capacity. If no machine meets those
conditions, the issue waits. The `linux-ok` label gives Linux preference. Without an OS
requirement, Autopilot can start the lane on this machine if the remote start fails. While
main's pause stands (the paused `main` row, #5902), it starts no lane, and each issue waits with
`main red`.

Autopilot starts no lead, restarts no lead (#5901) and pauses no epic over budget (#5902): there
are no epics (#10152). Lead targets and the cutover (#8108) went in #10153; Start lead and the
clients' epic controls in #10154.

## Its limits

An issue `on hold` is never started. Because the order comes from the priority, the Product
Owner sets the priority with care.

### How Autopilot's starts are limited (#8555)

Autopilot starts a lane only when all of these are true:

- **The destination machine has room.** Its capacity level is `ok`. For an issue with an `os:`
  label, the destination machine decides. Standalone folders use their own machine. The daemon
  measures capacity at startup and every 15 s.
- **The project is below its total.** The total is `helpers.mostNotArchived`, one number for
  the project (#8541). There is no working or pending limit. Where project admission governs,
  its ledger counts every session that is not archived. Elsewhere the folder's helper limits
  count the sessions started by sessions and Autopilot's lanes. At the total the row waits with
  `limit running`.

Autopilot checks project space when it plans the run and again at start. Project admission
reserves a session place in the project ledger. A capacity refusal leaves the issue waiting
for a future Autopilot run. Other start errors show `start failed:` and the reason.

A session that is archived, or asked to be archived, holds no place and is never shown as
Running.

## What it says

Each issue that Autopilot passes has one row in `autopilot/status`, with the reason it waits:
`limit running`, `capacity near`, `capacity full`, `on hold`, `main red`,
`mode <minimum priority>`, `one lane a run` or `start failed: …`. A run drops the waiting rows of
issues it no longer sees. An issue without one of the filter's labels has no row.
Each start, pause and resume is an event: `autopilot.started`, `autopilot.paused` and
`autopilot.resumed`.

`autopilot/log` is the history (#8185): what each run started, paused, resumed or skipped, newest first.
Consecutive runs that start nothing for the same reason share one line. The line shows the
latest run time and the number of skips. The daemon keeps up to 200 run groups and 500 entries
per folder in `autopilot-log/`.
Work ▸ Autopilot links to **Autopilot activity**, which shows the history and the time of its last update.
Turning Autopilot off clears the status and leaves the log.

Work ▸ Autopilot, on the Mac, the web page and the Remote (#10154), has the Autopilot card on top:
the mode ("Autopilot: On, High and above"), the Off switch, the minimum priority slider and the
**Labels** field, a list of labels separated by commas (empty: every issue). The line under them
says what Autopilot starts ("Starts High and Urgent work with the label bug"). The card offers
**Resume** when Autopilot pauses work. Under it is one row per ready issue that the filter keeps,
in `forge/next` order, each with **Starts next**, **Running** (with **Open session**) or
**Waits:** and its reason.
