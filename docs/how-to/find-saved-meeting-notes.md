---
diataxis: how-to
devices: [mac]
description: Find the notes, words and filed issues that Meeting Mode saved before it was removed.
---

# Find saved meeting notes

Meeting Mode is gone: the app no longer listens to meetings, and it has no Meeting pane or
New Meeting item. What it saved is still on disk. The app does not delete or change it.

## Before you start

- The Mac that listened to the meeting.

## Steps

1. **Notes and action items.** Open the folder you chose for the meeting. Each meeting
   with notes has a Markdown file in `docs/meetings/`, named from the meeting's title. It
   holds the notes and a link to each issue the app filed. Open it in any editor.
2. **Issues the app filed.** Each link in that file opens the issue on the forge. The issues
   stay where they are.
3. **The words.** In the app's data folder (`~/Library/Application Support/Agents` on a Mac,
   `~/.local/share/Agents` on Linux), `meetings.json` lists the meetings. The folder `agents/<session id>/meeting/` holds
   one meeting: `meeting.json` (its title and state), `notes.json`, `actions.json` and
   `segments.jsonl` (one JSON line for each piece of the transcript, with its time and
   speaker). All are plain text.
4. **The session.** The agent session that kept the notes is in the session list like any
   other session. Open it to read its chat.

Segments older than 90 days may already be gone: the old build removed them. A new build
removes nothing.
