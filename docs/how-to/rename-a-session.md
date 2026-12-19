---
diataxis: how-to
devices: [mac, iphone, ipad, web, server]
description: Rename a session, and see how a session links to the issues and pull requests it works on.
---

# Rename a session

A runtime names each session from its first prompt, and it can change the name later.
Give a session a title of your own when the runtime's name does not tell it apart. Your
title stays: the runtime's later names do not replace it.

- **Mac:** choose **Rename…** from the session's context menu in the sidebar or from the
  **Session** menu, or click **Rename** in the toolbar above the chat. You can also
  double-click the session's row, or highlight one row and press Return. The title
  becomes a field in the row, or in a popover under the toolbar.
- **iPhone and iPad:** long-press the session and tap **Rename…**, or tap **···** in the
  chat and tap **Rename…**. Type the title in **Rename Session** and tap **Rename**.
- **Web page:** choose **Rename…** from the session's menu in the sidebar or from **···**
  in the chat's header, or double-click the session's row. The title becomes a field in
  the row or in the header.

On the Mac and the web page, press Return to keep the title, or Escape to cancel. A
title is one line, with runs of spaces made into one, and 80 characters at most.

To give the session back the runtime's name, empty the field and keep it. The field shows
the runtime's latest name as its placeholder. An archived session cannot be renamed.
Agents see the new title too, in `list_sessions` and `read_session`.

## Link a session to its work

A session links to the issues and pull requests it works on with refs (#9845), not labels.
A ref is the item's full forge identity: the provider, the forge instance, the repository
or project, the kind (issue or pull request) and its number or key.

- An agent adds and removes its own refs with `set_session_refs`: the issue first, then
  its pull request. It cannot remove one of yours.
- An agent that starts a session gives it refs with `start_session`'s `works_on`.

## See also

- [Tools the app gives agents](../reference/agent-tools.md)
- [Stop and archive agents](archive-and-stop.md)
