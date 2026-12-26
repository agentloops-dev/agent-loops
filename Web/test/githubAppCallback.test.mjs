// The hand-back page's message for the organisation's GitHub App setup under way only.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const c = await load("src/model/connectorSetup.ts");

test("the hand-back page's message counts only for the setup's own state", () => {
  const ok = { origin: "https://oauth.agentloops.dev", data: { type: "agents-oauth-callback", code: "c0de", state: "ab.cd" } };
  assert.deepEqual(c.githubAppCallback(ok, "ab.cd"), { state: "ab.cd", code: "c0de" });
  assert.equal(c.githubAppCallback(ok, "other"), undefined);
  assert.equal(c.githubAppCallback({ ...ok, origin: "https://evil.example" }, "ab.cd"), undefined);
});
