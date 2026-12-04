---
epic: 7946
issue: 8109
date: 2026-12-04
reviewed-through: d1c6c618c
---

# Stage 8 review: lane and issue leads (#7946)

The performance and usability review of epic #7946 with the volumes of its
[approved data model](https://github.com/agentloops-dev/agent-loops/issues/7946#issuecomment-7267631734).
It covers P#8297 (#8105, lead targets), P#8340 (#8108, migration and Autopilot),
P#8339 (#8106, web lead cards behind `lane-leads`) and P#8394 (#8107, legacy lead
confirmation and Autopilot starts). Scratch data only. No product code changed.

## Set-up

Two ways, so that each number has a count behind it:

1. **Counted Go measurement** (a scratch test in `Go/internal/agentsd`, not kept). The
   project's authority was the control plane's ledger over a store that counted reads,
   writes and bytes, called through the host's real `leadCall` path. 30 lanes of 100
   members (3,000 issues in the lineage), 20 old lead sessions, the scope record padded
   to 1,995 targets (316 B each, 630 KB), a few active leads. Run twice: with this
   machine alone, and with an offline second machine in the scope. The fake forge
   counted every forge call.
2. **Scratch set-up on the real wire** (run-app, no window, Go binaries and `Web/dist`
   built from this tree). A scratch control plane and host, the project `p1` on a fixture
   GitHub (a scratch copy of `work6355-github.py`, `big`: 5,000 open issues, a label
   `lane-NN` on each), 50 lane documents, 5,000 issue snapshots (100 a lane), four old
   lead sessions (two on one issue), the control plane's record padded to 2,000 and then
   1,900 targets (20 live issue leads and one lane lead on lane members, the rest ended,
   on another machine). Auto used only the fake runtime; Autopilot stayed off.
   Flags `work` and `lane-leads` on. Times are `rpc.py` wall times less its 66 ms floor
   (a no-op call).

## Reads and time for each RPC

| RPC (Go measurement, 1,995 targets) | Authority calls | Record reads | Decoded | Time |
|---|---|---|---|---|
| `work/lead`, first in a scope (brings 20 old leads in) | 23 (20 import) | 24 | 0.1 MB, 21 writes | 169 ms |
| `work/lead`, after | 2 (snapshot, lookup) | 3 | 1.9 MB | 13–20 ms |
| `work/lane-board`, no leads (old caller) | 0 | 0 | — | 13 ms |
| `work/lane-board`, leads, page 50 | 6 lookup-many | 6 | 3.8 MB | 30 ms |
| `work/lane-board`, leads, page 100 | 12 lookup-many | 12 | 7.6 MB | 52 ms |
| `work/lane-board`, one lane, page 2 | 1 | 1 | 0.6 MB | 12 ms |
| `work/start-lead` (new) | 3 (snapshot, reserve, set) | 3 | 1.9 MB, 2 writes | 30 ms (10 ms when deferred) |
| `work/start-lead` (target held) | 2 | 2 | 1.3 MB | 8 ms |
| `work/set-issue-lead-autopilot` | 2 | 3 | 1.9 MB, 1 write | 19 ms |
| Autopilot, first run after cutover (50 epics) | 54 (50 enroll) | 54 | 34 MB, 4 writes | 230 ms |
| Autopilot, later runs | 2 | 2 | 1.3 MB | 10 ms |
| Hourly sweep (3 folder scopes) | 5 | 5 | 3.2 MB | 17 ms |

| RPC (scratch set-up, real wire, 2,000 targets, 50 lanes) | Net time |
|---|---|
| `work/lead` | under 5 ms |
| `work/lane-board`, no leads | about 10 ms |
| `work/lane-board`, leads, page 50 | about 50 ms |
| `work/lane-board`, leads, page 100 | about 80 ms |

