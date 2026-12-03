# forge/next puts a blocker before what it blocks (#8215)

Status: spec. Alex, 2026-12-01: "I like the idea of doing low priority work before high priority
if it is a blocker."

## The problem

`forge/next` (#5689, #5692, #7033; `Go/internal/agentsd/forgenext.go`) sorts the open issues by
not on hold, priority, size, oldest, number, and **drops** every issue with an open blocker. The
list is the ready work, and Autopilot starts the top row.

A low priority issue that blocks a high priority one sits low in the list. The high priority
issue cannot start until it closes, so the first thing the plan needs is the low one. Today
medium work with no blocker goes first, and the high priority issue waits for the low one's turn.

## The rule

An issue's **effective key** is the best of its own key and the effective keys of every open
issue it blocks, at any depth. The key is the tuple the order already uses:
`(on hold, priority, size, oldest, number)`, compared as `nextCompare` does today. The list is
sorted by effective key, and a blocker always comes before what it blocks.

```
#10 high, S      blocked by #12
#11 medium, XS
#12 low, L       (blocks #10)

today:    #11, then #12 (#10 is hidden until #12 closes)
the rule: #12 (effective key = #10's: high, S), then #11
```

- **A blocker takes the whole key of its best dependent, not only the priority.** Two blockers of
  the same high priority issue then go in that issue's key order, and a size tie breaks on the
  blocker's own key (its size, age, number).
- **A blocker never gets worse than its own key.** The effective key is the minimum.
- **A chain works through every link.** #12 blocks #13 blocks #10: #13 takes #10's key, and #12
  takes #13's effective key, which is #10's.
- **On hold does not pull a blocker up.** An item on hold has the worst key (on hold is the first
  key), so what it blocks gives its blocker nothing. A ready issue blocked by an issue on hold
  waits for Alex; its row says so (see Reasons).
- **Ready stays what it is.** The default list holds only issues with no open blocker. It still
  has the same rows as today; only their order changes, because a ready blocker's effective key
  comes from the issues it blocks. Autopilot's reading of the top row is unchanged.

Decided: the blocker takes its dependent's whole key, because the order must stay one total order
of one tuple (the same one in `nextCompare`, no second order to explain) and because a blocker
that only copied the priority would still lose to a smaller issue of the same priority.
Alex can overrule.

## The order is a topological order, so one sort is not enough

Sorting by effective key alone fails on a tie. A blocker that inherited its dependent's key has
that key as its own best, and the dependent's own key is at least as good as the blocker's, so
the dependent sorts first. The rule needs a blocker first, so the order is built, not sorted:

1. Read each candidate's open blockers from the lineage index (see "Where the edges come from"):
   edges `blocker -> dependent`, only between candidates.
2. Compute each key once (see Complexity).
3. Walk the issues from the dependents down to the blockers (reverse topological order), setting
   `effective(i) = min(key(i), effective(d) for each dependent d)`, and keep the **witness**: the
   dependent that gave the minimum.
4. Run Kahn's algorithm from the blockers up with a min-heap on `(effective key, own key)`: take
   the best issue with no unplaced blocker, place it, and free its dependents. A blocker always
   leaves the heap before the issues it blocks, and ties break on the own key, then number, so the
   order is total and the same on every run.

Only issues that are ready (no open blocker outside the candidates) are rows of the default
list. See "What an outside blocker does".

## Where the edges come from: the lineage index

The daemon's lineage index already holds what the order needs, so `forge/next` reads it and makes
no forge call for the edges:

- **Blocker edges:** each polled issue has `blocked-by` links to its blockers
  (`lineageForgeEdges`, `Go/internal/agentsd/lineagepoll.go`); `ActiveFrom(issue, blocked-by)`
  lists them. The work lane board and the goal strip read them the same way.
- **The key:** each issue's snapshot keeps its priority, size, on hold and created time, the
  tuple of `nextCompare`; its `State` says whether a blocker is still open.
- **Who works on a blocker:** a session has `works-on` links to the issues it works on, and a
  pull request has `fixes` and `closes` links; the reverse links of the blocker
  (`Reverse(issue)`) give the sessions and the open PRs that work on it, with their names.
- **How fresh:** the daemon polls the forges every 2 minutes with a 1 minute overlap
  (`lineagePollEvery`, `lineagePollOverlap`). The index is up to about 2 minutes behind.
  Forges that keep no blockers (`Caps().BlockedBy` false) have no edges: their order is today's,
  and the page says why. The poll keeps at most 100 relations of an item.
- **Per machine:** the index is the machine's own; the control plane merges the copies. A session
  on another machine shows once its copy has synced.

Decided: the order and the display read the index, and the **ready** decision keeps today's
checks: `takenIssues` and `prTakes` (a session or an open PR on the issue now), and one
confirming `Blockers` read from the forge for the rows the default list returns (at most 100, so
one page, one call). Because the index can miss a blocker added in the last 2 minutes, an issue
must not reach Autopilot as ready on the index's word alone; the confirmation is the safe side.
A blocker that closed a minute ago only shows as blocking for up to 2 minutes, which is also
safe. Alex can overrule.

## What the blockers are

- **Only open blockers count.** A closed blocker is no edge.
- **A blocker that is a candidate** (an open issue of the folder's repos that the list keeps)
  is an edge, and gets an effective key.
- **A blocker that is not a candidate** is outside: assigned, taken by a session or a PR
  (`takenIssues`, `prTakes`), another epic's child when the request names an epic, on another
  forge or repo that is not read, or past the pages read. Its dependents are **not ready**: they
  are not rows of the default list and they give the outside blocker nothing, since nothing here
  starts it. One that is taken is in progress; its dependents wait for it.
- **Epics.** With `level: epic` the nodes are the open epics and the edges are the epics' own
  "blocked by" links: an epic that blocks a high priority epic goes first, the same rule.
  Issues blocked by an epic, and the children of an epic that blocks something, are **not**
  changed in this spec (open question 1). The epic tree's `blocked` and `heldByEpic` rules
  (#7035) stay as they are.
- **A cycle** has no first member. Its members, and what they block, are not ready. They get no
  effective key from the cycle; they keep their own keys, and the row says
  `blocked by a cycle: #a, #b` in the blocked view. The daemon logs the cycle once per read.
- **A blocker on hold** keeps the worst key. Its dependent is not ready, and its reason says
  `waits for #n, which is on hold`.

Decided: an outside blocker gives nothing to its dependents' neighbours and stays out of the
order, because the daemon cannot start it, and a row for it would send a lane to work that
another session or person has.
Alex can overrule.

## The blocked view

The default list is the ready work and does not show blocked issues. A new request field shows
the plan: `forge/next` with `blocked: true` returns every candidate in the topological order
above, ready or not:

- A **ready** row is as today.
- A **blocked** row comes after every blocker of it that is a candidate, with `ready: false`,
  `waitsFor` (the open blockers, in order) with, for each, who works on it, from the index.
- **The invariant:** the ready rows of the blocked view are the default list, in the same order.
  A test holds this for random graphs.
- The list is cut at `nextMost` (100) rows in both views; the blocked view cuts after the
  topological order, so a row is never before its blocker.

Autopilot, leads and `forge/next` with no `blocked` read the default list. Only Work ▸ Next
asks for the blocked view, behind a control (see Clients).

## Reasons

`nextReasons` gives the words that put a row where it is. Two new ones:

- `first because it blocks #n (priority high, size S)`, on a row whose effective key is better
  than its own: the witness. The words that follow are the witness's, so a person sees why
  a low priority issue is first. A chain names the dependent at the end of the chain
  (the witness of the witness): "first because it blocks #10 through #13".
- `waits for #n` / `waits for #n, which is on hold` / `waits for #n, worked on by <session>` /
  `waits for #n, PR #m is open` / `blocked by a cycle: #a, #b`, on a row of the blocked view.

## Wire

- `ForgeNextRequest.blocked: bool` (optional, false).
- `ForgeNextRow.ready: bool`, `waitsFor: [ForgeNextWait]` and `ownKey` (the key the row has
  without the rule, so a client can say "its own priority is low" without reading the item
  again). A `ForgeNextWait` is `{ref, title, why, workedOn}`: `why` is `open`, `onHold` or
  `cycle`, and `workedOn` lists `{kind: session | pr, ref, name}` from the index, empty when
  nothing works on it.

A change in `Packages/Wire/schema/forge.schema.json` and `Packages/Wire/daemon/*.openrpc.json`,
`scripts/wire.sh gen`, and `WireSchemaTests` for the Swift side. Capability `forge.next/2`: a
client that does not know it reads the default list, which has the same shape as today.

## Complexity

n candidates (at most the issues read, as many pages as a plan reads), e blocker edges, k = 100
rows.

| Step | Today | The rule |
|---|---|---|
| Keys | `sizeRank` lowercases and trims every label on each comparison: O(n log n x labels) | Once per issue into a struct of integers and the date: O(n x labels) |
| Order | `SortStableFunc`: O(n log n) comparisons | Effective keys: O(n + e) comparisons. Heap Kahn: O((n + e) log n) |
| First k rows | n log n for the full sort | O(n + e + k log n): the heap stops after k pops |
| Blockers | one forge call per page of 100 candidates, stopping at 100 ready rows | the index: O(e) reads of local links, no forge call; one confirming call for the (at most 100) rows returned |

The sort is not the cost; the edges were. A forge read of the blockers of every candidate is what
the rule would have cost (a blocked issue gives its blocker its key, so every candidate's edges
are needed, not only the ready ones). The lineage index has them already, so the cost is O(e)
local reads.

- **Bound:** the candidates are bounded as `forgeNextReadOpen` bounds them today (pages as a plan
  reads); the edges are at most 100 per item (`lineagePollRelations`).
- **No cache of its own:** the index is the cache. The page keeps saying *Last update <time ago>*
  (#5139), now also for the edges (the index's last poll).
- **A cap:** a forge that keeps no blockers has no edges, the order is today's, and the page
  says why.

## Clients

Work ▸ Next is a Web + Mac link feature today; [#8210](https://github.com/agentloops-dev/agent-loops/issues/8210) (epic) brings it to the Mac, and the Remote's
port is on hold (#8213, #8214). So:

- **Ordering of the ready rows** changes in the daemon, with no client change: every client that
  draws `forge/next` shows the new order, with the reason `first because it blocks #n`.
- **The blocked view** is a **Show blocked** toggle on Work ▸ Next (a new control, so its PR
  waits for Alex): blocked rows are dimmed, indented under no one, and say `waits for #n`.
  The web page first (it has the page today), the Mac in the native Next of #8211, the Remote in
  its port.
- *Last update <time ago>* and the design system's existing list rows; no new component.

## What changes in the rules and docs

- `AGENTS.md` ("Every issue has an epic", item 3) says priority gives the order of the ready
  work; the new words: "A blocker goes before the work it blocks, with that work's priority and
  size." Alex approves the wording: it is Alex's rule.
- `docs/explanation/autopilot.md` and `specs/3659-standing-epics/spec.md` ("Since #5689 and
  #5692 the order comes from `forge/next`…") get one line.
- `.agents/personas/lead.md` and `.agents/skills/lead/`: a lead that reads the top row now gets
  the blocker first, so "start a lane for each child whose blockers are closed" stays true.

## Tests

- Table tests of the order: the example above; a chain; two blockers of one issue; a blocker of
  two issues of different priority; a tie that needs the heap (blocker inherits the dependent's
  exact key); an on hold dependent; an on hold blocker; an outside blocker; a cycle; a closed
  blocker; the 100 row cut.
- Property test on random DAGs: no row before its blocker; effective key never worse than own;
  the ready rows of the blocked view equal the default list; the order is the same for any input
  order.
- A benchmark of 5000 candidates with 5000 edges, to hold the complexity.
- `Go/internal/agentsd/forgenext_test.go` has the order's tests today; they stay, as the rule
  changes only the issues that block others.

## Open questions

1. **An epic that blocks an issue, or an issue that blocks an epic.** The children of a blocking
   epic could inherit the key of what the epic blocks. Default for now: no, an epic's blockers
   are read at epic level only; ask again once the Mac's Next page shows the epic order.
2. **The index's staleness** (up to about 2 minutes). The order and the display tolerate it; the
   ready decision does not, so it is confirmed with the forge. Should the poll for issues with
   open dependents be quicker? Default: no.
3. **A session on another machine** works on a blocker: it shows once the control plane's merged
   copy has it. Default: accept the delay.

## Implementation issues

Filed and sized from the points rubric (`.agents/personas/product-owner.md`), each its own lane,
orphans of the standing epic #4208:

1. #8216: Go: effective keys and the heap order for the default list; keys computed once; the
   tests and the benchmark; edges and facts read from the lineage index, the confirming `Blockers` read for the rows returned. Daemon only (`size:XS`, `linux-ok`).
2. #8217: Wire and Go: the blocked view, with who works on each blocker from the index, and the new reasons; `forge.next/2`. Blocked by #8216
   (`size:S`).
3. #8218: Web: **Show blocked** on Work ▸ Next. Blocked by #8217 (`size:M`).
4. #8219: Mac: the same in the native Next page. Blocked by #8217 and #8211 (`size:M`).
5. #8220: the rule's wording in `AGENTS.md` and the lead's persona and skill. Alex approves it.
   Blocked by #8216 (`size:XS`, `linux-ok`).

The Remote's part is not filed: it joins the port, #8214, which is on hold (Alex).
