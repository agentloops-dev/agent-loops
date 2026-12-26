// Cost ▸ Reports (#1811), as the window's and the Remote's ReportsPane: usage, cost and time by
// person, project, folder, machine and runtime, added up on the control plane from what each machine
// sends each hour. Cost ▸ Reports shows the caller's own machines (Me, #2071); Reports ▸ Spend
// has a scope, Me or the organisation, and names it.
import { BudgetAsks } from "./BudgetAsks";
import { useEffect, useMemo, useRef } from "preact/hooks";
import { useReadWhenUp } from "../model/linkReads";
import { signal, useSignal } from "@preact/signals";
import { go, replace, route, routeHash, usageAsked } from "../route";
import { hasPage } from "../model/work";
import type { Store } from "../model/store";
import type { BudgetStatus, CostCentre, FeatureUsage, LineageForecast, ReportDelivery, LineageForecastAssumes, LineageForecastWhatIfEffect, MachineRef, ReportFormat, ReportPage, ReportRange, ReportRow, ReportScope, ReportScopeOption, ReportValue, ReportValueRow, ReportView,
  UsageReport } from "../protocol/generated";
import { CallFailed } from "../wire/link";
import { adoption, adoptionLine, rangeAsked, barCaption, adoptionNote, budgetStatusWords, budgetWords, dimensionTitle, empty, exportName, groupViewNote, isGroupView, line, meNote,
  basisNote, memberNote, noOutcomes, noWorkflows, outcomeLine, outcomeTotals, outcomesNote, rangeSpan, ranges, reportTotals, runtimeLine,
  runtimesNote, sameScope, spendBarCaption, tokensBarCaption, scopeKey, lensAsked, lensQuery, dimensionsFor, spendDimensions, scopeNote, share, timeLine, timeNote, utcNote, waitingShare, weekTitle, workflowLine,
  workflowRows, workflowsNote, deleteViewWords, digestText, noCopy, noViews, noViewsHere, viewBy, viewWords, viewsNote } from "../model/reports";
import type { OutcomeGroup, OutcomeOrder, ReportDimension, ReportGroup, ReportMetric } from "../model/reports";
import { featureLine, featureUnused, featuresNote, mergeFeatures, noFeatures } from "../model/features";
import { hostAnswers } from "../model/capabilities";
import {
  estimateCoverageLine, estimateErrorLine, estimateLandsAtLine, leadLine, noValue, noValueHere, nodeName, rowLine,
  unlinkedLine, valueHeadline, valueNote, wasteLine,
} from "../model/value";
import { assumesLine, burnLine, burnRuntime, laneOptions, loadedLine, mergeBurns, mixOptions, nextNote, noNext,
  noNextHere, noNextOffline, noScores, serviceLevelLine, spendLines, whatIfLines, whatIfNote, whatIfOf } from "../model/planning";
import { deliveryCards, deliveryNote, noDelivery, repoTitle, sparkPath } from "../model/delivery";
import { deploysQuery } from "../model/deploys";
import { chooseRange, rangeOffered, reportRange } from "../model/reportRange";
import { buildsLinkQuery } from "../model/builds";
import { Capability } from "../protocol/capabilities.generated";
import { storesID, type Section } from "../model/console";
import { costTabs, usagePaneTitle, usagePanesOf } from "../model/nav";
import { ActivityPageView } from "./Activity";
import { dailyLimit, dailyLimitTitle, inReportTabs, tabScope } from "../model/reportTabs";
import { MultiplierPage } from "./Multiplier";
import { Choice } from "./Choice";
import { StoreSizesPage } from "./StoreSizes";
import { ask } from "./MessageKinds";
import { OutputCosts } from "./OutputCosts";
import { DataTable } from "./DataTable";
import { StatementPane } from "./Statement";
import { addCentreLink, amountWords, centreIDsNote, centreTotals, sharedKey } from "../model/costCentres";
import type { CentreTotal } from "../model/costCentres";

function sentence(error: unknown): string {
  if (error instanceof CallFailed) {
    // A control plane before #1811 keeps no reports.
    return error.code === -32601 ? "This control plane keeps no reports. Update it to see them." : error.message;
  }
  return "The control plane can’t be reached.";
}

/** The report of a range and scope, asked again when either changes, and the words of a call that failed.
 * A late answer to an earlier range or scope is dropped, and a report is shown only when it answers the
 * range and the scope on screen (#2201). */
function useReport(store: Store, range: ReportRange, scope: ReportScope | undefined) {
  const report = useSignal<UsageReport | null>(null);
  const problem = useSignal<string | null>(null);
  const asked = { range, scope: scope ?? { kind: "me" as const } };
  // The range and scope on screen now, for an answer that comes after they changed.
  const current = useRef(asked);
  current.current = asked;
  const load = async () => {
    const ask = asked;
    try {
      const got = await store.link.call("reports/usage", ask);
      if (ask.range !== current.current.range || !sameScope(ask.scope, current.current.scope)) return;
      report.value = got;
      problem.value = null;
    } catch (error) {
      problem.value = sentence(error);
    }
  };
  useEffect(() => { report.value = null; void load(); }, [range, scope && scopeKey(scope)]);
  const shown = report.value?.range === range && sameScope(report.value.scope, asked.scope) ? report.value : null;
  return { report, problem, shown };
}

/** With no `scope`, the Cost page's pane: the caller's own machines, an admin's too (#2071).
 * `seesMore` says whether reports/scopes offers the caller more than Me; the Cost page's pane asks
 * it itself (#2200). */
