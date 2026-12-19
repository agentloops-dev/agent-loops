// Compare Before and After (#9654): the pictures a session's chat holds, as SessionPicturesTests.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const p = await load("src/model/sessionPictures.ts");
const image = (data, mimeType = "image/png") => ({ type: "image", data, mimeType });

test("sessionPictures: in chat order from each source", () => {
  const pictures = p.sessionPictures([
    { id: "a", kind: { userMessage: { _0: "look", blocks: [{ type: "text", text: "look" }, image("AQ==")] } } },
    { id: "b", kind: { agentMessage: { text: "", blocks: [image("Ag==", "image/jpeg")] } } },
    { id: "c", kind: { toolCall: { _0: { title: "Screenshot", content: [{ type: "content", content: image("Aw==") }] } } } },
  ]);
  assert.deepEqual(pictures.map((x) => x.data), ["AQ==", "Ag==", "Aw=="]);
  assert.deepEqual(pictures.map((x) => x.from), ["person", "agent", "tool"]);
  assert.equal(p.pictureName(pictures[0]), "Picture 1 · from you");
});

test("sessionPictures: a repeat, an empty one and a non-picture are left out", () => {
  const pictures = p.sessionPictures([
    { id: "a", kind: { agentMessage: { text: "", blocks: [image("AQ=="), image("AQ=="), { type: "image", data: "", mimeType: "image/png", uri: "https://example.com/a.png" }, image("Ag==", "text/html")] } } },
  ]);
  assert.deepEqual(pictures.map((x) => x.data), ["AQ=="]);
});

test("beforeOf: the previous picture, else the next", () => {
  const pictures = p.sessionPictures([{ id: "a", kind: { agentMessage: { text: "", blocks: [image("AQ=="), image("Ag==")] } } }]);
  assert.equal(p.beforeOf(pictures[1], pictures).data, "AQ==");
  assert.equal(p.beforeOf(pictures[0], pictures).data, "Ag==");
  assert.equal(p.beforeOf(pictures[0], [pictures[0]]), undefined);
});
