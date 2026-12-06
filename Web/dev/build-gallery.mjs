import { copyFile, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
import { lucide } from "../lucide.mjs";

const web = fileURLToPath(new URL("../", import.meta.url));

export async function buildGallery(out) {
  const index = await readFile(join(web, "index.html"), "utf8");
  await writeFile(join(out, "index.html"), index
    .replace('<link rel="stylesheet" href="/app.css">', "")
    .replace('src="/app.js"', 'src="/gallery-start.js"'));
  await copyFile(join(web, "dev/start.js"), join(out, "gallery-start.js"));
  await build({
    absWorkingDir: web, entryPoints: ["dev/gallery.tsx"], bundle: true, format: "esm",
    jsx: "automatic", jsxImportSource: "preact", plugins: [lucide], outfile: join(out, "gallery-page.js"),
  });
  const css = await readFile(join(web, "dist/app.css"), "utf8");
  const layout = await readFile(join(web, "dev/gallery.css"), "utf8");
  // Every state is visible at once. Add preview selectors to the same rules as the
  // browser's states, with the same specificity. The production stylesheet stays intact.
  const interaction = css.replace(/:(hover|active|focus-visible|focus)(?![\w-])/g, (pseudo, state) =>
    `:is(${pseudo},[data-gallery-${state === "focus-visible" ? "focus" : state}])`);
  for (const theme of ["light", "dark"]) {
    const appearance = interaction.replace(/\(prefers-color-scheme:\s*(light|dark)\)/g, (_, scheme) =>
      scheme === theme ? "(min-width: 0px)" : "(max-width: 0px)");
    await writeFile(join(out, `gallery-${theme}.css`), `${appearance}\n${layout}`);
  }
}