export function ReportsPane({ store, runtimeName, scope, seesMore, initial, metric = "cost" }: { store: Store; runtimeName: (id: string) => string;
  scope?: ReportScope | undefined; seesMore?: boolean; initial?: Initial | undefined; metric?: ReportMetric }) {
  const range = useSignal<ReportRange>(initial?.range ?? reportRange.peek());
  const by = useSignal<ReportDimension>(initial?.by ?? (metric === "cost" ? "runtime" : "person"));
  const { problem, shown } = useReport(store, range.value, scope);
  const offered = useSignal<boolean>(false);
  const asked = { scope: scope ?? { kind: "me" as const } };
  useEffect(() => {
    if (seesMore !== undefined) return;
    // A control plane before scopes offers Me only.
    void store.link.call("reports/scopes", {}).then((r) => { offered.value = r.scopes.length > 1; }, () => { offered.value = false; });
  }, [seesMore]);
  const more = seesMore ?? offered.value;
  const exportRows = async (format: ReportFormat) => {
    try {
      const got = await store.link.call("reports/export", { range: range.value, format, ...asked });
      const url = URL.createObjectURL(new Blob([got.text], { type: format === "csv" ? "text/csv" : "application/jsonl" }));
      const a = document.createElement("a");
      a.href = url;
      a.download = exportName(range.value, format);
      a.click();
      URL.revokeObjectURL(url);
    } catch (error) {
      problem.value = sentence(error);
    }
  };
  // Spend's organisation lens adds up by cost centre too (#5521), from the answer's spend.byCostCentre.
  const ways = dimensionsFor(scope, metric === "cost" ? spendDimensions : undefined, metric === "cost");
  const way = ways.includes(by.value) ? by.value : ways[0]!;
  const centres = useCentreNames(store, way === "costCentre");
  // Added up once per report and way, not at each draw (#2057).
  const names = store.runtimes.value;
  const totals = useMemo(() => shown ? reportTotals(shown.rows, way, runtimeName, metric) : null, [shown, way, names, metric]);
  const row = (g: ReportGroup, bar: number | null) => (
    <li key={g.id} class={bar === null ? "report-total" : ""}>
      <span class={bar === null ? "strong" : ""}>{g.name}</span>
      <span class="quiet small">{line(g, metric)}{g.id === ":unassigned" && totals &&
        Object.keys(g.cost).sort().map((currency) => {
          const total = totals.total.cost[currency] ?? 0;
          if (total <= 0) return "";
          const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 }).format((g.cost[currency] ?? 0) / total);
          return ` · ${percent}${Object.keys(g.cost).length > 1 ? ` ${currency}` : ""}`;
        }).join("")}</span>
      {bar !== null && <span class="report-bar" aria-hidden="true"><span style={{ /* design-token-ignore inline-style: The bar width follows the reported share. */ width: `${Math.max(1, bar * 100)}%` }} /></span>}
    </li>
  );
  return (
    <div class="reports-pane">
      <div class="reports-head">
        <Choice label="Range" value={range.value} options={ranges.map((r) => [r, rangeSpan[r]] as const)} onPick={(r) => { pickRange(range, r); }} />
        <span class="reports-export">
          <button title="Save the rows of this range as CSV" onClick={() => void exportRows("csv")}>Export CSV</button>
          <button title="Save the rows of this range as JSON lines" onClick={() => void exportRows("jsonl")}>Export JSON lines</button>
          {scope && metric === "cost" && <SaveView store={store} page="spend" scope={scope} range={range.value} by={way} />}
        </span>
      </div>
      <Choice label="By" value={way} options={ways.map((d) => [d, dimensionTitle[d]] as const)} onPick={(d) => { by.value = d; }} />
      <p class="quiet small">{rangeSpan[range.value]}</p>
      {metric === "cost" && scope && shown?.budgets?.map((st) => <BudgetLine key={st.budget.id} status={st} />)}
      {/* A budget's holder answers Ask for More where they read the budget (#5528). */}
      {metric === "cost" && scope && <BudgetAsks store={store} />}
      {metric === "cost" && scope && shown?.budgets === undefined && shown?.budgetUSD !== undefined && shown.monthSpentUSD !== undefined && <Budget spent={shown.monthSpentUSD} budget={shown.budgetUSD} />}
      {problem.value && <p class="hint">{problem.value}</p>}
      {!totals && !problem.value && <p class="hint">Loading…</p>}
      {totals && shown && (
        <>
          {way === "costCentre" ? <CentreTable store={store} rows={centreTotals(shown.spend?.byCostCentre, centres.value ?? [])}
            named={centres.value !== null} /> : totals.groups.length === 0 ? <p class="hint">{empty}</p> : (
            <ul class="report-list">
              {row(totals.total, null)}
              {totals.groups.map((g) => row(g, share(totals, g)))}
            </ul>
          )}
          {way !== "costCentre" && totals.groups.length > 0 && <p class="quiet small">{metric === "tokens" ? tokensBarCaption : spendBarCaption}</p>}
          {metric === "cost" && basisNote(totals.total) && <p class="quiet small">{basisNote(totals.total)}</p>}
          <p class="quiet small">{`${note(shown, scope, more)} ${utcNote}`}</p>
        </>
      )}
    </div>
  );
}

/** The organisation's cost centres, to name By ▸ Cost centre's rows: null when the caller may not read them
 * (a holder who is not an admin sees ids) or the control plane has none. */
function useCentreNames(store: Store, wanted: boolean) {
  const centres = useSignal<CostCentre[] | null>(null);
  useEffect(() => {
    if (!wanted || !store.planeHas(Capability.reportsCostCentres1)) return;
    void store.link.call("reports/costCentres", {}).then((c) => { centres.value = c.centres; }, () => { centres.value = null; });
  }, [wanted]);
  return centres;
}

/** Spend ▸ By ▸ Cost centre (#5521): each centre's direct spend, the shared cost it takes, and the two;
 * No cost centre last, so the totals add up. */
function CentreTable({ store, rows, named }: { store: Store; rows: CentreTotal[]; named: boolean }) {
  const onlyNone = rows.every((r) => r.id === "");
  return (
    <>
      {rows.length === 0 ? <p class="hint">{empty}</p> : (
        <DataTable id="spend-centres" label="Spend by cost centre" rows={rows} rowKey={(r) => r.id} order={{ column: "total", dir: "desc" }}
          empty={empty} columns={[
            { id: "name", title: "Cost centre", sort: (r) => r.name, cell: (r) => <span class={r.id === "" ? "quiet" : "strong"}>{r.name}</span> },
            { id: "direct", title: "Direct", num: true, first: "desc", sort: (r) => Object.values(r.direct)[0] ?? 0, cell: (r) => amountWords(r.direct) },
            { id: "shared", title: "Shared", num: true, first: "desc", sort: (r) => Object.values(r.shared)[0] ?? 0, cell: (r) => amountWords(r.shared) },
            { id: "total", title: "Total", num: true, first: "desc", sort: (r) => Object.values(r.total)[0] ?? 0, cell: (r) => <span class="strong">{amountWords(r.total)}</span> },
          ]} />
      )}
      <p class="quiet small">{sharedKey}</p>
      {onlyNone && store.people.value?.admin && <p class="quiet small"><a href="#/settings/costCentres">{addCentreLink}</a></p>}
      {!named && !onlyNone && <p class="quiet small">{centreIDsNote}</p>}
    </>
  );
}

