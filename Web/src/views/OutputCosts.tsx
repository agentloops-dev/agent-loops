import { useEffect } from "preact/hooks";
import { useSignal } from "@preact/signals";
import { failedWords } from "../model/console";
import { money } from "../model/limits";
import { scopeKey } from "../model/reports";
import type { Store } from "../model/store";
import type { OutputCounts, OutputQuery, OutputReport, OutputRow, ReportScope } from "../protocol/generated";
import { routeHash } from "../route";
import { CallFailed } from "../wire/link";
import { MessageBanner } from "./MessageKinds";

const dimensions: ReadonlyArray<[OutputQuery["by"], string]> = [
  ["centre", "Cost centre"], ["project", "Project"], ["feature", "Feature"], ["epic", "Epic"],
];

function countOf(counts: OutputCounts, pr: boolean) {
  return pr ? counts.merged : counts.closed;
}

function costOf(counts: OutputCounts, pr: boolean) {
  return pr ? counts.prCost : counts.issueCost;
}

function amounts(cost: Record<string, number>, atLeast: boolean, divide = 1) {
  const values = Object.keys(cost).sort().map((currency) => money(cost[currency]! / divide, currency));
  return values.length ? `${atLeast ? "At least " : ""}${values.join(" · ")}` : "—";
}

function ratio(counts: OutputCounts, pr: boolean) {
  const count = countOf(counts, pr);
  return count ? amounts(costOf(counts, pr), pr ? counts.prUnpriced : counts.issueUnpriced, count) : "—";
}

const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });

function comparison(row: OutputRow, pr: boolean) {
  const { current, baseline } = row;
  if (!baseline) return "—";
  const count = countOf(current, pr);
  const previousCount = countOf(baseline, pr);
  if (!count || !previousCount) return "—";
  if (pr && (count < 5 || previousCount < 5)) return "Too few PRs";
  if (pr ? current.prUnpriced || baseline.prUnpriced : current.issueUnpriced || baseline.issueUnpriced) return "Price incomplete";
  const before = costOf(baseline, pr);
  const changes = Object.entries(costOf(current, pr)).sort(([a], [b]) => a.localeCompare(b)).flatMap(([currency, cost]) => {
    const previous = before[currency];
    if (previous === undefined || previous <= 0) return [];
    const change = cost / count / (previous / previousCount) - 1;
    return [change === 0 ? `${currency}: Same` :
      `${currency}: ${percent.format(Math.abs(change))} ${change < 0 ? "under" : "over"}`];
  });
  return changes.join(" · ") || "—";
}

function periodWords(row: OutputRow) {
  return row.period ? `${row.period.from} to ${row.period.through}` : "—";
}

function baselineCell(row: OutputRow, pr: boolean) {
  const change = comparison(row, pr);
  return <td>{row.baseline ? ratio(row.baseline, pr) : "—"}
    {change !== "—" && <div class="quiet small">{change}</div>}
  </td>;
}

function outputFields(row: OutputRow, compare: boolean) {
  return <>
    <td>{row.current.merged}</td>
    <td class={row.current.merged < 5 ? "quiet" : ""}>{ratio(row.current, true)}</td>
    {compare && baselineCell(row, true)}
    <td>{row.current.closed}</td>
    <td>{ratio(row.current, false)}</td>
    {compare && baselineCell(row, false)}
  </>;
}

function outputRows(report: OutputReport, group: string, compare: boolean) {
  return <>
    <div class="data-table-wrap" role="region" aria-label="Cost per delivered item" tabIndex={0}>
      <table class="data-table console-table">
        <thead><tr>
          <th scope="col">{group}</th>
          <th scope="col">Merged PRs</th><th scope="col">Cost per PR</th>
          {compare && <th scope="col">PR baseline and change</th>}
          <th scope="col">Closed issues</th><th scope="col">Cost per issue</th>
          {compare && <th scope="col">Issue baseline and change</th>}
        </tr></thead>
        <tbody>
          <tr><th scope="row">Total
            {report.summary.period && <div class="quiet small">{periodWords(report.summary)}</div>}
          </th>{outputFields(report.summary, compare)}</tr>
          {report.groups.map((row) => <tr key={row.key}><th scope="row">{row.name}
            {row.period && <div class="quiet small">{periodWords(row)}</div>}
          </th>{outputFields(row, compare)}</tr>)}
        </tbody>
      </table>
    </div>
    {report.months.length > 1 && <div class="data-table-wrap" role="region" aria-label="Cost by month" tabIndex={0}>
      <table class="data-table console-table">
        <thead><tr>
          <th scope="col">Month (UTC)</th><th scope="col">Merged PRs</th><th scope="col">Cost per PR</th>
          <th scope="col">Closed issues</th><th scope="col">Cost per issue</th>
        </tr></thead>
        <tbody>{report.months.map(({ key, current }) => <tr key={key}>
          <th scope="row">{key}</th><td>{current.merged}</td><td>{ratio(current, true)}</td>
          <td>{current.closed}</td><td>{ratio(current, false)}</td>
        </tr>)}</tbody>
      </table>
    </div>}
  </>;
}

