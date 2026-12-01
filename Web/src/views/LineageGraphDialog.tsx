import { useSignal } from "@preact/signals";
import type { Store } from "../model/store";
import { Capability } from "../protocol/capabilities.generated";
import type { LineageGraph } from "../protocol/generated";
import { formatRef, parseRef } from "../protocol/ref";
import { LastUpdate } from "./LastUpdate";
import { Modal } from "./Modal";

export function LineageGraphDialog({ store, close }: { store: Store; close: () => void }) {
  const reference = useSignal("");
  const selectedMachine = useSignal("");
  const reading = useSignal(false);
  const problem = useSignal("");
  const answer = useSignal<{ graph: LineageGraph; at: number } | undefined>(undefined);
  const mac = store.macHostID.value;
  const machines = store.hosts.value.filter((host) => store.has(host.id, Capability.lineage1))
    .sort((a, b) => Number(b.id === mac) - Number(a.id === mac) || a.name.localeCompare(b.name));
  const machine = machines.find((host) => host.id === selectedMachine.value)?.id ?? machines[0]?.id ?? "";

  const clearResult = () => {
    answer.value = undefined;
    problem.value = "";
  };
  const inspect = async () => {
    if (reading.value || !machine) return;
    clearResult();
    let ref: ReturnType<typeof parseRef>;
    try {
      ref = parseRef(reference.value.trim());
      if (!["goal", "lane", "issue"].includes(ref.type)) throw new Error();
    } catch {
      problem.value = "Enter a full goal, lane, or issue reference.";
      return;
    }
    reading.value = true;
    try {
      const graph = await store.link.call("lineage/walk", { node: { kind: ref.type, ref: formatRef(ref) }, depth: 1 }, machine);
      answer.value = { graph, at: Date.now() };
    } catch {
      problem.value = "Could not read links. Try again.";
    } finally {
      reading.value = false;
    }
  };

  return (
    <Modal label="Lineage graph" close={close}>
      <form class="sheet-body lineage-graph" onSubmit={(event) => { event.preventDefault(); void inspect(); }}>
        <h2>Lineage graph</h2>
        <label>Machine
          <select value={machine} disabled={reading.value} onChange={(event) => {
            selectedMachine.value = event.currentTarget.value;
            clearResult();
          }}>
            {machines.map((host) => <option key={host.id} value={host.id}>{host.id === mac ? "This Mac" : host.name}</option>)}
          </select>
        </label>
        <label>Node reference
          <input type="text" value={reference.value} placeholder="github:issue:owner/repo#123" disabled={reading.value}
            onInput={(event) => { reference.value = event.currentTarget.value; clearResult(); }} />
        </label>
        <p class="sheet-note">Enter a full goal, lane, or issue reference. The graph shows direct links in both directions.</p>
        {machines.length === 0 && <p class="sheet-note">No machine can read lineage.</p>}
        {problem.value && <p role="alert" class="failure">{problem.value}</p>}
        {answer.value && <GraphResult graph={answer.value.graph} at={answer.value.at} />}
        <div class="sheet-actions">
          <button type="button" onClick={close}>Close</button>
          <button type="submit" class="prominent" disabled={reading.value || !machine || !reference.value.trim()}>
            {reading.value ? "Reading links…" : "Inspect"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function GraphResult({ graph, at }: { graph: LineageGraph; at: number }) {
  return (
    <>
      <LastUpdate at={at} />
      <div class="lineage-graph-result">
        <h3>Nodes</h3>
        <ul>
          {graph.nodes.map((node) => <li key={JSON.stringify(node)}><code>{node.ref}</code></li>)}
        </ul>
        <h3>Edges</h3>
        {graph.links.length === 0 && <p>No links for this node.</p>}
        <ul>
          {graph.links.map((link) => (
            <li key={JSON.stringify(link)}><code>{link.from.ref}</code>
              <div>↓ {link.rel}{link.endedAt ? " (ended)" : ""}</div><code>{link.to.ref}</code>
            </li>
          ))}
        </ul>
        {graph.limited && <p>The result reached the graph limit.</p>}
      </div>
    </>
  );
}
