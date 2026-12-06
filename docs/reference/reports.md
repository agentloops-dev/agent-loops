---
diataxis: reference
devices: [mac, iphone, ipad]
description: Usage, cost and time by person, project, folder, machine and runtime, added up on the control plane from what each machine sends.
---

# Reports

A report shows the usage, cost and time of each person, project, folder, machine and
runtime (#1811). The control plane adds them up from what each machine sends.

## The Reports pane

The Cost page has two panes, **Cost** and **Reports**, on the Mac, the Remote and the web
page.

- **The range:** D (the last 24 hours, by the hour), W, M or 3M (the last 7, 30 or 90
  days, by the day), as the Cost page's charts.
- **By:** Person, Project, Folder, Machine or Runtime. The first line is the total. Under it
  is a line for each person, project, folder, machine or runtime, largest first, with a bar
  for its share of the largest. Each line says the cost, the tokens, the turns and the
  working time. A segmented control on the Mac and the web page, and a menu on the Remote.
- **Project** (#2670) adds up the folders of one [project](../explanation/folders-machines-worktrees.md)
  on every machine. The control plane finds each row's project from the folders that its
  machine last reported (`projects/joined`). A row's folder is in **No project** when its
  machine reported no project for it, or when two of that machine's folders have the same
  name and are in different projects.
- **Export** saves the rows of the range as CSV or as JSON lines. Each row has its
  project's id and name.
- **Page** (the Mac and the Remote, #2183): Spend, or Outcomes, Time, Runtimes, Adoption or
  Workflows, which are the web page's Reports pages below at the Me scope. A segmented control
  on the Mac, and a menu on the Remote. On the web page these pages are in Reports. Planning
  (#2351, #4528) is on the web page only (#3224), not on the Remote (tier Mac + web, #2796).
- **A control plane that keeps no reports** (one from before #1811) says so, and says to
  update it.

## Reports' pages, by question (#5280)

The list groups Reports' pages by the question each answers (spec #5276, option A): **Cost**
(Cost, with the tabs Spend, Tokens, Time and Statement, #6884, #5526), **Output** (Outcomes, Delivery), **Plan** (Forecast, Estimates), **Use**
(Adoption, Runtimes, Workflows), **Storage** (Store sizes, behind a flag) and **Saved** (Saved Views); Audit is under Records, for admins.
Usage and Multiplier are no longer pages: in the Me lens, Spend, Time and Outcomes end with **On
your machines**, the charts of the pane each repeats (Spend on Spend, Tokens on Tokens, Time on Time, the
Multiplier and Velocity on Outcomes). Features is Status ▸ Features: it is about the product and
the machines, not about work. An old `#/reports/usage`, `#/reports/multiplier` or
`#/reports/features` opens its new place. The Mac's Cost ▸ Open Reports opens Spend in the Me lens,
as before.

## Reports ▸ Store sizes, on the web page

**Store sizes** (#6907, `#/reports/stores`, under **Storage**) is behind the **Store sizes** switch in
Settings ▸ This app ▸ Features. It lists each declared store of the control plane
(`reports/storeSizes`, for an admin), of your apps under **Apps** (what your Mac, Remote or web page sent last,
#7204: its caches and its small stores, #8377) and of each of your machines (`stores/list`): its size, its records,
its average record, each of its limits with how much of it is used, when it was measured and its status.
A limit for each person, machine or session shows the largest one.

- **Over limit:** past its byte or its record limit. **Near limit:** 90% or more of one.
- **Stale:** measured more than 2 h ago on a machine, or 12 h ago on the control plane or in an app.
- **Unavailable:** not measured, or with no measure that its limits count; the row says why.
- **A machine that does not answer** is named in the banner, with the age of what is shown of it.

The page reads the last measurements and measures nothing. It shows what this browser read before at
once, and says **Last update**. It has no lens.

## Reports ▸ Spend, on the web page

Reports is one of the control plane's three apps on the web page, beside Workspace and the
[Console](console.md) (#1804). Its page **Spend** is the Reports pane with a scope:

- **Me:** your own machines, as the Cost page's Reports pane on all three clients.
- **The organisation:** everyone, for an admin only.
- **Budgets (#5522):** the lens's budgets from Console ▸ Report Policy, each with what its scope
  spent in its day or calendar month (UTC), Warn only or Stop, and where it is: a warning at 80%,
  reached at 100%, and for a Stop budget "New turns stopped until …". A month's budget in US dollars
  under its first warning has a forecast to the end of the month. A project's lens shows the
  project's budgets; the organisation's lens shows the organisation's and every cost centre's to an
  admin, and only their centres' to a holder; Me shows none. The control plane adds them up
  (`UsageReport.budgets`; `budgetUSD` and `monthSpentUSD` stay for a client before #5522, #2057).
  A centre's budget counts its direct spend, not its part of shared overhead.
- **Notices (#5523):** at a budget's warning and at 100%, the people who work on what it covers get
  a notice on every client with the percent used, the amount and currency, when it starts again
  and its holder (the budget's own, else its cost centre's holders). At a Stop budget the prompt
  bar says why it refuses a new turn and who holds the budget. New Session shows the chosen
  project's budget in one line. At 100%, select **Ask for More** on the notice or the Stop budget
  line. Enter the amount in the budget's currency and say why you need it. The line shows the
  request status. `docs/explanation/organisation-policy.md` explains how notices reach each client.
- **Ask for More of a budget (#5528):** when a Stop budget refuses a turn, the chat's Stopped by a
  policy Ask on the Mac, the Remote and the web has two fields, an amount (in the budget's currency)
  and a reason, and **Ask for More** (`policy/askForMore` with `budget` and `amount`). One ask a
  person a budget a day. The budget's holder answers it: the budget's own `holder`, else its cost
  centre's holders, else the admins. A holder answers on the web, under **Asks for More** on
  Reports ▸ Spend (the Reports section shows a count); an admin also on Console ▸ Requests ▸
  Budgets. **Approve** (`policy/raise` with the request and an amount) adds that amount to the
  budget until its period ends (`BudgetStatus.raised`), so a stop it lifts is lifted on every
  machine; **Deny** is `policy/refuseMore`. The person who asked sees the answer on the chat's stop.
  Each ask, approval and refusal is an Audit entry naming the amount, the budget and the person.
  The requests are kept in `v1/policy/requests/` until the budget's period ends (at most 1,000).

There is no group lens (#5278): Reports adds up Me and the organisation only. A saved view of a
group opens as Me and says so.

The Mac and the Remote show the Me scope only, also of the pages below (#2183).

### Spend in the API

`reports/usage` and the Read API return spend by project, epic and feature. Each
breakdown adds up to the spend in its scope, by currency. An empty key means
**Unassigned**. If a day reaches its row limit, the excess goes to **Other**.
The CSV and JSON lines exports include the project and initiative on each charge.

The machine keeps the project and initiative it knew at the time of banking.
Changes to a folder's project, an issue's parent or a feature label apply to
future charges. Older report rows have no epic or feature stamp. They count as
Unassigned in those breakdowns. For project, the control plane uses the
machine's last reported folder mapping for those older rows.

### Spend by cost centre (#5520)

An admin sets the organisation's cost centres and their rules with
`reports/setCostCentres` (the whole set at a time) and reads them with
`reports/costCentres`. A cost centre has an id, a name, an optional `code` (the
finance team's own id), its `holders` (person ids) and `showPeople`. A rule says:
from this UTC day on, the shares of this feature, project or person go to this
centre. An empty centre ends an earlier rule. At most 200 centres and 2,000 rules.

The control plane applies the rules when it reads spend, for each share, on the
share's own day. It tries the share's feature first, then its project, then its
person. A share keeps no centre, so a new rule changes future spend only: moving
a project to another centre from today does not move yesterday's spend.

`reports/usage` and the Read API add `byCostCentre` to the spend breakdown. An
empty key means no cost centre. `shared` spreads overhead and idle spend that has
no centre over the centres by their direct spend in the same period. The empty
key's `shared` is minus what it gave, so `cost` plus `shared` adds up to the same
total. Unassigned spend is never spread.

On the web page, Spend's Organisation lens adds up **By ▸ Cost centre** (#5521): each
centre's Direct, Shared and Total, with No cost centre last. A holder who reads no
centres sees their ids. An admin makes the centres and rules in Settings ▸ Cost Centres
([the Console](console.md#cost-centres)).

A holder who is not an admin has the organisation's scope in `reports/scopes`
(`holderOf` names the centres). In `reports/usage`, `reports/export` and the Read
API it keeps only the shares of the holder's centres, with no Unassigned and no
organisation budget. The rows show no person or machine unless the centre has
`showPeople`. The other reports refuse the organisation's scope to a holder.

### Compute spend (#5525)

Total spend is **AI** plus **Compute**. Compute is a machine's hours at its provider's
list price (`price` in [the machine provider contract](machine-providers.md)), banked by
the control plane, never by a provider's credential on it. Each hour that ended, the
control plane meters every listed, linked machine that has a price: one billed while it
exists is metered also when it is off, and one billed while it runs only when it runs.
It then splits the hour over the machine's own usage of that hour, by working time
(over the whole working time when parallel agents worked more than the hour). Each part
keeps that work's project, epic and feature. The rest is `idle`. Idle keeps the project
when all the hour's work was in one; otherwise it has none, and `byCostCentre` spreads it
by direct spend. The split is done again for the hour before, as a machine sends an
hour's usage after it ends. A machine's compute lines are rows of its own, with `charge.kind`
`compute`, no runtime, no tokens and no working time, under the same hours (7 days) and
days (13 months) as its usage. An hour when the control plane was not running is not
banked. The person's daily budget and the OTLP export count AI only. The web's Spend line
says **AI** and **Compute** when some of the cost is compute, and By ▸ Runtime names its
rows **Compute**.

On a machine, call `usage/spend` with the same range to read its spend breakdown.
For a Lineage total, call `lineage/cost` with node kind `epic` and the full issue
ref, or kind `feature` and the name after `feature:`.

### Monthly statement (#5526)

Reports ▸ Cost ▸ **Statement** is a month's spend for finance (showback). Pick a month (this
month or one of the 12 before it; older records are not kept) and, in the organisation's lens, a
cost centre: **All**, one centre or **No cost centre**. A holder who is not an admin picks only
their own centres. In the Me lens it is one person's spend, by project and epic, so a person on
their own (a contractor) can send it. It works with one person on a Mac too.

The page shows one table a currency (no conversion): the spend by what was bought (**AI** by
provider and runtime, **Compute** by machine, **Seats**, **Corrections**, **Overhead**,
**Unassigned**), then by project and epic, each with a total. Only a cost centre's statement
has a **Shared** column: its part of the overhead and idle spend with no cost centre, spread
by its share of direct spend each day, as in By ▸ Cost centre. A holder gets no Unassigned,
and no person or machine unless the centre has `showPeople`. **Download CSV (FOCUS 1.3)**
saves the lines; **Print or save as PDF** prints the statement alone, for a budget holder to
forward.

A month is open until the 5th day after it (spec #5519): **Open until 5 Dec. Figures can
still change.** After that it says **Closed 5 Dec. Final.** A seat line is final at the close.
The control plane makes the statement from the days it keeps (13 months) each time it is
asked, and keeps no copy (Principle 7).

`reports/statement` takes a `month` (`2006-01`), a `scope` as `reports/usage` does, and, for
the organisation's scope, a `centre` (an id, or empty for no cost centre). It answers the
`tables` and the `csv`.

The CSV is a [FOCUS 1.3](https://focus.finops.org/) Cost and Usage dataset, made with Go's
`encoding/csv` (no Go FOCUS library was found). It has every FOCUS 1.3 column, empty where a
statement has nothing (commitment discounts, capacity reservations, contracts, regions, unit
prices), then ours:

| Column | What it says |
|---|---|
| `BillingAccountId`, `BillingAccountName`, `BillingAccountType` | This control plane's id, the organisation's name, `Organisation` |
| `BillingPeriodStart`, `BillingPeriodEnd` | The month |
| `ChargePeriodStart`, `ChargePeriodEnd` | The UTC day |
| `ChargeCategory`, `ChargeClass`, `ChargeFrequency` | `Usage`, `Usage-Based`; a seat fee is `Recurring`; a correction is `Adjustment`, `Correction`, `One-Time` |
| `ServiceCategory`, `ServiceSubcategory`, `ServiceName` | `AI and Machine Learning`, `Generative AI`, the runtime; or `Compute`, `Virtual Machines`, `Machines` |
| `ServiceProviderName` and the other provider names | The runtime's maker (Anthropic, OpenAI, Google…) or `Machine provider` |
| `ListCost`, `BilledCost`, `EffectiveCost`, `ContractedCost`, `PricingCurrencyEffectiveCost` | The line's amount, in `BillingCurrency` |
| `SubAccountId`, `SubAccountName` | The runtime account, empty for the runtime's own sign-in |
| `ResourceId`, `ResourceName`, `ResourceType` | The machine (`Machine`) |
| `SkuId`, `SkuMeter` | The model, `Tokens` |
| `AllocatedMethodId`, `AllocatedMethodDetails`, `AllocatedResourceId`, `AllocatedTags` | Only on a cost centre's part of a shared line: `shared-by-direct-spend`, its `AllocatedRatio`, the centre |
| `Tags` | `x_Project`, `x_Feature`, `x_Epic`, `x_CostCentre` |
| `x_Method` | `direct`, `overhead`, `idle`, `unassigned` or `other` |
| `x_WorkNode`, `x_Project`, `x_ProjectName`, `x_Feature`, `x_Epic` | The work, as banked |
| `x_CostCentre` | The share's cost centre on its day |
| `x_Basis` | `reported`, `estimated`, `seat-spread` or `idle` |
| `x_Kind` | `ai`, `compute` or `seat` |
| `x_PersonId`, `x_Folder`, `x_Runtime`, `x_Workflow`, `x_Tokens` | Who, where, which runtime and workflow, and the tokens |
| `x_CostClass` | Empty for now: build or run has no source yet |

`scripts/focus-validator.sh` checks the CSV with the FinOps Foundation's
[FOCUS validator](https://github.com/finopsfoundation/focus_validator) (`focus-validator`
2.2.1, MIT) against FOCUS 1.3. Two of its 1.3 rules are wrong for every dataset with no
capacity reservation or SKU price, and the test lists them (`validatorBug`).

## Reports ▸ Outcomes and Time, on the web page

Two more pages of Reports (#2019), with the same scopes, ranges and **By** as Spend:

- **Outcomes** (R2): what the agents shipped. Each line says the pull and merge requests
  merged of those opened, the reverts, the cost of each merged one, the mean time from the
  agent's start to the merge, and the sessions. The largest number merged comes first.
- **Time** (R3): where the agents' time goes. Each line says the share of the time the
  agents waited for a person, the waits and the length of the middle one, and the time
  working. The most waiting comes first.
- **A pull or merge request counts** when an agent made it on its own branch (a worktree's
  branch) and the machine heard of it: a workflow or a wait on `pr.opened` or `pr.merged`
  from the GitHub or GitLab server. Thus two machines that hear the same repository count it
  once, and a person's own pull requests do not count. A revert is one whose title starts
  with "Revert".
- **A wait** is a question, a form or a permission that waits for its person in a turn. It
  counts once, in the hour it began, by its whole length: under 1 minute, 1 to 5, 5 to 15,
  15 to 60, 1 to 4 hours, or longer. The middle wait is the bucket it falls in.
- **A machine from before #2019** sends no counts, so its rows count as nothing done.

## Reports ▸ Runtimes, Adoption and Workflows, on the web page

Three more pages of Reports (#2019), with the same scopes:

- **Runtimes** (R4): which runtime earns its cost. By Runtime first. Each line says the
  cost, the pull requests merged, the cost of each merged one, the sessions that failed
  and their share, and the turns not priced. The largest cost comes first. A session fails
  when it ends in an error that nobody chose (`agent.failed`).
- **Adoption** (R5): each week (Monday, UTC), newest first: the active people, the
  sessions a person, and the runtimes and workflows in use. A person is active in a week
  when one of their machines, or a bot's, ran a turn.
- **Workflows** (R6): each workflow's runs (`workflow.ran`), its failed runs (its agent
  ended in an error), the cost of a run and the time working a run. By Workflow first. The
  most failed runs come first. By Person shows each bot's runs under its name.

## Reports ▸ Output ▸ Delivery: cost per delivered item (#5527)

Use **Through month** and **Months** to select one, three or six calendar months (UTC).
Group by project, feature, epic or cost centre. Admins and cost centre holders can filter
to a centre they can see. In the organisation lens a holder sees only their own centres.
The Me lens shows personal figures without baseline comparisons.

- **Cost per merged PR** divides the cost of its recorded work shares by the number of
  distinct merged PRs with shares. **Cost per closed issue** does the same for closed issues.
  The merge or close date puts the item in a month. The date of each share selects the
  cost centre rule. A PR or issue with shares in two groups counts once in each group
  and once in the total. Each group includes only its own shares.
- **Baseline.** In Console ▸ Report Policy an admin sets the first and last UTC day
  for a cost centre. The comparison uses the same method for that period. When you select
  a centre, each group uses its figures for that centre. With all centres selected, each
  cost centre row uses its own baseline. The report compares each currency separately.
- **Coverage.** A missing price gives an *At least* figure and no percentage comparison.
  A PR sample under five has no percentage comparison. The report excludes unassigned
  work, shared overhead, shares with no recorded completion, and seat prices spread at
  report time. The excluded spend shown is from the selected months. Earlier periods
  can have missing data because the spend and Lineage stores keep a limited history.

## Reports ▸ Delivery, Forecast and Estimates, on the web page (#2351, #4528, #5280)

Planning until #5280, Value before #4528: three pages from `reports/value` now. **Delivery** (under
Output) is what the work cost and delivered: the headline, waste, lead time, all in, unlinked, the
DORA figures and the issues and releases, with **Builds** and **Environments** under it. **Forecast**
(under Plan) is what comes next and What if. **Estimates** (under Plan) is how the estimates and
forecasts scored. A saved view's page is still `value` on the wire and opens Delivery, and an old
`#/reports/value`, `#/reports/value/builds` or `#/reports/value/delivery` opens its new place. The cost part: from the cost on the links (#2350). The control
plane adds up the nodes that the scope's machines send (`v1/lineage/<host>.json`); the
machines' copies of one node add up, as each banked its own turns.

- **The headline:** the cost of the work on issues and pull requests, the PRs merged, and
  the cost per merged PR (that cost by the PRs merged, waste included).
- **Waste:** the PRs closed without a merge and the merged reverts, and the failed CI rounds.
- **Lead time:** the median of the issues' lead times, each from the first work on the issue
  or its PRs (`firstAt`) to its last PR merged (`endedAt`).
- **All in** (#4524): the work and the turns with no issue or PR together, with the overhead
  ratio of the last 14 days.
- **Unlinked:** the turns with no issue or PR.
- **Delivery** (#4555, epic #4551): a row of cards for each repo the scope merged most in (at
  most 3, the most merges first), over the 4 weeks to now, whatever the range: lead time for
  changes, deployment frequency, change failure rate, failed deployment recovery time, rework
  rate, flow efficiency, the approval wait (with the share of PRs that waited) and CI time to
  green (with the failed rounds a PR). Each card has the 4-week figure, what it is made from,
  a line of the 4 weeks and, for the four DORA keys, DORA 2024's band. The bands come from
  teams of people, and agents merge many small PRs, so they are a reference, not a grade.
  The control plane works them out with `lineage.DeliveryOf` (the definitions are in
  `LineageDelivery` in `Packages/Wire/schema`) over the scope's nodes, with each
  release tag's time from its links (`v1/lineage-graph/<host>/links.json`). They follow the
  scope and the Report Policy, and are never a person's.
- **What comes next** (#4528), from `lineage/forecast` (#4526) on the person's own machines,
  whatever the scope: each weekly allowance's burn (when it runs out at this pace, or that it
  lasts to the reset; the newest reading from any machine), what a week and a month cost at the
  window's pace with the loaded figure beside it, each level's service level (P50 and P85
  cycle time), and when each open epic of the scope lands (P50 and P85, with its estimate to
  complete, direct and all in). The spend, service levels and epics are from this Mac when it
  has landings, else the machine with the most. `specs/4533-forecasting/spec.md` has the method.
- **What if** (#4531): a lane limit (1 to 10) and each runtime's share of the working hours
  (0% to 100%, the others share the rest), sent as `whatIf` to every machine's
  `lineage/forecast`, so every date, spend, burn and estimate to complete above is the
  what-if's. Under them, what the window ran with (`assumes`: the issues in flight in an
  average hour and at most, and each runtime's share and cost an hour) and what the picks moved
  (`whatIf`). A lane limit moves the dates and the dollars; a mix moves the dollars only. A
  what-if is never kept or scored.
- **How the estimates and forecasts scored** (#3561, #4525, #4528): the estimates' error, how
  often their P10–P90 range held, the landing date's error, and how often the epics' kept
  landing forecasts held their P50 and P85 dates (`forecastScore`, over the epics whose last PR
  merged in the range).
- **Issues and Releases:** each one's cost (its own and its PRs'), how its PRs ended, its
  waste and lead time, the most costly first, at most 100 each. Milestones went with #3878. On the Mac a GitHub one is a
  link.
- **The range:** a node counts when it last changed in the range, with all of its cost: a
  node's total is not kept by the day.

## Reports ▸ Saved Views, on the web page

- **Save View…** on each page of Reports keeps its scope, range and **By** under a name
  (#2019, R8). At most 50 a person.
- **Saved Views** lists them, each with **Open** (the page, its scope, range and By),
  **Copy Digest** (its numbers as a few lines of text: what was spent, the pull requests
  merged and their cost, the workflows with failed runs, the middle wait and the sessions
  that failed; a browser that refuses the clipboard is told so, #2263) and **Delete…**, which
  asks first (#2262).
- **A view is the person's own.** Nobody else sees it. A view of a scope the person no
  longer sees opens nothing: `reports/usage` checks the scope each time.
- **The control plane keeps them** in one object a person, `v1/reports/views/<user>.json`.
- **Not yet:** sending a digest each week by email or to a chat channel.

## What a machine sends

- **Each machine keeps a graph of the work** (#2348): links from a session to the issue it
  works on, the PRs it opens, and more, in `<root>/lineage.jsonl`. It keeps an ended link
  90 days and at most 20,000 links. `specs/2348-lineage/spec.md` says the rest.
- **Cost goes on the links** (#2350). When a turn's cost, tokens or time are banked, the
  machine banks them under the issues and PRs the session works on then, split evenly. A
  helper with no links of its own banks under its parent's. A turn with no link stays on
  its session. Each node's total is in `<root>/lineage-cost.json`, at most 5,000 nodes, 90
  days after the last change. `lineage/cost` adds them up to a PR, an issue (with the PRs
  that fix it), a release or a project, with the waste: the PRs closed without a merge
  and the merged reverts. The nodes that changed go with each `usage/rollup` (`work`).
- **A merged pull request can say what it cost** (#2352). When the folder's
  `.agents/folder.json` says `prCostComment` (`tokens` or `cost`; off is the default), the
  machine that hears `pr.merged` comments on the PR with the cost of the PR and the issues
  it fixes: cost, tokens, sessions, agent time, wait time and failed CI rounds. It edits
  that one comment when more is banked on them, for 30 days. The person's own `gh` or
  `glab` posts it. Project Settings ▸ General ▸ Cost on pull requests on the Mac, and the folder's
  **Cost on Pull Requests…** on the web page, set it.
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
- **The cost centres** (#5520): one file, `v1/reports/cost-centres.json`, at most 512 KiB.
- **The person is the machine's owner** (#994). Each machine belongs to one user. A row of
  a machine that was removed has no person. Only an admin sees it.

## Who sees what

- **The Cost page's Reports pane** shows your own machines, also for an admin, and says
  "Your machines" (#2071).
- **Reports ▸ Spend** on the web page names its scope: your machines or everyone's. Only an admin sees everyone's.

## Methods

- `reports/usage` with a range: `day` (the last 24 hours, by the hour), `week`, `month` or
  `threeMonths` (the last 7, 30 or 90 days, by the day). It gives the rows, oldest first.
- `reports/export` with a range and a format: `csv` (the default) or `jsonl`. The CSV has
  a cost column for each currency, such as `costUSD`, then `workflow` and the counts
  (`sessions`, `failedSessions`, `prsOpened`, `prsMerged`, `prsReverted`, `mergeSeconds`,
  `waits`, `workflowRuns`, `workflowFailures`; blank from a machine before #2019).

- `reports/value` (#2351) with a range and a scope: Reports ▸ Delivery, Forecast and Estimates (`ReportValue`), with
  `forecastScore` and `openEpics` (#4528), and `delivery` (#4555): a `ReportDelivery` a repo.
- `reports/costCentres` and `reports/setCostCentres` (#5520): the organisation's cost
  centres and their dated rules. Admins only.
- `reports/statement` (#5526) with a month, a scope and, for the organisation, a centre: the
  month's statement and its FOCUS CSV ([Monthly statement](#monthly-statement-5526)).
- `reports/views`, `reports/saveView` (a view with no `id` is new) and `reports/deleteView`
  (#2019): the caller's saved views.

## Reading the reports from another tool

### The read API

A BI tool reads the organisation's reports over HTTPS with a token an admin made in
Console ▸ Read API (#2019):

```sh
curl -H "Authorization: Bearer agread_…" \
  "https://control.example.com/v1/read/reports?range=month&format=csv"
```

- `range` is `day`, `week`, `month` (the default) or `threeMonths`, as for `reports/usage`.
- `format` is `json` (the default, the same answer as `reports/usage`), `csv` or `jsonl`
  (the same as `reports/export`).
- `report=delivery` (#4555) reads Reports ▸ Delivery's DORA figures instead, in JSON only:
  `{"delivery": [ReportDelivery, …]}`, a repo each.
- `report=statement` (#5526) reads a month's statement: `month=2026-11` (last month when
  absent), `centre=<id>` for one cost centre (`centre=` alone for no cost centre) and
  `project=<id>` for a project. `format=csv` is the FOCUS CSV; `json`, the default, is
  `reports/statement`'s answer. Finance can pull it on a schedule.
- **A token reads these reports and nothing else.** It opens no socket and calls no
  method.
- **The control plane keeps only the token's SHA-256.** The value is shown once.
- **Each token asks at most 30 times a minute.** Past that, the answer is 429 with
  `Retry-After`.
- **A token stops** when an admin revokes it, or when the admin who made it is no longer
  an admin. At most 10 tokens are live, and 50 are kept, revoked ones too.

### OpenCost

Run the Agent Loops plugin in the OpenCost pod. Make a Read API token for the plugin
in **Console ▸ Read API** on a control plane that serves the charge report.

1. Build the executable for the architecture of the OpenCost pod. For Linux on amd64,
   run this command from the Agent Loops checkout:

   ```sh
   GOOS=linux GOARCH=amd64 Go/scripts/go.sh build -trimpath \
     -o out/agentloops.ocplugin.linux.amd64 ./cmd/agentloops-ocplugin
   ```

   For arm64, replace both instances of `amd64` with `arm64`. Add the executable
   to the pod's plugin binary directory. OpenCost uses `/opt/opencost/plugin/bin` by default.
2. Mount `agentloops_config.json` from a Kubernetes Secret in OpenCost's plugin config
   directory. The default is `/opt/opencost/plugin/config`. Use the HTTPS address shown in
   **Console ▸ Read API**. Each plugin instance sends one billing currency. The default is USD.

   ```json
   {
     "url": "https://control.example.com/v1/read/reports",
     "token": "agread_…",
     "currency": "USD"
   }
   ```

3. Set `CUSTOM_COST_ENABLED=true` in the OpenCost container and roll out the deployment.
   With Helm, you can set this variable through `opencost.exporter.extraEnv` and add the
   executable and Secret mounts with `extraVolumes` and `opencost.exporter.extraVolumeMounts`.
4. Query `/customCost/total?window=today&aggregate=domain,resourceType,resourceName`
   on OpenCost. The domain is `agentloops`. Use the default blended cost type to include
   both reported and estimated AI spend and compute at list price. The resource name
   shows the allocation.
   The plugin response also supplies the FOCUS tags `x_Project`, `x_Feature`,
   `x_Epic` and `x_CostCentre`.

The plugin requests `/v1/read/reports?report=charges` with a bearer token and
`start`, `end`, `resolution` and `currency` query parameters. The UTC window includes
the start and excludes the end. Use RFC 3339 timestamps on hour or day boundaries,
according to the resolution (`hour` or `day`). The window can span up to 400 days.
Agent Loops keeps hourly data for seven days and daily data for 13 months.
OpenCost has its own retention settings.

The report resolves each charge's cost centre on the date of the charge. It includes AI
usage, the allocation of configured seat fees, and machine provider compute (#5525,
#8671). A compute line has `kind` `compute` and the service `compute`. It is a machine's
hour at its provider's list price, split over the work on the machine by project, feature,
epic and cost centre (`basis` `list-price`, list and effective cost, no billed cost). The
rest of the hour is its own line with `basis` `idle`. A compute line is never part of an AI
line of the same hour. In OpenCost, compute has the service category `Compute`, and an idle
line's resource name has `idle` after the service.

### OTLP metrics

agents-control sends today's figures to an OpenTelemetry collector over OTLP/HTTP (JSON)
when `OTEL_EXPORTER_OTLP_ENDPOINT` is set. It is off by default.

| Variable | What it does |
|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | The collector. The exporter sends to it with `/v1/metrics` added. |
| `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` | The full URL, in place of the one above. |
| `OTEL_EXPORTER_OTLP_HEADERS` | Headers as `key=value,key=value` (values URL-encoded), such as `authorization=Bearer%20…`. |
| `OTEL_METRIC_EXPORT_INTERVAL` | Milliseconds between sends: 300000 (5 minutes) by default, 60000 at least. |

Each metric is a cumulative sum that starts at midnight UTC, by runtime:
`agents.cost` (by currency), `agents.tokens` (by kind), `agents.turns`,
`agents.sessions` (ended or failed), `agents.pull_requests` (opened, merged, reverted),
`agents.workflow.runs` (succeeded or failed) and `agents.time` (working or waiting, in
seconds). The delivery figures (#4555) are gauges, the organisation's over the 4 weeks to now,
by `repo`: `agents.delivery.lead_time`, `agents.delivery.recovery_time`,
`agents.delivery.approval_wait` and `agents.delivery.ci_time_to_green` (the median, in
seconds), `agents.delivery.deployment_frequency` (releases a week),
`agents.delivery.change_failure_rate`, `agents.delivery.rework_rate` and
`agents.delivery.flow_efficiency` (0 to 1). A figure made from none sends no point. The token use is
also sent with OpenTelemetry's GenAI names (#5556), pinned to
[semantic conventions 1.41.0](https://github.com/open-telemetry/semantic-conventions/blob/v1.41.0/docs/gen-ai/gen-ai-metrics.md)
(the scope's `schemaUrl` says so): the histogram `gen_ai.client.token.usage`, each point
today's turns (count) and tokens (sum), by `gen_ai.provider.name` (`anthropic` for
Claude, `openai` for Codex, `gcp.gemini`, `x_ai` for Grok, else the runtime's id),
`gen_ai.token.type` (`input`, `output`, and `cache_read` for the cache reads, a value of
ours) and `runtime`, with `gen_ai.operation.name` `invoke_agent`. The GenAI conventions are
still experimental: 1.41.0 is the last release with this metric before they moved to their
own repository, whose v0.1.0 replaces it. `gen_ai.request.model` is not sent yet (a report
row has no model; the charge line, #5531, will), and there is no GenAI cost name, so
`agents.cost` is the only cost. No person, folder or machine is named. Console ▸ Read API shows where the
exporter sends and how its last send went. For the control plane's own health, use the
Prometheus metrics (`AGENTS_CONTROL_METRICS`, #2176).

## See also

- [The Console](console.md): Report Policy and the organisation's budget.

- [Events](events.md): the audit, which says who did what.
