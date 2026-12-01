// Settings ▸ Agent Runtimes ▸ Auto (#2658, Stories 3, 4 and 6): which runtimes Auto uses and in what order,
// and what each shared value is on each runtime. Kept on the Mac's host, which sends a change on to its
// machines; the same on every client. Listed in ./sections.ts.
import { useEffect, useState } from "preact/hooks";
import { Capability } from "../../protocol/capabilities.generated";
import type { AllowanceContinuation, AutoField, AutoMapping, AutoSettings, NativeSetting, RuntimeStatus } from "../../protocol/generated";
import type { Store } from "../../model/store";
import { autoFields, cellOf, fieldWords, levelWords, levelsOf, mappedRuntimes, markWords, unavailableState } from "../../model/levels";
import { useSettingsMachine } from "./SettingsMachine";
import { runtimesReadAt } from "../../model/runtimes";
import { LastUpdate } from "../LastUpdate";

/** A runtime's state, as the Auto page says it. */
function stateWords(store: Store, host: string, status: RuntimeStatus | undefined): string {
  const unavailable = unavailableState(status);
  if (unavailable || !status) return unavailable ?? "Not installed";
  if (store.account(host, status.runtime.id)?.state === "needsSignIn") return "Not signed in";
  const row = store.runtimeAllowances.value[host]?.rows.find((r) => r.credentialKey.startsWith(`${status.runtime.id}:`) && r.accountID === undefined);
  if (row && "out" in row.state.status) return "Out";
  if (row && "rateLimited" in row.state.status) return "Rate limited";
  return "Available";
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function AgentRuntimesSection({ store, down }: { store: Store; down: boolean }) {
  const { host: machine, picker } = useSettingsMachine(store);
  const host = machine ?? "";
  const settings: AutoSettings = store.autoSettings.value[host] ?? { order: [], excluded: [], overrides: [] };
  const mappings = store.autoMappings.value[host];
  const listed = store.runtimes.value[host] ?? [];
  const order = mappedRuntimes(mappings).length ? mappedRuntimes(mappings) : listed.map((r) => r.runtime.id);
  const name = (id: string) => listed.find((r) => r.runtime.id === id)?.runtime.name ?? id;
  const save = (next: AutoSettings) => void store.setAutoSettings(host, next);
  const move = (id: string, step: number) => {
    const ids = [...order];
    const i = ids.indexOf(id);
    if (i < 0 || i + step < 0 || i + step >= ids.length) return;
    [ids[i], ids[i + step]] = [ids[i + step]!, ids[i]!];
    save({ ...settings, order: ids });
  };
  const include = (id: string, on: boolean) =>
    save({ ...settings, excluded: on ? settings.excluded.filter((x) => x !== id) : [...settings.excluded.filter((x) => x !== id), id] });
  const setCell = (runtimeID: string, field: AutoField, level: string, native: NativeSetting | undefined) => {
    const overrides = settings.overrides.filter((o) => !(o.runtimeID === runtimeID && o.field === field && o.level === level));
    save({ ...settings, overrides: native ? [...overrides, { runtimeID, field, level, native }] : overrides });
  };
  // The states are from the last runtimes/list (#5145).
  const readAt = runtimesReadAt([listed]);
  const heading = <><h3 class="section-head" id="settings-auto">Agent Runtimes ▸ Auto</h3>{picker}
    {readAt !== undefined && <p><LastUpdate at={readAt} /></p>}
    <AllowanceChoice store={store} host={host} applied={settings} down={down} /></>;
  if (!machine) return <section aria-labelledby="settings-auto">{heading}</section>;
  if (!mappings) {
    // Shown while the cells load, and with why and Try again when they did not come (#2894).
    const problem = store.autoProblems.value[host];
    if (host && !problem) void store.loadAuto(host);
    return (
      <section aria-labelledby="settings-auto">
        {heading}
        {problem ? (
          <p class="failure small" role="alert">{problem}{" "}
            <button type="button" class="link" disabled={down} onClick={() => void store.loadAuto(host)}>Try again</button></p>
        ) : <p class="hint">Loading…</p>}
      </section>
    );
  }
  return (
    <section aria-labelledby="settings-auto">
      {heading}
      <h4 class="small">Runtimes</h4>
      <ol class="auto-runtimes">
        {order.map((id, i) => (
          <li key={id} class="setting">
            <label>
              <input type="checkbox" role="switch" disabled={down} checked={!settings.excluded.includes(id)}
                aria-label={`Include ${name(id)}`} onChange={(e) => include(id, e.currentTarget.checked)} />
              <span>{name(id)}</span> <span class="quiet small">{stateWords(store, host, listed.find((r) => r.runtime.id === id))}</span>
            </label>
            <span>
              <button type="button" class="link" disabled={down || i === 0} aria-label={`Move ${name(id)} up`} onClick={() => move(id, -1)}>↑</button>
              <button type="button" class="link" disabled={down || i === order.length - 1} aria-label={`Move ${name(id)} down`} onClick={() => move(id, 1)}>↓</button>
            </span>
          </li>
        ))}
      </ol>
      <p class="hint">Auto tries the included runtimes in this order, and starts the session on the first that can take it. A rate-limited one is tried last.</p>
      <h4 class="small">Mappings</h4>
      <p class="hint">What each value is on each runtime. Choose a cell to set one of the runtime’s own settings.</p>
      {autoFields.map((field) => (
        <div class="auto-table" key={field}>
          <table>
            <caption class="small">{fieldWords[field]}</caption>
            <thead><tr><th scope="col">Runtime</th>{levelsOf(field).map((l) => <th scope="col" key={l}>{levelWords(field, l)}</th>)}</tr></thead>
            <tbody>
              {order.map((id) => (
                <tr key={id}>
                  <th scope="row">{name(id)}</th>
                  {levelsOf(field).map((level) => (
                    <td key={level}>
                      <Cell cell={cellOf(mappings, id, field, level)} down={down} label={`${name(id)}, ${levelWords(field, level)}`}
                        choices={mappings.choices.filter((c) => c.runtimeID === id && c.field === field)}
                        set={(native) => setCell(id, field, level, native)} />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ))}
    </section>
  );
}

const allowanceChoices: Record<AllowanceContinuation, string> = {
  off: "Off",
  whenBack: "Continue when back",
  newSession: "Continue in new session",
};

function AllowanceChoice({ store, host, applied, down }: {
  store: Store; host: string; applied: AutoSettings; down: boolean;
}) {
  const supported = store.planeHas(Capability.user8);
  const changes = store.userScopeChanges.value;
  const [saved, setSaved] = useState<{ settings: AutoSettings | undefined; at: number }>();
  const [draft, setDraft] = useState<AllowanceContinuation>();
  const [reload, setReload] = useState(0);
  const [failure, setFailure] = useState("");
  useEffect(() => {
    if (!supported || down) return;
    let active = true;
    void store.link.call("user/settings", {}).then(({ auto }) => {
      if (!active) return;
      const settings = auto as unknown as AutoSettings | undefined;
      setSaved((prior) => (prior?.settings?.selectionRevision ?? 0) > (settings?.selectionRevision ?? 0)
        ? prior : { settings, at: Date.now() });
    }).catch(() => {
      if (active) setFailure("Could not load the allowance choice.");
    });
    return () => { active = false; };
  }, [store, supported, down, changes, reload]);
  const choice = saved?.settings?.allowanceContinuation;
  const save = async (next: AllowanceContinuation) => {
    setDraft(next);
    setFailure("");
    try {
      const reply = await store.link.call("user/setSettings", {
        part: "auto", expectedRevision: saved?.settings?.selectionRevision ?? 0,
        value: { allowanceContinuation: next },
      });
      if (!reply.auto) throw new Error("No saved choice");
      setSaved({ settings: reply.auto, at: Date.now() });
    } catch {
      setFailure("Could not save the allowance choice. Choose again to retry.");
      setReload((value) => value + 1);
    } finally {
      setDraft(undefined);
    }
  };
  return <div>
    <label class="setting">
      <span>When allowance runs out</span>
      <select value={draft ?? choice ?? ""} disabled={!supported || !saved || down || draft !== undefined}
        onChange={(event) => void save(event.currentTarget.value as AllowanceContinuation)}>
        {choice === undefined && <option value="" disabled>Use existing settings</option>}
        {Object.entries(allowanceChoices).map(([value, title]) => <option key={value} value={value}>{title}</option>)}
      </select>
    </label>
    {saved && <p><LastUpdate at={saved.at} /></p>}
    {failure && <p class="failure small" role="alert">{failure}</p>}
    {!supported ? <p class="hint">Update the control plane to save a choice.</p>
      : host && !store.has(host, Capability.autoContinuation1) ? <p class="hint">Update this machine to apply the choice.</p>
      : host && choice && applied.allowanceContinuation !== choice ? <p class="hint">Settings are saved and waiting for this machine.</p>
      : <p class="hint">{choice === undefined
        ? "Existing folder and workflow waits apply until you choose an option."
        : "This choice applies to future allowance stops."}</p>}
  </div>;
}

function Cell({ cell, choices, set, down, label }: {
  cell: AutoMapping | undefined; choices: { native: NativeSetting; words: string }[];
  set: (native: NativeSetting | undefined) => void; down: boolean; label: string;
}) {
  if (!cell) return <span class="quiet">—</span>;
  const index = choices.findIndex((c) => same(c.native, cell.native));
  const mark = cell.mark === "notPossible" ? cell.note ?? ""
    : cell.note && !cell.note.startsWith(markWords[cell.mark]) ? `${markWords[cell.mark]}: ${cell.note}` : cell.note ?? markWords[cell.mark];
  return (
    <span class="auto-cell">
      {choices.length > 0 ? (
        <select aria-label={label} disabled={down} value={index < 0 ? "" : String(index)}
          onChange={(e) => {
            const picked = choices[Number((e.currentTarget as HTMLSelectElement).value)];
            if (picked) set(picked.native);
          }}>
          {index < 0 && <option value="" disabled>{cell.words}</option>}
          {/* The cell's own words for the setting in force; the runtime's for the rest. */}
          {choices.map((c, i) => <option key={i} value={String(i)}>{i === index ? cell.words : c.words}</option>)}
        </select>
      ) : <span>{cell.words}</span>}
      <span class={`small ${cell.mark === "dropped" ? "failure" : "quiet"}`}>{cell.mark === "dropped" ? "⚠︎ " : ""}{mark}</span>
      {cell.mark === "yours" && <button type="button" class="link small" disabled={down} onClick={() => set(undefined)}>Reset</button>}
    </span>
  );
}
