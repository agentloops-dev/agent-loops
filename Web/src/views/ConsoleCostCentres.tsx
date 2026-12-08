// Settings ▸ Cost Centres (#5521, wireframe 6 of spike #5540): an admin makes, renames and removes
// the organisation's cost centres, names their holders, and gives projects and people to them by
// dated rules (reports/costCentres, reports/setCostCentres, #5520). The control plane applies a rule
// when spend is read, so a rule changes reports from its date and never before it. Web only (Admin,
// #3224). A feature rule has no screen here: the model has it, the page shows it and keeps it.
import { useEffect } from "preact/hooks";
import { useSignal } from "@preact/signals";
import type { Store } from "../model/store";
import type { CostCentre, CostCentreRule, CostCentres, Project, UsageReport } from "../protocol/generated";
import { failedWords } from "../model/console";
import {
  amountWords, centreID, centreTotals, countWords, dayWords, leftWords, matchKinds, matchTitle, noCentres, noCostCentre, pastWarning,
  peopleWords, removeQuestion, removeRefusal, replacesWords, rulesFoot, rulesHead, rulesOf, sharedKey, utcDay, withCentre, withoutCentre, withoutRule, withRule,
} from "../model/costCentres";
import { Choice } from "./Choice";
import { DataTable } from "./DataTable";
import { LastUpdate } from "./LastUpdate";
import { MessageBanner, ask } from "./MessageKinds";

/** A rule being added or changed: the one it replaces, or null for a new one. */
interface RuleDraft { old: CostCentreRule | null; rule: CostCentreRule }

