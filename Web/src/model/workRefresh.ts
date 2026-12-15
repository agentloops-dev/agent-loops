// Work ▸ Next and Autopilot activity use the Mac's refresh rules (#9468, #9492).
import type { Signal } from "@preact/signals";

const settle = 2_000;
const forgeCacheDelay = 61_000;
const fallback = 5 * 60_000;

export function movesWork(name: string): boolean {
  return name.startsWith("issue.") || name.startsWith("autopilot.") ||
    ["pr.opened", "pr.merged", "pr.closed", "pr.reopened"].includes(name);
}

/** While the page is open, read after new work events and on the fallback tick. */
export function watchWorkRefresh(changes: Signal<number>, refresh: () => void, lastRead?: () => number | undefined): () => void {
  let seen = changes.peek();
  let pending: ReturnType<typeof setTimeout>;
  function schedule() {
    const readAt = lastRead?.();
    // Let a burst settle and let Next's cached forge answer expire.
    const delay = readAt === undefined ? settle : Math.min(forgeCacheDelay, Math.max(settle, forgeCacheDelay - (Date.now() - readAt)));
    pending = setTimeout(() => {
      // A manual or fallback read can move the deadline while this timer waits.
      if (lastRead?.() !== readAt) schedule();
      else refresh();
    }, delay);
  }
  const stop = changes.subscribe((revision) => {
    if (revision === seen) return;
    seen = revision;
    clearTimeout(pending);
    schedule();
  });
  const tick = setInterval(refresh, fallback);
  return () => {
    stop();
    clearTimeout(pending);
    clearInterval(tick);
  };
}
