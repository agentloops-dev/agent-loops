# AGENTS.md

## Context routing

- Purpose and setup: `README.md`. Architecture, terminology, decisions: `docs/`.
- Hosting, sign-in, trust, customer data: follow `docs/explanation/direction.md` (#3403); a spec, plan or issue agrees with it or says which principle it leaves out and why.
- A task a skill covers: `.agents/skills/`. A specialist perspective: `.agents/personas/`.

## Naming an issue to Alex

- In every message Alex reads, the first mention of an issue, epic or PR has a few words and a Markdown link: `[#7033 (work goes by epic)](https://github.com/agentloops-dev/agent-loops/issues/7033)`, `[P#7243 (fix pushes need no ci lease)](https://github.com/agentloops-dev/agent-loops/pull/7243)`. Repeats need none.
- Titles and suggested prompts use the plain number, no link (#8008). `#NNN` citations in files and commits stay as they are.

## Libraries and durable data

- Before writing a parser, protocol, client, format or algorithm, look for a library: MIT/Apache-2.0/BSD/ISC (no GPL/AGPL in apps), updated in the last 12 months, has users, pinned version Dependabot watches. Prefer platform library, then official SDK, then a widely used one. Own code only when none fits; say why in the PR. A PR adding a library states purpose, licence, size.
- Store data in the project, else in `~/.agents`; not in an agent's memory.

## Keeping the three clients in step

- Three clients draw the same product: Mac (`App/`), Remote on iPhone/iPad (`Remote/`), web (`Web/`); `Shared/UI` is drawn by Mac and Remote.
- **Tier (#2796)** is the Tier cell of a feature's row in the parity table; tiers trim only the Remote.
  - **Core:** all three. **Mac + web:** no Remote parity issue (#2798 removes it from the Remote).
  - **Web + Mac link (#4937):** the web has it; the Mac shows one link, drawn nowhere else. For rare, costly features (Reports, Console admin pages; epic #4936). Status pages of what runs the work (Autopilot, Work ▸ Next) are client features, never a link (#8212). The link shows only when the web page is served and this Mac can open it, opens the right place (`#/reports/…`), and signs in as **Open in Browser** does; it carries no code or token.
  - **Mac only, Web only, Remote only (#4759):** one client by design. Web only = reports, figures about others, Console admin pages, the web's frame (#3224).
  - A new report, team or admin feature is Web only unless Alex chooses Web + Mac link; any other new feature not in the parity lists is Mac + web.
- **A UI change** (`App/Sources`, `Remote/Sources`, `Shared/UI`, `Web/src`) says in its commit what each of the other two clients does, one line each: `remote: same`, `web: #NNN` (parity issue), `mac: by design (no swipe on Mac)`, `remote: tier mac+web`, `remote: tier web+link`, `mac: tier web only`, `web: tier mac only`, `mac: tier web+link`. Docs only: `mac: docs only, remote: docs only, web: docs only`.

## Generated files

- `Web/dist` is not checked in (#473); `scripts/web.sh dist` makes it; `scripts/web.sh build` (under the "build" lease) checks a web change.
- **Wire types come from `Packages/Wire` (#1135):** change the schema or openrpc file first, run `scripts/wire.sh gen`, commit what it makes. `WireSchemaTests` says what to change in Swift by hand. Settle generated-file conflicts by rerunning gen, never by hand.
- **Design tokens come from `design/tokens.json` (#4602):** change it first, run `scripts/design.sh gen`, commit the output. `DesignTokensTests` says what to change by hand. A colour outside a token file fails lint (#4609): use `var(--…)` or `design/colour-allowlist.txt`.

## Verifying a lane's work

- **Verify only what you touched, with Nx (#5628):** `scripts/nx.sh affected -t gen build vet lint test` under the "build" lease. `--exclude='tag:xcode'` skips Swift; `scripts/nx.sh run <project>:<task>` runs one. Never connect Nx Cloud, add an Nx plugin or install without `--frozen-lockfile`.
- **CI is the only gate (#6438).** Run only what shows your change works, then push; do not rerun the whole suite. CI's `go`, `apps` and `test` jobs run every affected task.
- **Before any xcodebuild, swift build/test, `scripts/web.sh build` or ship.sh, lease "build"** (at most 60 min) and release it the moment the command ends. Never hold it while reading, editing or waiting.
- **Close every scratch app you ran** (run-app, walk simulator, headless Chrome) per the run-app skill's "When you are done" before you commit or end. A walk does not hold a place: commit, hand the walk on, end.

## Questions that already have an answer (#601)

Do these without asking, and say so.

- **Tests failing on main too, or timing tests failing under load:** never rerun a job to get green (#5754). Run the test alone 20 times under the "build" lease (`Go/scripts/go.sh test -race -count=20 -timeout=30m -run '^TestX$' ./internal/<package>/`; other languages: `fix-main` skill step 3). Fails: it is a bug; file it ("`TestX`: <what is wrong>"), fix or hand it on, do not quarantine. Passes 20 of 20: say so in the bug, and land one PR that quarantines it (`.flakyUnderLoad`, `flaky.UnderLoad(t, "#<bug>")`, `{ skip: flakyUnderLoad("#<bug>") }`); the bug stays open, titled by what fails with a "probable cause"; start a root-cause lane at once (#6037). On a lane's own PR only: quarantine in that branch with no PR of its own; the lead starts the root-cause lane (#6063).
- **Main broken:** the **Fix main** workflow (`.agents/workflows/fix-main.md`, skill `fix-main`) never reruns a job: it quarantines a flaky test on its own PR plus a bug, and bisects and fixes forward a break. It reverts only when Alex says so, and asks Alex when it cannot get green.
- **Alex's uncommitted edits in the main checkout:** leave them; to pull, `git stash push -u -m <tag>`, pull, `git stash apply` that entry, drop it; never a bare `git stash pop`; never commit or discard them.
- **Your scratch worktrees and /tmp folders:** discard when committed.
- **A PR gone stale in conflict:** merge `origin/main` (no rebase, no force-push); auto-merge takes it.
- **A UI change:** do every client its tier names. **Something to look at on a device:** look yourself first (`devicectl`, run-app on a scratch root); ask Alex only for what needs their hands.
- **A report with nothing to choose, or "I'm just investigating":** give the findings and options and stop.

**Decide and tell (#1083).** When one option is recommended and easy to undo (scope, design, clients, names), take it: write `Decided: <X>, because <Y>. Alex can overrule.` in the issue (PR body if none), add the `decided` label, say it in your reply.

**Alex's to-do (#1668).** When work needs Alex's hands, assign `alexec`, add `alex-todo`, start the body with `## What Alex does` (one checklist line per step); remove both when done. Also file (or add to) an issue under #3905 (`feature:autonomy`, `task` or `spike`) saying how an agent could do that step; do not wait on it.

Alex decides, by a form: anything hard to undo (deleting data, rewriting history, publishing outside the repo), money or outside accounts (except integration-test accounts and charges, below), restarts of the live app and installs on Alex's devices, a choice with no clearly best option.

## Work by epic, release from main (#1340, #3465, #3760)

- **Milestones are themes, not versions (#3760):** named by theme; the due date only orders milestones; only `1.0 Public release` has a version. A filed issue gets a milestone only when it serves its goal (#1340). A milestone is not a gate (#3465), is done when its last item closes, and never closes with open issues (#2455). Bugs, `polish` and `competitor` issues have no milestone (#3212), unless a bug blocks a milestone's goal or a competitor gap serves it.
- **Every issue has an epic (#7033).** An issue is a sub-issue of the epic it serves; with none it is an orphan taken by a standing epic's query: bugs by #4207 (the bug lane), the rest by #4208. "Blocked by" gives the sequence, also between epics; an issue with an open blocker is not ready, and a blocker goes before the work it blocks. An agent that files an issue gives it a parent (or says which standing epic takes it), a priority, a size, and "blocked by".
- **Order is `forge/next` (#5689, #5692):** on hold last, then priority (`high`, `medium`, none, `low`), size (`XS`…`XL`, none last; epics none), age, number, with the blocker rule. `level: epic` lists epics; `epic` lists an epic's ready children; Work ▸ Next shows the same. Nobody works out another order from prose.
- **Standing epics (#3659):** labels `epic` + `standing`, a query in a `standing` block, never close: #4207 (bugs, no parent), #4208 (all else, no parent). When places run short, pause a standing lane before another epic's, and a non-UI lane before a UI one. UI changes are filed `priority:medium` and go early (#2337).
- **`on hold`** means do not start; only Alex adds it. **Role first (#5290):** Engineer (agent work) = Core; Engineer (set-up) = Mac + web; Lead/Report reader = Web + Desk link; Admin = Web only or Web + link.
- **Each epic has a lead (#3265):** the Lead persona (`.agents/personas/lead.md`), started by Autopilot when on (#5897; `docs/explanation/autopilot.md`), else by Start lead or Alex. Several epics run at once under the lane and open-PR limits.
- **Releases (#3760, #3212, #2462):** every release is a minor from `main`, at most one tag per day (America/Los_Angeles); no patch milestones; only 1.0.0 waits on `1.0 Public release`. Reviews are paused until 1.0 (#3215); a release still runs the runtime check, competitor check and feature matrix, and files a `priority:high` bug per critical or high Dependabot alert.

## Plans (#3265)

- **One hierarchy** (`specs/3265-work-plans/spec.md`), a level label beside the type label: **Feature** (`feature:<name>`, a product theme, not an issue; an epic belongs to one feature and its children share the label); **Epic** (label `epic`, children are the plan, one lead); **Story** (a person can see or use it; a lane, one PR or stack); **Task** (changes no client; one PR); **Spike** (time-limited question ending in a decision or spec); **Bug** (`bug`). No `area:` labels.
- **Size on filing (#4532):** one `size:XS`–`size:XL` label from the rubric in `.agents/personas/product-owner.md`; epics none; never change it after filing.
- **One lead per epic** writes no code and starts a lane per ready child (a child whose blockers are closed); its lanes count towards the limits.
- **Priority on filing (#5692):** `priority:high` = blocker (main broken, release blocker, critical/high Dependabot alert) or Alex says so; `priority:medium` = a UI change or core usability; none = the rest; `priority:low` = nice to have. A forge with its own priority field uses it (#5747).
- **`linux-ok` (#5810)** marks an issue a Linux machine can fully do. The Product Owner adds it unless the issue changes `App/`, `Remote/`, `Shared/`, `Host/`, `Packages/AgentsKit` or `Packages/Wire`, or needs a Mac walk or Alex's devices. Every agent starting a lane for such an issue passes an online Linux machine from `list_machines` as `machine` to `start_session` (#5877); with none, it runs on the Mac. A lead runs anywhere.
- **A feature is up to three epics (#7037)**, each blocked by the previous: **design** (data model, wireframes, mock-ups; by default the MVP epic's first children; `priority:high` if a separate epic; closes on Alex's approval), **MVP or proof of concept** (one client, usually the Mac; closes at stage 8, the performance and usability review; the flag stays until the port is done), **port** (web and Remote per tier; a one-issue port goes to #4208, blocked by the MVP epic). A follow-up does not hold an epic open: one issue goes to #4208 (bug: #4207); several go to a new epic blocked by the first. Stages: `epic-lifecycle` skill. The app says "epic" for every forge.

## Landing a change

- **Every change has an issue and a PR.** Work on a branch in a worktree from `move_worktree` (never `git worktree add`; #615). Push, `gh pr create`, turn on auto-merge, wait with `wait_for_event` on `pr.merged`, `pr.closed`, `pr.blocked`, `pr.commented`, `checks.passed` (`.agents/personas/software-engineer.md` step 7), fix what CI fails. Never push to `main`.
- **Commit trailers (#6362):** turn on auto-merge with `scripts/automerge.sh <pr> <file>`, never a bare `gh pr merge --auto --squash`; `<file>` holds the lines `commit_trailers` (with `pr`) gave, as they came. After more work (CI fix, merge of main) ask again and rerun. `docs/reference/policy.md` says what each trailer is.
- **Lease `ci` before the first push only (#6513, #7243):** take it, push, release at once. A fix push (red check, conflict) on an open PR needs no lease. For a conflict, `git merge origin/main` (no rebase), settle, push, without rerunning tests.
- **A design system change waits for Alex (#8626).** Add the gallery pictures under `## Screenshots` and request Alex's review with `gh pr edit <n> --add-reviewer alexec`. CI requires a new Approve review after each push that changes the design system. See `design/review-paths.txt` for the paths. A new `design-token-ignore` line also requires review.
- **Other UI enhancements wait for Alex when they add a screen, control or layout (#2811, #3474).** That means a new window, sheet, pane, page, popover, tab or Settings section; a new button, menu item, toggle, field, picker, gesture or shortcut; or moved, regrouped or removed sections or controls, or changed navigation, in `App/Sources`, `Remote/Sources`, `Shared/UI` or `Web/src`. Everything else (copy, colour, spacing, icons, look of an existing control, empty states, polish), bug fixes and non-client changes auto-merge at once; a UI PR still has `## Screenshots` (one per state and client). The lane writes one line in the PR body: `Approval: needed (new control: …)` or `Approval: not needed (no new screen, control or layout)`; when unsure, ask for approval. When Alex comments on a merged PR that did not wait, a lane changes or reverts it on a new PR. A PR that waits:
  1. Walk it with run-app and take screenshots, one per state and client (`scripts/video/clip.sh` for motion; scratch data only, the repo is public). `pr-shots.sh` attaches them to the PR body (#6963).
  2. Open the PR with auto-merge off, screenshots under `## Screenshots`, and `gh pr edit <n> --add-reviewer alexec`. The requested review is the sign it waits (epic #5802); no label.
  3. Fix nothing else (no CI fixes, rebases, conflict fixes) until Alex answers. `wait_for_event` on `pr.reviewed`, `pr.commented`, `pr.closed` with `where: {"pr": <n>}` and end the turn.
  4. **The only approval is Alex's own review with Approve** (github.com or the app's Approve). A comment, chat, label or agent does not approve; if Alex says "approved" elsewhere, ask on the PR for a review. Request changes or any other comment: change it, retake screenshots, say what changed on the PR, request review again, wait. Unclear: ask on the PR. `pr.closed`: clean up and end.
  5. After Approve: write `Alex approved (<review link>)` in the PR body, fix failing checks, merge `origin/main`, turn on auto-merge, land it.
  - A stack (#1777) waits once, on its top PR. Voice mode is always Alex's test; say so in the PR.
  - **Posting (#3860):** until the agents' bot is on this Mac, `gh` posts as `alexec`: start comments with `<!-- agent -->`. Alex cannot approve a PR posted as `alexec`: a waiting PR is opened as the bot.
  - No approval labels (#5802); no `.github/CODEOWNERS` (#6045). **Request Alex's review only when the PR waits;** if added to one that does not, `gh pr edit <n> --remove-reviewer alexec`.
- **Agents test every integration on real accounts (#5679).** A lane makes each outside account with the `sign-up` skill: email agentloops@fastmail.com (codes via the `email` server), Alex's home address as billing address (from the card secret; never written in the repo, an issue or a PR), a Privacy.com card (`PRIVACY_CARD` or `PRIVACY_CARD_2`, via `fill_secret`). No form is needed for that account or charge. Each real-account test records an integration video (#1793); it gets no `alex-todo`. Only a step no agent can do (SMS to Alex's phone, a passkey, root MFA) goes to Alex by `hand_to_person`, with an issue under #3905; the lane lands its code and the epic's lead restarts the test later. A release does not wait for it.
- **Every issue gets its own agent, worktree and PR (#2504).** No path is locked to a lane; the second to land rebases. A follow-up to a running lane's work waits until that lane's PR has auto-merge on, then a new agent starts. Never message a running lane to take another issue. A stack is one agent per PR. Land a change across many files when no other lane is active.
- **Re-arm auto-merge after a base change (#1741):** run `scripts/rearm-automerge.sh <pr>`; a lane waiting on PRs runs `scripts/rearm-automerge.sh --stalled` each time it wakes, and waits on `checks.passed` too.
- **A stacked PR gets auto-merge only once its base is main (#1777):** when the PR below lands, `git rebase --onto origin/main <old base>`, set the base to main, then turn on auto-merge.
- **Label your session** with `set_session_labels`: `#<n>` for the issue, `P#<n>` for the PR, `merged` once it lands.
