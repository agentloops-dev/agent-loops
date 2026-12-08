// The #8550 walk: the web machine page in its five groups (#8547), on a scratch control plane. Shoots it online (with the
// admin's Control plane group, Software and Identity & links folded and then open), while it sets itself up (by writing the
// installer's reports to <root>/setup-reports.jsonl, as the #5354 walk does), and offline: it waits for <out dir>/offline,
// which the person running it writes after stopping the scratch host.
//
//   node Web/test/walk/machineGroups8550.mjs <WEB_URL> <browser code> <root> <out dir>

import { appendFileSync, existsSync, mkdirSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { launch } from "./cdp.mjs";

const [webURL, code, root, out] = process.argv.slice(2);
const js = JSON.stringify;
mkdirSync(out, { recursive: true });
const report = (step, state, more = {}) => appendFileSync(`${root}/setup-reports.jsonl`, `${js({ step, state, ...more })}\n`);

const chrome = await launch({ profile: `${out}-chrome` });
let page;
try {
  page = await chrome.page(webURL, { width: 1000, height: 2000 });
  await page.onNewDocument(`(() => { const W = window.WebSocket; window.WebSocket = function (...a) { const s = new W(...a); window.__walkSocket = s; return s; }; window.WebSocket.prototype = W.prototype; })();`);
  await page.goto(webURL);
  await page.waitFor(`document.querySelector("textarea") || document.body.textContent.includes("Settings")`, 20_000);
  if (await page.eval(`!!document.querySelector("textarea")`)) {
    await page.focus("textarea");
    await page.type(code);
    await page.press("Connect");
    await page.waitFor(`!document.querySelector("textarea") && document.body.textContent.includes("Settings")`, 20_000);
  }
  console.log("paired; approve this browser in the scratch window");
  await page.waitFor(`!document.body.textContent.includes("Approve this device")`, 180_000).catch(() => console.log("note: not approved"));
  // Load again once approved, so the host answers the page's own reads.
  await page.goto(webURL);
  await page.waitFor(`document.body.textContent.includes("Settings")`, 20_000);
  await sleep(3_000);
  await page.eval(`window.__walkReplies = {}; window.__walkSocket.addEventListener("message", (e) => { try { const m = JSON.parse(e.data); if (String(m.id).startsWith("walk-")) window.__walkReplies[m.id] = m; } catch {} })`);
  await page.eval(`window.__walkSocket.send(${js(js({ jsonrpc: "2.0", id: "walk-1", method: "machines/list", params: {} }))})`);
  await page.waitFor(`!!window.__walkReplies["walk-1"]`, 30_000);
  const hosts = await page.eval(`window.__walkReplies["walk-1"].result`);
  const host = (hosts?.machines ?? hosts ?? []).find((h) => h.state === "online");
  if (!host) throw new Error("no online machine");
  const origin = new URL(webURL).origin;
  await page.goto(`${origin}/#/machines/machine-${host.id}`);
  await page.waitFor(`document.body.textContent.includes("Capacity")`, 60_000);

  report("install", "done", { detail: "Agents 0.42.0" });
  report("compare", "done", { detail: "123 456: the machine that joined is the one made" });
  report("runtimes", "running", { detail: "Claude: 210 of 500 MB" });
  report("projects", "running", { detail: "website: running .agents/setup.sh" });
  await page.waitFor(`document.body.textContent.includes("Setting up")`, 60_000).catch(() => console.log("note: no set-up chip"));
  await sleep(8_000);
  await page.shot(`${out}/web-setting-up.png`);

  report("runtimes", "done", { detail: "Claude 2.1.9, Codex 0.98" });
  report("projects", "done", { detail: "website, on main" });
  report("signIn", "done", { detail: "Claude with a key from Secrets" });
  report("smoke", "done", { detail: "Answered in 4 s" });
  await page.waitFor(`!document.body.textContent.includes("Setting up")`, 60_000).catch(() => console.log("note: still setting up"));
  await sleep(8_000);
  await page.shot(`${out}/web-online.png`);
  // The admin's view with both folded groups opened: every section, Control plane last.
  await page.eval(`document.querySelectorAll("details.machine-group-fold").forEach((d) => { d.open = true; })`);
  await sleep(3_000);
  await page.shot(`${out}/web-admin.png`);
  await page.eval(`document.querySelectorAll("details.machine-group-fold").forEach((d) => { d.open = false; })`);

  console.log("stop the scratch host now, then touch", `${out}/offline`);
  while (!existsSync(`${out}/offline`)) await sleep(1_000);
  await page.waitFor(`document.body.textContent.includes("is offline")`, 120_000).catch(() => console.log("note: not offline yet"));
  await sleep(3_000);
  await page.shot(`${out}/web-offline.png`);
  console.log("done");
} catch (e) {
  console.log(`FAIL ${e.message}`);
  if (page) await page.shot(`${out}/web-failed-walk.png`).catch(() => undefined);
  process.exitCode = 1;
} finally {
  await chrome.close();
}
