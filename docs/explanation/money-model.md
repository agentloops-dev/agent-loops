---
diataxis: explanation
description: Who pays for agents and how their costs are priced and allocated.
---

# The money model

The customer pays the AI provider for API use and subscriptions. The customer also
pays the machine provider for compute, or runs agents on their own machines. The
Dragon Rider control plane is free. The [product direction](direction.md#money)
describes where a paid hosted service could fit.

## What the amounts mean

| Amount | How Dragon Rider gets it |
| --- | --- |
| Reported AI cost | The runtime reports a price for the turn. |
| Estimated AI cost | If a runtime reports only tokens and the model is in the price table, Dragon Rider can estimate the charge from the tokens. |
| Seat spread | An admin supplies a monthly price in US dollars per runtime. Reports allocate the price for each person who used the runtime that month. Reports divide the price evenly across the days in the month and weight each day's usage shares by tokens. A day with no use has an idle share. |
| Compute cost | The control plane meters linked machines that have a price from their provider. It uses the provider's hourly list price and billing rule. A machine billed while it exists can cost money while it is off. |
| Unpriced usage | Where pricing is missing, Spend can show **Not priced** and **At least**. These totals cover the part with a price. |

The monthly statement is for internal cost reporting. It keeps currencies separate.
An estimate, a configured seat price and a compute list price can differ from the
provider's invoice.

## How the allocation works

At the time the machine records usage, it saves the project, epic and feature it knows
for the work. If a session has several work links, its shares split evenly across the
links. A helper can inherit its parent's links. Changes to an assignment apply to
future charges. Missing stamps show as **Unassigned** in the related breakdown.

Compute follows the same work dimensions. The control plane divides an hour's compute
cost by the work done in that hour, using agent working time. The unused part is idle.
It keeps the project if all the work in the hour was for one project.
See [Compute spend](../reference/reports.md#compute-spend-5525).

A cost centre is resolved when the report reads a charge. The rule in effect on the
charge's UTC day wins in this order: feature, project, person. A rule can also send the
charge to **No cost centre**. This lets finance change a cost centre from a specified
date and keeps the charge's project, epic and feature stamps.

The allocation key for shared cost is each centre's proportion of direct spend.
Overhead and idle cost with no centre are distributed in proportion to direct spend
in the report period. The monthly statement makes that split by day. For example, if
one centre accounts for 75% of the direct spend used for the split, it receives 75%
of the shared cost. Unassigned work remains unassigned. The allocation distributes
the same spend across centres.

See [Show what agents cost to finance](../how-to/show-what-agents-cost-to-finance.md)
for budgets and statements, and [Reports](../reference/reports.md) for the API and exports.
