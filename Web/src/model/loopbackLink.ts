// A link to a server on the machine that wrote it (#8881): localhost and a port, as an agent writes
// one for a server it started. The address is the session's machine's own, so a page on another
// computer opens it in that machine's browser, in the session's take-over tab (AgentBrowserPane),
// not in a tab of this browser, where nothing listens. The window's and the Remote's
// LoopbackLink.swift say the same. One listener on the document takes every link the page draws:
// the chat's, a page's and a tool's output.
import type { Store } from "./store";
import { openTakeOver, route, type Route } from "../route";
import { onThisMac } from "../place";

/**
 * Whether `href` is an http or https link whose host is localhost, a name under .localhost, an
 * address in 127.0.0.0/8, [::1] or 0.0.0.0.
 */
export function isLoopback(href: string): boolean {
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return false;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return false;
  // A name written whole ends in a dot.
  const host = url.hostname.toLowerCase().replace(/\.$/, "");
  if (host === "localhost" || host.endsWith(".localhost")) return true;
  if (host === "[::1]" || host === "0.0.0.0") return true;
  return /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(host);
}

/**
 * Whether this page is in a browser on the session's machine: the page Agents serves at localhost,
 * and the session's host is the machine that serves it. There a loopback link opens as every other.
 */
export function onSessionMachine(store: Pick<Store, "hosts" | "plane" | "macHostID">, host: string,
  pageHost: string = location.hostname): boolean {
  if (!onThisMac(pageHost)) return false;
  const machine = store.hosts.value.find((h) => h.id === host)?.machineID;
  const serving = store.plane.value?.machineID;
  return machine && serving ? machine === serving : host === store.macHostID.value;
}

/** Where a click on `href` opens the session's take-over tab, or null for a link that opens as now. */
export function machineLink(store: Store, href: string, at: Route = route.peek(),
  pageHost: string = location.hostname): { host: string; folder: string; session: string; address: string } | null {
  if (!at.host || !at.session || !isLoopback(href) || onSessionMachine(store, at.host, pageHost)) return null;
  const agent = store.agent(at.host, at.session);
  return { host: at.host, folder: at.folder ?? agent?.worktree?.folder ?? agent?.cwd ?? "", session: at.session, address: href };
}

/** Lets the links of a session's page open on its machine (#8881). */
export function startMachineLinks(store: Store): void {
  globalThis.document?.addEventListener("click", (e) => {
    if (e.defaultPrevented || !(e.target instanceof Element)) return;
    const link = e.target.closest("a[href]");
    if (!(link instanceof HTMLAnchorElement)) return;
    const to = machineLink(store, link.href);
    if (!to) return;
    e.preventDefault();
    openTakeOver(to.host, to.folder, to.session, "browser", to.address);
  }, true);
}
