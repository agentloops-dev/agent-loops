# Data inventory: what Agents stores, where, and how it is bounded

Status: store inventory, updated for #6684. The rows record observed bounds and implementation
locations. Store kinds follow `specs/data-bounds/store-kinds.md`; a kind describes the access
contract, not the file format. A numeric limit that its responsible issue has not set is
marked **not specified**. Do not infer a product limit from an observed value or this inventory.

This inventory is the detailed list of stores. The reader summary is
`docs/explanation/compliance/data-and-retention.md`. `docs/reference/agents-folder.md` lists
the layout of the `.agents` folder.

**Kinds of bound** used in the tables:

- **time**: data older than a limit is deleted.
- **count**: only the newest N are kept.
- **size**: a byte limit.
- **life**: the data goes when its owner (an agent, a person, a machine) goes.
- **none**: nothing removes it.

**Swept** says when the bound is applied: on write, on read, hourly, or at start. A bound that
is applied only on read or only at start is a weak bound.

Paths in the first three sections are relative to `Go/internal/` unless shown otherwise.

## Contents

1. [On each machine (agentsd)](#1-on-each-machine-agentsd)
2. [In each folder (`<folder>/.agents/`)](#2-in-each-folder-folderagents)
3. [Outside our folders (runtimes, git, cloud)](#3-outside-our-folders)
4. [On the control plane](#4-on-the-control-plane)
5. [The hosted service](#5-the-hosted-service)
6. [Agents Host on the Mac](#6-agents-host-on-the-mac)
7. [The clients: Mac window, Remote, web page](#7-the-clients)
8. [In memory](#8-in-memory)
9. [Kind mapping and unresolved bounds](#9-kind-mapping-and-unresolved-bounds)

---

## 1. On each machine (agentsd)

`<root>` is `~/Library/Application Support/Agents` on a Mac, `~/.local/share/Agents` on Linux,
and `~/.agents-server/root` on a joined server. `<cache>` is
`~/Library/Caches/com.alexecollins.agents` on a Mac. `<logs>` is `~/Library/Logs/Agents` on a Mac.
(`agentsd/store/locations*.go`)

Every `*.json` store is written atomically (`store.WriteAtomically`, `store/files.go:16`). A
store that cannot be read is set aside as `.unreadable-<t>` or `.corrupt-<t>`, and only the
newest 3 are kept (`SetAsidesKept`, `store/files.go:45`).

A machine backup holds only `agent.json`, `transcript.jsonl`, `turns.jsonl`, `app-tools.jsonl`
and `said.json` for each agent, and `usage-history.json`, `time-history.json` and `erased.json`
from the root (`agentsd/backups.go:69,72`). It holds nothing else.

### Agents and conversations

| Store | Holds | Bound | Swept | In backup |
|---|---|---|---|---|
| `agents/<ID>/agent.json` | The agent's record | **life.** An archived agent is deleted after 7/14/30/90 days, 30 by default, a pinned one after 90 (`retention.go`, `sweepArchived`). | at start, then hourly (`retention.go:15,96-110`) | yes |
| `agents/<ID>/transcript.jsonl` | The whole conversation | **10 MB, 90 days**, live and pinned too; an entry 4 MB (`store/conversations.go`, #6706) | at start, then hourly; soon after a write past 20 MB | yes |
| `agents/<ID>/app-tools.jsonl` | Each call to an app tool | **2 MB, 90 days**; answers and arguments cut to 2,000 runes and a …, and a call to 512 KiB of arguments (#7187) (`store/conversations.go`, #6706) | at start, then hourly; soon after a write past 4 MB | yes |
| `agents/<ID>/said.json` | Search index of what was said | 32 KiB (`said.go:22`) | with the agent | yes |
| `<cache>/turns/<ID>.jsonl` | Turn summaries | life. Media base64 is limited (`turns.go:1197`). | with the agent (`store/store.go:217`) | **no** (the backup reads the wrong path) |
| `erasures.json` | Runtime copies still to erase | 1,000 entries, 3 tries, 7 days (`erasure.go:40-45`) | on write | no |
| `erased.json` | Every agent deleted here | 10,000 IDs, 400 days | on write | yes |
| `elsewhere.json` | Sessions started on or from other machines | 800 entries of 64 KiB; 90 days from when last heard | hourly and on save | no |

### Events, usage, cost and lineage

| Store | Holds | Bound | Swept | In backup |
|---|---|---|---|---|
| `events.jsonl` | The machine's events | 7 days and 10,000 events, applied at 10,500 (`events.go:30-35,460`). Consequence lines have no count limit. | at load, hourly, on write | no |
| `events-state.json` | Branch tips, cost crossings, disk levels, wait restarts | Live folders only; today only; pruned | on write | no |
| `usage-history.json` | Usage | 168 hour **keys**, 90 day **keys** (`cost.go:29-30`) | on write | yes |
| `time-history.json` | Time, recaps, records | 168 hours / 90 days / 90 recaps (`timeledger.go:297`) | on write | yes |
| `spend.json` | Daily spend for cost limits | 7 **keys** (`cost.go:28`) | on write | no |
| `report-hours.json` | Hourly rollup for the control plane | 8 days (`reportledger.go:30`) | on save | no |
| `features-history.json` | Feature use counts | 90 day keys (`features.go:20`) | on write | no |
| `lineage.jsonl` | SDLC graph links | Ended links 90 days, 20,000 links, rewritten at +2,000 (`lineage/lineage.go:97-107`) | at open and on append growth; **no timer** | no |
| `lineage-cost.json` | Cost per node | 90 days, 5,000 nodes (`lineagecost.go:35,40`) | on save | no |
| `lineage-sync.json` | Links and session states unsent to the control plane (#4275) | 2,000 links, 5,000 states saved (25,000 held); past that it saves "send all again" instead (`lineagesync.go:31-40`) | on save | no |
| `ci-timings/sync.json` | Days of build timings unsent to the control plane, per repository (#5232) | 90 days of at most 20 repositories (`cisync.go`) | on send | no |
| `lineage-comments.json` | PR cost comments | 500, 30 days (`lineagecomment.go:42-44`) | on save | no |
| `release-tags.json` | Tags already linked | 90 days, 5,000 tags of 1 KiB (`lineagerelease.go`, `openReleaseTags`) | hourly, and on write: age, and the count when twice over | no |
| `achievements.json` | Milestones | fixed set | n/a | no |

### Workflows, assessments, approvals and devices

| Store | Holds | Bound | Swept | In backup |
|---|---|---|---|---|
| `workflow-runs.json` | Workflow runs | 7 days, 90 when an agent still works; 1,000 of 64 KiB (`workflowbounds.go`, #6730) | at start, when a run ends, hourly | no |
| `workflows.json` | One state per (folder, workflow) | The approval and on or off: while the workflow is there, then 30 days; the last run and held fires: 90 days; 2,000 of 64 KiB; refuses when full of live ones (`workflowbounds.go`, #6730) | on write, hourly, the app's Remove | no |
| `workflow-copies/<sha256>` | Approved workflow and skill text | The copies that the states name; 1 MiB a file, 64 MiB in all; refuses when full (`workflowbounds.go`, #6730) | after each save | no |
| `assessments/*.json` | Runtime assessments | newest 50; 90 days from the start; 256 KiB per file (`assess_store.go`, #6724) | hourly, on start and on score | no |
| `mcp-events.json` | Seen MCP event IDs | 2,000 IDs, 7 days (`mcpevents.go:53-56`) | on write | no |
| `mcp-views/*.json` | View catalogues | pruned (`viewservers.go:369`) | on write | no |
| `mcp-approvals.json`, `plugin-approvals.json` | Approval digests | 2,000 of each kind of answer, 8 KiB each; 90 days after the server or plugin went | on write, hourly; on remove (MCP) | no |
| `devices.json` | Paired devices | 256 of 4 KiB each, else refused; 90 days unseen (`devices.go`, #6734) | on write, hourly, Forget | no |
| `review-dismissals.json` | Dismissed PRs | 2,000 of 8 KiB each, 90 days from the PR's last change or its dismissal (`reviews.go`, #6728) | hourly and on write | no |
| `review-opened.json` | Opened PRs | 2,000 of 8 KiB each, 90 days from the PR's last change or its opening (`reviews.go`, #6729) | hourly and on write | no |
| `lock-seen.json` | Signed request IDs | 4,096, 2 days (`lockcheck.go`) | hourly and on write | no |
| `attention.json` | Needs, deliveries | live needs only | on write | no |
| `leases.json`, `resources.json` | Resource leases | 240-minute lease cap; dropped on agent stop (`leases.go:28,383`) | on write | no |
| `guarded-files.json` | Guarded file states | folders that exist | on save | no |
| `org-routes/<id>.json`, `runtimes/org/…` | Org key routes, stand-in homes | 50 routes (`orgroutes.go:46`) | on delivery | no |
| `runtimes/accounts/<rt>/<id>/` | Homes of added runtime accounts, **with the runtime's own transcripts** | conversations: 1,200 MB a home, 90 days (`accounthistory.go`, #6707); the rest goes with the account (`accounts.go`) | hourly; on remove | no |
| `browser/profile/`, `browser/profile-sites.json` | Active Chromium profile and each site's last use | 200 sites, 256 MB of site data (a site used in the last 30 days stays), 90 days since last use; Chrome's downloads 1 GB (#6710) | hourly sweep, at each start | no |
| `folders.json` | The folders of this machine | 10,000 of 16 KiB each, else refused; until deleted (no age, on purpose) | on write | no |
| Small fixed files (`root-id.json`, `settings/*.json`, …) | Configuration | fixed shape | n/a | no |

### Transfers, backups and staging

| Store | Holds | Bound | Swept | In backup |
|---|---|---|---|---|
| `backups/<rootID>/*.tar.gz` | Machine backups | Keep 1–10, 3 by default; 90 days, but this machine's newest good one stays; `.tmp` after 24 h (#6709) | after each backup, when Keep changes, hourly. Other machines' backups in a shared folder at 90 days. | n/a |
| `backups-upload/`, `backups-download/` | Server backup staging | removed after use | on use | no |
| `.restore-*` | Restore staging | deferred `RemoveAll`. **A crash leaves it.** | never | no |
| `Outgoing/`, `Incoming/` | Export, send, import | 1 hour untouched (`send.go:25`) | **only on the next transfer, or at start** | no |
| `Clones/<id>` | Clone staging | removed after the clone | and at start (`folders.go:740`) | no |

### Caches and logs

| Store | Holds | Bound | Swept |
|---|---|---|---|
| `<logs>/daemon.log` (+ `.previous.log`) | Daemon log | 4 MiB + 1 older, 7 days (`rolllog/rolllog.go`, #6735) | on write, at start, every 30 s |
| `<logs>/mcp-logs/<name>-<hash>.log` | Hosted MCP stderr | 256 KiB + 1 older a server, 10 MB in all, 7 days (`hostedmcp.go`, #6736) | on write, on open, hourly |
| `<cache>/tools/<runtime>/<id>` | Pinned runtime toolsets | only the current one (`install.go:543`) | at host start |
| `<cache>/browser/chromium`, `toolsets` | Playwright Chromium | old revisions are left to Playwright | on install |
| `<cache>/browser/output/<agent>` | Playwright output | removed when the session ends. **A crash leaves it.** | session end |
| `<cache>/catalog-staging/<id>` | Skill previews | 8, 30 minutes (`skillcatalog/preview.go:37-38`). The list is in memory only, so **folders left over at a restart are never swept**. | on Put/Get/Take |
| `<cache>/option-cache.json` | Runtime options | 50 (`options.go:44`) | on write |
| `~/Library/{Caches,Logs}/…/roots/<name>-<hash>` | Cache and logs for each non-default root | **none on count**; never removed when the root is deleted | never |

### `~/.agents` and `~/.agents-secrets`

| Store | Holds | Bound | Swept |
|---|---|---|---|
| `~/.agents/settings/*.json` | Settings that follow the person (see `docs/reference/agents-folder.md`) | fixed shape | n/a |
| `~/.agents/summaries/*` | Daily summaries, none written since #5853 | the newest 3, 90 days after their last change (#6714) | hourly |
| `~/.agents-secrets/secrets.env`, `connections.json`, `provider-secrets.json` | Personal secrets, OAuth connections (Linux; the Keychain on a Mac), machine provider secrets | one per entry; `connections.json`: 16 of 64 KiB each (#6743) | the person edits them |
| `~/.agents-secrets/sessions/<agent>.json` | Session-only secrets | Values go at archive; the file goes at delete; orphans are swept at start (`sessionsecrets.go:221-275`) | archive, delete, start |

## 2. In each folder (`<folder>/.agents/`)

| Store | Holds | Bound | Swept |
|---|---|---|---|
| `attachments/` | Files attached to prompts | 500 MB per folder; 7 days if no kept transcript names the file; `.tmp` after 1 day (`attachments.go:27,28,34`) | hourly, at start, on write. **Only in folders that still have an agent** (`attachments.go:82-90`). |
| `dropbox/**` | Files handed to a workflow | 25 MB per file and 500 MB a folder; 90 days (#6711). | hourly |
| `worktrees/<name>` + branch `agents/<name>` | Git worktrees agentsd makes | **none, on purpose: user-owned** (#6708, closed as not planned) | when its agent is archived or deleted (#3726, #3877) |
| `reviews/runtimes/<rt>-<date>.md` | Runtime assessment reports | 1 MiB per report; newest 50 per machine; 90 days; not those git tracks (`assess_reports.go`, #6712) | hourly, on start and on score |
| `workflows/assess-<id>.md` | Assessment throwaway workflow | **none** | never |
| `pins.json` | Pinned pages, views, sessions and workflows, and hidden views | 10 pages and views, 10 sessions and 10 workflows, 4 KiB a pin; 50 hidden views, 1 KiB each; 128 KiB in all; a write past that is refused (`pins.go`, #6725). No age, on purpose: current state, until removed | on write, on archive |
| `folder.json`, `policy.json`, `mcp.json`, `personas/`, `skills/`, `plugins/`, `workflows/`, `docs-maps.json`, `marketplaces.json`, `mcp.removed.json`, … | Folder configuration (meant to be committed) | small; `mcp.removed.json` capped (`removedconnectors.go`) | edited in place |

## 3. Outside our folders

Agents starts these processes and tools, but it does not own what they store.

| Store | Holds | Bound | Cleared by |
|---|---|---|---|
| `~/.claude/projects/<slug>/<sid>.jsonl` (or `CLAUDE_CONFIG_DIR`, and `<root>/runtimes/accounts/claude/<id>`) | Claude's copy of each conversation | **none, because of a bug.** Erasure looks in `folders/`, not `projects/` (`agentsd/erasure.go:371-372`): **#3625**. 6.0 GB on Alex's Mac. | erasure, after #3625 is fixed |
| `~/.claude/{todos,file-history,session-env,debug}/<sid>*` | Claude's per-session extras | erased (`erasure.go:373-376`) | agent delete |
| `~/.codex/sessions/…/rollout-*-<sid>.jsonl` (or `CODEX_HOME`) | Codex's copy | erased (`erasure.go:381-382`) | agent delete |
| Grok, Copilot, OpenCode, Cursor and Antigravity session stores | Their copies | **none**, unless the adapter supports ACP `session/delete`; the code knows only Claude's and Codex's files (`erasure.go:302-310,367-386`) | — |
| `~/.claude/history.jsonl`, `~/.codex/*.sqlite`, `history.jsonl`, … | Runtime-wide history and indexes | **none** (not ours) | — |
| `~/.npm/_npx` | `npx` cache for the Claude ACP adapter (`agentsd/runtimes.go:45`) | npm's own | — |
| Docker images and named volumes for Docker workspaces | Images pulled, volumes | **none.** `docker rm -f -v` removes containers and anonymous volumes; images and named volumes stay (`workspacecommands/presets.go:89-95`). | — |
| DigitalOcean, Codespaces, EC2 and GCP machines | Cloud machines | **none in count or time**; no idle stop | only `delete_machine` |
| `~/.ssh/config`, one block per codespace | `gh codespace ssh --config` output | **none**; no code removes a block (`codespacessh/codespacessh.go:131-152`) | — |
| `~/Library/…/NativeMessagingHosts` | Chrome native messaging manifest | 1 file | — |
| `$TMPDIR/agents-*` (Go) | Git indexes, screenshots, ssh install scratch | removed with `defer` | function exit |
| `/tmp/agents-tunnels-<uid>-<pid>` | ssh control sockets | removed on clean stop. **A crash leaves one per pid.** | — |
| `$TMPDIR/agents-output-<id>.<ext>` (Mac window) | Background output opened in TextEdit (`App/Sources/Sidebar/BackgroundPane.swift:70-77`) | **none** | macOS temp purge only |
| `~/.Trash/<skill>` | Removed skills | the person's Trash | — |

The MCP servers in `cmd/*-mcp` write nothing to disk. Their state is in memory and capped (for
example, the WhatsApp inbox holds 1,000 items, `whatsappmcp/inbox.go:29`). Tokens come from the
environment.

## 4. On the control plane

The store is a folder (`~/Library/Application Support/Agents Control/store/`) or a bucket
(`s3://<bucket>/control/v1/…`, `Host/Sources/StoreChoice.swift:121,143`).

One hourly sweep (`controlplane/sweep.go:15-30,424`) deletes at most 1,000 objects a round, and
runs rounds until it is done. It sweeps audit and seals, codes, tombstones, orphans, usage, runs
and lineage, and it runs the backups' `pruneOrphans` once a day. **Joins, lockjoins, signins,
linkRequests, and policy, governance and remove requests are pruned only when read.**

`agents-control backup` copies all of `v1/` except `v1/leases/` and `v1/copies/`. A store copy or
handover also leaves out `v1/keys/` (`storecopy.go:21,25`). These, a restore and the hosted restore write
each record's bytes as they are, by design (#7251, `docs/explanation/data-stores.md`).

### People, machines and clients

| Key | Holds | Bound | Swept |
|---|---|---|---|
| `v1/control.json` | Owner, endpoints, epoch, control key public parts, audit days | 1, 64 KiB (#6771) | on write |
| `v1/clients/<UUID>.json` | Name, kind, public key, last seen, APNs token, ≤16 Live Activity tokens (12 h each), Web Push subscription | 16 KiB a record, 1 MiB in all (#6757; hosted: 5/50 clients too). Key life 90 days (`keylife.go:18`). | Tombstone 7 days. A client whose key expired is forgotten by the hourly sweep (#6757). |
| `v1/machines/<id>.json` | Name, key, platform, version, owner, workspace | 32 KiB a record, 1 MiB in all (#6758; hosted: 2/20 machines too) | Tombstone 7 days. No git lends: the control plane deletes a record's `gitFrom` at its first start after #7286 (`records.DropGitLends`). A machine with no workspace whose key expired is removed by the hourly sweep (#6758); a linked one stays until removed. |
| `v1/people/<id>.json` | Name, role, sign-ins (email, login), SCIM part, old names (90 days) | 16 KiB a record, 1 MiB in all, removed people 1 MiB more (#7019) | A removed person goes after 14 days, or 90 when they have a sign-in (#6756) |
| `v1/groups/<id>.json` | Name, members | 1,000, 256 KiB each (`records/groups.go`, #7248) | tombstone 7 days |
| `v1/projects/<id>.json` | Name, owner, slots, ≤20 boards | 500 per person, 64 KiB each (`records/projects.go`, #7248) | tombstone 7 days |
| `v1/projectFolders/<host>.json` | A machine's joined folders | 1,000, 512 KiB (#7248) | orphan sweep |
| `v1/locks/<person>/<n>.json` | Machine-lock chain | 4,096 per person (`machinelock/lock.go:40`) | only on Reset. **Not deleted when the person is removed.** |
| `v1/users/<u>/settings.json`, `notices.json`, `secrets/<NAME>.json`, `offers/` | Person settings, notice bucket, sealed secrets, agents' offers | 256 KiB a part, 5 MiB of settings, 16 KiB a secret sealed to 200 (5 MiB), 200 secrets, 200 tombstones, 100 offers (`usersettings/usersettings.go`) | on write; on person removal; a removed secret's tombstone hourly at 90 days (#6780) |
| `v1/links/<channel>/<sha>.json` | Channel identity → person, and when it last acted | 4 KiB a record, 1 MiB in all (#6763) | 90 days unused, hourly; on unlink or person removal |

### Requests, codes and sign-in

| Key | Holds | Bound | Swept |
|---|---|---|---|
| `v1/codes/<id>.json`, `.spent` | Purpose, owner, invite name and role, expiry | **No count cap**; only rate limited (2/s, burst 20, `limits.go:46-47`) | 24 h after expiry |
| `v1/joins/`, `v1/lockjoins/`, `v1/signins/` | Waiting join, lock-join and sign-in asks (keys, source IP) | 50 / 200 / 50 open, per-person caps; 10-minute life; joins 1,000 kept of 4 KiB (#7251) | 1 h after expiry, on read and hourly (#3649) |
| `v1/linkRequests/<id>.json` | Link asks | 50 open; 24 h | on read only |
| `v1/oidc/state/`, `v1/oidc/tickets/` | PKCE verifier, sealed refresh token | 10 / 2 minutes. **No count cap.** | 1 h, hourly |
| `v1/signin.json`, `v1/signin/providers/`, `v1/signin/domains/` | Sign-in settings, org OIDC providers, domain claims | 16 KiB; 5 providers of 16 KiB (95 tombstones); 20 domains of 4 KiB (#6773 to #6775) | on write, on remove; a removed provider's tombstone hourly at 90 days, once nothing names it |
| `v1/signin/refresh/<person>/<prov>.json` | Sealed org refresh token | 1 per person per provider | person removal |
| `v1/scim/<prov>/names/<sha>.json` | userName → person | 1 per SCIM user | rename or delete. **Not on an admin's remove.** |
| `v1/scim/tokens/`, `v1/read/tokens/` | Token hashes, last-use IP | 2 live / 20 a provider; 10 live / 50; 8 KiB when made; a live one has no age (#6766, #6767) | on write; hourly, 90 days after a revoke or end |
| `v1/requests/remove/<user>.json` | SCIM delete → admin ask | 1 per person | removal or read |
| `v1/policy/requests/`, `v1/governance/requests/` | Budget and catalogue asks | 1,000 total; decided ones 30 days; a governance one 90 days from the ask at most (#6764) | on read, hourly |

### Work data

| Key | Holds | Bound | Swept |
|---|---|---|---|
| `v1/kept/<host>/<seq>-<id>.json` | Prompts and agent starts for a stopped workspace, **with attachments** | 20 and 800 MiB per host, failed ones too; each up to 40 MiB (#6674, #7251) | on delivery or host removal; hourly, failed ones at 7 days and any at 90 |
| `v1/copies/<host>.json` | A host's last folders and agents (≤500, **with titles**) | 1 per host, 4 MiB; a heartbeat 4 KiB (#7248) | on host forget |
| `v1/usage/hours/`, `v1/usage/days/` | Usage and cost by person, project, folder, machine, runtime | 7 days / 90 days (`reports.go`); 1 MiB a period, 200,000 hours and 100,000 days (#7248) | hourly |
| `v1/lineage/<host>.json` | Cost per issue, PR and session node | 5,000 nodes of 64 KiB, 32 MiB, 90 days (`lineagecost.go`, `boundLineage`, #6768) | on write, hourly |
| `v1/lineage-graph/<host>/links.json`, `states.json`, `changes/*.json` | A machine's lineage links and its sessions' state changes (#4275); each send's changes since the last roll-up (#6584) | Links by `lineage.Bound` (ended 90 days, 20,000); states as on the machine (90 days, each session's last, `lineage.MostStates`); at most `mostLineageChanges` (32) changes before a send or the hourly sweep rolls them up; a removed machine's after a day (`lineagegraph.go`) | on write, hourly |
| `v1/deploys/<host>.json` | A machine's deploys, as deploys/delivery's figures need them: refs, names, states, times, tiers, merge times; no titles or logs (#5496) | 1,000 deploys a send, each in place of the last; of each deploy the newest 1,000 merges and 200 health signals, 20 environments; a removed machine's after a day (`deploys.go`) | on write, hourly |
| `v1/build-timings/<host>/<forge>/<path>/<day>.json`, `meta.json` | A machine's CI runs, jobs and steps of a repository: refs, times, conclusions, runner labels, names; no titles or logs (#5232) | As on the machine (`citimings`: 90 days, 20,000 runs a repository, PR steps 14 days), each day bounded on write; a stopped machine's swept once a day; a removed machine's after a day (`builds.go`) | on write, hourly |
| `v1/runs/<day>/<hash>.json` | Workflow trigger claims | 7 days; 4 KiB a claim; 100,000 claims (#7248) | hourly |
| `v1/reports/views/<user>.json` | Saved report views | 50, 64 KiB a person (#6779) | on write; person removal |
| `v1/providers/<id>.json` | Machine providers | 10, 64 KiB each, more is refused (#6762) | on remove; a tombstone after 7 days, and past 100 the oldest |
| `v1/machine-names/<person>.json` | The person's machine-N counter (#3972), the provider New Machine uses and what the person chose on each provider's form last (#3979; only the values that were not the form's defaults, in `chosen`, #6686) | 1 per person: one number, one provider id, one set of choices per provider that is still here; 64 KiB (#6759) | person removal, and hourly for a removed person; no age before that (a number is never used again) |
| `v1/tunnels/<id>.json` | Server reverse tunnels | unjoined 15 minutes | on use |
| `v1/policy.json`, `v1/policy.sig`, `v1/policy/versions/` | Org policy, its signature and old versions | 64 KiB, 1 KiB (#6772); 100 versions, 90 days from when each was replaced (#6765) | on write, hourly |
| `v1/governance/machines/`, `v1/governance/approvals/` | Installed servers and skills; approvals | 500 items, 1 MiB a machine; 1,000 approvals of 8 KiB, no age while in force (#6764) | hourly: those of a removed machine, person or group |
| `v1/org/routes/<id>.json` + `.secret.json` | Org keys and gateways | 50 routes of 256 KiB, 4 MiB sealed (#6776) | on write; tombstone swept |

### Audit, keys and backups

| Key | Holds | Bound | Swept |
|---|---|---|---|
| `v1/events/<day>/…` | Audit entries (who, method, host, target) | 90 days by default, 1–3,650 (`audit/audit.go:29-33`); hosted plans 7 / 90 days. **No size cap per day.** | hourly, by day |
| `v1/events/<day>/<ms>-<rand>.json` | **Mesh change events** (several copies only) | **The audit's days, so up to 10 years** (`mesh.go:675`) | same sweep |
| `v1/audit-seals/`, `v1/audit-sinks.json` | Daily chain heads; ≤4 SIEM sinks with sealed tokens | with the day, 100,000 seals of 1 KiB (#7251); 4, 64 KiB (#6777) | hourly; on write (sinks) |
| `v1/keys/control.sealed` (+ previous) | KMS-sealed control key | 2 of 64 KiB (#7251); previous after 30 days | on write |
| `v1/backups.key` | Sealed key for server backups | 1 of 4 KiB (#7251) | on write |
| `v1/backups/<owner>/<host>/<name>/…` | Servers' sealed backups (transcripts) | 8 MiB × 1,024 parts = 8 GiB a backup; Keep 1–10, 20 GiB a host (#3648); 90 days, but the newest of a host that is here stays (#7251) | on commit, daily. A name more than a day ahead is refused, and its parts deleted. |
| `runtime/control-capacity/<copyID>.json` | A copy's capacity sample | 1 per copy of 4 KiB, 100; 1 day (#7251) | on stop; hourly |
| `v1/leases/`, `v1/copies/<copyID>.json` | Mesh leases and heartbeats | 30 s; a lease 1 KiB, a heartbeat 4 KiB (#7248) | orphan sweep |
| `handover/forwarding-*`, `handover/mark-*` | Move forwarding; move check marks | forwarding ≤30 days. **An abandoned mark stays for ever.** | — |
| `probe/<copy>-<hex>` | Start-up probe | removed with `defer`; a folder store sweeps after 1 h. **On S3, never.** | — |

## 5. The hosted service

| Key | Holds | Bound | Swept |
|---|---|---|---|
| `hosted/v1/accounts/<id>.json` | Sign-in provider and subject, login, plan, suspension or idle pause, certificate time, last use (a day), **Stripe customer and subscription IDs** | 100 accounts (`hosted/signup.go:40`); a free one paused 90 days idle, deleted 90 days later; a paid one while paid (#6785) | hourly (`hosted/idleaccounts.go`); Delete Account |
| `hosted/v1/{github,apple,google}/<subject>.json` | Sign-in → account | 1 per account | with the account |
| `hosted/v1/gone/<id>.json` | A deleted account's day and why, for 410 gone | 1,000 of 128 B; 90 days (#6785) | hourly |
| `hosted/v1/invites/<code>.json` | Expiry and **who used it** | 1,000 of 4 KiB, else refused; 14-day life, 90 at most (#6782) | hourly, at expiry; Delete Account of who used it |
| `hosted/v1/waiting/`, `waitlist/` | Waitlist | 10,000 of 4 KiB, else refused; 90 days (#6786) | hourly; on sign-up or a block |
| `hosted/v1/allow/` | Operator's allow list | 10,000 of 4 KiB, else refused; 90 days from the last allow (#6783) | hourly; operator |
| `hosted/v1/blocked/`, `blocked/email/` | Operator's block lists | 10,000 each of 4 KiB, else refused; no age (#6784) | operator |
| `hosted/v1/stripe/<evt>.json` | Stripe events seen | 30 days, 10,000 of 1 KiB (#7251) | daily |
| `hosted/v1/usage/<id>.json` | Account byte count | 1 per account | with the account |
| `hosted/v1/emails/<mark>.json` | Email mark → account | 1 per account | with the account |
| `accounts/<id>/v1/…` | That account's whole control-plane store (section 4) | Plan: storage 1 / 20 GB, machines 2 / 20, clients 5 / 50, events 7 / 90 days (`hosted/plans.go:37-40`) | Delete Account |
| `<dir>/<date>/<account>/…` (operator's disk) | Per-account backups | **none unless `--keep N`** (`cmd/agents-hosted/admin.go:162-191`) | — |

Sessions are signed cookies (30 days); the server keeps nothing for them.

## 6. Agents Host on the Mac

| Store | Holds | Bound |
|---|---|---|
| `~/Library/Application Support/Agents Control/` | `store/`, `tls/`, `secrets-key`, `apns.p8`, `web.json`, `control-key` (scratch) | fixed |
| `…/Agents Control/store-before-<…>` | A whole old store, set aside on a store switch or a move back (`HostModel.prepareReturn`) | The newest 2, 1 GiB in all, 90 days once superseded (#6769). Each holds the audit, sealed secrets and server backups. |
| Keychain `com.alexecollins.agentshost` | `control-key`, `bucket-keys`, `control-key-before-<unix>` | `control-key-before-*`: the newest 2; 90 days once no `store-before-*` folder is left (#6770) |
| `~/Library/Logs/Agents/control.log` | Control plane log | 4 MB + 1 older, 7 days (`rolllog/rolllog.go`, #6901) |
| Web Push VAPID key (`AGENTS_WEBPUSH_KEY_FILE`) | Push signing key | 1. **Not in `agents-control backup`**, so a restore breaks browser push. |

## 7. The clients

### Mac window

| Store | Holds | Bound | Cleared |
|---|---|---|---|
| Defaults `draft.agent.<uuid>`, `draft.new.<folder>`, `draft.start` | Unsent prompts and attachments, ≤1 MiB each | 40 drafts, a new one over that refused; 30 days (`DraftStore.swift`); removed on archive (`App/Sources/Chat/DraftKeeper.swift`) | archive, 30 days, send |
| Defaults `newSessionProjectFolders` | Last folder per project | 1,000 of 2 KiB, a new one past that not kept (#7252) | with its folder |
| Defaults `sidebar.folds` / `folded` / `openSessions` | Sidebar fold state | `openSessions` 200; 1,000 open and 1,000 folded names of 2 KiB a scope (#7252) | with their folder |
| Defaults `sidebar.<window>.width` / `.pane` | Inspector size per folder window | 2,000 (#7252) | with its folder |
| Defaults `machineLockPin.<ctrlkey>` (+ `.lock`, `:<person>`) | Machine-lock pins and the stored lock | 5,000 of 1 KiB, and 100 whole locks of 1 MiB, one past that refused (#7252) | a lock reset, another control plane, Forget |
| Defaults display and UI choices | Fixed key set | fixed | — |
| Defaults domains `<bundle>.walk.*`, `.root.*` | A scratch copy's preferences | walk: when its folder is gone; root: 7 days (`WindowDefaults.swift:38`) | at launch |
| `…/Application Support/Agents/control-client.json`, `control-client.here.json` | Pairing (0600, not backed up) | 1 | Forget This Mac |
| Keychain `control-client-key`, `lock-signing-key` (+ `.walk.<name>`) | Client key, lock signing key | **one more per walk name, never removed** | never (Forget keeps the client key by design) |
| `WKWebsiteDataStore.default()` (browser pane), and defaults `browserPane.sites` | Cookies, logins, localStorage, caches of the sites the pane opened, and when each was last opened (`App/Sources/Sidebar/BrowserPaneStore.swift`) | 10 MB, 100 sites, 90 days since last opened (#6796) | hourly sweep; Forget This Mac |
| Kokoro voice models (FluidAudio cache) | TTS models, copied or downloaded | **none**; can be hundreds of MB (`Shared/UI/Voice/KokoroVoice.swift:89-107`) | never |
| `~/Library/Logs/Agents/crashes/`, `hangs/` | Crash notes, hang stacks | 20 each; a hang note 2 MiB, 90 days (#7252) | at launch, hourly |
| `$TMPDIR/agents-output-*` | See section 3 | none | — |

### Remote (iPhone and iPad)

| Store | Holds | Bound | Cleared |
|---|---|---|---|
| Defaults `draft.agent.<uuid>`, … | Unsent prompts and attachments, ≤1 MiB each | As the Mac: 40 drafts, 30 days, archive (`Remote/Sources/StartAgent/StartDraftKeeper.swift`) | archive, 30 days, send |
| App group `Library/Caches/attention-snapshot.json` | The widget's needs-you rows **with headlines in plain text** | 12 rows, 64 KiB, 90 days (#7252); stale after 15 minutes | **not on Forget**: the widget keeps showing the old pairing |
| Defaults `machineLockPin.*`, `newSessionProjectFolders`, fold sets | As on the Mac | **none** | never |
| Defaults `liveActivityTurns` | Turns covered by the Live Activity | the activity's sessions | when the activity ends |
| `Library/Caches/remote.log` (+ `.1`) | Device log | 256 KiB × 2, a line 64 KiB, 90 days (#7252) | rotation |
| `Application Support/Agents/control-client.json` | Pairing | 1 | Forget This iPhone |
| Keychain `device-key` (shared group), `control-client-key`, `lock-signing-key` | Device and client keys | 1 each | never |
| Delivered notifications, categories | Banners | 32 categories | on reconnect; not on Forget |

### Web page

| Store | Holds | Bound | Cleared |
|---|---|---|---|
| IndexedDB `agents` | Non-extractable pairing key, lock signing key | 1 | Forget, re-pair, forgotten by the control plane |
| IndexedDB `agents-signin` | Pending org sign-in key (10 minutes) | 1 | on use; expiry checked on read |
| localStorage `agents.drafts` | Drafts | 40 drafts, 256 KiB attachments, 30 days without an edit (`Web/src/model/drafts.ts`) | send, 30 days, Forget |
| localStorage `agents-lock-pin`, `…:<person>` | Machine-lock pins | **none. Not keyed by control plane**, so a re-pair to another one reads the old pin. | never |
| localStorage folds, `newSession.projectFolders`, start form, UI choices | UI state | fold sets and project map **none** | never |
| sessionStorage filters and sort | Per tab | fixed | tab close |
| Service worker `/sw.js` + push subscription | Web Push (no offline cache) | 1 | **not on Forget** |

## 8. In memory

Only data that grows is listed here. Most in-memory caches have a bound; the ones without one
are in bold.

| Process | What | Bound |
|---|---|---|
| agentsd | **`d.sessionCost`** (`agentsd/cost.go:278`) | **none**: one entry per agent that ever cost, for the life of the process |
| agentsd | **`d.viewCalls`** (`views.go:128`) | 64 calls per agent; **agent keys never removed** |
| agentsd | **`undoNotes.byAgent`** (`turnundo.go:399`) | **none until the agent's next turn** |
| agentsd | **ACP terminal buffer** (`acp/session.go:811`) | 256 KiB default; **the runtime sets the limit, with no upper cap** |
| agentsd | Event consequences (`events.go:248`) | **no count cap** |
| agentsd | Held lines when the disk is full | 1 MiB per agent (`store/held.go:23`) |
| agentsd | Transcript line indexes, turns caches | 32 each |
| agentsd | Terminal scrollback | 4 MiB a terminal (`shells.go:34`) |
| control plane | **`notices.Desk.posted`** (`controlplane/notices/desk.go:29`) | **none**; a need that is never withdrawn (host crash) stays |
| control plane | **Peer `presence`** (`router.go:705`) | **none**: added by client ID, removed by session ID, so never removed |
| control plane | **`storecopy` `written`** (`storecopy.go:68`) | **the whole store in memory** during backup, store copy or handover, server backups included |
| control plane | Socket out-queue | 8,192 messages × 1,024 sockets, **by count, not bytes** (messages up to 40–64 MiB) |
| control plane | `readcache` | 40,000 entries, **by count, not bytes** |
| control plane | `clientRates` | 4,096, **soft** (only idle entries go) |
| control plane | Audit writer queue, sink outboxes, push queues | 10,000; 10,000 × 4; 256 (drop when full) |
| Mac + Remote | **`AgentsModel` entries, turns, artifacts, file changes** | 600 / 48 / 100, **but trimmed only while the chat follows the end** (`AgentsModel.swift:643`). A chat scrolled up or paged back grows without limit, once per popped-out window. |
| Mac + Remote | `recentEvents` | 1,000 on live insert; **paging back is not trimmed** (`AgentsModel.swift:1218`) |
| Mac | `ServerPictures`, `PinnedPage` pictures | 24 per host, **no byte limit** (the phone has 64 MiB) |
| Web | Chat history | 600–800 entries; paging back stops at 1,600 entries / 200 turns (`Web/src/model/store.ts:86-87`) |
| Web | **`events[host]`** (`store.ts:3561-3593`) | **none** in the page; each load merges into the list. The daemon's 10,000 is the real limit. |
| All clients | `chartHints`, `pageRevisions`, `leadAsked`, `startedPages` | **none**, small |

## 9. Kind mapping and unresolved bounds

The old ranked list and the old comparison of the reader page with this inventory are retired.
They describe findings from an earlier code snapshot. Use the current store rows above for
observed bounds. Use the approved kind mapping and retention decisions for the target contract.

The mapping below covers mixed families. A family with more than one kind must split by the
access pattern shown; do not label the whole file with one kind.

| Store family | Kind | Bounds and action |
|---|---|---|
| Whole JSON files and singleton records | Document | Per-store record, collection, age, and refuse or evict limits are **not specified until the responsible store issue sets them**. |
| Transcripts and ordered event histories | Log | Transcript: 10 MB per chat and 90 days (#6706); runtime home: 1,200 MB and 90 days (#6707). Audit detail: configured 1–90 days; byte/count limit **not specified** (#6755). |
| Usage, cost, timing, health, and capacity samples | Time series | 168 hours of hourly detail, then daily roll-up through 90 days where the store is usage data; each store's byte or count bound is **not specified until its issue sets it**. |
| Lineage links and provenance | Graph plus log | Graph projection and ordered change log are separate stores; each collection's numeric bound is **not specified until its responsible issue sets it**. |
| Attachments, artifacts, exports, backups, binary request bodies | Blob | Use #5713. Per-blob and owner quotas are **not specified until the responsible store issue sets them**. Keep backup: 90 days, and a warning over 10 MB (#6709). Operator backup: 90 days, and a warning over 10 MB (#6787). |
| Current state, indexes, routes, policy, and workflow run state | Key-value | Per-record, collection, and age limits are **not specified until the responsible store issue sets them**. |
| Local copies, work cache, browser data, derived indexes | Cache | Evict by declared byte/count and age limits; individual limits are **not specified until the responsible store issue sets them**. |
| Credentials, signing keys, and sealed connection material | Secret | Never expose plaintext through a list operation. Record lifetime and size limits are **not specified until the responsible store issue sets them**. |

### Stores that break a rule, with their kind

One row for each child issue of #6809, #6810 and #6811: the store, its kind, its bound as read
from the code on 2026-11-21, the evidence, and the issue that brings it into line. A row here is
newer than a row above for the same store.

| Store | Kind | Holds | Bound | Evidence | Issue |
|---|---|---|---|---|---|
| `<root>/agents/<id>/` (agent.json, transcript.jsonl, app-tools.jsonl, said.json) and `<cache>/turns/` | log | Conversations | Archived agents go after 7/14/30/90 days or Forever; a live or pinned agent never ages; no size limit on a transcript | `Go/internal/agentsd/retention.go:89-93; store/locations.go:100-102` | #6706 |
| `<root>/runtimes/accounts/<rt>/<id>/` | blob | Runtime account homes, with the runtimes' own transcripts | Conversations: 1,200 MB a home and 90 days, the oldest first; those of sessions not archived, or written in the last 24 hours, stay | `Go/internal/agentsd/accounthistory.go` | #6707 |
| `<folder>/.agents/worktrees/` | blob | Agent worktrees | User-owned: no bound, on purpose | `docs/explanation/compliance/data-and-retention.md (In each folder)` | #6708 |
| `<root>/backups/` | blob | This machine's backups | The newest Keep (1-10); 90 days; the newest good one stays; over 10 MB is made, with a warning | `Go/internal/agentsd/backups.go` (`pruneBackups`) | #6709 |
| `<root>/browser/profile/`, `<root>/browser/profile-sites.json` | blob | Browser sign-ins and site storage, and each site's last use (key-value) | A site 90 days after its last use; over 200 sites or 256 MB the ones used longest ago, none used in the last 30 days; a profile not run for 90 days whole; caches emptied at start, 64 MB HTTP cache, Chrome's downloads 1 GB; the last uses 1,000 sites (Alex, 2026-11-24) | `Go/internal/browser/bounds.go` | #6710 |
| `<folder>/.agents/dropbox/` | blob | Files handed to workflows | 25 MB a file and 500 MB a folder from dropbox/put, which refuses; 90 days from the last change or arrival; what git tracks stays | `Go/internal/agentsd/dropbox.go`, `host.go` (`putInDropbox`) | #6711 |
| `<folder>/.agents/reviews/runtimes/` | document | Runtime assessment reports | 1 MiB per report; newest 50 per machine; 90 days | `Go/internal/agentsd/assess_reports.go` | #6712 |
| `~/.agents/summaries/` | document | Daily summaries from before #5853 | 1 MiB per page; newest 3; 90 days | `Go/internal/agentsd/oldsummaries.go` | #6714 |
| `<root>/erased.json` | document | IDs of deleted agents | 10,000 IDs, 400 days | `Go/internal/agentsd/erasure.go:43-44` | #6715 |
| `<root>/repo-aliases.json` | key-value | Repo renames | 1,000 renames of 2 KiB each, 90 days, the oldest first | `Go/internal/agentsd/repoaliases.go` (`openRepoAliases`) | #6716 |
| `<root>/release-tags.json` | log | Linked release tags | 5,000 tags of 1 KiB; 90 days | `Go/internal/agentsd/lineagerelease.go` | #6717 |
| `<root>/requests/<id>.json` | document | Open questions and forms | 1,000 records of 256 KiB; 90 days, open too (dropped, its asker told); ended ones 14 days | `Go/internal/agentsd/requestfiles.go` | #6718 |
| `<root>/lineage-deploys.json` | key-value | Each deploy's last event | 1,000 deploys of 16 KiB each, 90 days from the last event, the oldest first | `Go/internal/agentsd/lineagedeploy.go` (`openDeploys`) | #6719 |
| `<root>/account-ops.json` | key-value | Last operation of each account and secret | 1,000 entries of 1 KiB each, 90 days, the oldest first | `Go/internal/agentsd/accountops.go` (`openAccountOps`) | #6720 |
| `<root>/elsewhere.json` | key-value | Sessions on other machines | 800 entries of 64 KiB each, 90 days from when the machines last spoke of the session, the oldest first | `Go/internal/agentsd/elsewhere.go` (`openElsewhere`) | #6722 |
| `<root>/secret-ops-pending.json` | log | Secret audit entries not yet sent | 1,000 operations of 16 KiB each, 90 days, the oldest first | `Go/internal/agentsd/secretops.go` (`openSecretOpsPending`) | #6721 |
| `<root>/lock-seen.json` | key-value | Replay IDs of signed requests | 4,096 of 128 bytes each, 2 days, the one signed first goes first; a cutoff refuses what went | `Go/internal/agentsd/lockcheck.go` (`openLockSeen`) | #6723 |
| `<root>/assessments/` | document | Runtime assessments | The newest 50; 90 days from the start; 256 KiB per file | `Go/internal/agentsd/assess_store.go` | #6724 |
| `<folder>/.agents/pins.json` | key-value | Pinned pages, views, sessions and workflows, and hidden views | 10 of each and 50; 4 KiB a pin, 1 KiB a hidden view, 128 KiB a folder; until removed (no age, on purpose: a person's choices, committed with the folder) | `Go/internal/agentsd/pins.go` (`pinsFileMost`) | #6725 |
| `~/.agents/mcp.removed.json` | key-value | Removed MCP servers | 100 of 256 KiB each, 90 days from the removal; refuses when full | `Go/internal/agentsd/removedconnectors.go` (`openRemovedConnectors`) | #6727 |
| `<root>/review-dismissals.json` | key-value | Dismissed PR links | 2,000 of 8 KiB each, 90 days from the PR's last change or its dismissal, the oldest first; For Review leaves out a PR unchanged for 90 days; goes with its folder | `Go/internal/agentsd/reviews.go` (`openReviewMarks`) | #6728 |
| `<root>/review-opened.json` | key-value | Opened PR links | 2,000 of 8 KiB each, 90 days from the PR's last change or its opening, the oldest first; goes with its folder | `Go/internal/agentsd/reviews.go` (`openReviewMarks`) | #6729 |
| `<root>/workflows.json` (states) and `workflow-copies/` | key-value | Workflow states and approved copies | 2,000 states of 64 KiB, 64 MiB of copies; live approvals and on or off until removed (current state, on purpose), the last run and held fires 90 days, all 30 days after the file goes; the runs are `workflow-runs.json` (log, 1,000 of 64 KiB, 90 days) | `Go/internal/agentsd/workflowbounds.go` | #6730 |
| `<root>/connector-setup.json` | key-value | Connector set-up for each folder | 2,000 of 64 KiB each, the one read longest ago first; what a read found 90 days; ticks and done marks until the folder leaves the machine (no age, on purpose: current state) | `Go/internal/agentsd/connectorsetup.go` (`saveSetupLocked`) | #6731 |
| `<root>/catalog-skills.json` | key-value | Installed catalog skills | 2,000 of 8 KiB each, else refused; until removed (no age, on purpose: current state), or 30 days after the item went | `Go/internal/agentsd/skillcatalog/sidecar.go`, `smallstores.go` (`sweepCatalogItems`) | #6732 |
| `<root>/catalog-mcp.json` | key-value | Installed catalog MCP servers | 2,000 of 8 KiB each, else refused; until removed (no age, on purpose: current state), or 30 days after the item went | `Go/internal/agentsd/mcpcatalog/files.go`, `smallstores.go` (`sweepCatalogItems`) | #6733 |
| `<root>/devices.json` | document | Paired devices | 256 of 4 KiB each, a new one past that refused; 90 days unseen | `Go/internal/agentsd/devices.go` (`deviceLimit`) | #6734 |
| `<logs>/daemon.log` | log | What the machine did | 4 MB and one older file, 7 days; the oldest go first | `Go/internal/rolllog/rolllog.go` | #6735 |
| `<logs>/mcp-logs/` | log | Hosted MCP servers' stderr | 256 KiB and one older file a server, 10 MB in all, 7 days; the oldest go first | `Go/internal/agentsd/hostedmcp.go` (`dropOldHostedLogs`) | #6736 |
| `<file>.unreadable-*`, `<file>.corrupt-*` | blob | Stores set aside when unreadable | The newest 3 and 100 MB of each file and kind; 90 days | `Go/internal/agentsd/store/files.go` (`sweepSetAsides`) | #6737 |
| `~/.agents-secrets/sealed.json` | secret | Sealed secrets | 200 from the control plane and 200 of the machine's own, 16 KiB a value, 64 KiB a record; refuse | `Go/internal/agentsd/secretbounds.go` (`sealedFile`) | #6738 |
| `~/.agents-secrets/sessions/` | secret | Secrets for one session | 1,000 sessions of 200 secrets, 16 KiB a value, 64 KiB a record, and 400 expired names; refuse; values go on archive, the file on delete | `Go/internal/agentsd/secretbounds.go` (`sessionFile`) | #6739 |
| `~/.agents-secrets/mcp-sign-ins.json` | secret | MCP OAuth tokens | 200 sign-ins and 200 clients of 64 KiB; refuse; 200 notes of 4 KiB that a server needs a sign-in, 90 days | `Go/internal/agentsd/mcpcatalog/signins.go` (`signInStore`) | #6740 |
| `~/.agents-secrets/hints.json` | secret | Last 4 characters of each secret | 200 of 256 bytes; refuse; with its secret | `Go/internal/agentsd/secretbounds.go` (`hintsFile`) | #6741 |
| `~/.agents-secrets/descriptions.json` | key-value | Secret descriptions (not secret) | 400 of 2 KiB; refuse; with its secret; stays out of `.agents` (Alex, 2026-11-24) | `Go/internal/agentsd/secretbounds.go` (`descriptionsFile`) | #6742 |
| Keychain `agents.connection.<hash>` (Linux `~/.agents-secrets/connections.json`) | secret | Forge connections: the token, and where it is sent (stays with the token, Alex, 2026-11-24) | Linux: 16 of 64 KiB each; Mac: one a provider, a `security` line of 4,095 bytes; else refused; until removed | `Go/internal/connections/store.go` (`MaxConnections`) | #6743 |
| `<root>/folders.json` | key-value | The folders of this machine: path, added, archived, pinned | 10,000 of 16 KiB each, else refused; until deleted (no age, on purpose); stays in the data root on purpose: paths of one machine (Alex, 2026-11-24) | `Go/internal/agentsd/store/store.go` (`foldersMost`, `checkFolders`) | #6744 |
| `~/.agents/settings/wake.json` | key-value | Keep awake, grace hours, warm runtimes | One, 4 KiB. Moved from the data root; shared by the machines that share the folder (Alex, 2026-11-24) | `Go/internal/agentsd/wake.go` (`Set`) | #6745 |
| `<root>/machine-settings/backup-settings.json` | key-value | This machine's backup schedule, target, folder and retention count | One record of 32 KiB on write. Imports the record for the root ID and keeps the source files | `Go/internal/agentsd/backups.go` | #7099 |
| `<root>/machine-settings/image-hosts.json` | key-value | The image hosts allowed on this machine | 100 hosts and 32 KiB on write. Imports the record for the root ID and keeps the source file | `Go/internal/agentsd/imagehosts.go` | #7099 |
| `<root>/allowances.json` | key-value | Allowance for each credential | 90 days; 500 of 64 KiB, the oldest goes. Derived, stays in the data root | `Go/internal/agentsd/allowances.go` (`boundAllowancesLocked`) | #6747 |
| `<root>/runtime-accounts.json` | key-value | Runtime accounts the person added and named | Until removed; 100 of 4 KiB, else refused. Stays in the data root (Alex, 2026-11-24) | `Go/internal/agentsd/accounts.go` (`saveAccountsLocked`) | #6748 |
| `<root>/relay/granted.json` | key-value | A SHA-256 of the stand-in bearer last granted for each runtime whose sign-in this Mac lends | Until the next grant replaces it; 2 entries, one a runtime | `Go/internal/mac/signin/relays.go` (`keep`) | #7170 |
| `<root>/runtimes/relays.json` | secret | On a machine that borrows a sign-in: the stand-in and CA the Mac lent for each runtime, so the gate opens again after a restart | Until a new offer replaces it, the lend is taken back or the machine leaves the lock; 2 entries, 64 KiB, else not read; 0600 | `Go/internal/agentsd/relay.go` (`keepRelay`) | #7369 |
| `<root>/mcp-approvals.json` | key-value | The person's MCP server approvals | 2,000 of each kind, 8 KiB each, else refused; 90 days after the server went. Stays in the data root: a trust source | `Go/internal/agentsd/approvalbounds.go` | #6749 |
| `<root>/plugin-approvals.json` | key-value | The person's plugin approvals | 2,000 of each kind, 8 KiB each, else refused; 90 days after the plugin went. Stays in the data root: a trust source | `Go/internal/agentsd/approvalbounds.go` | #6750 |
| `<root>/policy.json`, `policy-seen.json` | key-value | Signed copy of the org policy | 1 MiB (larger: applied, not kept) and 4 KiB. Stays in the data root: a trust source (Alex, 2026-11-24) | `Go/internal/agentsd/policy.go` (`toldPolicy`) | #6751 |
| `<root>/project-tools.json` | key-value | Project tools from the control plane | 16 MiB (larger: applied, not kept). Stays in the data root (Alex, 2026-11-24) | `Go/internal/agentsd/projecttools.go` (`heardProjects`) | #6752 |
| `<root>/host-user.json` | key-value | The machine's user from the control plane | 256 KiB (larger: without the bots' names). Stays in the data root (Alex, 2026-11-24) | `Go/internal/agentsd/hostuser.go` (`keepHostUser`) | #6753 |
| `<root>/lock-pin.json` | key-value | The machine lock's trust pin | One, 4 KiB. Stays in the data root: a trust source (Alex, 2026-11-24) | `Go/internal/agentsd/lock.go` (`TakeLock`) | #6754 |
| `<root>/lock-records.json` | key-value | The number last taken of each signed record (an approval of a set-up script) | 2,000 counters, 1 MiB, else refused; no age. Stays in the data root: a trust source | `Go/internal/agentsd/lockrecords.go` (`keepRecordCounters`) | #7167 |
| `<root>/machine-setup-approved.json` | key-value | The approved text of each set-up script and its approvals, on the sender | 2 scripts, 512 KiB, else refused; no age. Stays in the data root: a trust source | `Go/internal/agentsd/setupscripts.go` (`keepApprovedSetup`) | #7167 |
| `<root>/machine-setup.json` | document | The setup.sh this machine was sent last, its approval, and how its last run went, on the target | 1, 512 KiB, else refused; no age: the copy in force. In the data root, not `~/.agents/machine-setup/` | `Go/internal/agentsd/setupuser.go` (`keepUserSetup`) | #7155 |
| `<root>/logs/user-setup.log` | log | The output of the last run of the person's setup.sh | 1 run, 1 MiB (the rest is not kept); 90 days | `Go/internal/hostsetup/script.go` (`OpenUserScriptLog`) | #7155 |
| `v1/events/<day>/` (audit) | log | Audit events | 90 days by default; an admin sets 1 to 3,650; no count or size limit a day | `Go/internal/controlplane/audit/audit.go:31,241` | #6755 |
| `v1/people/` tombstones | document | A removed person who had a sign-in | 90 days, swept hourly; then a cutoff for each provider (`v1/signin/cutoffs/`) refuses an account nobody has (#6756) | `Go/internal/controlplane/signin_cutoff.go` | #6756 |
| `v1/clients/` | document | Paired clients | 16 KiB a record, 1 MiB in all; forgotten when its key expires, at most 90 days unused; tombstone 7 days | `Go/internal/controlplane/keylife.go:18,139,145-177` | #6757 |
| `v1/machines/` | document | Machines | 32 KiB a record, 1 MiB in all; removed when its key expires, at most 90 days unused, or by a person when linked to a workspace; tombstone 7 days; the git lends of #1122 (`gitFrom`) deleted at start (#7286) | `Go/internal/controlplane/keylife.go`, `records/machinebounds.go`, `records/records.go` (`DropGitLends`) | #6758, #7286 |
| `v1/machine-names/<person>.json` | key-value | A person's machine-N counter and last provider options | 64 KiB a person; until the person is removed (no age before, on purpose: a number is never used twice) | `Go/internal/controlplane/providers/defaults.go:20-63`, `Go/internal/controlplane/sweep.go` (`sweepMachineNames`) | #6759 |
| `v1/machine-setup-times.json` | time series | Set-up durations | 90 days, 50 a step, 32 KiB; on write and hourly; no roll-up | `Go/internal/controlplane/machinesetuptimes.go` | #6760 |
| `v1/warm-pools/<id>.json` | document | Warm pools and their claims | 10 pools a provider and 256 KiB a pool, else refused; claims 7 days and 500 a pool; the pool until deleted or its person is removed. Its config stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/warmpool.go` (`mostPoolsAProvider`, `warmPoolMost`, `forget`) | #6761 |
| `v1/providers/` | document | Machine providers | 10 and 64 KiB each, else refused; until removed; a tombstone 7 days and 100 at most. Its config stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/providers/bounds.go`, `Go/internal/controlplane/sweep.go` (`sweepProviders`) | #6762 |
| `v1/links/` | document | Channel identity links | 4 KiB a record, 1 MiB in all; 90 days unused, or until unlinked or the person goes | `Go/internal/controlplane/linkbounds.go` | #6763 |
| `v1/governance/` approvals | document | Catalogue approvals | 1,000 of 8 KiB, else refused; in force until taken back or the person or group goes | `Go/internal/controlplane/governance.go` (`sweepApprovals`) | #6764 |
| `v1/policy/versions/` | document | Old policy versions | 100 of 64 KiB; 90 days after it was replaced | `Go/internal/controlplane/policy.go` (`sweepPolicyVersions`) | #6765 |
| `v1/scim/tokens/` | secret | SCIM token hashes, revoked ones too | 20 a provider, 8 KiB when made; live until revoked or ended, then 90 days; until the provider is removed | `Go/internal/controlplane/scim_tokens.go` (`sweep`) | #6766 |
| `v1/read/tokens/` | secret | Read token hashes, revoked ones too | 50, 8 KiB when made; live until revoked, then 90 days | `Go/internal/controlplane/readapi.go` (`sweep`) | #6767 |
| `v1/lineage/<host>.json` | graph | Lineage node cost | 5,000 nodes of 64 KiB, 32 MiB and 90 days a machine, on write and hourly | `Go/internal/controlplane/lineagecost.go` (`boundLineage`, `sweepLineage`) | #6768 |
| `Agents Control/store-before-*` (Mac) | blob | Whole old stores | The newest 2, 1 GiB in all, 90 days, on write and hourly; evict the oldest. Count and size never take the newest, and nothing ages out while the control plane is away from this Mac (Alex, 2026-11-24) | `StoresAside.expiredFolders`, `Host/Sources/HostModel.swift` (`sweepAside`) | #6769 |
| Keychain `control-key-before-*` (Mac) | secret | Old control keys | The newest 2, 32 bytes each; 90 days, on write and hourly, but held while a `store-before-*` folder is left; evict | `Host/Sources/ControlKey.swift` (`pruneKeysAside`), `StoresAside.expiredKeys` | #6770 |
| `v1/control.json` | key-value | Control plane settings | 64 KiB, else a person's change is refused. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/records/fits.go` | #6771 |
| `v1/policy.json`, `v1/policy.sig` | key-value | The org policy | 64 KiB and 1 KiB, else refused; the kill switch never is. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/policy.go` (`nextPolicy`) | #6772 |
| `v1/signin.json` | key-value | Sign-in providers that are on | 16 KiB, else refused. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/signin.go` | #6773 |
| `v1/signin/providers/` | key-value | Org OIDC providers | 5 of 16 KiB, else refused; a tombstone goes at 90 days, once nothing names its ID, and 95 at most. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/signin_org.go`, `Go/internal/controlplane/sweep.go` (`sweepRemovedOrgProviders`) | #6774 |
| `v1/signin/domains/` | key-value | Domain claims | 20 of 4 KiB, else refused; until removed. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/signin_domains.go` | #6775 |
| `v1/org/routes/` | key-value | Org keys and gateways | 50 of 256 KiB and 4 MiB sealed, else refused; until removed. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/orgroutes.go` | #6776 |
| `v1/audit-sinks.json` | key-value | SIEM sinks | 4 in 64 KiB, else refused. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/auditing_sinks.go` | #6777 |
| `v1/reports/policy.json` | key-value | Budgets | One budget, 4 KiB. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/reports_scope.go` | #6778 |
| `v1/reports/views/` | key-value | Saved report views | 50 and 64 KiB a person, else refused; until removed, or with the person. Stays in the control plane's store (Alex, 2026-11-24) | `Go/internal/controlplane/reports_views.go` | #6779 |
| `v1/users/` | key-value | Settings and secrets that follow a person | 256 KiB a part, 5 MiB of settings, 200 secrets of 5 MiB sealed, 100 offers, else refused; with the person. A removed secret's tombstone 90 days, 200 at most. They follow the person, so they stay in the store | `Go/internal/controlplane/usersettings/usersettings.go`, `Go/internal/controlplane/usersettings/offers.go` | #6780 |
| `Agents Control/web-off` (Mac) | key-value | The web page turned off | One empty file; until the page is turned on. This control plane's own configuration, beside its store | `Go/cmd/agents-control/main.go` (`serveWeb`) | #6781 |
| hosted `v1/invites/` | document | Invite links | 1,000 of 4 KiB, else refused; until it expires, 90 days at most | `Go/internal/hosted/recordbounds.go` (`sweepInvites`) | #6782 |
| hosted `v1/allow/` | key-value | The operator's allow list | 10,000 of 4 KiB, else refused; 90 days from the last allow | `Go/internal/hosted/recordbounds.go` (`sweepAllowed`) | #6783 |
| hosted `v1/blocked/`, `v1/blocked/email/` | key-value | The operator's block lists | 10,000 each of 4 KiB, else refused; no age, until unblocked (Alex, 2026-11-24: a blocked person must not come back) | `Go/internal/hosted/recordbounds.go` (`putBlock`, `putEmailBlock`) | #6784 |
| hosted `v1/accounts/`, sign-in links, `v1/emails/`, `v1/usage/` | document | Accounts | 100 accounts of 8 KiB, links and usage 128 bytes; a free account is paused after 90 days with no use and deleted 90 days later, hourly; a paid one stays while it is paid, the exception of #7094 | `Go/internal/hosted/signup.go` (`MaxAccounts`), `accounts.go` (`accountRecordMost`, `remove`), `idleaccounts.go` | #6785, #7094 |
| hosted `v1/gone/` | key-value | Deleted accounts' tombstones | 1,000 of 128 bytes, 90 days, hourly | `Go/internal/hosted/idleaccounts.go` | #6785 |
| hosted `v1/waitlist/`, `v1/waiting/` | document | The waitlist | 10,000 of 4 KiB, else refused; 90 days, or sign-up or a block | `Go/internal/hosted/recordbounds.go` (`sweepWaitlist`) | #6786 |
| Operator backups | blob | Each account's store | The newest 7, or 1 to 90; 90 days; the newest copy of an account that exists stays; over 10 MB is made, with a warning | `Go/internal/hosted/backup.go` (`PruneBackups`) | #6787 |
| `control.log` (`~/Library/Logs/Agents/control.log` or `/data/control.log`) | log | Operational log lines | 4 MB and one older file, 7 days; the oldest go first | `Go/internal/rolllog/rolllog.go` | #6901 |
| Mac `<cache>/work-cache.sqlite` | cache | Work cache: forge items, bodies, comments, page answers | 200 MiB (Remote: 50 MiB), least recently drawn out first; 4 MiB a record; 90 days (#6788) | `Packages/AgentsKit/Sources/AgentsKitCore/Client/WorkCache.swift` (`Bounds`) | #6788 |
| Web IndexedDB `agents` › `work` | cache | Work cache: forge items, bodies, comments, page answers | 50 MiB, least recently drawn out first; 4 MiB a record; 90 days (#6976) | `Web/src/model/workCache.ts` (`webBounds`) | #6976 |
| Mac `<cache>/copy/` (local copy) | cache | Machines, folders, records, the ends of 20 chats | 200 MiB, 20 chats, 200 archived records a machine; 16 MiB a record; 90 days; a machine no longer listed is dropped (#6789) | `Packages/AgentsKit/Sources/AgentsKitCore/Client/LocalCopy.swift` | #6789 |
| Remote `Caches/copy/` (local copy) | cache | As the Mac's local copy | 50 MiB, 20 chats; 16 MiB a record; 90 days; a machine no longer listed is dropped (#6789) | `Packages/AgentsKit/Sources/AgentsKitCore/Client/LocalCopy.swift` | #6790 |
| Web IndexedDB `agents` › `copy` | cache | As the Mac's local copy, and Work's pictures | 50 MiB, 20 chats, 2000 pictures; 16 MiB a record; 90 days; a machine no longer listed is dropped (#6792) | `Web/src/model/localCopy.ts` | #6792 |
| Web `localStorage` `agents.drafts` | document | Drafts | 40, a new one over that refused; attachments under 256 KiB; 30 days since the last edit (#6793) | `Web/src/model/drafts.ts` | #6793 |
| Mac and Remote defaults `draft.*` | document | Drafts | 40, a new one over that refused; 1 MiB a draft, 512 KiB of it attachments; 30 days since the last edit (#6794) | `Packages/AgentsKit/Sources/AgentsKitCore/Model/DraftStore.swift` | #6794 |
| Remote app group `shared-inbox.json` | blob | What was shared to Agent Loops | 100 shares, 10 MB in all, one over either refused; 90 days, then New session says how many went | `Packages/AgentsKit/Sources/AgentsKitCore/Widget/SharedInbox.swift` | #6795 |
| Mac browser pane `WKWebsiteDataStore.default()` | blob | Cookies and site storage of the sites the pane opened | 10 MB (caches go first) and 100 sites, the site opened longest ago out first; 90 days since a pane last opened it; a site in an open pane stays; all of it on Forget (Alex, 2026-11-24) | `App/Sources/Sidebar/BrowserPaneStore.swift`, `Packages/AgentsKit/Sources/AgentsKitCore/Client/BrowserSites.swift` (`Bounds`) | #6796 |
| `machinePicker.pinned` (Mac, Remote, web) | key-value | Pinned machines | 100 of 64 bytes each, one over that refused; until removed, or its machine is no longer listed (no age, on purpose: a person's choice) | `Packages/AgentsKit/Sources/AgentsKitCore/Sidebar/MachinesGroup.swift` (`MachinePins`); `Web/src/model/machinePicker.ts` | #6797 |
| Remote defaults `remote.startFolders` | key-value | Start folders, each with its machine | 100 of 1,024 + 64 bytes each, one over that refused; until removed, its machine is no longer listed, or Forget (no age, on purpose: a person's choice) | `Packages/AgentsKit/Sources/AgentsKitCore/Sidebar/StartFolders.swift` | #6798 |
| Mac and Remote `App Support/Agents/control-client.json` | key-value | The pairing with a control plane | One, until Forget; stays outside `.agents` on purpose: one device's identity, not backed up (Alex, 2026-11-24) | `App/Sources/Control/ControlConfig.swift:40; Remote/Sources/Link/ControlPlaneLink.swift:20` | #6800 |
| Mac MDM profile `ControlPlaneAddress`, `ControlPlaneKey`, `MustJoin` | key-value | An org's pin to its control plane | Three settings, read only, set by the org; stays outside `.agents` on purpose: a person's file must not replace it | `Packages/AgentsKit/Sources/AgentsKitCore/Control/MachinePin.swift:15-17` | #6801 |
| Mac and Remote defaults `voiceMode.*` | key-value | Voice mode settings | A fixed set of short values; stays on the device on purpose, no age (Alex, 2026-11-24) | `Shared/UI/Voice/VoiceSettingsSection.swift` (`VoiceSettings`) | #6802 |
| `catalog.personas.marketplace` (Mac, Remote mirror) | cache | The personas marketplace, in `display.json` | One short value; a value from before the move is sent once | `Packages/AgentsKit/Sources/AgentsKitCore/Model/DisplayPreference.swift` (`moved`) | #6803 |
| Web `localStorage` `agents.startForm` | key-value | Folders a new session reaches | 100 of 1,024 bytes each, one over that refused; until removed or Forget; stays in the browser on purpose, no age (Alex, 2026-11-24) | `Web/src/model/startForm.ts` | #6805 |
| `reviewDiffLayout` (Mac, Remote mirror) | cache | The diff layout, in `display.json` | One short value, one key on the three clients; a value from before the move is sent once | `Packages/AgentsKit/Sources/AgentsKitCore/Model/DisplayPreference.swift` (`moved`); `Web/src/model/diffLayout.ts` | #6806 |
| `sessionSummaryMode` (Mac mirror) | cache | The last Summary / Chat choice of the session picker, in `display.json` | One short value (`chat`, or none for the summary); the Web and the Remote read it when they add the picker (#7324, #7325) | `Packages/AgentsKit/Sources/AgentsKitCore/Model/DisplayPreference.swift` | #7576 |
| `dragon` `~/.config/dragon/hosts.json`, `lock-keys/` | secret | Pairings with their keys, the default host, lock pins | 20 control planes of 4 KiB, one over that refused; a lock key and a pin for each; until `dragon auth logout`; stays outside `.agents` on purpose: one terminal's identity | `Go/cmd/dragon/hosts.go` (`room`, `write`); `lockkey.go` | #6807 |
| `agentsctl` `~/.agents-go/ctl.json` | secret | One pairing, with its key | 1 of 4 KiB; until `agentsctl unpair`; stays outside `.agents` on purpose: one client's identity | `Go/cmd/agentsctl/main.go` (`file`, `unpair`) | #6808 |

### Machine ownership audit (#7099)

| Data | Owner and path |
| --- | --- |
| Backup settings and image-host approvals | One daemon installation. The local data root holds both settings. |
| Folder paths, allowances, runtime accounts, connector and plugin approvals, host user, lock pin, signed organisation policy, and project tools | One machine. The daemon's data root already holds these records. |
| Keep-awake settings, personal connector definitions and removed connectors | The person. These stay with the rest of the person's settings and connector files in `~/.agents/`. |
| Saved daily summaries and retired check suggestions | Legacy files. Only the existing retention sweeps use them. The files have no machine ID. |
| Connection credentials, secret descriptions and provider secrets | The credential store on the machine. Keep each credential with its metadata. |
| Mac host role | One Mac. The local root holds the role. The app copies the entry for its current Bonjour name and keeps the shared file. |
| DigitalOcean SSH key pair | The machine that carries the provider. It makes a local key pair for new droplets. The old key stays available for existing droplets. |

Two more stores have a bug instead of a store issue: the bus log `v1/bus/` (log; 100,000
envelopes and 1 GiB a person, 90 days; #6671) and `v1/release-keys/` (secret; deleted with the machine and
swept hourly; #6672, closed).

### Stores found for #6684

These had no row above. Paths in the evidence are relative to `Go/internal/`.

| Store | Kind | Holds | Bound | Evidence |
|---|---|---|---|---|
| `<root>/ci-timings/<forge>/<path>/<day>.jsonl` | time series | CI runs, jobs and steps | 90 days, 20,000 runs a repository, steps of other branches 14 days; a run over 4 MiB is kept with less (#7190, #7352) | `citimings/store.go` (`writeDay`) |
| `<root>/revisions.json` | log | Revisions and removed records | 2,000 removals, 7 days, the oldest first (#7350) | `agentsd/store/revisions.go` (`noteRemoved`) |
| `<root>/root-id.json`; `root-path` in each root's own cache and log folders | key-value | The root's id, made time and path; the root's path | 1 of 16 KiB; 1 of 4 KiB a folder; no age: they name the root (#7350) | `agentsd/store/store.go` (`loadOrMakeRootID`), `agentsd/store/roots.go` (`MarkOwnFolders`) |
| `<root>/runtimes/claude-sign-in` | secret | Claude's token or key from a sign-in made here | 1 of 16 KiB, a longer one refused; until sign-out (#7350) | `agentsd/runtimesignin.go` (`keepClaudeSignIn`) |
| `<root>/self-update.json` | key-value | Self-update on or off, and the version rolled back from | 1 of 4 KiB, a larger one refused (#7350) | `agentsd/selfupdate.go` (`writeSelfUpdateSettings`) |
| `<root>/setup-reports.jsonl.sent` | key-value | How far the set-up steps were sent | 1 number of 20 bytes (#7350) | `agentsd/setupforward.go` |
| `<logs>/daemon.log`, the detached supervisor's standard output and error | log | What the runtime wrote outside the log's lines (a panic) | With `daemon.log`: the supervisor's rolled file takes its standard output and error (#7348) | `cmd/agentsd/main.go` (`detach`), `cmd/agentsd/supervise.go` (`openSuperviseLog`) |
| `~/.agents/settings/ready-made-copy.json` | document | The fetched ready-made workflows and skills | 1 of 8 MiB, a larger one refused; replaced by each fetch (#7349) | `agentsd/dotagents.go` (`saveReadyMade`) |
| `~/.agents/settings/removed-workflows.json`, `ready-made-workflows.json`, `ready-made-kept.json`, `ready-made-skills.json`, `ready-made-updated.json` | key-value | Removed ready-made ids, and the digests made and kept; when a copy was updated | 1,000 ids of 256 bytes a file, one more not kept; no age, but `ready-made-updated.json` 7 days (#7349) | `agentsd/readymade.go` (`keepsReadyMadeID`), `agentsd/readymadeskills.go` |
| `~/.agents/whatsapp/<number>.json` | document | WhatsApp messages of each number | 2,000 messages and 4 MiB of text a number, 30 days; a text cut at 64 KiB (#7191, #7352) | `whatsappmcp/store.go` |
| The control plane's release folder, `<version>/` | blob | Release files served to its Macs | this release and the one before; 1 GiB a file (#7352) | `controlplane/releasefiles.go` (`download`, `prune`) |
| `<cache>/archived-summaries.json` | cache | Index of archived agents | life | `agentsd/store/locations.go:119` |
| `<root>/alive.json`, `background.json` | key-value | Last run; background processes over a stop | 1 of each; `alive.json` 1 MiB, a larger one not written (#7350) | `agentsd/restarts.go` (`writeAlive`), `agentsd/backgroundended.go:159` |
| `<root>/catalog-pending.json` | document | An install in progress | 1, removed at recovery | `agentsd/skillcatalog/installer.go:230` |
| `<root>/secret-ops.json` | key-value | Last operation of each secret | life (its secret); 500 of 16 KiB, the oldest first (#7350) | `agentsd/secretops.go` (`saveSecretOpsLocked`) |
| `<root>/github-bot-copies.json` | key-value | Who has the bot's key | lock's machines; 16 forgotten Apps | `agentsd/githubbotcopy.go:42` |
| `<root>/control-clients.json` | key-value | Copy of the paired clients | replaced by each list | `agentsd/localpath.go:45` |
| `<root>/policy-yours-seen.json`, `lock.json`, `suspended.json` | key-value | Small state | fixed shape; `suspended.json` 4 KiB, a larger one applied and not kept (#7350) | `agentsd/policyyours.go:33`, `agentsd/lock.go:38`, `agentsd/usersuspend.go` (`keepSuspension`) |
| `<root>/setup-reports.jsonl` | log | Steps of the machine's set-up | one run; a new run truncates it | `hostsetup/report.go:23` |
| `v1/machine-setup/<host>.json` | document | A machine's set-up steps | 1 per machine, 512 KiB; 90 days after it ended, none while it runs; on machine removal, and hourly for a machine that is gone (7 days after its last change) (#6968) | `controlplane/machinesetup.go` (`sweepMachineSetups`) |
| `v1/machine-versions/<host>.json` | document | A machine's versions | 20 deploys, 64 KiB; a deploy 90 days, the version now none; on machine removal, and hourly for a machine that is gone (a day after it was last seen) (#6969) | `controlplane/machineversions.go` (`sweepMachineVersions`) |
| `v1/approvals/<person>/` | document | Signed approvals | 2,000 of 8 KiB a person, else refused; until the person is removed (no age before, on purpose: the same file is not approved again; #6970) | `controlplane/approvals.go` (`forgetApprovals`, `sweepApprovalsOfGone`) |
| `v1/failed-makes/<provider>.json` | log | Failed makes | 5 a provider, 64 KiB; 90 days, on write and hourly; deleted with the provider (#6971) | `controlplane/providers/defaults.go` (`SweepFailedMakes`) |
| `v1/maturity/<id>.json` | document | Feature maturity evidence | 84 of 4 KiB, updated in place, else refused; no age, on purpose: a rating is current state (#6905, #6972) | `controlplane/maturity/store.go` (`update`) |
| `<root>/store-sizes.json` | key-value | The last measurement of each declared store | 200 of 4 KiB, 90 days; replaced hourly (#6906) | `agentsd/storesizes.go` (`openStoreSizes`) |
| `v1/store-sizes.json` | key-value | The last measurement of each declared store | 1, 128 KiB; replaced every 6 hours (#6906) | `controlplane/storesizes.go` (`measureStores`) |

Mixed files follow these decisions: `workflows.json` splits into document/configuration, key-value
run state, and log history; `lineage.jsonl` stays an append log with a separate bounded graph
projection; a Keychain connection item keeps credentials in the secret store and non-secret
metadata in a document. Only time-series data rolls up. Audit, conversations, logs, and event
files expire without a summary. The `Forever` setting and a live conversation do not extend the
90-day maximum age.

Numeric product bounds still missing from responsible child issues include
control-plane entity, release-key, and invite quotas; browser quotas; and store-specific
record and collection limits where the rows above say
**not specified**. The epic lead must track these in the existing responsible child issues or
file a follow-up child issue when no owner exists. Do not replace this statement with estimates.
