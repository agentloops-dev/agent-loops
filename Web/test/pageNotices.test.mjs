// The page's own notification for a notice (#2860): only a notice sent to the "mac" surface, with
// a sound, while the page is allowed and in front; it names the notice's line.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const pageNotices = await load("src/pageNotices.ts");

const need = { id: { notice: "line" }, kind: "notice", raisedAt: 0, folder: "file:///work/", headline: { h1: "work", h2: "Fix", h3: "Done" } };
const change = { needID: { notice: "line" }, need, to: { mac: {} }, alert: true };

test("a notice sent to the computer posts here while the page is in front", () => {
  assert.equal(pageNotices.noticeToPost(change, "granted", true), "line");
});

test("nothing posts when it is not allowed, not in front, elsewhere, quiet or no notice", () => {
  assert.equal(pageNotices.noticeToPost(change, "default", true), undefined);
  assert.equal(pageNotices.noticeToPost(change, "granted", false), undefined);
  assert.equal(pageNotices.noticeToPost({ ...change, to: { device: "phone" } }, "granted", true), undefined);
  assert.equal(pageNotices.noticeToPost({ ...change, alert: false }, "granted", true), undefined);
  const permission = { needID: { permission: "p" }, need: { ...need, id: { permission: "p" }, kind: "permission" }, to: { mac: {} }, alert: true };
  assert.equal(pageNotices.noticeToPost(permission, "granted", true), undefined);
});

test("the page says whether it may show them", () => {
  assert.match(pageNotices.pagePermissionText("default"), /^Allow notifications/);
  assert.match(pageNotices.pagePermissionText("denied"), /blocks/);
});

// Web Push (#1486): what the worker shows, where it can be had, and what Settings says.
const pushItem = await load("src/pushItem.ts");

test("a Web Push shows the need's words, buzzing only for an alert, one a need", () => {
  const shown = pushItem.notificationFor({ needID: { permission: "P" }, alert: true, headline: { h1: "work", h2: "Fix the gallery", h3: "may run" } });
  assert.equal(shown.title, "Fix the gallery");
  assert.equal(shown.options.body, "may run");
  assert.equal(shown.options.silent, false);
  assert.equal(shown.options.tag, 'need:{"permission":"P"}');
  const quiet = pushItem.notificationFor({ needID: { permission: "P" }, alert: false });
  assert.equal(quiet.title, "Dragon Rider");
  assert.equal(quiet.options.body, "An agent needs you");
  assert.equal(quiet.options.silent, true);
  assert.equal(quiet.options.data.open, "/");
});

test("a machine's notice opens the machines, not a chat (#3682)", () => {
  assert.equal(pageNotices.isMachineNotice("disk:/"), true);
  assert.equal(pageNotices.isMachineNotice("e0000000-0000-4000-8000-000000000006"), false);
  const disk = pushItem.notificationFor({ needID: { notice: "disk:/" }, alert: true, headline: { h1: "mac", h2: "Disk almost full", h3: "1.5 GB free" } });
  assert.equal(disk.title, "Disk almost full");
  assert.equal(disk.options.data.open, "/#/machines/machines");
});

test("Web Push needs a worker and a push manager; on iOS, the Home Screen", () => {
  assert.equal(pageNotices.webPushHere(true, true, false), "off");
  assert.equal(pageNotices.webPushHere(true, false, true), "homeScreen");
  assert.equal(pageNotices.webPushHere(false, false, false), "unsupported");
  assert.match(pageNotices.webPushText("homeScreen"), /Home Screen/);
  assert.match(pageNotices.webPushText("on"), /page closed/);
  assert.match(pageNotices.webPushText("none"), /no Web Push/);
  assert.equal(pageNotices.webPushText("off"), "");
});

test("a key is said in base64url without padding", () => {
  assert.equal(pageNotices.base64url(new Uint8Array([251, 255, 0]).buffer), "-_8A");
  assert.equal(pageNotices.base64url(null), "");
});

test("base64url encodes a large key buffer without spreading its bytes", () => {
  const bytes = new Uint8Array(1 << 20).fill(255);
  assert.equal(pageNotices.base64url(bytes.buffer), Buffer.from(bytes).toString("base64url"));
});

test("only a reached budget push opens Ask for More of that budget", () => {
  const period = "2027-01-01T00:00:00Z";
  const reached = `budget:project:shop:month#reached@${period}`;
  const shown = pushItem.notificationFor({ needID: { notice: reached }, alert: true });
  assert.deepEqual(shown.options.actions, [{ action: "budget-ask", title: "Ask for More" }]);
  const url = new URL(shown.options.data.open, "https://example.test");
  assert.equal(url.searchParams.get("budgetNotice"), reached);

  const warning = pushItem.notificationFor({ needID: { notice: reached.replace("reached", "warning") }, alert: true });
  assert.equal(warning.options.actions, undefined);
  assert.equal(warning.options.data.open, "/");
});
