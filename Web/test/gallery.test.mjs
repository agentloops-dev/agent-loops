import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdir, mkdtemp, readdir, rename, rm } from "node:fs/promises";
import { basename, join } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { buildGallery } from "../dev/build-gallery.mjs";
import { flakyUnderLoad } from "./flaky.mjs";

const web = fileURLToPath(new URL("../", import.meta.url));
const image = "mcr.microsoft.com/playwright:v1.60.0-noble@sha256:9bd26ad900bb5e0f4dee75839e957a89ae89c2b7ab1e76050e559790e946b948";

test("the web gallery matches the light and dark reference pictures", { timeout: 150_000, skip: flakyUnderLoad("#10346") }, async () => {
  const cache = join(web, "node_modules/.cache");
  await mkdir(cache, { recursive: true });
  const out = await mkdtemp(join(cache, "gallery-"));
  const container = basename(out);
  const update = process.env.UPDATE_GALLERY === "1";
  try {
    await buildGallery(out);
    const result = spawnSync("docker", [
      "run", "--rm", "--init", "--network=none", "--env", "HOME=/tmp",
      "--name", container,
      "--user", `${process.getuid()}:${process.getgid()}`,
      "--mount", `type=bind,source=${web},target=/web,readonly`,
      "--mount", `type=bind,source=${out},target=/gallery`,
      image, "node", "/web/test/Gallery/capture.mjs", ...(update ? ["--update"] : []),
    ], { encoding: "utf8", timeout: 120_000 });
    if (result.error) {
      if (result.error.code === "ETIMEDOUT") spawnSync("docker", ["rm", "-f", container], { stdio: "ignore", timeout: 5000 });
      throw result.error;
    }
    assert.equal(result.status, 0, result.stdout + result.stderr);
    if (update) {
      const actual = join(out, "actual");
      const [architecture] = await readdir(actual);
      assert(architecture, "No pictures were captured");
      const snapshots = join(web, "test/Gallery/Snapshots", architecture);
      await rm(snapshots, { recursive: true, force: true });
      await rename(join(actual, architecture), snapshots);
    }
  } catch (error) {
    const actual = join(out, "actual");
    const saved = join(cache, "gallery-actual");
    await rm(saved, { recursive: true, force: true });
    await rename(actual, saved).catch((failure) => { if (failure.code !== "ENOENT") throw failure; });
    throw error;
  } finally {
    await rm(out, { recursive: true, force: true });
  }
});
