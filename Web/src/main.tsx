// The web remote's entry point (spec 071).
// First, so a code or an org provider's ticket in the address is gone before the router reads it (#109, #1002).
import { linkedCode, oidcBack } from "./pairLink";
// A sign-in's answer that the hand-back page sent here (#6074), given to the tab that waits for it.
import { handBack } from "./oauthHandBack";
import { render } from "preact";
import { App } from "./App";
import { Store } from "./model/store";
import { Session } from "./session";
import { startPresence } from "./presence";
import { openPushedBudgetAsk } from "./views/chat/PolicyStopCard";
import { dropWebPush, startPageNotices } from "./pageNotices";
import { forgetPins } from "./model/machineLock";
import { forgetForm } from "./model/startForm";
import { effect } from "@preact/signals";
import { startAgentLinks } from "./model/agentLink";
import { startMachineLinks } from "./model/loopbackLink";
import { startSpinnerClock } from "./spinnerClock";
import { LocalCopy, setWorkCopy, startLocalCopy } from "./model/localCopy";
import { WorkCache, setWorkCache } from "./model/workCache";
import { keyValueStores, measureKeyValue, startStoreReport } from "./model/clientStoreReport";

handBack();
const session = new Session();
const store = new Store(session.link);
startPresence(store);
openPushedBudgetAsk();
startPageNotices(store);
startAgentLinks(store);
startMachineLinks(store);
startSpinnerClock();
// This device's copy of the sessions (#4790): drawn at once, written only while signed in.
const copy = new LocalCopy();
startLocalCopy(store, copy);
setWorkCopy(copy);
// Work's cache (#6356): the Work records this device read, written only while signed in, and gone at sign-out.
const work = new WorkCache();
setWorkCache(work);
store.drafts.open();
// This page's own store sizes, for Reports ▸ Store sizes (#7204): its caches, and its small stores (#8377).
const sizes = startStoreReport({ "client.web-local-copy": copy, "client.web-work-cache": work },
  (stores) => session.link.call("reports/sendStoreSizes", { stores }), undefined,
  () => measureKeyValue(keyValueStores, { local: globalThis.window?.localStorage, session: globalThis.window?.sessionStorage }));
effect(() => {
  const kind = session.state.value.kind;
  if (kind === "open" || kind === "down") { copy.open(); work.open(); }
  sizes.connected(kind === "open");
});
// Forgotten, here or in another tab (#3670): the drafts, the lock pins and the push subscription
// were that control plane's, and go with it, as does the copy, deleted with the keys (#4790).
effect(() => {
  const kind = session.state.value.kind;
  if (kind === "unpaired" || kind === "pairing") { copy.forget(); work.forget(); }
  if (kind !== "forgotten") return;
  copy.forget();
  work.forget();
  store.drafts.clear();
  forgetPins();
  forgetForm(globalThis.localStorage);
  void dropWebPush();
});
const root = document.getElementById("app");
if (root) render(<App session={session} store={store} />, root);
session.start(linkedCode, oidcBack);
// A tab coming back into view tries again at once (contracts/browser-auth.md, "Closing"), or checks
// a link that stayed up while its heartbeat rested (#170).
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible") session.link.retryNow();
});
// And so does the network coming back, as the window and the Remote do on a network change (#82).
addEventListener("online", () => session.link.retryNow());
// A code put in the address of a page already open changes only its fragment (#4129): load the
// page again, so the code is taken as at the start.
addEventListener("hashchange", () => {
  if (location.hash.startsWith("#code=")) location.reload();
});