export function CostCentresPage({ store, down }: { store: Store; down: boolean }) {
  const kept = useSignal<CostCentres | null>(null);
  const readAt = useSignal<number | undefined>(undefined);
  const spend = useSignal<UsageReport | null>(null);
  const projects = useSignal<Project[]>([]);
  const problem = useSignal<string | null>(null);
  const busy = useSignal(false);
  // The centre open below the list: an id, "" for No cost centre, "new" for one being added, null for none.
  const open = useSignal<string | null>(null);
  const load = async () => {
    try {
      const [centres, listed, usage] = await Promise.all([
        store.link.call("reports/costCentres", {}),
        store.link.call("projects/list", {}).catch(() => null),
        store.link.call("reports/usage", { range: "month", scope: { kind: "org" } }).catch(() => null),
      ]);
      kept.value = centres;
      if (listed) projects.value = listed.projects;
      spend.value = usage;
      readAt.value = Date.now();
      problem.value = null;
    } catch (error) {
      problem.value = failedWords(error);
    }
  };
  const peopleChanges = store.peopleChanges.value;
  const projectChanges = store.projectsChanges.value;
  useEffect(() => { if (!down) void load(); }, [down, peopleChanges, projectChanges]);
  const save = async (next: CostCentres): Promise<boolean> => {
    busy.value = true;
    try {
      kept.value = await store.link.call("reports/setCostCentres", next);
      problem.value = null;
      // A rule moves spend between centres: read the spend again.
      void store.link.call("reports/usage", { range: "month", scope: { kind: "org" } }).then((u) => { spend.value = u; }, () => undefined);
      return true;
    } catch (error) {
      problem.value = failedWords(error);
      return false;
    } finally {
      busy.value = false;
    }
  };
  const c = kept.value;
  const people = (store.people.value?.people ?? []).filter((p) => p.kind === "person");
  const personName = (id: string) => people.find((p) => p.id === id)?.name;
  const projectName = (id: string) => projects.value.find((p) => p.id === id)?.name;
  const valueName = (r: CostCentreRule) => (r.match === "project" ? projectName(r.value) : r.match === "person" ? personName(r.value) : r.value) ?? r.value;
  const totals = centreTotals(spend.value?.spend?.byCostCentre, c?.centres ?? []);
  const spent = (id: string) => totals.find((t) => t.id === id)?.total ?? {};
  const centreName = (id: string) => (id === "" ? noCostCentre : c?.centres.find((x) => x.id === id)?.name ?? id);
  type Row = { id: string; centre: CostCentre | null };
  const rows: Row[] = [...(c?.centres ?? []).map((centre) => ({ id: centre.id, centre })), { id: "", centre: null }];
  const opened = c && open.value !== null && open.value !== "new" ? rows.find((r) => r.id === open.value) ?? null : null;
  return (
    <div class="cost-centres">
      {readAt.value !== undefined && <p><LastUpdate at={readAt.value} /></p>}
      {problem.value && <MessageBanner tone="failure">{problem.value}</MessageBanner>}
      {!c && !problem.value && <p class="hint">Loading…</p>}
      {c && (
        <>
          <div class="table-tools">
            <button type="button" class="prominent" disabled={down || busy.value} onClick={() => { open.value = "new"; }}>Add cost centre</button>
          </div>
          {c.centres.length === 0 ? <p class="hint">{noCentres}</p> : (
            <DataTable id="cost-centres" label="Cost centres" rows={rows} rowKey={(r) => r.id || "-none"} order={{ column: "name", dir: "asc" }}
              empty={noCentres} onOpen={(r) => { open.value = r.id; }} rowClass={(r) => (r.id === open.value ? "cost-centre-open" : undefined)} columns={[
                { id: "name", title: "Cost centre", sort: (r) => (r.centre ? r.centre.name : "￿"),
                  cell: (r) => <span class={r.centre ? "strong" : "quiet"}>{r.centre?.name ?? noCostCentre}</span> },
                { id: "code", title: "Code", sort: (r) => r.centre?.code ?? "", cell: (r) => r.centre?.code ?? "" },
                { id: "holders", title: "Holders", num: true, sort: (r) => r.centre?.holders.length ?? -1,
                  cell: (r) => (r.centre ? countWords(r.centre.holders.length, "holder") : "–") },
                { id: "rules", title: "Rules", num: true, sort: (r) => rulesOf(c, r.id).length, cell: (r) => countWords(rulesOf(c, r.id).length, "rule") },
                { id: "spend", title: "Last 30 days", num: true, first: "desc", sort: (r) => Object.values(spent(r.id))[0] ?? 0,
                  cell: (r) => amountWords(spent(r.id)) },
              ]} />
          )}
          {open.value === "new" && (
            <CentreForm key="new" centre={null} busy={busy.value || down} taken={c.centres.map((x) => x.id)}
              onCancel={() => { open.value = null; }}
              onSave={async (centre) => { if (await save(withCentre(c, centre))) open.value = centre.id; }} />
          )}
          {opened && (
            <section class="cost-centre" aria-labelledby="cost-centre-open">
              <h3 class="section-head" id="cost-centre-open">
                {opened.centre ? `${opened.centre.name}${opened.centre.code ? ` · code ${opened.centre.code}` : ""}` : noCostCentre}
              </h3>
              {opened.centre && (
                <CentreDetail key={opened.id} centre={opened.centre} all={c} busy={busy.value || down} people={people}
                  onSave={(next) => save(next)} onRemoved={() => { open.value = null; }} />
              )}
              <Rules c={c} centre={opened.id} busy={busy.value || down} people={people} projects={projects.value}
                valueName={valueName} centreName={centreName} save={save} />
            </section>
          )}
          <p class="hint">{sharedKey}</p>
        </>
      )}
    </div>
  );
}

