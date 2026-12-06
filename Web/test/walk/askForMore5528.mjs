// The #5528 walk: Ask for More of a budget. As the scratch control plane's admin, sets a $0.01 a day Stop budget of the
// organisation and a seat price for Claude, so a seated turn reaches it; then walks the page in headless Chrome: the
// holder's Asks for More on Reports ▸ Spend and Console ▸ Requests, and Approve. A budget with no holder is the admins' to answer, so the scratch admin is its holder.
//
//   node Web/test/walk/askForMore5528.mjs <WEB_URL> set <browser code>
//   node Web/test/walk/askForMore5528.mjs <WEB_URL> status <browser code>
//   node Web/test/walk/askForMore5528.mjs <WEB_URL> answer <browser code> - <out dir>
//
// The ask itself is made from the scratch window (walk.py), where the chat is: a new browser first waits for the
// machine lock.

import { setTimeout as sleep } from "node:timers/promises";
import { load } from "../load.mjs";
import { launch } from "./cdp.mjs";

const w = await load("test/wire.ts");
const [webURL, phase, code, title, out] = process.argv.slice(2);

/** Pairs as a browser at `base`, then connects again as itself; returns a raw line client. */
async function paired(base, codeText, name) {
  const origin = new URL(base).origin;
  const url = base.replace(/^http/, "ws").replace(/\/$/, "") + "/v1/connect";
  const code = w.parseCode(codeText);
  if (!code) throw new Error("not a client code");
  const keys = new w.MemoryKeyStore();
  let socket = await opened(url, origin);
  await w.pair(linesOf(socket), code, origin, name, async () => {
    const { pair, publicRaw } = await w.makeKeyPair();
    const client = w.newClientID();
    keys.record = { privateKey: pair.privateKey, publicKey: pair.publicKey, client,
      control: w.base64url(code.controlKey), paired: "" };
    return { client, publicRaw };
  }, undefined, "browser");
  socket.close();
  socket = await opened(url, origin);
  const lines = linesOf(socket);
  await w.connect(lines, keys.record, origin, undefined, "browser");
  let id = 0;
  return {
    async ask(method, params = {}) {
      id += 1;
      socket.send(JSON.stringify({ m: { jsonrpc: "2.0", id, method, params } }));
      for (;;) {
        const frame = JSON.parse(await lines.next(30_000));
        const reply = typeof frame.m === "string" ? JSON.parse(frame.m) : frame.m;
        if (reply?.id === id) return reply.error ? { error: reply.error } : { result: reply.result };
      }
    },
    close() { socket.close(); },
  };
}

function opened(url, origin) {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(url, { headers: { Origin: origin } });
    socket.onopen = () => resolve(socket);
    socket.onerror = (event) => reject(new Error(`could not open ${url}: ${event.message ?? "error"}`));
  });
}

function linesOf(socket) {
  const lines = new w.Lines(socket);
  socket.onmessage = (event) => lines.push(String(event.data));
  socket.onclose = () => lines.end(new Error("closed"));
  return lines;
}

if (phase === "set") {
  const admin = await paired(webURL, code, "ask5528 admin");
  const set = await admin.ask("reports/setPolicy", { budgetsUSD: {}, seatsUSD: { claude: 300 },
    budgets: [{ id: "", scope: "org", amount: 0.01, currency: "USD", period: "day", mode: "stop" }] });
  console.log("reports/setPolicy:", set.error ? `REFUSED ${set.error.message}` : JSON.stringify(set.result.budgets));
  admin.close();
  process.exit(0);
}

if (phase === "status") {
  const admin = await paired(webURL, code, "ask5528 status");
  const got = await admin.ask("reports/usage", { range: "day", scope: { kind: "org" } });
  console.log(got.error ? `REFUSED ${got.error.message}` : JSON.stringify({ budgets: got.result.budgets, rows: got.result.rows?.length }));
  admin.close();
  process.exit(0);
}

const chrome = await launch({ profile: `/tmp/run-ask5528-chrome-${process.pid}` });
chrome.pages = [];
try {
  // The holder's side reads the control plane only, so it needs no machine lock: the ask is made from the window.
  const page = await chrome.page(webURL, { width: 1280, height: 900 });
  chrome.pages.push(page);
  await page.waitFor(`document.querySelector("textarea")`);
  await page.focus("textarea");
  await page.type(code);
  await page.press("Connect");
  await sleep(6000);
  await page.eval(`location.hash = "#/reports/spend"`);
  await page.waitFor(`document.getElementById("budget-asks")`, 60_000);
  await sleep(2000);
  await page.shot(`${out}/web-spend-asks.png`);
  console.log("asks:", await page.eval(`document.getElementById("budget-asks").parentElement.innerText.replace(/\\n+/g, " / ")`));
  await page.eval(`location.hash = "#/requests"`);
  await page.waitFor(`document.getElementById("budget-asks")`, 20_000);
  await sleep(1500);
  await page.shot(`${out}/web-requests.png`);
  await page.eval(`location.hash = "#/reports/spend"`);
  await page.waitFor(`document.getElementById("budget-asks")`, 20_000);
  await sleep(1000);
  await page.press("Approve");
  await page.waitFor(`!document.getElementById("budget-asks")`, 20_000);
  await sleep(2500);
  await page.shot(`${out}/web-approved-spend.png`);
  console.log("budget:", await page.eval(`document.querySelector(".report-budget")?.innerText ?? ""`));
} catch (error) {
  // Where the page was when a step did not come: a shot to read, never one for the PR.
  for (const page of chrome.pages ?? []) await page.shot(`${out}/debug.png`).catch(() => {});
  throw error;
} finally {
  await chrome.close();
}
