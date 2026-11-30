---
diataxis: how-to
devices: [mac, iphone, ipad, web]
description: Start a session on Auto, choose which runtimes Auto uses and in what order, and read or change what each value is on each runtime.
---

# Use Auto

With **Auto**, Dragon Rider selects a runtime when the session starts. It maps the
model, permission mode, and sandbox you select to settings for that runtime.
Use Auto to let Dragon Rider select another eligible runtime when one is out of
allowance.

## Before you start

- At least one runtime installed and signed in. See [Sign a runtime in](sign-a-runtime-in.md).

## Start a session on Auto

1. Click **New session** in a folder (or press ⌘N).
2. Open the runtime chooser and select **Auto**. Auto is the default on a new install.
3. Select the shared options:
   - **Permission mode**: **Plan**, **Ask**, **Approve for me** or **Bypass Permissions**.
   - **Sandbox**: **Default sandbox**, **Runtime sandbox** or **No sandbox**.
   - **Model**: **Fast**, **Balanced** or **Smart**.

   **Approve for me** and **Bypass Permissions** approve permission requests.
   **Plan** and **Ask** show a request card. To use a runtime's own settings,
   select that runtime in the chooser.
4. Enter a prompt and send it. When the session starts, its header shows Auto
   and the selected runtime, for example **Auto · Claude**.

The same options are available on Mac, iPhone, iPad, and web. If the session
queues, Dragon Rider selects the runtime when the session can start. It checks
your settings and the types of attachments in the prompt. Later prompts in
that session use its selected runtime.

With **Ordered**, Auto uses the first eligible runtime in your order. With
**Weighted**, Auto selects at random from the eligible runtimes with positive
weights. In both methods, Auto uses the rate-limited runtimes only when no other
runtime is eligible. A helper that an Auto session starts
without a named runtime uses Auto too.

## Choose the runtimes and their order

1. Open **Settings ▸ Agent Runtimes ▸ Auto** (on the web page: **Settings ▸ Agent Runtimes ▸
   Auto**, under Machines).
2. Under **Runtimes**, turn **Include** off for a runtime that Auto must not use. Each row
   says the state of the runtime now: **Available**, **Rate limited**, **Out**, **Not signed
   in** or **Not installed**.
3. Drag a runtime to a new place (on iPhone, tap **Edit**; on the web page, use **↑** and
   **↓**; on the Mac, **Move Up** and **Move Down** are also in its menu). Auto tries the
   runtimes from the top.

On the Mac, set **Method** to **Weighted** to set each runtime's weight.
Enter a whole number from 0 to 100. A higher weight gives an eligible runtime
a greater chance. A weight of 0 leaves it out. **Reset** sets its weight to 1.
Switching methods keeps the order and the weights. If no runtime can start,
Agent Loops tells you why and keeps your draft.

## Read and change the mappings

Under **Mappings** there is one table for each field: **Model**, **Permission mode**,
**Permission requests** and **Sandbox**. Each cell is the runtime's own setting for that
value, with a mark:

- **auto-mapped**: the app's default for that value.
- **nearest safer**: the runtime has no exact match, so the cell gives the agent less access,
  never more. The note says why, such as "nearest safer: no plan mode".
- **Not possible**: the runtime cannot give that value with less access. Auto does not use
  that runtime when a session asks for that value.
- **yours**: you chose it. **Reset** puts the app's default back.
- **no longer offered** (with ⚠︎): the runtime check found that the runtime does not offer
  this model or mode now. Auto does not use that runtime for that value until you choose
  another setting.

To change a cell, click it and choose one of the runtime's own settings. The app does not
refuse a setting that gives more access: you chose it. The mapping applies to every agent
that uses the value, on Auto or on a named runtime.

On iPhone, the tables show one runtime at a time: choose the runtime, and its values are rows.

## If it doesn't work

- **The prompt stays in the box, with a line such as "Claude: out; Codex: not signed in".**
  No included runtime can take the session with the values you chose. The line says why for
  each runtime. Include another runtime, sign one in, or choose other values.
- **All runtimes are excluded.** Turn on **Include** for at least one runtime on
  the Auto settings page.
- **The session ran out.** See [Keep going when a runtime runs out](keep-going-when-a-runtime-runs-out.md):
  under **Its allowance ran out**, choose **Continue at 07:00** or **Continue in new session**.

## Related

- [Choose a runtime, model and mode](choose-runtime-model-mode.md)
- [Runtimes ▸ Auto](../reference/runtimes.md#auto)
- [Workflow triggers and actions](../reference/workflows.md): `runtime: auto`
