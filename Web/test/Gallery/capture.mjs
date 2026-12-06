import assert from "node:assert/strict";
import { mkdir, readdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { serve } from "../../dev/server.mjs";
import { launch } from "../walk/cdp.mjs";

const update = process.argv.includes("--update");
const gallery = "/gallery";
const architecture = process.arch === "x64" ? "amd64" : process.arch;
const snapshots = join("/web/test/Gallery/Snapshots", architecture);
const actual = join(gallery, "actual", architecture);
const browsers = await readdir("/ms-playwright");
const chromium = browsers.find((name) => /^chromium-\d+$/.test(name));
assert(chromium, "The image must contain Chromium");
const server = await serve(gallery, "/web/dist");
const chrome = await launch({
  path: `/ms-playwright/${chromium}/${process.arch === "arm64" ? "chrome-linux" : "chrome-linux64"}/chrome`,
  stderr: "inherit",
  profile: "/tmp/gallery-chrome",
  args: ["--no-sandbox", "--disable-dev-shm-usage", "--disable-gpu", "--force-color-profile=srgb"],
});
try {
  await mkdir(actual, { recursive: true });
  const page = await chrome.page(undefined, { width: 1120, height: 800 });
  await page.cdp("Emulation.setDeviceMetricsOverride", { width: 1120, height: 800, deviceScaleFactor: 1, mobile: false });
  await page.cdp("Emulation.setTimezoneOverride", { timezoneId: "UTC" });
  // Session and update previews use the same date on every run.
  await page.onNewDocument(`
    const time = Date.UTC(2026, 11, 5, 12);
    Date = new Proxy(Date, {
      apply: () => new Date(time).toString(),
      construct: (target, args) => Reflect.construct(target, args.length ? args : [time]),
      get: (target, key) => key === "now" ? () => time : Reflect.get(target, key),
    });
  `);
  const files = [];
  const changed = [];
  for (const theme of ["light", "dark"]) {
    await page.goto(`${server.url}/?theme=${theme}#/gallery`);
    await page.waitFor(`document.querySelector(".gallery-entry iframe")?.contentDocument?.querySelector("dialog[open]")`);
    const entries = await page.eval(`(async () => {
      await document.fonts.ready;
      await document.querySelector(".gallery-entry iframe").contentDocument.fonts.ready;
      for (const doc of [document, document.querySelector(".gallery-entry iframe").contentDocument]) {
        for (const animation of doc.getAnimations()) {
          if (animation.effect.getTiming().iterations === Infinity) {
            animation.pause();
            animation.currentTime = 0;
          } else {
            animation.finish();
          }
        }
      }
      return [...document.querySelectorAll("[data-gallery-entry]")].map(element => {
        const { x, y, width, height } = element.getBoundingClientRect();
        return { name: element.dataset.galleryEntry, x: Math.floor(x), y: Math.floor(y),
          width: Math.ceil(x + width) - Math.floor(x), height: Math.ceil(y + height) - Math.floor(y) };
      });
    })()`);
    assert(entries.length > 0, "The gallery is empty");
    for (const { name, ...clip } of entries) {
      assert(clip.width > 0 && clip.height > 0, `Empty entry: ${name}`);
      const file = `${theme}-${name}.png`;
      files.push(file);
      const { data } = await page.cdp("Page.captureScreenshot", {
        format: "png", clip: { ...clip, scale: 1 }, captureBeyondViewport: true,
      });
      const picture = Buffer.from(data, "base64");
      if (update) {
        await writeFile(join(actual, file), picture);
      } else {
        const reference = await readFile(join(snapshots, file)).catch(error => {
          if (error.code !== "ENOENT") throw error;
        });
        if (!reference?.equals(picture)) {
          changed.push(file);
          await writeFile(join(actual, file), picture);
        }
      }
    }
  }
  assert.deepEqual(page.errors, [], "Browser errors while rendering the gallery");
  if (!update) {
    const stored = await readdir(snapshots).catch(error => {
      if (error.code !== "ENOENT") throw error;
      return [];
    });
    const extra = stored.filter(file => !files.includes(file));
    assert(changed.length === 0 && extra.length === 0, [
      `Changed or missing ${architecture} pictures: ${changed.join(", ")}`,
      `Unused pictures: ${extra.join(", ")}`,
      "Review Web/node_modules/.cache/gallery-actual. To accept changes, run UPDATE_GALLERY=1 node --test test/gallery.test.mjs from Web.",
    ].join("\n"));
  }
} finally {
  await chrome.close();
  server.close();
}
