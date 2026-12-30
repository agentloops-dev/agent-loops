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
| Compute cost | The control plane meters linked machines that have a price from their provider. It uses the provider's hourly list price and billing rule. A machine billed while it exists can cost money while it is off. |
| Unpriced usage | Where pricing is missing, Spend can show **Not priced** and **At least**. These totals cover the part with a price. |

Spend keeps currencies separate. An estimate and a compute list price can differ from
the provider's invoice.

## How the allocation works

At the time the machine records usage, it saves the project, epic and feature it knows
for the work. If a session has several work links, its shares split evenly across the
links. A helper can inherit its parent's links. Changes to an assignment apply to
future charges. Missing stamps show as **Unassigned** in the related breakdown.

Compute follows the same work dimensions. The control plane divides an hour's compute
cost by the work done in that hour, using agent working time. The unused part is idle.
It keeps the project if all the work in the hour was for one project.
See [Compute spend](../reference/reports.md#compute-spend-5525).

Cost centres, seat prices, budgets, spending limits, the monthly statement, the read API,
OpenCost and the OTLP export were removed in #10654, and the hosted service's paid plan
through Stripe in #10729; each issue says how to bring its part back.

See [Reports](../reference/reports.md) for the API and exports.
