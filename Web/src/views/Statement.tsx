// Reports ▸ Cost ▸ Statement (#5526, wireframe 9 of spike #5540): a month's spend for finance, of the lens (Me, a
// project, the organisation) or of one cost centre. The figures by what was bought and by project and epic, a FOCUS
// CSV to download, and the page to print or save as PDF for a budget holder to forward. Made when asked, kept nowhere.
import { useEffect, useRef } from "preact/hooks";
import { useSignal } from "@preact/signals";
import type { CostCentre, ReportScope, ReportStatement, ReportStatementLine, ReportStatementTable } from "../protocol/generated";
import type { Store } from "../model/store";
import { Capability } from "../protocol/capabilities.generated";
import { CallFailed } from "../wire/link";
import { money } from "../model/limits";
import { sameScope, scopeKey, utcNote } from "../model/reports";
import { amountOrDash, centreChoices, directOnly, lastMonth, lineCaption, noStatementSpend, notKept,
  sharedNote, showsShared, statementFile, statementHeading, statementMonths, statementQuery, statusWords } from "../model/statement";
import { Choice } from "./Choice";
import { DataTable } from "./DataTable";

const noStatements = "This control plane makes no statements. Update it to see them.";

function sentence(error: unknown): string {
  if (error instanceof CallFailed) return error.code === -32601 ? noStatements : error.message;
  return "The control plane can’t be reached.";
}

export function StatementPane({ store, scope, lensName }: { store: Store; scope: ReportScope | undefined; lensName: string }) {
  const lens = scope ?? { kind: "me" as const };
  const org = lens.kind === "org";
  const months = statementMonths(new Date());
  const month = useSignal(lastMonth(new Date()));
  const centre = useSignal("*");
  const statement = useSignal<ReportStatement | null>(null);
  const problem = useSignal<string | null>(null);
  const who = useSignal<{ admin: boolean; held: string[] }>({ admin: false, held: [] });
  const centres = useSignal<CostCentre[]>([]);
  const served = store.planeHas(Capability.reportsStatement1);
  useEffect(() => {
    if (!org) return;
    void store.link.call("reports/scopes", {}).then((r) => { who.value = { admin: r.admin, held: r.holderOf ?? [] }; }, () => undefined);
  }, [org]);
  useEffect(() => {
    if (!org || !who.value.admin || !store.planeHas(Capability.reportsCostCentres1)) return;
    void store.link.call("reports/costCentres", {}).then((c) => { centres.value = c.centres; }, () => undefined);
  }, [org, who.value.admin]);
  // The month, lens and centre on screen now, for an answer that comes after they changed.
  const asked = statementQuery(lens, month.value, centre.value);
  const current = useRef(asked);
  current.current = asked;
  useEffect(() => {
    if (!served) return;
    const ask = asked;
    statement.value = null;
    problem.value = null;
    void store.link.call("reports/statement", ask).then((got) => {
      const now = current.current;
      if (ask.month !== now.month || ask.centre !== now.centre || !sameScope(ask.scope, now.scope)) return;
      statement.value = got;
    }, (error) => { problem.value = sentence(error); });
  }, [month.value, centre.value, scopeKey(lens), served]);
  const download = (st: ReportStatement) => {
    const url = URL.createObjectURL(new Blob([st.csv], { type: "text/csv" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = statementFile(st);
    a.click();
    URL.revokeObjectURL(url);
  };
  const choices = org ? centreChoices(who.value.admin, centres.value, who.value.held) : [];
  const st = statement.value;
  return (
    <div class="reports-pane statement-pane">
      <div class="reports-head">
        <Choice label="Month" value={month.value} options={months.map((m) => [m.value, m.title] as const)} onPick={(m) => { month.value = m; }} />
        {choices.length > 1 && <Choice label="Cost centre" value={centre.value} options={choices} onPick={(c) => { centre.value = c; }} />}
      </div>
      {!served && <p class="hint">{noStatements}</p>}
      {problem.value && <p class="hint">{problem.value}</p>}
      {served && !st && !problem.value && <p class="hint">Loading…</p>}
      {st && (
        <>
          <p class="quiet small" role="status">{statusWords(st)}</p>
          {st.tables.length === 0 ? <p class="hint">{noStatementSpend}</p>
            : st.tables.map((t) => <StatementTable key={t.currency} st={st} table={t} lensName={lensName} />)}
          {st.tables.length > 0 && <p class="quiet small">{showsShared(st) ? sharedNote : directOnly}</p>}
          {st.tables.length > 0 && (
            <span class="reports-export statement-actions">
              <button title="Save this month’s lines as a FOCUS 1.3 CSV, for finance tools" onClick={() => download(st)}>Download CSV (FOCUS 1.3)</button>
              <button title="Print this statement, or save it as a PDF to forward" onClick={() => window.print()}>Print or save as PDF</button>
            </span>
          )}
          <p class="quiet small">{`${notKept} ${utcNote}`}</p>
        </>
      )}
    </div>
  );
}

/** One currency's figures: by what was bought, then by project and epic, each with its total last. */
function StatementTable({ st, table, lensName }: { st: ReportStatement; table: ReportStatementTable; lensName: string }) {
  const shared = showsShared(st);
  const amount = (n: number) => money(n, table.currency);
  const columns = (title: string) => [
    { id: "name", title, cell: (l: ReportStatementLine) => <span class={l.key === "total" ? "strong" : l.key === "unassigned" || l.key === ":unassigned" ? "quiet" : ""}>{l.name}</span> },
    { id: "direct", title: "Direct", num: true, cell: (l: ReportStatementLine) => shared ? amountOrDash(l.direct, table.currency) : amount(l.direct) },
    ...shared ? [{ id: "shared", title: "Shared", num: true, cell: (l: ReportStatementLine) => amountOrDash(l.shared, table.currency) }] : [],
    { id: "total", title: "Total", num: true, cell: (l: ReportStatementLine) => <span class={l.key === "total" ? "strong" : ""}>{amount(l.total)}</span> },
    { id: "basis", title: "", cell: (l: ReportStatementLine) => <span class="quiet small">{lineCaption(l, st.closed) ?? ""}</span> },
  ];
  return (
    <section class="statement-table">
      <h3>{statementHeading(st, lensName, table.currency)}</h3>
      <DataTable id={`statement-lines-${table.currency}`} label={`What was bought, ${table.currency}`} rows={[...table.lines, table.total]}
        rowKey={(l) => l.key} order={{ column: "", dir: "asc" }} empty={noStatementSpend} columns={columns("What was bought")} />
      <DataTable id={`statement-work-${table.currency}`} label={`By project and epic, ${table.currency}`} rows={[...table.work, table.total]}
        rowKey={(l) => l.key} order={{ column: "", dir: "asc" }} empty={noStatementSpend} columns={columns("Project and epic")} />
    </section>
  );
}