export function OutputCosts({ store, scope, admin, down }: { store: Store; scope: ReportScope; admin: boolean; down: boolean }) {
  const now = new Date();
  const latest = now.toISOString().slice(0, 7);
  const first = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 7)).toISOString().slice(0, 7);
  const month = useSignal(latest);
  const months = useSignal(1);
  const centre = useSignal("");
  const by = useSignal<OutputQuery["by"]>(scope.kind === "org" ? "centre" : "project");
  const report = useSignal<OutputReport | null>(null);
  const centres = useSignal<OutputReport["centres"]>([]);
  const problem = useSignal("");
  const unsupported = useSignal(false);
  useEffect(() => {
    if (down) return;
    let active = true;
    const ask: OutputQuery = { scope, month: month.value, months: months.value, by: by.value,
      ...(centre.value ? { centre: centre.value } : {}) };
    report.value = null;
    problem.value = "";
    void store.link.call("reports/output", ask).then((result) => {
      if (!active) return;
      report.value = result;
      centres.value = result.centres;
      unsupported.value = false;
    }, (error: unknown) => {
      if (!active) return;
      unsupported.value = error instanceof CallFailed && error.code === -32601;
      problem.value = failedWords(error);
    });
    return () => { active = false; };
  }, [store, down, scopeKey(scope), month.value, months.value, by.value, centre.value]);
  if (unsupported.value) return null;
  const shown = report.value;
  const hasBaseline = shown?.summary.period || shown?.groups.some((row) => row.period);
  return <section aria-labelledby="output-cost-heading">
    <h3 id="output-cost-heading">Cost per delivered item</h3>
    <div class="reports-head">
      <label>Through month <input type="month" value={month.value} min={first} max={latest} onChange={(event) => {
        const value = event.currentTarget.value;
        if (value >= first && value <= latest) month.value = value;
      }} /></label>
      <label>Months <select value={months.value} onChange={(event) => { months.value = Number(event.currentTarget.value); }}>
        <option value={1}>1 month</option><option value={3}>3 months</option><option value={6}>6 months</option>
      </select></label>
      {centres.value.length > 0 && scope.kind !== "me" && <label>Cost centre <select value={centre.value}
        onChange={(event) => { centre.value = event.currentTarget.value; }}>
        <option value="">All centres</option>
        {centres.value.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
      </select></label>}
      <label>By <select value={by.value} onChange={(event) => {
        const picked = dimensions.find(([value]) => value === event.currentTarget.value);
        if (picked) by.value = picked[0];
      }}>
        {dimensions.filter(([value]) => value !== "centre" || scope.kind === "org" || centres.value.length > 0)
          .map(([value, name]) => <option key={value} value={value}>{name}</option>)}
      </select></label>
    </div>
    {problem.value && <MessageBanner tone="failure">{problem.value}</MessageBanner>}
    {!shown && !problem.value && <p class="hint" role="status">Loading cost per delivered item…</p>}
    {shown && <>
      {shown.summary.current.merged === 0 && <p class="hint">No pull requests merged in this range. No ratio.</p>}
      {shown.summary.current.merged > 0 && shown.summary.current.merged < 5 &&
        <p class="hint">{shown.summary.current.merged} merged PRs. Too few for a baseline comparison.</p>}
      {shown.summary.current.closed === 0 && <p class="hint">No issues closed in this range. No ratio.</p>}
      {scope.kind !== "me" && !hasBaseline && <p class="hint">No baseline set.
        {admin && <> Set one in <a href={routeHash({ nav: "settings", section: "reportPolicy" })}>Report Policy</a>.</>}</p>}
      {outputRows(shown, dimensions.find(([value]) => value === by.value)?.[1] ?? "Group", scope.kind !== "me")}
      <p class="quiet small">Excluded spend in these months: {amounts(shown.excluded, shown.excludedUnpriced)}.</p>
    </>}
    <p class="quiet small">Each cost uses recorded work shares for items that merged or closed in these UTC months.
      Each item counts once in each group where it has a share. The total counts it once across all groups.
      The report keeps currencies separate. It excludes shared overhead, unassigned work, work without a recorded merge or close, and seat allocations calculated at report time.
      Earlier baseline periods can have no retained records. Baseline dates use UTC.</p>
  </section>;
}
