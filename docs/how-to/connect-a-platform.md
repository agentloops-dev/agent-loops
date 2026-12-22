---
diataxis: how-to
description: Connect an organisation GitHub, Slack or WhatsApp app to a project.
devices: [mac, web]
---

# Connect a platform app to a project

As an organisation administrator, open **Platform connectors** on the project's
**Connectors** page in the browser. On Mac, use **Manage Platform Connectors in Browser**.

## GitHub

1. In **Project GitHub App**, enter the organisation and select **Create GitHub App…**.
2. Select **Install on GitHub**. Give the app access to the project's repository.
3. Return to Dragon Rider and select **Verify Repository**.

The verified event topic identifies that repository. The machine that completes
setup uses the app's installation credentials for the supported project Work actions.

The project owner can add a **Project action grant** for a specific caller and
operation. Select the repository and installation. For an item read or comment,
enter the item number to limit the grant to that item. **Revoke** removes the grant.

## Slack

1. In **Project Slack app**, select **Prepare Slack Webhook**.
2. Give the Slack channel or inbox ID and the machine's secret names for the app's
   bot token and signing secret. Select **Verify Slack Channel**.
3. Copy the callback address to the app's Events API settings.

## WhatsApp

1. In **Project WhatsApp inbox**, select **Prepare WhatsApp Webhook**.
2. Give the business account and phone-number IDs. Give the machine's secret names
   for the access token, app secret, and verification token. Select **Verify WhatsApp Inbox**.
3. Give Meta the callback address and subscribe to messages.

For Slack and WhatsApp, link the people who can act through the app. Keep the existing
local connector for workflows that use `question.answered`. See
[Channels](../reference/channels.md) and [Use WhatsApp](use-whatsapp.md).
