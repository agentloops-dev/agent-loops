// Reads that wait for the link (#7056, epic #8139). A new tab draws its machines from this browser's copy before its link
// is open and before it knows its place in the lock, so a page that reads at start read too early: the read failed, or
// the control plane answered for no machine, and the page stayed empty until a reload. #7050 fixed it for Messages;
// this is that fix for every page. A page reads once the link is open, again each time the link opens again or this
// browser's place in the lock changes, and keeps what it shows while it reads again.
import { useEffect, useRef } from "preact/hooks";
import type { Store } from "./store";

/**
 * The key of a tab's reads: null while the link is not open, else one that changes each time the link opens (`opens`
 * counts the openings) and each time this browser's place in the machine lock changes, as the machines' answers can.
 */
export function readsKey(open: boolean, opens: number, lock: string): string | null {
  return open ? `${opens}|${lock}` : null;
}

/** True when a read for `ask` keeps what the page shows: the same thing is asked again, for a new link or lock. */
export function keepsShown(shownFor: string | null, ask: string): boolean {
  return shownFor === ask;
}

/** What a page reads with useReadWhenUp. `read` never fails: it gives what the page says of a failure. */
export interface UpRead<T> {
  read: () => Promise<T>;
  /** The answer, when no newer read began. */
  take: (got: T) => void;
  /** What is shown is for another ask: show that it reads (placeholders). */
  clear: () => void;
}

/**
 * Reads `ask` once the link is open, when `ask` changes, and again when the link opens again or the lock changes
 * (store.readsUp). A new ask clears what is shown first; a read again keeps it until its answer comes.
 */
export function useReadWhenUp<T>(store: Store, ask: string, { read, take, clear }: UpRead<T>): void {
  const up = store.readsUp.value;
  const shownFor = useRef<string | null>(null);
  useEffect(() => {
    if (!keepsShown(shownFor.current, ask)) clear();
    shownFor.current = ask;
    if (up === null) return;
    let current = true;
    void read().then((got) => { if (current) take(got); });
    return () => { current = false; };
  }, [ask, up]);
}
