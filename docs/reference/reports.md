---
diataxis: reference
devices: [mac, iphone, ipad]
description: The Mac's Reports page (Cost, Velocity, Cycle time, Follow-on commits and Multiplier), and the usage, cost and time that each machine sends to the control plane.
---

# Reports

Reports shows the usage, cost and time of your agents (#1811), and what they shipped. Each
machine keeps its own figures, and the control plane adds them up from what each machine
sends.

## The Reports page

On the Mac, **Reports** in the sidebar has the tabs **Cost**, **Velocity**, **Cycle time**,
**Follow-on commits** and **Multiplier**. The project filter limits each tab to one
project, or shows all projects (#10650).

- **Cost** has the tabs **Spend**, **Tokens** and **Time**. See
  [See usage, cost and time](../how-to/see-usage-cost-and-time.md).
- **Velocity** and **Cycle time** show the pull requests that agents merged, and how long
  each took.
- **Follow-on commits** shows the commits added to a pull request after it opened, as a
  mean per bar with P50, P85 and P95 (#10090, #10448). It is on the Mac only.
- **Multiplier** shows the Multiplier, the crowd and your bests.

On the iPhone and the iPad, Reports has **Multiplier** and **Velocity** only.

### Spend on a machine

On a machine, call `usage/spend` with a range to read its spend breakdown by project, epic
and feature. Each breakdown adds up to the spend in its scope, by currency. An empty key
means **Unassigned**. If a day reaches its row limit, the excess goes to **Other**.

The machine keeps the project and initiative it knew at the time of banking.
Changes to a folder's project, an issue's parent or a feature label apply to
future charges. Older report rows have no epic or feature stamp. They count as
Unassigned in those breakdowns.

For a Lineage total, call `lineage/cost` with node kind `epic` and the full issue
ref, or kind `feature` and the name after `feature:`.

### Compute spend (#5525)

Total spend is **AI** plus **Compute**. Compute is a machine's hours at its provider's
list price (`price` in [the machine provider contract](machine-providers.md)), banked by
the control plane, never by a provider's credential on it. Each hour that ended, the
control plane meters every listed, linked machine that has a price: one billed while it
exists is metered also when it is off, and one billed while it runs only when it runs.
It then splits the hour over the machine's own usage of that hour, by working time
(over the whole working time when parallel agents worked more than the hour). Each part
keeps that work's project, epic and feature. The rest is `idle`. Idle keeps the project
when all the hour's work was in one; otherwise it has none. The split is done again for the
hour before, as a machine sends an hour's usage after it ends. A machine's compute lines are
rows of its own, with `charge.kind` `compute`, no runtime, no tokens and no working time,
under the same hours (7 days) and days (13 months) as its usage. An hour when the control
plane was not running is not banked.

## What a machine sends

- **Each machine keeps a graph of the work** (#2348): links from a session to the issue it
  works on, the PRs it opens, and more, in `<root>/lineage.jsonl`. It keeps an ended link
  90 days and at most 20,000 links. `specs/2348-lineage/spec.md` says the rest.
- **Cost goes on the links** (#2350). When a turn's cost, tokens or time are banked, the
  machine banks them under the issues and PRs the session works on then, split evenly. A
  helper with no links of its own banks under its parent's. A turn with no link stays on
  its session. Each node's total is in `<root>/lineage-cost.json`, at most 5,000 nodes, 90
  days after the last change. `lineage/cost` adds them up to a PR, an issue (with the PRs
  that fix it) or a project, with the waste: the PRs closed without a merge
  and the merged reverts. The nodes that changed go with each `usage/rollup` (`work`).
- **A merged pull request can say what it cost** (#2352). When the folder's
  `.agents/folder.json` says `prCostComment` (`tokens` or `cost`; off is the default), the
  machine that hears `pr.merged` comments on the PR with the cost of the PR and the issues
  it fixes: cost, tokens, sessions, agent time, wait time and failed CI rounds. It edits
  that one comment when more is banked on them, for 30 days. The person's own `gh` or
  `glab` posts it. Project Settings ▸ General ▸ Cost on pull requests on the Mac sets it.
- **The machine makes most links itself** (#2349): a session's `#n`, `P#n` or Linear-key
  label, a helper's parent, a workflow's run, the sessions on a pull request's branch and
  the issues its body closes (`Fixes #n`). A merged or closed pull request, a label taken
  off and an archived session end their links.
- **Each machine keeps its usage by the UTC hour**, by folder and runtime, in
  `<root>/report-hours.json`. It keeps 8 days.
- **A row** has the cost (by currency), the tokens (input, output, thought, cache read and
  cache write), the turns, the turns with no price, the working seconds and the waiting
  seconds. Working is the agent, its tools and waiting on others. Waiting is waiting for
  the person.
- **The counts** (#2019): the sessions that began and those that failed, the pull requests
  opened, merged and reverted, their time to merge, the waits for the person by length, and
  the workflow runs and failed runs. The agents a workflow started have rows of their own,
  with the workflow's id (`workflow`). The machine counts
  them from its own event log (`events.jsonl`) at each send, from the position it counted
  to last, and from its time ledger.
- **The folder** is the name of the folder. Thus the same repository on two
  machines adds up into one folder.
- **Each hour**, and each time the machine connects again, it sends the hours that changed
  since the last send (`usage/rollup`, on its channel 0). It also sends each UTC day that
  those hours are in, added up from its own hours. One send has at most 48 hours. If a
  send fails, the machine tries again the next hour.
- **UTC, not the machine's own time zone.** Thus machines in different time zones add up
  into the same hour and day. The Cost page on each machine keeps its own local hours, as
  before.

## What the control plane keeps

- **One file for each machine and hour**, under `v1/usage/hours/<hour>/<host>.json`, for
  7 days.
- **One file for each machine and day**, under `v1/usage/days/<day>/<host>.json`, for 90
  days.
- **A send replaces the file** for that machine and period. Only that machine writes it.
- **The hourly sweep** deletes older hours and days.
- **The cost on links** (#2350): one file for each machine, `v1/lineage/<host>.json`. A
  node sent replaces that machine's copy of it. It keeps 90 days after a node's last
  change, at most 5,000 nodes. The sweep deletes the file of a removed machine.
- **Each machine belongs to the control plane's one person** (#10657).

## Methods

- `reports/usage` with a range: `day` (the last 24 hours, by the hour), `week`, `month` or
  `threeMonths` (the last 7, 30 or 90 days, by the day). It gives the rows, oldest first.
- `reports/export` with a range and a format: `csv` (the default) or `jsonl`. The CSV has
  a cost column for each currency, such as `costUSD`, then `workflow` and the counts
  (`sessions`, `failedSessions`, `prsOpened`, `prsMerged`, `prsReverted`, `mergeSeconds`,
  `waits`, `workflowRuns`, `workflowFailures`; blank from a machine before #2019).

## See also

- [Events](events.md): the audit, which says who did what.