/** Whose machines the report is of, named from the answer's scope (#2201); Reports ▸ Spend is
 * named only to someone it offers more than Me (#2200). */
function note(shown: UsageReport, scope: ReportScope | undefined, more: boolean): string {
  if (!scope) return meNote(more);
  const of = shown.scope ?? scope;
  if (of.kind === "me" && !more) return memberNote;
  return scopeNote(of);
}

type CountsKind = "outcomes" | "time" | "runtimes" | "workflows";

/** How each page of counts adds up, sorts, says and draws its groups. */
const countsPages: Record<CountsKind, { order: OutcomeOrder; by: ReportDimension; words: (g: OutcomeGroup) => string; note: string; caption: string;
  none: string; rows: (rows: readonly ReportRow[]) => readonly ReportRow[]; nothing: (t: OutcomeGroup) => boolean;
  bar: (g: OutcomeGroup, most: OutcomeGroup[]) => number }> = {
  outcomes: { order: "merged", by: "person", words: outcomeLine, note: outcomesNote, caption: barCaption.outcomes, none: noOutcomes, rows: (r) => r,
    nothing: (t) => t.sessions + t.opened === 0, bar: (g, all) => fraction(g.merged, Math.max(0, ...all.map((x) => x.merged))) },
  time: { order: "waiting", by: "person", words: timeLine, note: timeNote, caption: barCaption.time, none: empty, rows: (r) => r,
    nothing: (t) => t.workingSeconds + t.waitingSeconds === 0, bar: (g) => waitingShare(g) },
  runtimes: { order: "cost", by: "runtime", words: runtimeLine, note: runtimesNote, caption: barCaption.runtimes, none: empty, rows: (r) => r,
    nothing: (t) => t.turns + t.sessions === 0, bar: (g, all) => fraction(costOf(g), Math.max(0, ...all.map(costOf))) },
  workflows: { order: "failing", by: "workflow", words: workflowLine, note: workflowsNote, caption: barCaption.workflows, none: noWorkflows, rows: workflowRows,
    nothing: (t) => t.runs + t.turns === 0, bar: (g) => fraction(g.runFailures, g.runs) },
};

const fraction = (part: number, all: number) => all > 0 ? part / all : 0;
const costOf = (g: OutcomeGroup) => Object.values(g.cost)[0] ?? 0;

/** What a saved view opens a page with. */
interface Initial { range: ReportRange; by?: ReportDimension | undefined }

/** The saved view to open, set by Reports ▸ Saved Views and read by the page it names (#2019). */
const opened = signal<ReportView | null>(null);

/** Save View…: keeps the page's scope, range and way to add up under a name, for the caller (#2019). */
function SaveView({ store, page, scope, range, by }: { store: Store; page: ReportPage; scope: ReportScope; range: ReportRange;
  by?: ReportDimension }) {
  const naming = useSignal(false);
  const name = useSignal("");
  const said = useSignal<string | null>(null);
  const save = async () => {
    try {
      await store.link.call("reports/saveView", { id: "", name: name.value, page, scope, range, ...(by ? { by } : {}) });
      said.value = "Saved. It is in Reports ▸ Saved Views.";
      naming.value = false;
      name.value = "";
    } catch (error) {
      said.value = error instanceof CallFailed && error.code === -32601 ? noViewsHere : sentence(error);
    }
  };
  if (!naming.value) {
    return (
      <span class="reports-export">
        <button title="Keep this page’s scope, range and way to add up under a name" onClick={() => { naming.value = true; said.value = null; }}>Save View…</button>
        {said.value && <span class="quiet small">{said.value}</span>}
      </span>
    );
  }
  return (
    <form class="reports-export" onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <input aria-label="View name" placeholder="Monday digest" maxLength={80} value={name.value} autoFocus
        onInput={(e) => { name.value = (e.target as HTMLInputElement).value; }} />
      <button type="submit" disabled={name.value.trim() === ""}>Save</button>
      <button type="button" onClick={() => { naming.value = false; }}>Cancel</button>
      {said.value && <span class="hint">{said.value}</span>}
    </form>
  );
}

/** Reports ▸ Saved Views (R8), #2019: the caller's saved views, each to open, copy as a digest or delete. */
function SavedPage({ store, scopes }: { store: Store; scopes: readonly ReportScopeOption[] }) {
  const views = useSignal<ReportView[] | null>(null);
  const problem = useSignal<string | null>(null);
  const copied = useSignal<string | null>(null);
  const failed = (error: unknown) => {
    problem.value = error instanceof CallFailed && error.code === -32601 ? noViewsHere : sentence(error);
  };
  useEffect(() => {
    store.link.call("reports/views", {}).then((r) => { views.value = r.views; }, (e: unknown) => { views.value = []; failed(e); });
  }, []);
  const scopeName = (v: ReportView) => isGroupView(v) ? "Me" : scopes.find((o) => scopeKey(o.scope) === scopeKey(v.scope))?.name ?? "A scope you no longer see";
  const open = (v: ReportView) => {
    opened.value = v;
    go({ nav: "reports", section: viewSection(v.page) });
  };
  const digest = async (v: ReportView) => {
    const text = store.link.call("reports/usage", { range: v.range, scope: isGroupView(v) ? { kind: "me" } : v.scope }).then((r) => digestText(v, scopeName(v), r));
    try {
      // Safari refuses a write that comes after an await (#2263): give the clipboard the promise of the text at once.
      if (typeof ClipboardItem !== "undefined" && navigator.clipboard.write) {
        await navigator.clipboard.write([new ClipboardItem({ "text/plain": text.then((t) => new Blob([t], { type: "text/plain" })) })]);
      } else {
        await navigator.clipboard.writeText(await text);
      }
      copied.value = v.id;
    } catch {
      // A failed call says why; a refused write is not the control plane's fault.
      const asked = await text.then(() => null, (e: unknown) => e ?? new Error());
      if (asked) failed(asked);
      else problem.value = noCopy;
    }
  };
  const remove = async (v: ReportView) => {
    if (!await ask(deleteViewWords(v.name))) return;
    try {
      views.value = (await store.link.call("reports/deleteView", { id: v.id })).views;
    } catch (error) {
      failed(error);
    }
  };
  return (
    <div class="reports-pane">
      {problem.value && <p class="hint">{problem.value}</p>}
      {views.value === null && !problem.value && <p class="hint">Loading…</p>}
      {views.value?.length === 0 && !problem.value && <p class="hint">{noViews}</p>}
      {views.value && views.value.length > 0 && (
        <ul class="report-list">
          {views.value.map((v) => (
            <li key={v.id}>
              <span class="strong">{v.name}</span>
              <span class="quiet small">{viewWords(v, scopeName(v))}</span>
              <span class="reports-export">
                <button onClick={() => open(v)}>Open</button>
                <button title="Copy this view’s numbers as text" onClick={() => void digest(v)}>{copied.value === v.id ? "Copied" : "Copy Digest"}</button>
                <button class="destructive" onClick={() => void remove(v)}>Delete…</button>
              </span>
            </li>
          ))}
        </ul>
      )}
      <p class="quiet small">{viewsNote}</p>
    </div>
  );
}

