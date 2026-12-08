import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { buildGallery } from "./build-gallery.mjs";
import { serve } from "./server.mjs";

const out = await mkdtemp(join(tmpdir(), "web-gallery-"));
try {
  await buildGallery(out);
  const server = await serve(out, fileURLToPath(new URL("../dist", import.meta.url)), Number(process.env.PORT ?? 4173));
  console.log(`${server.url}/#/gallery`);
  await new Promise((resolve) => {
    process.once("SIGINT", resolve);
    process.once("SIGTERM", resolve);
  });
  server.close();
} finally {
  await rm(out, { recursive: true, force: true });
}
