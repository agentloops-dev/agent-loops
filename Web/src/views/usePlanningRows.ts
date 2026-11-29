import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";

interface PlanningItem { ref: string; title: string }
interface Read<Item> { project: string; items: Item[]; at: number }
type ReadHost<Item> = (store: Store, project: string, host: string) => Promise<{ items: Item[]; resolving: boolean }>;

export function usePlanningRows<Item extends PlanningItem>(
  store: Store, project: string, hostKey: string, refresh: number, readHost: ReadHost<Item>,
) {
  const [reads, setReads] = useState<Record<string, Read<Item>>>({});
  useEffect(() => {
    const hosts = hostKey ? hostKey.split(",") : [];
    setReads((previous) => Object.fromEntries(hosts.flatMap((host) => {
      const read = previous[host];
      return read?.project === project ? [[host, read]] : [];
    })));
    let active = true;
    const timers: ReturnType<typeof setTimeout>[] = [];
    const readRows = async (host: string, index: number, attempt = 0) => {
      try {
        const answer = await readHost(store, project, host);
        if (!active) return;
        const read = { project, items: answer.items, at: Date.now() };
        setReads((previous) => ({ ...previous, [host]: read }));
        // Give the background lookups up to 30 seconds before the next normal refresh.
        if (answer.resolving && attempt < 15) {
          timers[index] = setTimeout(() => { void readRows(host, index, attempt + 1); }, 2000);
        }
      } catch {
        // Keep the last read and its time until Timeline refreshes.
      }
    };
    for (const [index, host] of hosts.entries()) void readRows(host, index);
    return () => { active = false; for (const timer of timers) clearTimeout(timer); };
  }, [store, project, hostKey, refresh, readHost]);

  const items = new Map<string, Item>();
  let at: number | undefined;
  for (const host of hostKey.split(",")) {
    const read = reads[host];
    if (!read || read.project !== project) continue;
    for (const item of read.items) {
      if (items.has(item.ref)) continue;
      items.set(item.ref, item);
      at = Math.min(at ?? read.at, read.at);
    }
  }
  return {
    items: [...items.values()].sort((a, b) => a.title.localeCompare(b.title) || a.ref.localeCompare(b.ref)),
    at,
  };
}

