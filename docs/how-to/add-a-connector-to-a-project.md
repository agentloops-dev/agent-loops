---
diataxis: how-to
description: Add an Email or Google Chat polling connector to a project and approve it on a machine.
devices: [mac, web]
---

# Add a connector to a project

Use **Project polling connectors** on the project's **Connectors** page. An Email or
Google Chat connector polls for the active waits and enabled workflows of this project.

1. Add the credentials as secrets on each machine that can poll for the project.
2. Open **Project polling connectors**. Choose **Add Email…** or **Add Google Chat…**.
3. Give the connector a name. For Email, enter the IMAP address with TLS or STARTTLS.
   Give the secret names for the mailbox user and password. For Google Chat, enter the
   space resource name, the credentials secret name, and a dedicated Pub/Sub subscription.
   Give the Chat app access to the space.
4. Save the connector. In **Needs You**, approve the connector on each machine that can
   poll. Approve it again on those machines if you change the connection.
5. Copy the **Event topic** to the event trigger for a project workflow or to a wait.
   Use `email.received` or `message.received`, respectively.

**Event sources** shows the route status and the polling machine when it holds a lease. It also names the project leader (its machine and folder, or "No leader machine now"). Under each platform source it says whether the leader answers its reads: ready, no leader, leader offline, no credential on the leader, or no history (WhatsApp, when the leader did not verify the inbox). "No credential" is the leader's own refusal; it clears when a later read is not refused for that reason.
If a connector is unavailable, check its approval and credentials on that machine.

For project Email tools, the project owner adds a **Project action grant** for a
session or workflow and one mailbox folder. Reading, marking and moving require
separate grants. A move needs a move grant for both the source and destination folders.

When you move a personal event trigger to a project, first check that the project route
supplies the events and filters the trigger uses. Google Chat project polling supplies
message references. Keep the local connector for `question.answered` and triggers that
filter on message text.

See [connector levels](../explanation/connector-levels.md) and
[start a workflow from an MCP event](start-a-workflow-from-an-mcp-event.md).
