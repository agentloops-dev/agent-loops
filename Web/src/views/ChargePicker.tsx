import { useSignal } from "@preact/signals";
import { useEffect, useRef } from "preact/hooks";
import type { ForgeItem, LineageNode } from "../protocol/generated";
import { absolutePath } from "../model/fileWatch";
import type { Store } from "../model/store";
import { FieldNote } from "./MessageKinds";

export function ChargePicker({ store, host, folder, forSession, close, choose }: {
  store: Store; host: string; folder: string; forSession: boolean;
  close: () => void; choose: (target: LineageNode) => Promise<void>;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const query = useSignal("");
  const items = useSignal<ForgeItem[]>([]);
  const selected = useSignal<LineageNode | null>(null);
  const problem = useSignal("");
  const loading = useSignal(true);
  const saving = useSignal(false);
  useEffect(() => {
    dialog.current?.showModal();
  }, []);
  useEffect(() => {
    let current = true;
    loading.value = true;
    selected.value = null;
    problem.value = "";
    const wait = setTimeout(() => {
      void store.link.call("forge/issues", { folder: absolutePath(folder), state: "open", query: query.value, limit: 50 }, host)
        .then((answer) => {
          if (!current) return;
          items.value = answer.items;
          problem.value = answer.errors?.[0]?.message ?? "";
        }, (error: unknown) => { if (current) problem.value = String(error); })
        .finally(() => { if (current) loading.value = false; });
    }, query.value ? 250 : 0);
    return () => { current = false; clearTimeout(wait); };
  }, [store, host, folder, query.value]);
  const features = forSession ? [...new Set(items.value.flatMap((item) => item.feature ? [item.feature] : []))].sort() : [];
  const options = [...features.map((ref) => ({ node: { kind: "feature", ref }, title: `feature:${ref}` })), ...items.value];
  const save = async () => {
    if (!selected.value || saving.value) return;
    saving.value = true;
    try {
      await choose(selected.value);
      close();
    } catch (error) {
      problem.value = String(error);
    } finally {
      saving.value = false;
    }
  };
  return <dialog class="sheet" ref={dialog} aria-label="Charge to" onClose={close}>
    <h2>Charge to…</h2>
    <label>Search issues and epics <input type="search" value={query.value}
      onInput={(event) => { query.value = event.currentTarget.value; }} /></label>
    {loading.value ? <p class="quiet">Loading…</p> : options.length ? (
      <select size={6} aria-label="Open issues, epics and features" onChange={(event) => {
        selected.value = options[event.currentTarget.selectedIndex]?.node ?? null;
      }}>
        {options.map(({ node, title }) => <option key={node.ref}>{title}</option>)}
      </select>
    ) : !problem.value && <p class="quiet">No open issues match.</p>}
    {problem.value && <FieldNote role="alert">{problem.value}</FieldNote>}
    {forSession && <p class="quiet">This also moves Unassigned spend in open months.</p>}
    <div class="sheet-actions">
      <button type="button" onClick={close}>Cancel</button>
      <button type="button" class="prominent" disabled={!selected.value || loading.value || saving.value}
        onClick={() => void save()}>{forSession ? "Charge" : "Choose"}</button>
    </div>
  </dialog>;
}
