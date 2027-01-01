---
diataxis: reference
devices: [mac, iphone, ipad]
description: The four agent settings, where they are kept, and their methods.
---

# Agent settings

Four settings tell agents what they may do (#10659): `commitTrailers`, `connectorTools`,
`noticeLimits` and `helpers`. They are plain settings. Nothing signs or syncs them. Before
#10659 they were rules of the policy layers; the keys and defaults did not change.

The types are in `Packages/Wire/daemon/org.schema.json` (`AgentSettings`,
`AgentSettingsState`, `HelperSettings`, `NoticeLimitSettings`) and
`connections.schema.json` (`ConnectorToolRule`).

## Where they are kept

| Copy | File | Who changes it |
|---|---|---|
| Yours | `<settings>/agent-settings.json`, 0600, at most 64 KiB | The person's own clients, with `agentSettings/setYours`. |
| A folder's | `.agents/folder.json`, under the same keys | The person's own clients, with `agentSettings/setFolder`. The file is guarded: a change that waits for approval refuses the next one. |

The folder's value comes first, then yours, then the default. Nothing looks for the tighter
value. `noticeLimits` is yours only: a folder cannot set it. On the first start after
#10659, a machine reads the four rules once from its old `policy-yours.json`.

## The settings

| Key | Values | Default | What it does |
|---|---|---|---|
| `commitTrailers` | `{<trailer>: on \| off}` | Every trailer **On**, `Cost` **Off** | Which trailers an agent's commits and squash messages carry: `Managed-by`, `Runtime`, `Model`, `Cost`, `Tokens`, `Duration`, `Session`, `Fixes` (also `Refs`), `Epic`, `Requested-by`, `Approved-by`. `Co-authored-by` is not a key: it is the runtime's own line (#7174). A key a machine does not know is kept and has no effect. See [Commit trailers](#commit-trailers). |
| `connectorTools` | `{<connector>: {writes?, tools?: {<tool>: allow \| ask \| off}}}` | **Ask** for a tool that writes, **Allow** for a tool that only reads | **Allow**, **Ask** or **Off** for each tool of a connector. `writes` is one level for each tool that writes and that `tools` does not name. A tool writes unless its annotations say `readOnlyHint: true`, or when they say `destructiveHint: true`. See [Connector tools](#connector-tools). |
| `noticeLimits` | `{burst?: 1–20, waitMinutes?: 1–1440}` | 3 and 10 | How many notices an agent may send in a burst, and the minutes it waits after one. Yours only. |

A value out of range, or a level or trailer value the machine does not know, is refused. An older file can still have `helpers.mostNotArchived`, the old session total: it is read and ignored. Nothing limits how many sessions are not archived (#10769); a start waits only while a workflow or machine capacity holds starts.
Nothing is kept.

## Methods

| Method | What it does |
|---|---|
| `agentSettings/get {folder?}` | Yours, the folder's when `folder` is given, and the folder's change that waits for approval (`pending`), if any. |
| `agentSettings/setYours {settings}` | Saves your settings. |
| `agentSettings/setFolder {project?, folder, settings}` | Saves the folder's `commitTrailers`, `connectorTools` and `helpers` in its `.agents/folder.json`. |
| `agentSettings/changed {folder?}` | To every client: a copy changed. |

The capability is `agent-settings/1`. A change from an agent, an MCP tool or a workflow is
refused: only the person's own clients change these settings. `folders/summary` gives
`effectiveHelperTotal` and `helperTotalFrom` (`folder`, `you`, `project` or `default`).

## Connector tools

The `connectorTools` setting (#4099) is set on a connector's **Tools** list (Settings ▸ Agent
Configuration ▸ Connectors, or the folder's). `mcp/tools` gives a connector's tools as its
last health check's `tools/list` gave them, each with the level in force and the
destination's own level. `mcp/setToolLevel` sets one tool's level, or with no tool the
`writes` switch, in your settings (a connector of yours) or in the folder's
`.agents/folder.json` (one of the folder's). Only the person's own clients can call it:
never an agent.

How a level is kept:

| Runtime | Off | Allow and Ask |
|---|---|---|
| Claude | `disallowedTools` on `session/new`: `mcp__<connector>__<tool>` | A permission request for an Allow tool is allowed with no card; an Ask tool shows the card. |
| Copilot | `--deny-tool <connector>(<tool>)` | The same |
| OpenCode | `tools: {<connector>_<tool>: false}` in `OPENCODE_CONFIG_CONTENT` | The same |
| The others | A permission request for an Off tool is refused, and the chat says that the tool is Off and where to change it. | The same |

A runtime that uses a tool without asking (a mode such as Bypass Permissions) and has no deny
list of its own is not stopped by an Off level. A runtime starts again at its next turn when
its Off tools change.

### Project GitHub action grants

The project owner adds and revokes these grants in the project's **Connectors** settings.
Each grant names the caller, operation, GitHub installation, and repository. It can also
name one issue or pull request. A grant for a different caller or operation gives no access.

Project GitHub Work and the project MCP comment tool check the same grants. The executing
machine also checks its own `connectorTools` setting. For an MCP comment that requires approval,
the approval shows the installation, repository, pull request and comment text. It applies
to that call. The machine checks the grant again before it posts the comment.

### Project Email action grants

The owner selects an Email connection and one mailbox folder. A read grant lets a
session or workflow list and read messages in that folder. Marking and moving
messages each require their own grant. To move a message, the caller needs a move
grant for the source folder and another for the destination. If either grant is
**Ask**, the machine shows both folders and checks the grants again after approval.

## Commit trailers

`git/trailers {session, pr?}` (capability `host.commit-trailers/1`, #6371) gives the trailer
lines of a commit by the session's agent, or of its pull request's squash message, by the
`commitTrailers` setting in force for the session's folder. The worktree's `commit-msg` hook and
the agents' tool `commit_trailers` ask it; an agent types no trailer by hand. A trailer with
no value is left out. The lines come in this order:

| Trailer | Value |
|---|---|
| `Managed-by` | `Agent Loops <noreply@agentloops.dev>`: the app ran the work. It does not say that the app wrote the code. |
| `Runtime` | The runtime's name: `claude-code`, `codex`, `opencode`, … |
| `Model` | The model's id, without Claude's `claude-` prefix: `opus-5-5`. Another runtime's model keeps its id as it is (`gpt-6-luna`). Left out when the model is not known. |
| `Session` | The session's id. Not its web address, which would put the Mac's hardware id and the person's home folder in public history. |
| `Fixes` | One line for each issue the PR closes: the forge's read of the PR (GitHub's `closingIssuesReferences`, from its body or branch), else the issues its body names. An epic (label `epic`, also a standing epic) is never `Fixes` (#8838). Each other issue the session is labelled with (`#n`), or the PR names, is a `Refs` line. With no `pr`, every one is `Refs`: a commit on a branch closes nothing. |
| `Epic` | The first issue's parent: lineage's part-of link, else one read of the issue from the forge cache. |
| `Requested-by` | The login of the person's forge connection. |
| `Approved-by` | Each login whose newest review of the PR approves it: one read of the PR from the forge cache. Only with `pr`. |
| `Cost`, `Tokens`, `Duration` | The totals of the sessions labelled with the PR (`P#<n>`) or its issues, from the cost on the link (`lineage-cost.json`): the PR, the issues it fixes, and the session's own `#n`. With no `pr`, the session's issues; with none, the session itself. As `$3.00`, `in=412.0k out=38.0k` and `47m`. |

At most two forge calls a PR, each read from the forge cache when it has the answer. A
trailer the setting turns off is not worked out, so it costs no forge call.

**`Co-authored-by` is the runtime's (#7174).** The block has none, and the app does not change
the runtime's own attribution: the runtime's settings (the person's and the project's) decide
whether it writes one, as Claude Code's `attribution.commit`. The worktree's `commit-msg` hook
never adds, changes or removes a `Co-authored-by`, also when an old setting still has
`"Co-authored-by": "off"`. The runtime's line and the block end in one last paragraph, so git
reads both. A runtime that writes none gets none.

### Commit trailers on main

The app's tool `commit_trailers {pr?}` (#6362) is `git/trailers` for the session that calls
it: a script on the socket is a stranger and cannot call `git/trailers`, so an agent asks with
its own token. It gives the lines, one a line, to write as they come as the message's last
paragraph. A person or a script then reads them with no API call:
`git log --format='%(trailers:key=Cost,valueonly)'`.

GitHub's squash runs no hook, so in this repo a lane writes the squash message itself:
`scripts/automerge.sh <pr> <file>`, with the lines `commit_trailers` gave for the PR in
`<file>`, turns on squash auto-merge with each commit's message (its own trailers taken out,
merges of the base left out) and one block at the end. To that block it adds each commit's
`Co-authored-by` as its runtime wrote it, and each commit author but the PR's own, as GitHub's
own squash message names them, each line once. It fails on a key that is not a `commitTrailers.<key>` of the wire schema, or `Refs`, so
the keys do not drift. `scripts/rearm-automerge.sh` keeps the message when it turns auto-merge
off and on again; a lane that did more work runs `commit_trailers` and `scripts/automerge.sh`
again, so the totals count it. A PR that a person makes with no agent gets no block.

This repo's `.agents/folder.json` sets `"commitTrailers": {"Cost": "on"}` (Alex, 2026-11-19):
`Cost` shows on its commits. The folder's value comes before a person's.

### The worktree's commit-msg hook

Each worktree that the app makes (new, on a branch, made again, or an older one that an agent
starts in) gets a hooks folder of its own, `.git/worktrees/<name>/agents-hooks/`. The daemon
turns on `extensions.worktreeConfig` and sets `core.hooksPath` with `--worktree`, so the main
checkout and the folder's other worktrees do not change. A repository that keeps `core.bare`
or `core.worktree` in its shared config gets no hook, as git asks. It is a git hook, not a
runtime hook: it never holds an agent's tool use.

- **The folder's own hooks still run.** The folder links `commit-msg`, and each hook's name
  that the folder's own hooks folder has as a program: the last `core.hooksPath` of a scope
  other than the worktree's (as Husky sets it), else the repository's `hooks` folder (where
  lefthook and pre-commit write theirs). Each of those runs the folder's hook of the same name.
  The daemon reads that folder when it puts the hook in, when a session starts in the
  worktree and when it starts (for each worktree that an agent not archived works in), so a
  hook the folder adds later runs from the next session. A name the folder does not have gets
  no link (#6529): git runs `reference-transaction` three times for each ref that a fetch or a
  rebase changes, and with a link each run started four processes, so a fetch of 300 branches
  took 28 s, not 0.15 s.
- **`commit-msg`** runs the folder's own `commit-msg` first; when that refuses the commit, it
  stays refused. Then, in a session, `agents-trailers MSGFILE` (`agentsd trailers`, beside
  `agents-secret` on the session's PATH, with the same grant) asks agentsd for the session's
  `git/trailers` and writes the block as the message's last paragraph: it takes out a trailer
  of a key the setting turns off (`Fixes` also takes out `Refs`), puts the block's `Managed-by`,
  `Runtime`, `Model`, `Session`, `Epic`, `Cost`, `Tokens` and `Duration` in place of one
  already there, and adds each other line that is not there yet. Other trailers, such as a
  person's `Signed-off-by` and the runtime's `Co-authored-by`, stay. An editor's comments and `commit -v`'s scissors stay after it.
- **A person's own commit** (no session's grant in the environment) gets no block.
- **When agentsd does not answer**, the message stays as it is and the hook prints one line.
  It never refuses a commit of its own.
- **`git commit --no-verify`** skips it. The squash message (#6362) still applies the setting.
