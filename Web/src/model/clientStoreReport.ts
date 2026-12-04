// The sizes of this page's own stores, sent to the control plane (#7204, epic #6669), so Reports ▸ Store sizes shows them
// under Apps for this person. Sizes and counts only, never what is stored. The page measures when it reaches the control
// plane, then every 6 hours while it stays connected, as the Mac and the Remote do.
import type { ClientStoreSize } from "../protocol/generated";
import type { CacheStore } from "./cacheStore";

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

/** Where the measurement goes: reports/sendStoreSizes on the control plane. */
export type SendSizes = (stores: ClientStoreSize[]) => Promise<unknown>;

/**
 * Sends the caches' sizes when `connected` turns true, then every `sendEvery` while it stays so. A control plane too old
 * for it, or one that does not answer, is no fault: the next measurement goes the next time. Returns a stop.
 */
export function startStoreReport(caches: Readonly<Record<string, CacheStore>>, send: SendSizes,
  every: number = sendEvery): { connected(on: boolean): void; stop(): void } {
  let timer: ReturnType<typeof setInterval> | undefined;
  const once = async () => {
    const stores = await measureCaches(caches);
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
