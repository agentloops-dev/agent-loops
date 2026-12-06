---
diataxis: how-to
devices: [web]
description: Allocate agent spend, review budgets and send a monthly statement to finance.
---

# Show what agents cost to finance

Use Reports on the web to review what each cost centre spent and send finance a monthly
statement. An organisation admin sets the allocation rules, seat prices and budgets.
A budget holder can review the spend they have access to and answer requests for more.

## Set up cost centres and budgets

1. In **Settings ▸ Cost Centres**, add each centre. Use the code that finance uses for it.
   Add its holders and choose whether they can see each person's spend.
2. Add a rule for each project or person and set its start date in UTC. Check the date:
   a rule with a date in the past can change the allocation of spend from that date.
   An admin can also set feature rules through the API. See [Cost Centres](../reference/console.md#cost-centres).
3. In **Console ▸ Report Policy**, enter the monthly seat price in US dollars for each
   runtime you pay for by seat. Save the prices.
4. On the same page, add a daily or monthly budget for the organisation, a project or a
   cost centre. Choose **Warn only** or **Stop** and save. A cost centre's budget uses
   its direct spend. The shared column of its report is separate.

## Review the charges and answer requests

1. Open **Reports ▸ Cost ▸ Spend**. In the organisation lens, select **By ▸ Cost centre**.
   Check **Direct**, **Shared**, **Total** and **No cost centre**. Use **By ▸ Project**,
   **Feature** or **Epic** to check where the work was charged. Read **Estimated**,
   **Seat spread** and **Not priced** with the amounts. See [The money model](../explanation/money-model.md).
2. Check the budget status. The default warning is at 80%, and the budget is reached at
   100%. The notice gives the amount, currency, reset time and holder. A reached **Stop**
   budget prevents new turns in its scope until the period resets or an increase lifts
   the stop.
3. At 100%, an engineer can select **Ask for More** from the notice, the session's
   budget line or the policy stop in chat. They enter an amount in the budget currency
   and a reason. A holder opens **Asks for More** in Spend, then approves an amount or
   denies the request. Admins can also answer in **Console ▸ Requests ▸ Budgets**.
   An approved increase lasts until the current period ends.

Engineers can check their own spend by runtime, project, feature or epic on the Mac
or Remote Cost page, or in the web Spend report with the **Me** lens. New Session shows
where work will be charged. Use **Charge to…** in the session menu to update the charge
for future work. See [See usage, cost and time](see-usage-cost-and-time.md).

## Send the monthly statement

1. Open **Reports ▸ Cost ▸ Statement**. Select the month and cost centre. An admin can
   also select **All** or **No cost centre**. Holders can select their own centres.
   Use **Me** for a statement of your own spend by project and epic.
2. Check the totals for each currency. Review AI, compute, seats, corrections, overhead
   and unassigned spend. A centre's statement also shows its share of overhead and idle
   spend. While the statement shows **Open**, the figures can change. The close date
   shown is the fifth day of the next month.
3. Select **Download CSV (FOCUS 1.3)** for finance's cost tools, or **Print or save as
   PDF** for a copy to send to the budget holder. Compare the statement with provider
   invoices before using it for reconciliation. See [Monthly statement](../reference/reports.md#monthly-statement-5526).

Cost per delivered item against a baseline is pending (#5527).

## Send costs or metrics to another tool

- Use the [OpenCost plugin](../reference/reports.md#opencost) to bring AI, seats and
  provider compute into OpenCost with project, feature, epic and cost centre tags.
- Use [OTLP metrics](../reference/reports.md#otlp-metrics) to send daily usage to an
  OpenTelemetry collector. Token use is available as `gen_ai.client.token.usage` as
  well as `agents.tokens`. AI cost is available as `agents.cost`.
