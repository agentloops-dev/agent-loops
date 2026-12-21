---
diataxis: reference
devices: [mac, iphone, ipad]
description: The secrets and settings that follow you across your machines.
---

# Secrets and what follows you

The control plane keeps your secrets and the settings that follow you, and sends them to
each machine of yours when it joins and when they change
(#1760, #2410). Nobody else's machine gets them. On the Mac, open **Settings ▸ You ▸ Secrets**; on the Remote and the web page, **Status ▸ Secrets**.

## Secrets

A secret is a name and a value, such as `GITHUB_TOKEN`. The name uses capital letters,
digits and `_`. Write `${GITHUB_TOKEN}` in an MCP server's `env` or `headers`, and each
machine fills it in from its sealed store, `~/.agents-secrets/sealed.json`, which only agentsd opens.
A command of yours reads one with `agents-secret NAME`.

- **Add a Secret…** keeps a new secret. **Replace…** gives it a new value. **Remove…** takes
  it out of the sealed store on every machine of yours.
- No client can read a value back, you included.
- Each row says how many machines have the secret.
- When a machine of yours is removed, the secrets it had say so. Change each one where it
  was issued, then replace it here.

The client you use (the web page, the Mac window or the Remote) seals each secret with
HPKE to the key of each machine that can use it. It also seals a copy to each of your
clients that can seal it again. The control plane stores and forwards the encrypted
values. It has no key that can open them.

See [Security overview](../explanation/compliance/security-overview.md#where-secrets-live).

## Settings

Each setting has one scope:

| Part | Its pane on the Mac | On each machine |
|---|---|---|
| MCP servers | Agent Configuration ▸ Connectors | `~/.agents/mcp.json`'s `mcpServers` |
| Agent configuration | Agent Configuration, its other pages | `~/.agents/AGENTS.md`, `personas/<name>.md`, `skills/<name>/SKILL.md` |
| Agent runtime choices | Chat prompt (permission); Agent Runtimes (sandbox) | `sandbox.json` and `client-permissions.json` in the settings folder |
| Cost limits | Cost | `limits.json` |
| Resources | Resources | `resources.json` |
| Environment variables | Environment (#5260) | `~/.agents/env`, unless it was changed by hand there ([`env`](agents-folder.md#env)) |

- Agent configuration, MCP servers, runtime choices and cost limits are **Yours, on every
  machine**. Their panes have no scope switch. An edit is sent to every machine of yours.
- Resources are **This Mac's**. Each machine keeps and edits its own `resources.json`.
- Runtime sign-ins stay on each machine.

On the Mac, Remote and web, the sidebar lists **Secrets**, **Accounts** and **Environment** under **Status**.
