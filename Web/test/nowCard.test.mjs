// The Now card (#5033; specs/session-cards/spec.md, family 5): the goal is at the top.
// Each client puts the current plan in the top card or its Tasks pane. The card at the foot
// shows what the agent does or waits on, with its leases and background work.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";
import { appCss } from "./appCss.mjs";

const read = (path) => readFileSync(new URL(`../../${path}`, import.meta.url), "utf8");
const w = await load("src/model/nowWords.ts");

test("the Now card says what the window's and the Remote's say", () => {
  const swift = read("Shared/UI/Chat/NowCard.swift") + read("Shared/UI/Chat/LiveTile.swift");
  for (const word of [w.nowWorking, w.nowShowMore, w.nowShowLess,
    ...["screen", "browser", "simulator"].map(w.nowDriving)]) {
    assert.ok(swift.includes(`"${word}"`), word);
  }
  assert.equal(w.nowBackground(1), "1 background task");
  assert.equal(w.nowBackground(2), "2 background tasks");
  assert.ok(swift.includes('"1 background task"') && swift.includes('"\\(count) background tasks"'));
});

test("a plan in the transcript is one line with its count", () => {
  const steps = [{ content: "a", status: "completed", priority: "medium" }, { content: "b", status: "pending", priority: "medium" }];
  assert.equal(w.nowPlan({ state: "current", entries: steps }), "Plan · 2 steps");
  assert.equal(w.nowPlan({ state: "withdrawn", entries: steps.slice(0, 1) }), "Plan, dropped · 1 step");
  assert.match(read("Web/src/views/chat/Rows.tsx"), /return <PlanLine plan=/);
  assert.match(read("Shared/UI/Chat/TranscriptRows.swift"), /PlanLine\(plan: plan\)/);
});

test("the top Now card leaves the Remote plan to the Tasks pane", () => {
  const chat = read("Web/src/views/Chat.tsx");
  assert.match(chat, /<NowTop agent=\{agent\} \/>/);
  assert.doesNotMatch(chat, /<GoalCard |<CurrentPlanStrip /);
  const mac = read("App/Sources/Chat/ChatView.swift");
  const remote = read("Remote/Sources/Chat/RemoteChatView.swift");
  assert.match(mac, /NowTopCard\(agent: agent\)/);
  assert.match(remote, /NowTopCard\(agent: agent, showsPlan: false\)/);
  assert.doesNotMatch(mac, /GoalCard\(|CurrentPlanStrip\(/);
  assert.doesNotMatch(remote, /GoalCard\(|CurrentPlanStrip\(/);
});

test("one Now card at the foot, after Waiting for you, and nothing of it over the prompt", () => {
  const chat = read("Web/src/views/Chat.tsx");
  const waiting = chat.indexOf('<div class="waiting" role="group"');
  const now = chat.indexOf("<NowFoot ");
  assert.ok(waiting > 0 && now > waiting, "the Now card comes after the asks");
  // The working line, the lease line, the waits and the background rows are said once, in it.
  assert.doesNotMatch(chat, /<p class="working"/);
  assert.equal(chat.match(/<BackgroundRows /g)?.length, 1);
  assert.equal(chat.match(/<LeaseLine /g)?.length, 1);
  assert.ok(chat.indexOf("<BackgroundRows ") < chat.indexOf("<NowFoot "), "background work is the Now card's detail");
  assert.doesNotMatch(chat.slice(chat.indexOf('<footer class="foot">')), /<BackgroundRows /);

  const transcript = read("Shared/UI/Chat/ChatTranscript.swift");
  assert.match(transcript, /nowCard\.inColumn\(column\)/);
  assert.doesNotMatch(transcript, /WorkingLine\(|LeaseLine\(/);
  for (const file of ["App/Sources/Chat/PromptBar.swift", "Remote/Sources/Chat/PromptBar.swift"]) {
    assert.doesNotMatch(read(file), /PromptHeader\(/, file);
  }
});

test("the Now card is on the ground with no rule round it (#6818, #10516), with its bar in the accent and no state colour but Waiting for you's yellow (#8742)", () => {
  const css = appCss();
  const card = css.match(/^\.now-card \{([^}]*)\}/m);
  assert.ok(card, "a .now-card rule");
  assert.match(card[1], /background: var\(--paper-ground\)/);
  assert.doesNotMatch(card[1], /border:/);
  assert.match(css, /\.now-bar > span \{[^}]*background: var\(--accent\)/);
  // The approved design (#8582): "Waiting for you" is the one yellow in the chat, so the
  // attention tint is the only state colour the Mac's card may use.
  const swift = read("Shared/UI/Chat/NowCard.swift");
  assert.doesNotMatch(swift, /StateTint\.(?!attention\b)|tinted\(/);
});

test("the foot's line is a line of the transcript that opens to all its words (#10536)", () => {
  const css = appCss();
  const foot = css.match(/^\.now-card\.now-foot \{([^}]*)\}/m);
  assert.ok(foot, "a .now-card.now-foot rule");
  assert.match(foot[1], /background: none/);
  assert.match(foot[1], /padding: 0/);
  assert.match(css, /\.now-head\.open \.now-what \{[^}]*white-space: normal/);
  const now = read("Web/src/views/Now.tsx");
  assert.match(now, /title=\{words\}/, "hovering shows all of it");
  assert.match(now, /full\.value = !full\.value/, "a line with nothing more opens on its own");
  const swift = read("Shared/UI/Chat/NowCard.swift") + read("Shared/UI/Chat/WaitCard.swift");
  assert.match(swift, /struct NowOpening/);
  assert.equal(swift.match(/NowOpening\(help:/g)?.length, 2, "the working and the waiting line both open");
  assert.match(swift, /\.appText\(sharpened \? \.reading : \.supporting\)/);
});
