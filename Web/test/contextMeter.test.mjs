import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { ContextMeter } = await load("src/views/PromptStatus.tsx");
const session = { state: "ready", createdAt: 1, lastActivityAt: 2 };
const meter = (agent, costs) => ContextMeter({ agent: { ...session, ...agent }, costs });

test("the context meter is absent without measurements and retains the ring without a price", () => {
  assert.equal(meter({}), null);
  assert.equal(meter({ lastActivityAt: 1 }), null);
  const [ring, figure] = meter({ usage: { used: 20, size: 100 } }).props.children;
  assert.equal(ring.props["aria-label"], "20% context used");
  assert.equal(figure, null);
});

test("the meter shows a reported zero price or an applicable token figure", () => {
  const [, price] = meter({ costToDate: { USD: 0 } }).props.children;
  assert.match(price, /0[.,]00/);
  const [, tokens] = meter({ tokensToDate: 15, tokenCeiling: 30 }).props.children;
  assert.equal(tokens, "15 of 30 tokens");
});
