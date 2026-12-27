---
diataxis: reference
devices: [mac, iphone, ipad]
description: Channel identities linked to people, so a chat or email message acts only as the person who approved it.
---

# Channels

A channel is a chat app or a mailbox that an MCP server brings in (#1223), such as Slack,
Google Chat (`googlechat`, #1016), WhatsApp (`whatsapp`, #1352) or email. A message on it can start a workflow. A channel identity (a Slack user, an email
address) can be faked or given to someone else, so it acts as a person only once that person
has linked it (#1762, spec 736 FR-037).

## A message from an identity that is not linked starts nothing

- **The server names the sender.** A server's event that is a message carries `sender`:
  the channel (`slack`, `email`), the identity on it, and a name or email address when the
  channel knows them. An event with no `sender` is not a message, and runs as before.
- **The machine asks first.** Before the event is raised, the machine asks the control plane
  whom the identity is linked to (`links/check`). Linked: the event is raised, and names the
  person (`sender_user`, `sender_name`). Not linked, refused, or no control plane to ask:
  nothing starts, and the message is not tried again.
- **The person is asked.** The first message from an identity that is not linked asks the
  control plane's one person (#10657). The request names them when their sign-in email is
  the sender's email (for email, the address itself). Only they approve a link.
- **One card at a time.** An identity has at most one request a day. A denied identity asks
  again only after a day. At most 50 requests wait at once.

## Email needs DKIM

A message from an email address acts only when the receiving mail server found a DKIM pass
signed by the address's domain, or a parent of it (`mail.example.com` signed by
`example.com`). A DMARC pass from SPF alone is not enough. Anything else is refused, and asks
for no link. The email server (`agents/email`) reads the result from the topmost
`Authentication-Results` header, which is the receiving server's.

## Approving a link

The request shows as a card at the top of the sidebar, on the Mac and the iPhone and iPad:
**Link Slack user @sam to you?**, with **Approve** and **Deny**. **Settings ▸ Control plane ▸ Channels** shows the cards waiting too, and each link.

## Links

A link is a channel, an identity on it, the person, and who approved it when. The person sees
and removes their links. **Remove…** in Settings ▸ Control plane ▸ Channels unlinks one, asked first.

## On the wire

`links/list`, `links/requests`, `links/approve`, `links/deny` and `links/remove`, with
`control/linkRequested`, `control/linkDecided` and `control/linksChanged`; `links/check` from
a machine on its channel 0 (`Packages/Wire/control.openrpc.json`). Links are
kept in the control plane's store at `v1/links/<channel>/<sha256(identity)>.json`, and
requests at `v1/linkRequests/<request>.json`.

## Slack

The slack server (`slack-mcp`, #1351) names a Slack user as `team/user`, such as
`T0123/U0456`: a user's id is unique only in its workspace. It also gives the name and email
that Slack has for the user, so the first message asks the person with that sign-in email. A
message and a question's answer both carry the sender. See
[Reach agents from Slack](../how-to/reach-agents-from-slack.md).

## WhatsApp

The whatsapp server (`whatsapp-mcp`, #1352) names a person by their number in international
form, digits only, such as `15551234567`: WhatsApp checked it when they signed up, and it
does not change. It gives the profile's name too, but no email address, so the first message
from a number asks the control plane's person. See
[Use WhatsApp](../how-to/use-whatsapp.md).

Channel servers still run on the machines whose workflows hear them. Running them on the
control plane itself (FR-036) is for the Channels milestone.
