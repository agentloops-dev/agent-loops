# Routing for current connectors

**Status** — Routing review approved by Alex. User connector hosting updated to use the project leader machine.

This review covers all 16 entries in the [Dragon Rider connector catalog](../../Go/internal/agentsd/mcpcatalog/agents.json).
The proposed routes use the levels in the [connector spec](spec.md). They do not set a rollout order.

## Where events go today

An event-capable connector provides events to `agentsd` through `events/poll`. The workflow
or wait supplies the subscription and its filters. `agentsd` raises the event in the scope
of the subscribing folder. If the event supplies a channel sender, `agentsd` checks the
sender's link to a person before it raises the event. A polling lease can put a subscription
on another of that person's machines. See [event polling and dispatch](../../Go/internal/agentsd/mcpevents.go).

## How the proposed routes select a destination

- **Platform.** A verified installation, app, or endpoint identifies the Agent Loops
  organisation. Within that organisation, a registered repository, tracker team or project
  identifies the eligible Agent Loops projects. A linked chat sender identifies a person.
  If more than one authorised project subscribes to the same source, each gets the
  event. If no route matches, discard the event. A workflow or wait applies its own
  filters and permissions after routing. On Hosted, each organisation owns its Apps.
  The shared receiver uses each connection's inbound verification credential.
- **Project.** An approved connector polls with the credentials on the machine that runs
  the subscription. Its project sets the source and supplies the destination scope. The
  project can set up its own connector even when another project uses the same source.
- **User.** The project leader machine runs a connector for its owner after approval.
  Agents in the project can call the tools with the owner's permissions. Events go to
  the owner's matching subscriptions in that project.
- **Folder.** An existing local entry keeps its folder scope and its machine approval.
  It can override a project entry of the same name. Custom MCP servers use the folder,
  project or user route of the entry that supplies them. A server with no events provides
  tools only, where the entry and tool permissions allow them.

## Connector routes

| Connector | Event source today | Proposed destination and lookup |
| --- | --- | --- |
| GitHub | API polling for a repository. The folder's push remote is the default. | **Platform.** GitHub instance + verified installation ID → Agent Loops organisation. Repository ID → registered projects in that organisation. Use the same lookup for GitHub Enterprise Server, with its own instance address. The person's bot App and GitHub sign-in do not supply this route. |
| GitLab | API polling for a GitLab project by path or ID. The folder's push remote is the default. | **Platform candidate.** GitLab instance + configured webhook source → organisation. GitLab project ID → registered Agent Loops projects. Use the target repository for a merge request from a fork. Use the existing poll for event types the hook does not supply. |
| Forgejo | API polling for a repository on Forgejo or Gitea. The folder's push remote is the default. | **Project.** Match the configured instance and repository to subscriptions in the project. Codeberg and self-hosted instances can have repositories with the same name. |
| Bitbucket | Bitbucket Cloud API polling for `workspace/repository`. The folder's push remote is the default. | **Project.** Match the configured workspace and repository to subscriptions in the project. |
| Azure DevOps Repos and Pipelines | API polling for `organisation/project/repository` or `collection/project/repository`. Includes pipeline runs and deployments. | **Project.** Match the configured instance, organisation or collection, and Azure DevOps project. Match pull requests to their repository. Deliver pipeline events without a repository only to projects with an explicit pipeline subscription. |
| Azure Boards | API polling for work items in a configured Azure DevOps project, with an optional area filter. | **Project.** Match the instance, organisation or collection, and Azure DevOps project. Apply the configured area filter. A Repos route does not grant a Boards route. |
| Linear | API polling for a workspace, with an optional team filter. | **Platform candidate.** Verified workspace registration → organisation. Linear team ID → registered Agent Loops projects. Use Project polling until there is a platform route. A personal workspace can use User polling. |
| Jira | API polling for a Jira site, with an optional project-key filter. | **Platform candidate.** Verified site registration → organisation. Jira project ID → registered Agent Loops projects. Use Project polling until there is a platform route. A personal site can use User polling. |
| Email | One IMAP mailbox, with IDLE and polling. Subscriptions can filter folder, sender, recipient and subject. | **User** for a personal mailbox. On the project leader machine, match the configured mailbox and subscription. **Project** for a shared mailbox set up for that project. The configured mailbox determines the scope. The message's `To` header is a filter within that scope. |
| Slack | A host connects to one Slack app by Socket Mode. Subscriptions filter channel, user or thread. | **Platform.** Match the verified app installation and workspace to the organisation. Use the workspace and Slack user ID to look up a linked person. A channel can narrow a subscription. It does not grant access to a project. |
| Google Chat | A host pulls from the Chat app's Pub/Sub subscription. The connector filters by space and can include message text. | **Project or User polling.** Match the configured Chat app and subscription, then the space and linked Chat user. A future platform route would first bind the app and its subscription to the organisation. |
| WhatsApp | Meta sends a webhook to the host connector for one WhatsApp Business number. | **Platform.** Match the registered app and receiving phone-number ID to the organisation. Within that connection, match the sender's WhatsApp identity to a linked person. Use the receiving number in the route so two numbers can handle the same sender independently. |
| Sentry events | API polling for new and regressed issues in a Sentry organisation, with project, environment and level filters. | **Project.** Match the configured Sentry instance, organisation and project. Apply environment and level filters. Use a User connector on the project leader machine for personal monitoring. |
| Sentry tools | The official remote MCP server supplies tools through OAuth. | **Tools only.** Use the User or Project entry and its authorisation. Event routing uses the separate Sentry events entry. |
| Better Stack events | API polling for incidents in a Better Stack team, with an optional monitor filter. | **Project.** Match the configured service and team, then the monitor ID. Use a User connector on the project leader machine for personal monitoring. |
| Better Stack tools | The official remote MCP server supplies tools through OAuth. | **Tools only.** Use the User or Project entry and its authorisation. Event routing uses the separate Better Stack events entry. |

## Conditions for platform delivery

- Verify an installation before binding it to an organisation. GitHub's setup redirect
  carries an installation ID, but that ID alone does not prove the installer has access.
  Use verified installation and repository IDs on webhook delivery. Stop routing when
  GitHub removes the installation or its access to that repository.
  [GitHub setup URL](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/about-the-setup-url)
  · [GitHub webhook payloads](https://docs.github.com/en/webhooks/webhook-events-and-payloads)
- For chat, use the linked sender and the person who owns the waiting workflow or session.
  Send a `question.answered` event only to the question's original wait, with the same
  app and conversation and an authorised respondent. Drop unknown senders. A sender link
  does not give permission to start a workflow in another project.
- Route a small envelope. Before moving a chat connector to the platform, check that the
  receiving machine can retrieve what its workflows need. Today Google Chat and WhatsApp
  can filter on message text. WhatsApp's history is in the host connector's local store.
  The WhatsApp move needs a way to preserve those reads and filters before the host
  listener can stop. See the [integration reference](../../docs/reference/integrations.md#mcp-and-github).
- When polling and platform delivery overlap, match the same provider event across both
  sources before starting work. Check this for each connector before replacing its poll.
