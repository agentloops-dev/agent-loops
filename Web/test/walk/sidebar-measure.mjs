// The web Sessions sidebar's measures for the quieter UI epic (#9832): the baseline (#9849) and
// the check after the change (#9850) run this same script on the same seed
// (scripts/seed-sidebar.py), so the two are compared like for like.
//
//   node Web/test/walk/sidebar-measure.mjs <ROOT> <WEB_URL> <browser code> [runs]
//
// In headless Chrome with a throwaway profile, 1440x900. Prints, each the median of RUNS loads:
//   first list (mark)     the page's `agents:first-list` mark: the list is in hand
//   first rows drawn      the first moment a session row is in the DOM, from the page's start
//   row click to chat     a real click (CDP mouse events) on a row to its chat shown: the
//                         `agents:session-open` measure, and the click's Event Timing duration (INP)
//   scroll hitches        the sidebar scrolled top to bottom 40 px a frame: frames over 20 ms
//   DOM nodes per row     the elements in one session row (.nav-item), median and most
// INP shows -1 when the click took under 16 ms: Event Timing reports no shorter event.
// ROOT is the run-app root whose scratch window approves this browser into the machine lock (#3490).

import { execFileSync } from "node:child_process";
import { launch } from "./cdp.mjs";

const [root, webURL, code, runsArg] = process.argv.slice(2);
if (!root || !webURL || !code) {
  console.error("usage: sidebar-measure.mjs <ROOT> <WEB_URL> <browser code> [runs]");
  process.exit(2);
}
const runs = Number(runsArg ?? 5);
const walkPy = new URL("../../../.agents/skills/run-app/scripts/walk.py", import.meta.url).pathname;
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const ROW = ".nav-item .row.session";

const chrome = await launch({ profile: `/tmp/sidebar-measure-chrome-${process.pid}` });
try {
  const page = await chrome.page(`${webURL}#code=${encodeURIComponent(code)}`, { width: 1440, height: 900 });
  // The first session row's time, and every click's Event Timing duration, from the page's start.
  await page.onNewDocument(`
    window.__rows = -1; window.__clicks = [];
    new MutationObserver((_, o) => {
      if (document.querySelector(${JSON.stringify(ROW)})) { window.__rows = performance.now(); o.disconnect(); }
    }).observe(document, { childList: true, subtree: true });
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) if (e.name === "click" || e.name === "pointerup") window.__clicks.push(e.duration);
    }).observe({ type: "event", durationThreshold: 0, buffered: true });
  `);
  await page.waitFor(`performance.getEntriesByName("agents:first-list").length > 0`, 60_000);
  await page.eval(`location.hash = "#/agents"`);
  await sleep(2000);
  const asked = `document.body.innerText.includes("Approve this device on another of your devices.")`;
  for (let i = 0; i < 30 && await page.eval(asked); i++) {
    // The Mac folds a browser's join card to one line (#10079): open it, then compare and approve.
    // The cards are drawn in a project window; open one first (`walk.py ROOT menu File "Open Project…"`).
    for (const label of ["=Not now", "asks to join your devices", "=Compare Digits", "=Approve"]) {
      try { execFileSync("python3", [walkPy, root, "press", label], { stdio: "ignore", timeout: 20_000 }); } catch { /* not on screen yet */ }
    }
    await sleep(2000);
  }
  await page.waitFor(`!${asked}`, 10_000);
  await page.eval("location.reload()");
  await sleep(1500);
  await page.waitFor(`performance.getEntriesByName("agents:first-list").length > 0`, 30_000);
  // Every folder unfolded, as the window shows its project's sessions; a lead's children stay
  // folded, as on the Mac. The page keeps the folds, so each load after draws the same rows.
  await page.eval(`document.querySelectorAll('button.disclosure[aria-expanded="false"]').forEach((b) => b.click())`);
  await sleep(1500);
  const url = await page.eval("location.href");

  const times = { "first list (mark)": [], "first rows drawn": [], "row click to chat": [], "row click INP": [], "scroll hitches": [] };
  let rows = 0;
  for (let i = 0; i < runs; i++) {
    await page.goto("about:blank");
    await page.goto(url);
    await page.waitFor(`window.__rows >= 0 && performance.getEntriesByName("agents:first-list").length > 0`, 30_000).catch(() => {});
    await sleep(1500);
    times["first list (mark)"].push(await page.eval(`performance.getEntriesByName("agents:first-list").at(-1)?.startTime ?? -1`));
    times["first rows drawn"].push(await page.eval("window.__rows"));
    rows = await page.eval(`document.querySelectorAll(${JSON.stringify(ROW)}).length`);

    // A real click on the fifth row in sight, its middle.
    const box = await page.eval(`(() => {
      const r = [...document.querySelectorAll(${JSON.stringify(ROW)})].filter((e) => !e.closest(".chosen") && !e.classList.contains("chosen"))[4]
        ?.getBoundingClientRect();
      return r ? { x: r.x + r.width / 2, y: r.y + r.height / 2 } : null;
    })()`);
    const before = await page.eval(`performance.getEntriesByName("agents:session-open", "measure").length`);
    await page.eval("window.__clicks = []");
    if (box) {
      for (const type of ["mousePressed", "mouseReleased"]) {
        await page.raw("Input.dispatchMouseEvent", { type, x: box.x, y: box.y, button: "left", clickCount: 1 });
      }
    }
    const came = await page.waitFor(`performance.getEntriesByName("agents:session-open", "measure").length > ${before}`, 15_000)
      .then(() => true, () => false);
    times["row click to chat"].push(came ? await page.eval(`performance.getEntriesByName("agents:session-open", "measure").at(-1).duration`) : -1);
    await sleep(500);
    times["row click INP"].push(await page.eval("Math.max(-1, ...window.__clicks)"));

    // The sidebar's own scroller, top to bottom, 40 px a frame.
    times["scroll hitches"].push(await page.eval(`(async () => {
      let s = document.querySelector(${JSON.stringify(ROW)});
      while (s && !(s.scrollHeight > s.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(s).overflowY))) s = s.parentElement;
      if (!s) return -1;
      s.scrollTop = 0;
      const frame = () => new Promise((r) => requestAnimationFrame(r));
      await frame();
      let last = performance.now(), hitches = 0, frames = 0;
      while (s.scrollTop + s.clientHeight < s.scrollHeight - 1) {
        s.scrollTop += 40;
        await frame();
        const now = performance.now();
        frames++;
        if (now - last > 20) hitches++;
        last = now;
      }
      window.__frames = frames;
      return hitches;
    })()`));
  }

  const nodes = await page.eval(`[...document.querySelectorAll(".nav-item")].filter((e) => e.querySelector(".row.session"))
    .map((e) => e.querySelectorAll("*").length + 1).sort((a, b) => a - b)`);
  const median = (values) => {
    const kept = values.filter((v) => v >= 0).sort((a, b) => a - b);
    return kept.length ? Math.round(kept[Math.floor((kept.length - 1) / 2)]) : "-";
  };
  for (const [name, values] of Object.entries(times)) {
    console.log(`web: ${name.padEnd(20)} median ${String(median(values)).padStart(6)}  (all: ${values.map(Math.round).join(" ")})`);
  }
  console.log(`web: session rows in the DOM ${rows}, scroll frames ${await page.eval("window.__frames")}`);
  console.log(`web: DOM nodes per row   median ${median(nodes)}, most ${nodes.at(-1) ?? "-"}, fewest ${nodes[0] ?? "-"} (${nodes.length} rows)`);
} finally {
  await chrome.close();
}