/** A new centre's name and code. */
function CentreForm({ centre, busy, taken, onSave, onCancel }: { centre: CostCentre | null; busy: boolean; taken: string[];
  onSave: (c: CostCentre) => void; onCancel?: () => void }) {
  const name = useSignal(centre?.name ?? "");
  const code = useSignal(centre?.code ?? "");
  const submit = () => {
    const trimmed = name.value.trim();
    if (!trimmed) return;
    const codeText = code.value.trim();
    const base: CostCentre = centre ?? { id: centreID(trimmed, taken), name: trimmed, holders: [], showPeople: false };
    const next: CostCentre = { ...base, name: trimmed };
    if (codeText) next.code = codeText;
    else delete next.code;
    onSave(next);
  };
  const changed = centre === null || name.value.trim() !== centre.name || code.value.trim() !== (centre.code ?? "");
  return (
    <form class="cost-centre-names" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <label class="setting"><span>Name</span>
        <input type="text" maxLength={120} autocomplete="off" autofocus={centre === null} value={name.value}
          onInput={(e) => { name.value = (e.currentTarget as HTMLInputElement).value; }} /></label>
      <label class="setting"><span>Code</span>
        <input type="text" maxLength={120} autocomplete="off" placeholder="P-1042" value={code.value}
          onInput={(e) => { code.value = (e.currentTarget as HTMLInputElement).value; }} /></label>
      <div class="sheet-actions">
        {onCancel && <button type="button" disabled={busy} onClick={onCancel}>Cancel</button>}
        <button type="submit" class="prominent" disabled={busy || !name.value.trim() || !changed}>{centre ? "Save" : "Add cost centre"}</button>
      </div>
    </form>
  );
}

