---
diataxis: how-to
devices: [mac]
description: Give the agents in one folder their own commit trailers, connector tools and helper total, commit them with the folder's code, and answer a change made outside the app.
---

# Set rules for a folder

A folder can have its own agent settings (#10659): `commitTrailers`, `connectorTools` and
`helpers.mostNotArchived`. They apply to every agent that works in the folder. The folder's
value comes before yours, and yours comes before the default. The settings are kept in the
file `.agents/folder.json` in the folder. Commit the file, and each person who opens the
folder gets the same settings. See [Agent settings](../reference/policy.md) for each key.

## Set a value

On the Mac:

1. Open the folder, then choose **Project Settings…** (⌥⌘,).
2. For commit trailers and the helper total, open **Agent Settings** in the rail. For a
   connector's tools, open **Connectors** and the connector's **Tools** list.
3. Choose a value. A row the folder does not set shows your value.
4. Commit `.agents/folder.json` with the folder's code.

To remove a value from the folder, set it back to your value, or remove the key from the file.

## Answer a change made outside the app

`.agents/folder.json` is a guarded file. A change made outside the app, for example from a
pull, waits for your OK. Until then, the settings that you approved last apply:

- **Allow** applies the change.
- **Keep** puts the file back as you approved it last.
- **Show Change** shows the whole change.

While a change waits, the app does not write the file.

## When a setting stops a tool

When a connector's tool is **Off**, the agent cannot use it. The chat says that the tool is
Off and where to change it: Connectors in Settings for yours, or the folder's Connectors.
