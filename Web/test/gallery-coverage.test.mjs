// Every component that design/components.json lists for the web has a sample in the web gallery,
// and every sample is one of them (#8631). The Swift gallery has the same test for the Mac and
// the Remote (App/Tests/Gallery/GallerySnapshotTests.swift).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { samples, tierClients, webComponents, catalog } = await load("test/gallery-entry.ts");

/** Components listed for the web that the gallery does not draw yet, each with the issue that
 *  adds it. Only take names out of this list. */
const knownGaps = {
  "Machine project choices": "#8782",
  "Stored file preview": "#8782",
};

test("every component's tier is one the gallery knows", () => {
  const unknown = catalog.components.filter((component) => !tierClients[component.tier]).map(({ name, tier }) => `${name} (${tier})`);
  assert.deepEqual(unknown, [], "components.json tiers with no clients in Web/dev/catalog.ts");
});

test("every component listed for the web has a gallery sample", () => {
  const missing = webComponents.map(({ name }) => name).filter((name) => !samples[name] && !knownGaps[name]);
  assert.deepEqual(missing, [], "components.json components with no sample in Web/dev/samples.tsx");
});

test("a known gap is still a gap", () => {
  const listed = new Set(webComponents.map(({ name }) => name));
  const closed = Object.keys(knownGaps).filter((name) => samples[name] || !listed.has(name));
  assert.deepEqual(closed, [], "take these out of knownGaps in this test");
});

test("every gallery sample is a component listed for the web", () => {
  const listed = new Set(webComponents.map(({ name }) => name));
  const extra = Object.keys(samples).filter((name) => !listed.has(name));
  assert.deepEqual(extra, [], "samples in Web/dev/samples.tsx that components.json does not list for the web");
});
