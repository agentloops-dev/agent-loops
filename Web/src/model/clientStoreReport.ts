// The sizes of this page's own stores, sent to the control plane (#7204, epic #6669), so Reports ▸ Store sizes shows them
// under Apps for this person. Sizes and counts only, never what is stored. The page measures when it reaches the control
// plane, then every 6 hours while it stays connected, as the Mac and the Remote do.
import type { ClientStoreSize } from "../protocol/generated";
import type { CacheStore } from "./cacheStore";
import { pinnedKey, recentKey } from "./machinePicker";

/** As often as the control plane measures its own (#6906): Reports calls one older than twice it stale. */
export const sendEvery = 6 * 60 * 60 * 1000;

/** Each cache by its catalogue id; one that cannot be measured says why. */
export async function measureCaches(caches: Readonly<Record<string, CacheStore>>): Promise<ClientStoreSize[]> {
  return Promise.all(Object.entries(caches).map(async ([id, cache]): Promise<ClientStoreSize> => {
    try {
      const stats = await cache.stats();
      return { id, bytes: stats.bytes, records: stats.count };
    } catch {
      return { id, why: "It could not be read in this browser." };
    }
  }));
}

/** A small store in localStorage or sessionStorage (#8377): the keys it owns, and whether a record is a key or each item
 *  that a key holds as JSON (a list of folds is one key of many names). */
export interface KeyValueStore {
  id: string;
  storage: "local" | "session";
  owns(key: string): boolean;
  records?: "keys" | "items";
}

const key = (id: string, name: string, records: "keys" | "items" = "keys", storage: "local" | "session" = "local"): KeyValueStore =>
  ({ id, storage, records, owns: (k) => k === name });
const prefixed = (id: string, prefix: string, storage: "local" | "session" = "local"): KeyValueStore =>
  ({ id, storage, owns: (k) => k.startsWith(prefix) });

/** This page's small stores, by the keys of the modules that write them (each `putEntry` of the store-bounds catalogue). */
export const keyValueStores: readonly KeyValueStore[] = [
  key("client.web-achievements", "agents.achievements.seen", "items"),
  { id: "client.web-agent-filters", storage: "session", owns: (k) => k === "agentsFilterMachine" || k === "agentsFilterState" },
  key("client.web-drafts", "agents.drafts", "items"),
  key("client.web-feature-flags", "featureFlags"),
  prefixed("client.web-first-build", "agents.firstBuild."),
  { id: "client.web-folds", storage: "local", records: "items", owns: (k) => k === "agents.sidebar.folds" || k === "agents.sidebar.folded" },
  // Every control plane's pins, a person's, and the recovery marks beside them (machineLock.ts).
  { id: "client.web-lock-pins", storage: "local", owns: (k) => k === "agents-lock-pin" || k.startsWith("agents-lock-pin:") || k.startsWith("agents-lock-pin.") },
  key("client.web-multiplier-shown", "agents.multiplier.shown"),
  key("client.web-new-session-folder", "agents.sidebar.newSessionFolder"),
  key("client.web-new-session-projects", "agents.newSession.projectFolders", "items"),
  key("client.web-open-sessions", "agents.sidebar.openSessions", "items"),
  key("client.web-page-zoom", "pageTextZoom"),
  key("client.web-picked-project", "agents.pickedProject"),
  key("client.web-pinned-machines", pinnedKey, "items"),
  key("client.web-recent-machines", recentKey, "items"),
  key("client.web-start-form", "agents.startForm"),
  prefixed("client.web-table-sort", "tableSort.", "session"),
  key("client.web-thoughts", "showsThoughts"),
  prefixed("client.web-work-remembered", "agents.work.filters."),
];

const encoder = new TextEncoder();

/** How many items a value holds as JSON: a list's or a map's; anything else is one. */
function items(value: string): number {
  try {
    const parsed: unknown = JSON.parse(value);
    if (Array.isArray(parsed)) return parsed.length;
    if (parsed && typeof parsed === "object") return Object.keys(parsed).length;
  } catch {
    // Not JSON: one.
  }
  return 1;
}

type Readable = Pick<Storage, "length" | "key" | "getItem">;

/** Each store's keys: the bytes of the keys and their values as UTF-8, and the records. A storage that is off says why. */
export function measureKeyValue(stores: readonly KeyValueStore[], storages: { local?: Readable; session?: Readable }): ClientStoreSize[] {
  const kept = new Map<string, Array<[string, string]>>();
  const read = (which: "local" | "session"): Array<[string, string]> | undefined => {
    if (kept.has(which)) return kept.get(which);
    const storage = storages[which];
    if (!storage) return undefined;
    try {
      const pairs: Array<[string, string]> = [];
      for (let i = 0; i < storage.length; i++) {
        const name = storage.key(i);
        if (name !== null) pairs.push([name, storage.getItem(name) ?? ""]);
      }
      kept.set(which, pairs);
      return pairs;
    } catch {
      return undefined;
    }
  };
  return stores.map((store): ClientStoreSize => {
    const pairs = read(store.storage);
    if (!pairs) return { id: store.id, why: "It could not be read in this browser." };
    let bytes = 0;
    let records = 0;
    for (const [name, value] of pairs) {
      if (!store.owns(name)) continue;
      bytes += encoder.encode(name).length + encoder.encode(value).length;
      records += store.records === "items" ? items(value) : 1;
    }
    return { id: store.id, bytes, records };
  });
}

/** Where the measurement goes: reports/sendStoreSizes on the control plane. */
export type SendSizes = (stores: ClientStoreSize[]) => Promise<unknown>;

/**
 * Sends the caches' sizes, and the small stores' that `small` measures, when `connected` turns true, then every `sendEvery`
 * while it stays so. A control plane too old for it, or one that does not answer, is no fault: the next measurement goes the
 * next time. Returns a stop.
 */
export function startStoreReport(caches: Readonly<Record<string, CacheStore>>, send: SendSizes,
  every: number = sendEvery, small: () => ClientStoreSize[] = () => []): { connected(on: boolean): void; stop(): void } {
  let timer: ReturnType<typeof setInterval> | undefined;
  const once = async () => {
    const stores = [...await measureCaches(caches), ...small()];
    if (stores.length > 0) await send(stores.slice(0, 100)).catch(() => undefined);
  };
  const stop = () => {
    if (timer !== undefined) clearInterval(timer);
    timer = undefined;
  };
  return {
    connected(on: boolean) {
      if (!on) return stop();
      if (timer !== undefined) return;
      void once();
      timer = setInterval(() => void once(), every);
    },
    stop,
  };
}
