---
diataxis: explanation
description: Why a control plane has one person, how a machine becomes theirs, and why machines are not shared.
---

# People and machines

A control plane has one person (#10657). That person has their clients, and every machine
(a machine or a workspace) belongs to them. People, roles and invites are removed: a person
who wants to work with someone else gives them a control plane of their own, and git is
between them.

## The one person

The person on a control plane is the **local owner**. How they are made depends on the shape
([Direction](direction.md#three-ways-to-run-it)):

- **Hosted, at agentloops.dev:** the person who signs up with Apple, Google or GitHub is
  their account's first and only person. The sign-up page is not a client. From
  the Mac app, they sign in with the same provider, and the phone pairs from the Mac, with no code (#3386).
  See [Run the hosted service](../how-to/run-the-hosted-service.md).
- **A control plane on a Mac or on your own hosting:** the local owner signs in with the
  control plane's own key: the codes Dragon Rider and `agents-control` make are theirs.
  Nothing asks them to sign in anywhere, and no account outside is needed.

## Machines are not shared

A machine runs agents with its user's sign-ins, keys and files: a second person on it could
act as the first. So a machine is never shared, also not to see. A control plane from an
older build can still keep a client or a machine of a second person. The control plane
refuses each of them: it closes the client, and it closes the machine's connection
(#10657). An invite code from an older build pairs nobody.

This holds on the machine too:

- **The direct path.** The Mac window reaches this Mac's machine over a local socket
  (#1118). The machine lets in only a window of its own user, even if a control plane
  were to list another.
- **An agent's tools.** `list_sessions`, `read_session`, `message_session` and the leases
  act on the machine they run on. They never reach through the control plane to another
  machine, so an agent acts as its machine's user, and reaches only that user's sessions.
  `start_session` with a `machine` (#2887) is the one exception. It goes through the
  control plane, only to another machine of the same user, and only after that user says
  yes. The agent that started such a session then reaches it, and only it (#2927):
  its `list_sessions`, `read_session`, `message_session`, `wait_for_event` on `agent.ended`,
  `stop_session` and `archive_session` go through the control plane to that machine,
  which answers only the agent its own record says started the session. Each machine
  keeps that record in `elsewhere.json` in its data folder.

## How a machine becomes the person's

- **A code** made on one of the person's clients.
- **Approval:** a machine with no code asks to join, and shows a short code. The person
  approves it on one of their clients within 10 minutes.
- **A machine provider's start:** the person started it.

## What comes later

Sign-in with Google, Apple or GitHub is here (#995); see
[Sign in with Google, Apple or GitHub](../how-to/sign-in-with-google-apple-or-github.md).
Chat identities link to the person with [channel links](../reference/channels.md).
Groups, bots and team workflows (#10655), organisation sign-in (#10656) and people, roles
and invites (#10657) are removed.
