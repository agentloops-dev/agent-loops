---
diataxis: explanation
devices: [mac, iphone, ipad, server]
description: Why Dragon Rider is agentic software delivery (idea to epic, epic to merged pull request, deployment and rollback), how it runs the coding agents you already use, and when something else is the better choice.
---

# Why Dragon Rider

**Dragon Rider is agentic software delivery. Agents take the work from idea to epic, from epic
to merged pull request, and through deployment and rollback. A person is not necessary for
each step. Keep your editor and your coding agent: Dragon Rider runs them, shows which one
needs you, and lets you answer them from your phone.**

## The three parts of delivery

"Software delivery" is the work from an idea to code that runs in production. Dragon Rider
puts agents on all of it, not only on the code, and it names the three parts so nobody
reads "delivery" as CI/CD only:

- **Idea to epic.** You say what you want in a sentence. An agent files it as an issue,
  with a size and a priority, or as an epic whose children are in order. The plan is in
  your tracker. See [Planning](planning.md).
- **Epic to merged pull request.** A lead agent starts one agent for each child that is
  ready. Each agent works on a branch of its own, takes turns with what it shares, waits
  for CI, fixes what fails and lands its pull request. You approve only the changes that
  need a person. See [Agents that work together, and on their own](#agents-that-work-together-and-on-their-own).
- **Deployment and rollback.** Dragon Rider reads your deploys from the systems that do
  them, and shows what is live, its health and each rollback. Agents that deploy, watch
  and roll back by themselves are the part that comes next. See
  [The deploy model](deploys.md).

## It is not an editor

An editor with an agent in it is built for one task at a time: you ask, you watch, you
accept. Dragon Rider is built for five agents on five tasks while you are in a meeting. It has no
editor of its own. Open the same folder in yours whenever you like.

## It runs the agents you already have

Dragon Rider starts the coding tools you already use (Claude, Codex, Antigravity, Grok,
Copilot and Cursor), each signed in with your own account and plan. The ones it can
install, it installs in a folder of its own. It brings no model and no bill of its own. You can choose a different runtime, model and permission mode for each agent.

They do not all do the same things; [Runtimes](../reference/runtimes.md) lists each.

## It shows which agent needs you

Every agent sits in one group: **Needs you**, **Waiting**, **Working**, **Done** or
**Paused**. **Needs you** holds questions, unresolved blocks, endings
nobody accounted for and unexpected stops; a finished turn you haven't read keeps an
unread mark wherever it is; **Waiting** carries on by itself. When an agent
ends its turn, it says in one sentence how it went. You can read the list and know what to open without reading any
conversation. See [Statuses and groups](../reference/statuses.md).

## You see the work, not just the chat

When an agent writes a document for you, such as a plan, a spec or a review, it opens
beside the conversation and fills in as the agent writes. Each change is marked, and the
page moves to it. You can type on the page yourself while it is being written, on the Mac,
the iPhone or the iPad. Diagrams arrive as pictures in the page, not as text to imagine.
See [Follow a live document](../how-to/follow-a-live-document.md).

When it changes code, the **Changes** pane lists every file it touched, with each edit
coloured down to the word. See [Read an agent's changes](../how-to/read-an-agents-changes.md).

## Agents that work together, and on their own

This is the second part of delivery, from epic to merged pull request. Agents take turns with what they share, wait for things to happen, and start when
something happens, without you.

Here is one afternoon. An agent finishes a change, and a
[workflow](../reference/workflows.md), a Markdown file kept in the repository, starts
another agent to test it. The tester needs the iOS simulator to reproduce a failure, but
another agent is using it. So it asks for a [lease](leases.md), gets in line
and ends its turn. It spends nothing while it waits, and it is started again when the
simulator is free.

It reproduces the failure, fixes it and commits. Then it
[waits for `main` to move](../how-to/wait-for-something.md) so it can rebase. Its turn
ends again, and nothing polls. When `main` moves, it is woken and told so. It rebases and
finishes, and a release agent that was waiting for it wakes up and starts on the release
notes.

You were not asked for anything. The list shows each step as it happens.

Each part can be used on its own:

- **Leases.** Agents take turns with anything only one of them should use at a time: a
  simulator, a browser, the screen, or anything an agent names. The Mac's Resources page
  shows who holds what, and you can end a lease.
  See [Leases on shared resources](leases.md).
- **Events and waiting.** An agent can wait for another agent finishing, a branch
  moving, the Mac waking, or you coming back. The Mac keeps a log of events, and the phone and iPad can read it.
  See [Events](../reference/events.md).
- **Workflows.** A workflow starts an agent on a schedule, such as every weekday at nine,
  or on an event, such as an agent finishing or a branch moving. It is a file beside your
  code, reviewed like code.
  See [Set up a workflow](../how-to/set-up-a-workflow.md).
- **Agents that manage agents.** An agent can start others (three running and five kept at once, unless you change it per folder), brief them, wait
  for them and stop them. Each can work in a [worktree](../how-to/start-in-a-worktree.md)
  of its own, so they never edit the same files.
  See [Tools the app gives agents](../reference/agent-tools.md).

Claude and Cursor may ask your permission before an agent uses some of these tools.

## They keep working without you

Your agents belong to a helper that runs in the background, not to the window. Close the
window or quit the app, and they carry on. They can still ask you questions, and the
questions wait. While a turn is in progress, the Mac does not go to sleep on its own. If
the Mac restarts, the agents that were working pick up where they stopped once you log in
again. See [The window and the host](window-and-daemon.md).

On your iPhone or iPad you see the same list. You can read a conversation as it happens,
answer questions, send a prompt or a picture, start and stop agents, and open their files
and a terminal. When an agent needs you and you are away from the Mac, the device you used
last gets a notification. See [How the phone and iPad reach your agents](phone-and-ipad.md).

## Your machines, one figure

The work happens on your Mac, or on a Linux server of your own. There is no service of
ours in between. See [Add a machine](../how-to/add-a-machine.md).

What every agent spends, on every runtime and server, adds up to one figure for today.
You can set a limit per agent and per day. See [Settings](../reference/settings.md).

## Compared with what you use now

**An agent in your editor** (Cursor, VS Code with Copilot, Windsurf, Zed).
You keep your editor. Dragon Rider adds many agents at once, live documents, watched pull
requests and everything above. You give up
editing and chatting in one window.

**An agent in a terminal** (Claude Code, Grok, Cursor's agent).
You keep the same tool, because Dragon Rider runs it, and adds a window over all your sessions.
In the conversations Dragon Rider starts, the tool's own scheduling, notifications and reports go
through the app instead; from Terminal it is unchanged. Its sub-agents are left alone — the
agent runs them itself, and Claude's and Codex's are drawn over the prompt so you can watch
them. See [Why agents' own tools are taken away](scoped-tools.md).

**An agent in someone's cloud** (Copilot's coding agent, Codex in the cloud, Claude Code
on the web).
The work stays on your machines, with your own tools, files and simulators. You give up
having someone else's machine work while yours is off.

**Another app that runs several agents.**
Compare on the runtimes you already use, leases, events, workflows, the phone and servers.

## When something else is better

- **You want one assistant beside the file you are editing.** Your editor's agent is
  closer to hand.
- **You are not on a Mac.** Dragon Rider needs a Mac. Servers and phones hang off one.
- **You want to download and go.** Today Dragon Rider is an alpha, on TestFlight by invitation.
- **You want to reach your agents with the Mac asleep.** Dragon Rider on your Mac stop being
  reachable while it sleeps, and so does everything else if the control plane runs on it.
  To work with the Mac asleep, put the work on a server and run the control plane as
  copies elsewhere (see [The control plane](control-plane.md)).
- **Your machine should be off while the work happens.** A cloud agent does that; Dragon Rider
  does not.

[Start here: your first agent](../tutorials/first-agent.md){ .md-button .md-button--primary }
