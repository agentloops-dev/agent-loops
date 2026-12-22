---
name: feature-lifecycle
description: Take a feature from a missing behavior that Alex finds to every client its tier names, as issues in thin slices (#6253, #10151) - ideate, a data model with its access patterns, HTML wireframes, a build on one client, a performance and usability review with realistic data, then the port to the other clients. No epics, leads, feature flags or design gates. Load principles.md at the data model and the build. Use when Alex starts a new feature, asks to ideate a product area, asks for a data model or wireframes, or asks how a feature goes from idea to all clients.
---

# Feature lifecycle

This skill takes one feature from a missing behavior to all clients. It is light and
iterative. It is not a spec-driven waterfall: do not use the `speckit-*` skills for it.

- **A feature is a `feature:<name>` label,** not an issue. Every issue of the feature has
  the label. There is no epic and no lead (#10151): each issue is ordinary work, and
  Autopilot or a person starts a lane for it in `forge/next` order.
- **The order is "blocked by"** between the issues, never prose or a parent issue.
- **Thin slices, no feature flag, no design gate (Alex, 2026-12-20, #10029).** Each
  issue works when it lands and is on for everyone. Ask Alex about a design only when it
  has no clear best option (AGENTS.md, "Decide and tell").
- **The principles are in `principles.md`,** beside this file. Read it for the data model
  and the build. Each output agrees with it, or says which principle it leaves out and why.
- **The output goes in the forge, not in a file** (#5312). Write it in the issue body or
  in a comment on it. Put a long part in a `<details>` block.

## Who does each step

The Product Owner (`.agents/personas/product-owner.md`) does steps 1 to 4 with Alex and
files the issues. Lanes (`.agents/personas/software-engineer.md`) do the rest, one issue
each. A lane that finds more work files it as a new issue of the feature.

## 1. Find what is missing

Alex uses the product and finds a behavior that is wrong or missing. Write it in one or
two sentences, as Alex said it.

## 2. Ideate

Talk the area through with Alex. Find how other products do it: search the web, and read
the competitor reports in `~/.agents/reviews/competitors/`.

- Pick or make the `feature:` label. Give the feature a role and a tier (AGENTS.md,
  "Keeping the three clients in step"). The tier says which clients step 6 ports to.
- File the first issues: the missing behavior, what other products do (with links), and
  the options, the recommended one first.

## 3. Data model and access patterns

Read `principles.md` first. Draft the data model in the first build issue (or a
`spike` when it needs its own decision). Base it on open source projects and other
literature: name them. Add a short "Storage and access" section that answers:

1. What is the expected volume of each record type, and how fast does it grow?
2. How long does each record type live? What is its retention, and what roll-up keeps
   the long view?
3. What are the hot queries and read paths that the screens use?
4. If the data grows, how do you partition or shard it, and on what key?
5. How does each record type map to a real database later? Which storage interface
   keeps the reads behind it?
6. What is the maximum size of a record, and the maximum number of records?
7. Which calls go to a third party (GitHub, Jira…), how many for each screen, and how
   do you batch them?

Write the API too: the RPC methods, which lists have pages, and the new optional fields.

## 4. Wireframes

When the feature adds a screen, make a wireframe of it in basic HTML, not ASCII art. Use
plain boxes, real labels, and sample data of a realistic size. Show each state: loaded,
empty, refreshing, and a failed optimistic update. Show "Last update <time ago>" where
the page shows cached data. Draw only the clients that the tier names. Use the tokens in
`design/tokens.json` and the components in `docs/reference/design-system.md`. Put them
on the issue ("Where wireframes go", below).

## 5. Build in thin slices

Read `principles.md` again. Build the first version on one client, normally the Mac
window, from the bottom up: the store and the wire first, then the cache, then the
screens. Each slice is one issue, one lane and one PR, "blocked by" the slice under it.
The UI rules of AGENTS.md apply. Each change Alex asks for after using it is a new issue.

Then review it as an issue of its own: load realistic data volumes (step 3's), read the
logs, count the queries of each screen and how long each takes, look for N plus one
queries (mainly to a third party that limits its rate), and find the order of
complexity of each data path. Follow the `performance-review` and `usability-check`
skills for the method, for this feature only. File each finding as an issue of the
feature; the critical and high ones block the port.

## 6. Port to the other clients

Port the feature to the clients that its tier names: the web page, and the Remote on
iPhone and iPad when the tier is Core. One issue per client, "blocked by" the review.
Each port follows the same principles and has the same cache shape. Update the parity
table (`docs-parts/parity/`) in the same branch.

## Where wireframes go

A wireframe is never committed to `main` (#5312). Do these steps:

1. Write the HTML in a scratch folder in `/tmp`.
2. Open it with the `browser_*` tools and take a screenshot of each screen and state.
3. Write the comment in a file: refer to each picture as `![…](./<screen>-<state>.png)`, and
   put the HTML source in a `<details>` block.
4. Post it on the issue with the pictures: the run-app skill's
   `scripts/pr-shots.sh comment <issue> <comment.md> <picture>...` (#6963). It pushes nothing.
5. Delete the scratch folder.
