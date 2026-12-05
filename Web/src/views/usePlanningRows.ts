import { useEffect, useMemo, useState } from "preact/hooks";
import type { Store } from "../model/store";

export interface PlanningItem { ref: string; title: string }
interface Read<Item> { project: string; items: Item[]; at: number }
export type ReadHost<Item> = (store: Store, project: string, host: string,
  previous: readonly Item[]) => Promise<{ items: Item[]; resolving: boolean }>;

// The last read of each page from each machine, kept while the web page is open (#8027): a page
// opened again draws its counts at once, with Last update, and reads again behind them.
const keptReads = new WeakMap<object, Map<string, Read<PlanningItem>>>();

function keptFor<Item extends PlanningItem>(readHost: ReadHost<Item>): Map<string, Read<Item>> {
  let kept = keptReads.get(readHost);
  if (!kept) {
    kept = new Map();
    keptReads.set(readHost, kept);
  }
  return kept as Map<string, Read<Item>>;
}

export function usePlanningRows<Item extends PlanningItem>(
  store: Store, project: string, hostKey: string, refresh: number, readHost: ReadHost<Item>,
) {
  const [reads, setReads] = useState<Record<string, Read<Item>>>(() => Object.fromEntries(
    [...keptFor(readHost)].filter(([host, read]) => hostKey.split(",").includes(host) && read.project === project)));
  const request = useMemo(() => ({ project, hostKey, refresh }), [project, hostKey, refresh]);
  const [result, setResult] = useState<{ request: typeof request; answered: number }>();
  useEffect(() => {
    const hosts = hostKey ? hostKey.split(",") : [];
    const kept = keptFor(readHost);
    setReads((previous) => Object.fromEntries(hosts.flatMap((host) => {
      const read = previous[host]?.project === project ? previous[host] : kept.get(host);
      return read?.project === project ? [[host, read]] : [];
    })));
    let active = true;
    const timers = new Map<string, () => void>();
    const wait = (host: string, ms: number) => new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, ms);
      timers.set(host, () => { clearTimeout(timer); resolve(); });
    });
    // A read refused while the page is still joining the machine (its lock, at first load) is asked again, after 2, 4
    // and 8 seconds (#8162): the Timeline asked once, at once, and drew no goal until the next refresh.
    const readOnce = async (host: string) => {
      for (let retry = 0; ; retry++) {
        try {
          const previous = kept.get(host);
          return await readHost(store, project, host, previous?.project === project ? previous.items : []);
        } catch (error) {
          if (!active || retry >= 3) throw error;
          await wait(host, 2000 * 2 ** retry);
        }
      }
    };
    const readRows = async (host: string): Promise<boolean> => {
      try {
        for (let attempt = 0; active; attempt++) {
          const answer = await readOnce(host);
          if (!active) return false;
          const read = { project, items: answer.items, at: Date.now() };
          kept.set(host, read);
          setReads((previous) => ({ ...previous, [host]: read }));
          // Give background lookups up to 30 seconds before the next normal refresh.
          if (!answer.resolving || attempt >= 15) return true;
          await wait(host, 2000);
        }
      } catch {
        // Keep the last read and its time after a failed refresh.
      }
      return false;
    };
    void Promise.all(hosts.map(readRows)).then((answers) => {
      if (active) setResult({ request, answered: answers.filter(Boolean).length });
    });
    return () => { active = false; for (const cancel of timers.values()) cancel(); };
  }, [store, project, hostKey, request, readHost]);

  const items = new Map<string, Item>();
  let at: number | undefined;
  let readAt: number | undefined;
  for (const host of hostKey.split(",")) {
    const read = reads[host];
    if (!read || read.project !== project) continue;
    readAt = Math.min(readAt ?? read.at, read.at);
    for (const item of read.items) {
      if (items.has(item.ref)) continue;
      items.set(item.ref, item);
      at = Math.min(at ?? read.at, read.at);
    }
  }
  return {
    items: [...items.values()].sort((a, b) => a.title.localeCompare(b.title) || a.ref.localeCompare(b.ref)),
    at,
    readAt: at ?? readAt,
    reading: hostKey !== "" && result?.request !== request,
    answered: result?.request === request ? result.answered : undefined,
  };
}