/** The page a saved view opens (#5280): Planning's views ("value" on the wire) open Delivery, its first part. */
export function viewSection(page: ReportPage): string {
  return page === "value" ? "delivery" : page;
}

/** The Me lens's own part of Spend, Time and Outcomes (#5280): what was Reports ▸ Usage (#956, #4598), Activity's Cost,
 * Tokens, Time and Velocity, the pane of each that the page repeats, from the person's own machines; and on Outcomes the
 * Multiplier (#3990), which was a page of its own. */
function YoursPart({ store, section }: { store: Store; section: string }) {
  const panes = usagePanesOf(section);
  const asked = usageAsked.peek();
  const pane = useSignal(asked && panes.includes(asked) ? asked : panes[0]);
  if (!pane.value) return null;
  return (
    <section class="report-yours" aria-label="On your machines">
      <h2 class="section-head">On your machines</h2>
      {section === "outcomes" && <MultiplierPage store={store} inReports />}
      {panes.length > 1 && (
        <div class="tabs" role="tablist" aria-label="Show">
          {panes.map((p) => (
            <button key={p} role="tab" aria-selected={pane.value === p} class={pane.value === p ? "on" : ""}
              onClick={() => { pane.value = p; usageAsked.value = undefined; }}>{usagePaneTitle[p]}</button>
          ))}
        </div>
      )}
      <div class="usage-pane"><ActivityPageView key={pane.value} store={store} page={pane.value} inReport /></div>
    </section>
  );
}

/** A picked range is every report's (#10522). An address that named another range drops it, so a reload keeps the pick. */
function pickRange(range: { value: ReportRange }, picked: ReportRange) {
  range.value = picked;
  chooseRange(picked);
  const at = route.peek();
  if (!rangeAsked(at.query)) return;
  const q = new URLSearchParams(at.query);
  q.delete("range");
  replace({ ...at, query: q.toString().replace(/%3A/g, ":") || undefined });
}

function RangePicker({ range, from = 0 }: { range: { value: ReportRange }; from?: number }) {
  return (
    <Choice label="Range" value={range.value} options={ranges.slice(from).map((r) => [r, rangeSpan[r]] as const)} onPick={(r) => { pickRange(range, r); }} />
  );
}

/** Reports ▸ Outcomes (R2), Time (R3), Runtimes (R4) and Workflows (R6), #2019: what the agents did,
 * from the counts each machine adds to its rows. */
function CountsPane({ store, runtimeName, scope, kind, initial }: { store: Store; runtimeName: (id: string) => string; scope: ReportScope | undefined;
  kind: CountsKind; initial?: Initial | undefined }) {
  const page = countsPages[kind];
  const range = useSignal<ReportRange>(initial?.range ?? reportRange.peek());
  const by = useSignal<ReportDimension>(initial?.by ?? page.by);
  const { problem, shown } = useReport(store, range.value, scope);
  const ways = kind === "workflows" ? ["workflow" as const, ...dimensionsFor(scope)] : dimensionsFor(scope);
  const way = ways.includes(by.value) ? by.value : ways[0]!;
  const names = store.runtimes.value;
  const totals = useMemo(() => shown ? outcomeTotals(page.rows(shown.rows), way, page.order, runtimeName) : null,
    [shown, way, names, kind]);
  const row = (g: OutcomeGroup, total: boolean) => (
    <li key={g.id} class={total ? "report-total" : ""}>
      <span class={total ? "strong" : ""}>{g.name}</span>
      <span class="quiet small">{page.words(g)}</span>
      {!total && totals && <span class="report-bar" aria-hidden="true"><span style={{ /* design-token-ignore inline-style: The bar width follows the group share. */ width: `${Math.max(1, page.bar(g, totals.groups) * 100)}%` }} /></span>}
    </li>
  );
  return (
    <div class="reports-pane">
      <div class="reports-head">
        <RangePicker range={range} />
        {scope && <SaveView store={store} page={kind} scope={scope} range={range.value} by={way} />}
      </div>
      <Choice label="By" value={way} options={ways.map((d) => [d, dimensionTitle[d]] as const)} onPick={(d) => { by.value = d; }} />
      <p class="quiet small">{rangeSpan[range.value]}</p>
      {problem.value && <p class="hint">{problem.value}</p>}
      {!totals && !problem.value && <p class="hint">Loading…</p>}
      {totals && shown && (
        <>
          {page.nothing(totals.total) ? <p class="hint">{page.none}</p> : (
            <ul class="report-list">
              {row(totals.total, true)}
              {totals.groups.map((g) => row(g, false))}
            </ul>
          )}
          {!page.nothing(totals.total) && <p class="quiet small">{page.caption}</p>}
          <p class="quiet small">{page.note}</p>
          {scope && <p class="quiet small">{`${scopeNote(scope)} ${utcNote}`}</p>}
        </>
      )}
    </div>
  );
}

/** Reports ▸ Adoption (R5), #2019: each week's active people, sessions, runtimes and workflows in use. */
function AdoptionPane({ store, scope, initial }: { store: Store; scope: ReportScope | undefined; initial?: Initial | undefined }) {
  const range = useSignal<ReportRange>(initial?.range ?? rangeOffered(reportRange.peek(), ranges.slice(1)));
  const { problem, shown } = useReport(store, range.value, scope);
  const weeks = useMemo(() => shown ? adoption(shown.rows) : null, [shown]);
  return (
    <div class="reports-pane">
      <div class="reports-head">
        <RangePicker range={range} from={1} />
        {scope && <SaveView store={store} page="adoption" scope={scope} range={range.value} />}
      </div>
      <p class="quiet small">{rangeSpan[range.value]}</p>
      {problem.value && <p class="hint">{problem.value}</p>}
      {!weeks && !problem.value && <p class="hint">Loading…</p>}
      {weeks && shown && (
        <>
          {weeks.length === 0 ? <p class="hint">{empty}</p> : (
            <ul class="report-list">
              {weeks.map((w) => (
                <li key={w.week}>
                  <span>{weekTitle(w.week)}</span>
                  <span class="quiet small">{adoptionLine(w)}</span>
                </li>
              ))}
            </ul>
          )}
          <p class="quiet small">{adoptionNote}</p>
          {scope && <p class="quiet small">{scopeNote(scope)}</p>}
        </>
      )}
    </div>
  );
}