**Forge calls: none** on every lead path, in both set-ups (the fake forge's counter, and
the fixture's `/calls` did not move while the pages and RPCs ran). Lead joins read only
the ledger and the lineage snapshots. The web pages make one call each: Lanes one
`work/lane-board` for every lane; an issue page one `work/lead`; **Show more** one
`work/lane-board` for one lane. No call per row.

## Order of each data path

N = targets in the scope (at most 2,000), L = lanes, P = page size, I = issues in the
lineage, M = members of a lane, K = old leads or epics brought in, H = machines on the control plane.

| Path | Order | Note |
|---|---|---|
| Ledger read (every operation) | O(N) | one JSON object of up to 4 MiB per scope, read and decoded whole |
| Ledger write (reserve, set, import, enroll, confirm) | O(N) | read, change, encode and conditional put of the whole object |
| `work/lead` | 3 · O(N) | reconcile snapshot, lookup, then the state read again (#8443) |
| `work/lane-board` without leads | O(I + L · M) | unchanged by this epic; built whole, then paged |
| `work/lane-board` with leads | O(I + L·M) + ⌈L·(P+1)/256⌉ · O(N) | one ledger read per 256 targets (#8442) |
| `work/start-lead` | 3 · O(N) | under `d.leads.mu`, one start at a time on a machine |
| Old leads brought in (once per machine and scope) | O(K · N) | one call and one write per lead (#8444) |
| Autopilot enrollment (once per machine and scope) | O(K · N) | one call per epic (#8444) |
| Control plane, each call | O(H) + O(N) | lists the joined folders of every machine, then the ledger |

## The four approval cases on the web (`lane-leads` on)

1. **Start and reopen an issue lead with no planning label.** #50000 (no sub-issues):
   the card said "No issue lead · The lead will work from this issue."; **Start issue
   lead** first hit the cap (2,000 targets, see #8445; the card kept its state and
   showed the reason with **Try again**), then, at 1,900, started a session ("Session
   on … · waiting"). A label added on the forge left the same session on the issue and
   on lane 00. **Open issue lead** opened it. The fixture has no sub-issues, so the
   case "with sub-issues" was not walked on the web; the Go test
   `TestStartLeadOnAnIssueNeedsNoLabelOrPlan` covers it.
2. **Race the starts.** Two `work/start-lead` calls with different request IDs and one
   old-path start (`agents/start` labelled lead, working on #49960) at the same time
   gave one session; a retry with the first request ID gave the same one. The web card
   of #49960 showed that session, and **Open issue lead** opened it. Autopilot's start in
   the race is covered by `TestAutopilotAndManualStartsRaceToOneLead`, not walked (no
   Autopilot on a scratch set-up, as it can start a real runtime).
3. **Bring old leads in.** Three old leads came in with their session IDs on the first
   read (cutover at once, one machine). Two sessions on #49970 showed **Issue lead needs
   confirmation**; **Review existing leads**, choosing the second and **Confirm existing
   lead** made it the lead, the other session stayed, and the **Let Autopilot start or
   restart the lead** choice showed. Bringing them in again changed nothing. The two
   claims had the same name (#8447). The offline machine was measured in Go, not
   walked: every start is deferred, and the web does not show why before a press (#8449).
4. **Members come and go.** #49990 (with an old lead) joined lane 00 and #500 (with a
   queued lead) left it on the forge; after the host's poll the lane showed #49990 with
   its lead and no #500, and both leads stayed. #50000 left the lane while the page was
   open; **Refresh** took the row away but did not name it, as lane 00 has two pages
   (#8446). A member whose lead is on another machine shows only a disabled button (#8448).

## Findings (follow-up epic #8450)

Filed as children of #7946. The lead then moved them to the follow-up epic #8450, which #7946 blocks.

None is critical or high: nothing makes a page slow at the data model's volume (the
worst lane board is about 80 ms), no path calls the forge, and no lead is lost or
doubled.

| Issue | Finding | Type | Priority | Size |
|---|---|---|---|---|
| #8445 | Ended lead pointers fill the 2,000-target cap and block every new lead; the words say "end one" | bug | medium | S |
| #8446 | A member that leaves a lane of more than one page is not named | story | medium | S |
| #8449 | Lead cards do not show that the scope waits for a machine's old leads | story | medium | S |
| #8447 | Two claims with the same title cannot be told apart | story | medium | XS |
| #8448 | A member's lead on another machine shows only a disabled button | story | medium | XS |
| #8442 | Lane board reads the whole record once per 256 targets | task | none | S |
| #8443 | `work/lead` reads the record three times | task | low | XS |
| #8444 | Import and Autopilot enrollment write one target per round trip | task | low | S |