/** A centre's name, code, holders and whether its holders see each person, and Remove. */
function CentreDetail({ centre, all, busy, people, onSave, onRemoved }: { centre: CostCentre; all: CostCentres; busy: boolean;
  people: { id: string; name: string }[]; onSave: (next: CostCentres) => Promise<boolean>; onRemoved: () => void }) {
  const set = (next: CostCentre) => void onSave(withCentre(all, next));
  const refusal = removeRefusal(all, centre);
  const remove = async () => {
    if (!await ask(removeQuestion(centre))) return;
    if (await onSave(withoutCentre(all, centre.id))) onRemoved();
  };
  const others = people.filter((p) => !centre.holders.includes(p.id));
  return (
    <>
      <CentreForm centre={centre} busy={busy} taken={[]} onSave={set} />
      <div class="setting">
        <span>Holders</span>
        <span class="cost-centre-holders chips">
          {centre.holders.length === 0 && <span class="quiet">None</span>}
          {centre.holders.map((h) => {
            const name = people.find((p) => p.id === h)?.name;
            return (
              <span key={h} class={`chip${name ? "" : " attention"}`} title={name ? undefined : leftWords(h)}>
                {name ?? leftWords(h)}
                <button type="button" class="chip-remove" aria-label={`Remove ${name ?? h} as a holder`} disabled={busy}
                  onClick={() => set({ ...centre, holders: centre.holders.filter((x) => x !== h) })}>×</button>
              </span>
            );
          })}
          {others.length > 0 && (
            <select aria-label="Add a holder" disabled={busy} value=""
              onChange={(e) => { const id = (e.currentTarget as HTMLSelectElement).value; if (id) set({ ...centre, holders: [...centre.holders, id] }); }}>
              <option value="">Add a person…</option>
              {others.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          )}
        </span>
      </div>
      <Choice label="People" value={centre.showPeople ? "each" : "totals"} options={[["totals", peopleWords.totals], ["each", peopleWords.each]] as const}
        onPick={(v) => { if (!busy) set({ ...centre, showPeople: v === "each" }); }} />
      <div class="sheet-actions">
        <button type="button" disabled={busy || refusal !== null} title={refusal ?? undefined} onClick={() => void remove()}>Remove cost centre</button>
      </div>
      {refusal && <p class="quiet small">{refusal}</p>}
    </>
  );
}

/** The dated rules that pay to a centre ("" for No cost centre), and the row that adds or changes one. */
function Rules({ c, centre, busy, people, projects, valueName, centreName, save }: { c: CostCentres; centre: string; busy: boolean;
  people: { id: string; name: string }[]; projects: Project[]; valueName: (r: CostCentreRule) => string; centreName: (id: string) => string;
  save: (next: CostCentres) => Promise<boolean> }) {
  const editing = useSignal<RuleDraft | null>(null);
  const rules = rulesOf(c, centre);
  const today = utcDay(new Date());
  const draft = editing.value;
  const choices = (match: CostCentreRule["match"]) =>
    match === "person" ? people.map((p) => [p.id, p.name] as const) : projects.map((p) => [p.id, p.name] as const);
  const change = (rule: Partial<CostCentreRule>) => { if (draft) editing.value = { ...draft, rule: { ...draft.rule, ...rule } }; };
  const commit = async () => {
    if (!draft || !draft.rule.value || !draft.rule.from) return;
    if (await save(withRule(c, draft.old, draft.rule))) editing.value = null;
  };
  const warning = draft ? pastWarning(draft.rule.from, centreName(draft.rule.centre), today) : null;
  return (
    <div class="cost-centre-rules">
      <h4 class="section-head">Rules</h4>
      <p class="quiet small">{rulesHead}</p>
      {rules.length === 0 ? <p class="hint">No rules pay to {centreName(centre)}.</p> : (
        <DataTable id="cost-centre-rules" label={`Rules of ${centreName(centre)}`} rows={rules} rowKey={(r) => `${r.from} ${r.match} ${r.value}`}
          order={{ column: "from", dir: "asc" }} empty="" columns={[
            { id: "from", title: "From", sort: (r) => r.from, cell: (r) => dayWords(r.from) },
            { id: "match", title: "Match", sort: (r) => r.match, cell: (r) => (
              <>
                {r.match === "feature" ? "Feature" : matchTitle[r.match]} <span class="strong">{valueName(r)}</span>
                {replacesWords(c, r) && <><br /><span class="quiet small">{replacesWords(c, r)}</span></>}
              </>
            ) },
            { id: "pays", title: "Pays", cell: (r) => centreName(r.centre) },
            { id: "actions", title: "", class: "actions", cell: (r) => r.match !== "feature" && (
              <>
                <button type="button" disabled={busy} onClick={() => { editing.value = { old: r, rule: { ...r } }; }}>Edit</button>
                <button type="button" disabled={busy} onClick={() => void save(withoutRule(c, r))}>Remove</button>
              </>
            ) },
          ]} />
      )}
      {draft ? (
        <form class="cost-centre-rule" onSubmit={(e) => { e.preventDefault(); void commit(); }}>
          <label class="cost-centre-field">From
            <input type="date" required value={draft.rule.from} onInput={(e) => change({ from: (e.currentTarget as HTMLInputElement).value })} /></label>
          <label class="select-label">Match
            <select value={draft.rule.match} onChange={(e) => change({ match: (e.currentTarget as HTMLSelectElement).value as CostCentreRule["match"], value: "" })}>
              {matchKinds.map((m) => <option key={m} value={m}>{matchTitle[m]}</option>)}
            </select></label>
          <label class="select-label">{draft.rule.match === "person" ? "Person" : "Project"}
            <select value={draft.rule.value} onChange={(e) => change({ value: (e.currentTarget as HTMLSelectElement).value })}>
              <option value="">Choose…</option>
              {choices(draft.rule.match).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </select></label>
          <label class="select-label">Pays
            <select value={draft.rule.centre} onChange={(e) => change({ centre: (e.currentTarget as HTMLSelectElement).value })}>
              {c.centres.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
              <option value="">{noCostCentre}</option>
            </select></label>
          <span class="sheet-actions">
            <button type="button" disabled={busy} onClick={() => { editing.value = null; }}>Cancel</button>
            <button type="submit" class="prominent" disabled={busy || !draft.rule.value || !draft.rule.from}>{draft.old ? "Save" : "Add rule"}</button>
          </span>
          {draft.rule.match === "person" && <p class="quiet small">A person rule pays for their spend that no project or feature rule takes.</p>}
          {warning && <p class="small attention">{warning}</p>}
        </form>
      ) : (
        <div class="table-tools">
          <button type="button" disabled={busy} onClick={() => { editing.value = { old: null, rule: { from: today, match: "project", value: "", centre } }; }}>Add a rule</button>
        </div>
      )}
      <p class="quiet small">{rulesFoot}</p>
    </div>
  );
}