/** Planning's three pages since #5280 (were Reports ▸ Planning, #4528; Value before, #2351), each from reports/value. */
type ValuePart = "delivery" | "forecast" | "estimates";

/** Reports ▸ Output ▸ Delivery, ▸ Plan ▸ Forecast and ▸ Plan ▸ Estimates (#5280), from the machines' lineage nodes as
 * reports/value adds them up. Delivery: what the work cost and delivered (cost per merged pull request, all in beside it,
 * waste and lead time), the DORA figures of each repo (#4555), then each issue and release (#3023), the most costly first.
 * Forecast: what comes next, from lineage/forecast (#4526): the burn against each allowance, the spend at this pace, the
 * service levels, and What if (#4531). Estimates: how the estimates scored. */
function ValuePane({ store, scope, part, initial, admin, down }: { store: Store; scope: ReportScope | undefined; part: ValuePart;
  initial?: Initial | undefined; admin: boolean; down: boolean }) {
  const range = useSignal<ReportRange>(initial?.range ?? reportRange.peek());
  const value = useSignal<ReportValue | null>(null);
  const problem = useSignal<string | null>(null);
  const asked = { range: range.value, scope: scope ?? { kind: "me" as const } };
  const current = useRef(asked);
  current.current = asked;
  useEffect(() => {
    value.value = null;
    const ask = asked;
    store.link.call("reports/value", ask).then((got) => {
      if (ask.range !== current.current.range || !sameScope(ask.scope, current.current.scope)) return;
      value.value = got;
      problem.value = null;
    }, (error: unknown) => {
      problem.value = error instanceof CallFailed && error.code === -32601 ? noValueHere : sentence(error);
    });
  }, [range.value, scope && scopeKey(scope)]);
  const shown = value.value?.range === range.value && sameScope(value.value.scope, asked.scope) ? value.value : null;
  // An issue or a release opens its Work page (#3088), its lineage and its forge's link there.
  const row = (r: ReportValueRow) => {
    const n = r.node;
    return (
      <li key={n.ref}>
        {hasPage(n) ? <a href={routeHash({ nav: "work", section: n.kind, item: n.ref })}>{nodeName(n)}</a> : <span>{nodeName(n)}</span>}
        <span class="quiet small">{rowLine(r)}</span>
      </li>
    );
  };
  const lead = shown && leadLine(shown);
  const loaded = shown && loadedLine(shown);
  const unlinked = shown && unlinkedLine(shown);
  const estimates = shown && estimateErrorLine(shown);
  const coverage = shown && estimateCoverageLine(shown);
  const landsAt = shown && estimateLandsAtLine(shown);
  const empty = shown && shown.issues.length === 0 && shown.prsMerged + shown.prsClosed === 0;
  return (
    <div class="reports-pane">
      {part === "delivery" && <OutputCosts store={store} scope={asked.scope} admin={admin} down={down} />}
      {/* What comes next is the machines' last 14 days, whatever the range: Forecast has none to pick. */}
      {part !== "forecast" && (
        <div class="reports-head">
          <RangePicker range={range} />
          {/* A saved view's page is still "value" on the wire: it opens Delivery (viewSection). */}
          {scope && part === "delivery" && <SaveView store={store} page="value" scope={scope} range={range.value} />}
        </div>
      )}
      {part !== "forecast" && <p class="quiet small">{rangeSpan[range.value]}</p>}
      {problem.value && <p class="hint">{problem.value}</p>}
      {!shown && !problem.value && part !== "forecast" && <p class="hint">Loading…</p>}
      {part === "delivery" && <>
        {empty && <p class="hint">{noValue}</p>}
        {shown && !empty && (
          <ul class="report-list">
            <li class="report-total"><span class="strong">{valueHeadline(shown)}</span><span class="quiet small">{wasteLine(shown)}</span></li>
            {loaded && <li><span>{loaded}</span></li>}
            {lead && <li><span>{lead}</span></li>}
            {unlinked && <li><span class="quiet">{unlinked}</span></li>}
          </ul>
        )}
        {shown?.delivery && <DeliveryPart delivery={shown.delivery} range={range.value} />}
        {shown && !empty && shown.issues.length > 0 && <h3>Issues</h3>}
        {shown && !empty && shown.issues.length > 0 && <ul class="report-list">{shown.issues.map(row)}</ul>}
        {shown && !empty && shown.releases.length > 0 && <h3>Releases</h3>}
        {shown && !empty && shown.releases.length > 0 && <ul class="report-list">{shown.releases.map(row)}</ul>}
        {shown?.limited && <p class="quiet small">The 100 most costly of each.</p>}
        <p class="quiet small">{valueNote}</p>
      </>}
      {part === "forecast" && <NextPart store={store} />}
      {part === "estimates" && shown && <>
        {!estimates && <p class="hint">{noScores}</p>}
        {estimates && (
          <ul class="report-list">
            <li><span>{estimates}</span></li>
            {coverage && <li><span class="quiet small">{coverage}</span></li>}
            {landsAt && <li><span class="quiet small">{landsAt}</span></li>}
          </ul>
        )}
      </>}
      {scope && <p class="quiet small">{scopeNote(scope)}</p>}
    </div>
  );
}

/** Reports ▸ Delivery's DORA row (#4555; was Planning's): a card a figure for each repo the scope merged most in, with its
 * 4-week figure, a line of its weeks and DORA 2024's band where one exists. A repo's name heads its row only when
 * there are more than one. */
