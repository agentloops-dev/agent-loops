// Run against a scratch host seeded with scripts/seed-sidebar.py and one pinned session.
// Pass WEB_URL and a scratch profile path. Pipe a browser pairing code to stdin.
// Approve the browser on the scratch Mac. For a paired profile, use empty stdin.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { launch } from "./cdp.mjs";

const [url, profile] = process.argv.slice(2);
const code = readFileSync(0, "utf8").trim();
const chrome = await launch({ profile });
try {
  const page = await chrome.page(url, { width: 1280, height: 900 });
  await page.eval('localStorage.setItem("featureFlags", JSON.stringify({"flag:dot-rows": false}))');
  await page.goto("about:blank");
  await page.goto(url + (code ? "#code=" + encodeURIComponent(code) + "&to=/agents" : "#/agents"));
  await page.waitFor('document.querySelector("nav")', 30_000);
  await page.eval('location.hash = "#/agents"');
  await page.waitFor('document.querySelector(".sidebar .row.session")', 30_000);
  const rows = ".sidebar .row.session";
  assert.deepEqual(await page.eval('[...document.querySelectorAll(".quiet-group h2")].map(el => el.textContent)'), ["Pinned", "Recent"]);
  assert.ok(await page.eval('document.querySelectorAll(".quiet-group .child .row.session").length > 0'));
  assert.ok(await page.eval(`[...document.querySelectorAll("${rows}")].every(row => row.querySelector(".row-dot"))`));
  await page.eval(`document.querySelector("${rows}").click()`);
  await page.waitFor(`document.querySelector("${rows}").matches(".chosen[aria-current=true]")`);
  await page.focus(rows);
  await page.key("ArrowDown");
  await page.waitFor(`document.querySelectorAll("${rows}")[1].matches(".chosen[aria-current=true]")`);
  console.log("Pinned, Recent, child rows, dots, selection and Down Arrow passed");
} finally {
  await chrome.close();
}