function DeliveryPart({ delivery, range }: { delivery: readonly ReportDelivery[]; range: ReportRange }) {
  return (
    <>
      <h3>DORA figures</h3>
      {delivery.length === 0 && <p class="hint">{noDelivery}</p>}
      {delivery.map((d) => (
        <section key={d.repo} class="delivery-repo">
          {delivery.length > 1 && <h4>{repoTitle(d.repo)}</h4>}
          <ul class="delivery-cards">
            {deliveryCards(d.figures).map((c) => {
              const path = sparkPath(c.weeks, 96, 20);
              return (
                <li key={c.key} class="delivery-card">
                  <span class="quiet small">{c.title}</span>
                  <span class="delivery-value strong">{c.value}</span>
                  {path ? (
                    <svg class="delivery-spark" viewBox="-1 -1 98 22" width="98" height="22" role="img" aria-label={`${c.title}, the last 4 weeks`}>
                      <path d={path} />
                    </svg>
                  ) : <span class="delivery-spark" aria-hidden="true" />}
                  <span class="quiet small">{c.detail}</span>
                  {c.band && <span class="delivery-band">{`DORA: ${c.band}`}</span>}
                  {/* The way in to Builds (#5178, spec 5166 board 4 note 5), with the card's repo and the range. */}
                  {c.key === "ciTimeToGreen" && (
                    <a class="small" href={routeHash({ nav: "reports", section: "delivery", item: "builds", query: buildsLinkQuery(d.repo, range) })}>Build trends ›</a>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      ))}
      {delivery.length > 0 && <p class="quiet small">{deliveryNote}</p>}
      {/* The figures of each environment, from the deploys themselves (#5245, spec 5239 board 5). */}
      <p class="small"><a href={routeHash({ nav: "reports", section: "delivery", item: "environments", query: deploysQuery({ range: range === "day" ? "week" : range, tier: "production" }) })}>The DORA figures of each environment ›</a></p>
    </>
  );
}

/** Reports ▸ Forecast (#5280; was what comes next on Reports ▸ Planning, #4528), from lineage/forecast on the person's own machines: each
 * allowance's burn, the newest reading of it from any machine; the spend and the service levels of the machine with
 * the most landings (this Mac first). What if (#4531): a lane limit
 * and a runtime mix, asked of every machine, move the figures; the mix to pick from is the main machine's. */
function NextPart({ store }: { store: Store }) {
  const answering = store.hosts.value.filter((h) => hostAnswers(h.state));
  const hosts = answering.filter((h) => store.has(h.id, Capability.lineageForecast1)).map((h) => h.id);
  const all = useSignal<{ host: MachineRef; forecast: LineageForecast }[] | null>(null);
  const names = runtimeNameIn(store);
  // The what-if's picks: "" is as the window ran. assumes is what the window ran with, from the first answer.
  const lanes = useSignal("");
  const mix = useSignal<Record<string, string>>({});
  const assumes = useSignal<LineageForecastAssumes | undefined>(undefined);
  const whatIf = whatIfOf(lanes.value, mix.value, assumes.value);
  const whatIfKey = JSON.stringify(whatIf ?? null);
  // Read once the link is open, and again when it opens again or the lock changes (#7056).
  const up = store.readsUp.value;
  useEffect(() => {
    if (up === null) return;
    let live = true;
    // A new what-if keeps the figures on screen until its answer comes.
    const ask = whatIf ? { whatIf } : {};
    // Every machine's forecast in one call to the control plane (#5592).
    const asked = new Set<string>(hosts);
    void store.link.call("lineage/forecastAll", ask).then((all) => all.forecasts, () => [])
      .then((got) => {
        if (!live) return;
        const answers = got.filter((g) => asked.has(g.machine)).map((g) => ({ host: g.machine, forecast: g.forecast }));
        all.value = answers;
        const main = mainForecast(answers, store.macHostID.value);
        if (!main) return;
        if (!assumes.value) assumes.value = main.forecast.assumes;
      });
    return () => { live = false; };
  }, [hosts.join(" "), whatIfKey, up]);
  if (hosts.length === 0) return <p class="hint">{answering.length === 0 ? noNextOffline : noNextHere}</p>;
  if (all.value === null) return <p class="hint">Loading…</p>;
  const main = mainForecast(all.value, store.macHostID.value);
  const burns = mergeBurns(all.value.map((a) => a.forecast));
  const spend = main ? spendLines(main.forecast) : [];
  const levels = main?.forecast.serviceLevels ?? [];
  return (
    <>
      {burns.length === 0 && spend.length === 0 && levels.length === 0 && <p class="hint">{noNext}</p>}
      {(burns.length > 0 || spend.length > 0) && (
        <ul class="report-list">
          {burns.map((b) => <li key={b.credentialKey}><span>{burnLine(b, names(burnRuntime(b)))}</span></li>)}
          {spend.map((line) => <li key={line}><span class="quiet">{line}</span></li>)}
        </ul>
      )}
      {levels.length > 0 && <h4>Service levels</h4>}
      {levels.length > 0 && <ul class="report-list">{levels.map((l) => <li key={l.level}><span>{serviceLevelLine(l)}</span></li>)}</ul>}
      {assumes.value && main && (
        <WhatIfPart assumes={assumes.value} windowDays={main.forecast.windowDays} effect={main.forecast.whatIf} names={names}
          lanes={lanes.value} mix={mix.value} onLanes={(v) => { lanes.value = v; }} onMix={(runtime, v) => { mix.value = { ...mix.value, [runtime]: v }; }} />
      )}
      <p class="quiet small">{nextNote}</p>
    </>
  );
}

/** What if (#4531): the lane limit and each runtime's share, what the window ran with, and what the picks moved. */
function WhatIfPart({ assumes, windowDays, effect, names, lanes, mix, onLanes, onMix }: {
  assumes: LineageForecastAssumes; windowDays: number; effect: LineageForecastWhatIfEffect | undefined; names: (runtime: string) => string;
  lanes: string; mix: Record<string, string>; onLanes: (v: string) => void; onMix: (runtime: string, v: string) => void;
}) {
  return (
    <>
      <h4>What if</h4>
      <div class="report-whatif">
        <Choice label="Lanes" value={lanes} options={laneOptions(assumes)} onPick={onLanes} />
        {assumes.runtimes.length > 1 && assumes.runtimes.map((r) => (
          <Choice key={r.runtime} label={names(r.runtime)} value={mix[r.runtime] ?? ""} onPick={(v) => onMix(r.runtime, v)}
            options={mixOptions(r.share, effect?.mix && !mix[r.runtime] ? effect.mix[r.runtime] ?? 0 : undefined)} />
        ))}
      </div>
      <ul class="report-list">
        <li><span class="quiet small">{assumesLine(assumes, windowDays, names)}</span></li>
        {effect && whatIfLines(effect, assumes).map((line) => <li key={line}><span>{line}</span></li>)}
      </ul>
      {effect && <p class="quiet small">{whatIfNote}</p>}
    </>
  );
}

/** The machine whose forecast the page shows: this Mac when it has landings, else the one with the most. */
function mainForecast<T extends { host: MachineRef; forecast: LineageForecast }>(answers: readonly T[], mac: string | null | undefined): T | undefined {
  const here = answers.find((a) => a.host === mac && a.forecast.landings > 0);
  return here ?? [...answers].sort((a, b) => b.forecast.landings - a.forecast.landings)[0];
}

/** Status ▸ Features (#2165; Reports ▸ Features until #5280), as the window's: which methods the clients and agents called on the
 * person's own machines, from each machine's counts added up, the least used first. The counts stay
 * on the machines, so it has no scope. */
function FeaturesPane({ store }: { store: Store }) {
  const usage = useSignal<FeatureUsage | null>(null);
  const hosts = store.hosts.value.filter((h) => hostAnswers(h.state)).map((h) => h.id);
  // Every machine's counts in one call to the control plane (#5592), once the link is open (#7056).
  useReadWhenUp(store, hosts.join(" "), {
    read: () => {
      const asked = new Set<string>(hosts);
      return store.link.call("reports/featuresAll", {}).then((all) => all.usage, () => [])
        .then((all) => mergeFeatures(all.filter((u) => asked.has(u.machine)).map((u) => u.usage)));
    },
    take: (got) => { usage.value = got; },
    clear: () => { usage.value = null; },
  });
  const shown = usage.value;
  return (
    <div class="reports-pane">
      {shown && <p class="quiet small">{featuresNote(shown)}</p>}
      {!shown && <p class="hint">Loading…</p>}
      {shown && (shown.features.length === 0 ? <p class="hint">{noFeatures}</p> : (
        <ul class="report-list">
          {shown.features.map((f) => (
            <li key={f.method}>
              <span><code>{f.method}</code>{f.quarter === 0 && <span class="report-unused small"> {featureUnused}</span>}</span>
              <span class="quiet small">{featureLine(f, shown.days)}</span>
            </li>
          ))}
        </ul>
      ))}
    </div>
  );
}

/** A runtime's name, from the first host that knows it. */
export function runtimeNameIn(store: Store) {
  return (id: string) => Object.values(store.runtimes.value).map((list) => list.find((s) => s.runtime.id === id)?.runtime.name)
    .find((name) => name) || id;
}

/** This month's spend against the scope's budget, with a forecast to the month's end (#1804). The
 * control plane adds the month up (#2057). */
function Budget({ spent, budget }: { spent: number; budget: number }) {
  const used = Math.min(1, budget > 0 ? spent / budget : 0);
  return (
    <div class="report-budget">
      <span class="strong">{budgetWords(spent, budget)}</span>
      <span class={`report-bar${used >= 1 ? " over" : ""}`} aria-hidden="true"><span style={{ /* design-token-ignore inline-style: The bar width follows the allowance used. */ width: `${Math.max(1, used * 100)}%` }} /></span>
    </div>
  );
}

/** A budget of the lens (#5522): what its scope spent in its period against it, Warn only or Stop, and the
 * warning it is at. A control plane before #5522 sends only the organisation's (Budget). */
function BudgetLine({ status }: { status: BudgetStatus }) {
  const used = Math.min(1, status.budget.amount > 0 ? status.spent / status.budget.amount : 0);
  const tone = status.state === "reached" ? " over" : status.state === "warning" ? " warning" : "";
  return (
    <div class="report-budget">
      <span class="strong">{budgetStatusWords(status)}</span>
      <span class={`report-bar${tone}`} aria-hidden="true"><span style={{ /* design-token-ignore inline-style: The bar width follows the budget used. */ width: `${Math.max(1, used * 100)}%` }} /></span>
    </div>
  );
}

/** The lens bar's lens, named for the page's title: "Spend · Project Agents" (#5279). Set by the page, read by the frame. */
export const lensName = signal<string | undefined>(undefined);
/** The lens the person last chose, which stays when they go to another page (#5279). */
const lastLens = signal<ReportScope>({ kind: "me" });

/** One lens bar at the top of every page of Reports (#5279): Me · Project ▾ · Organisation. Below 760 it is one menu. */
function LensBar({ options, current, onPick }: { options: readonly ReportScopeOption[]; current: string; onPick: (scope: ReportScope) => void }) {
  const at = (key: string) => options.find((o) => scopeKey(o.scope) === key)?.scope;
  const projects = options.filter((o) => o.scope.kind === "project");
  const me = options.find((o) => o.scope.kind === "me");
  const org = options.find((o) => o.scope.kind === "org");
  const onProject = current.startsWith("project:");
  const words = options.find((o) => scopeKey(o.scope) === current);
  return (
    <div class="lens-bar" role="group" aria-label="Lens">
      <span class="lens-wide">
        <span class="choice-name">Lens</span>
        {me && <button class={`lens-seg${current === "me" ? " on" : ""}`} aria-pressed={current === "me"} onClick={() => onPick(me.scope)}>Me</button>}
        {projects.length > 0 && (
          <label class={`lens-seg lens-project${onProject ? " on" : ""}`}>
            <select aria-label="Project" value={onProject ? current : ""} onChange={(e) => { const next = at((e.currentTarget as HTMLSelectElement).value); if (next) onPick(next); }}>
              {!onProject && <option value="" disabled>Project ▾</option>}
              {projects.map((o) => <option key={scopeKey(o.scope)} value={scopeKey(o.scope)}>{onProject ? `Project: ${o.name}` : o.name}</option>)}
            </select>
          </label>
        )}
        {org && <button class={`lens-seg${current === "org" ? " on" : ""}`} aria-pressed={current === "org"} onClick={() => onPick(org.scope)}>Organisation</button>}
      </span>
      <span class="lens-narrow">
        <Choice label="Lens" value={current} options={options.map((o) => [scopeKey(o.scope), o.scope.kind === "project" ? `Project ${o.name}` : o.name] as const)}
          {...(words ? { title: words.name } : {})} onPick={(k) => { const next = at(k); if (next) onPick(next); }} />
      </span>
    </div>
  );
}

/** The daily limit for all projects at the top of Cost (#10254, #8774): the person's, across every project, so the filter does
 * not change it. Nothing with no daily money limit. */
function DailyLimitCard({ store, down }: { store: Store; down: boolean }) {
  useEffect(() => { if (!down) for (const host of store.hosts.value) void store.loadCost(host.id); }, [down, store.hosts.value.map((h) => h.id).join(" ")]);
  const daily = dailyLimit(store.costs.value);
  if (!daily) return null;
  return (
    <section class="daily-limit" aria-label={dailyLimitTitle}>
      <h2 class="section-head">{dailyLimitTitle}</h2>
      <progress aria-label={dailyLimitTitle} max={1} value={daily.used} />
      <p>{daily.value}</p>
      <p class={`quiet small${daily.used >= 0.8 ? " close" : ""}`}>{daily.left}</p>
    </section>
  );
}

/** Velocity, Cycle time and Achievements, Reports' tabs (#10254): the filter's project's, as the Mac's. The reads carry the
 * project (ProjectScopedMethods). */
export function ReportPane({ store, pane }: { store: Store; pane: "velocity" | "cycletime" | "achievements"; down: boolean }) {
  // A new filter is a new page: it reads again for the project (as the Mac's).
  const key = store.shownProject.value ?? "";
  return pane === "achievements" ? <MultiplierPage key={key} store={store} inReports />
    : <ActivityPageView key={key} store={store} page={pane} inReport />;
}

/** The pages with no lens: they are not about the work of a scope. */
const noLens: ReadonlySet<string> = new Set(["saved", "features", storesID]);

const valueParts: Record<ValuePart, true> = { delivery: true, forecast: true, estimates: true };

/** A page of Reports (#1804), the control plane's app beside the Workspace and the Console: Me, a project
 * or the organisation, as reports/scopes offers them (#5279). */
export function ReportsPage({ store, section, down }: { store: Store; section: Section; down: boolean }) {
  const scopes = useSignal<ReportScopeOption[] | null>(null);
  const admin = useSignal(false);
  // The runtimes' names, from each machine that answers.
  useEffect(() => { if (!down) for (const host of store.hosts.value) void store.loadRuntimes(host.id); }, [down]);
  const changes = store.peopleChanges.value;
  useEffect(() => {
    if (down) return;
    // A control plane before scopes: Me, as Cost ▸ Reports has it.
    void store.link.call("reports/scopes", {}).then((r) => { scopes.value = r.scopes; admin.value = r.admin; }, () => { scopes.value = []; admin.value = false; });
  }, [down, changes]);
  // Cost's pages read the filter's project (#10254, #10223): no lens bar, no lens in the address.
  const tabbed = inReportTabs(section.id);
  const setLens = (lens: ReportScope) => {
    if (tabbed) return;
    lastLens.value = lens;
    const r = route.value;
    replace({ ...r, query: lensQuery(r.query, lens) || undefined });
  };
  // A saved view opens its page on its scope, range and way (#2019); the next page opens as before.
  const view = opened.value && viewSection(opened.value.page) === section.id ? opened.value : null;
  useEffect(() => {
    if (view) setLens(isGroupView(view) ? { kind: "me" } : view.scope);
    else if (opened.value && viewSection(opened.value.page) !== section.id) opened.value = null;
  }, [view?.id, section.id]);
  // The lens stays when the person goes to another page: an address with none takes the last one chosen (#5279).
  const named = new URLSearchParams(route.value.query ?? "").has("lens");
  useEffect(() => { if (!tabbed && !named && !view && lastLens.value.kind !== "me" && section.id !== "features" && section.id !== storesID) setLens(lastLens.value); }, [section.id]);
  // Cost's Open Reports on the Mac (#4938) names the range in the address: #/reports/spend?range=month.
  const asked = rangeAsked(route.value.query);
  // The range the address names is every report's from now on (#10522).
  useEffect(() => { if (asked && asked !== reportRange.peek()) chooseRange(asked); }, [asked]);
  const initial = view ? { range: view.range, by: viewBy(view) } : asked ? { range: asked } : undefined;
  const list = scopes.value ?? [];
  const shown = store.shownProject.value;
  const wanted = scopeKey(tabbed ? tabScope(shown) : lensAsked(route.value.query));
  // A lens the person cannot see is not offered: the page shows Me.
  const option = list.find((o) => scopeKey(o.scope) === wanted) ?? list.find((o) => o.scope.kind === "me") ?? list[0];
  useEffect(() => { lensName.value = !tabbed && option?.scope.kind === "project" && section.id !== "features" && section.id !== storesID ? option.name : undefined; return () => { lensName.value = undefined; }; }, [option?.name, option && scopeKey(option.scope)]);
  const bar = !tabbed && !noLens.has(section.id) && list.length > 0;
  const lens = tabbed ? tabScope(shown) : option?.scope;
  return (
    <>
      {bar && <LensBar options={list} current={option ? scopeKey(option.scope) : "me"} onPick={setLens} />}
      {costTabs.some(([id]) => id === section.id) && <DailyLimitCard store={store} down={down} />}
      {costTabs.some(([id]) => id === section.id) && (
        <div class="tabs" role="tablist" aria-label="Cost">
          {costTabs.map(([id, title]) => (
            <button key={id} role="tab" aria-selected={section.id === id} class={section.id === id ? "on" : ""}
              onClick={() => { const { query } = route.value; go({ nav: "reports", section: id, ...query ? { query } : {} }); }}>{title}</button>
          ))}
        </div>
      )}
      {view && isGroupView(view) && <p class="quiet small" role="status">{groupViewNote}</p>}
      {section.id === "features" ? <FeaturesPane store={store} />
        : section.id === storesID ? <StoreSizesPage store={store} down={down} />
        : scopes.value !== null && (section.id === "saved" ? <SavedPage store={store} scopes={list} />
        : section.id in countsPages
        ? <CountsPane key={`${section.id}:${view?.id ?? ""}:${wanted}`} store={store} runtimeName={runtimeNameIn(store)} scope={lens}
          kind={section.id as CountsKind} initial={initial} />
        : section.id in valueParts ? <ValuePane key={`${section.id}:${view?.id ?? ""}:${wanted}`} store={store} scope={lens}
          part={section.id as ValuePart} initial={initial} admin={admin.value} down={down} />
        : section.id === "adoption" ? <AdoptionPane key={`${view?.id ?? ""}:${wanted}`} store={store} scope={lens} initial={initial} />
        : section.id === "statement" ? <StatementPane key={wanted} store={store} scope={lens} lensName={option?.name ?? "Me"} />
        : <ReportsPane key={`${section.id}:${view?.id ?? asked ?? ""}:${wanted}`} metric={section.id === "tokens" ? "tokens" : "cost"} store={store} runtimeName={runtimeNameIn(store)} scope={lens} seesMore={list.length > 1} initial={initial} />)}
      {scopes.value !== null && !tabbed && (!lens || lens.kind === "me") && usagePanesOf(section.id).length > 0 && <YoursPart key={section.id} store={store} section={section.id} />}
    </>
  );
}
