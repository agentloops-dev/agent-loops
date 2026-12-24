---
diataxis: reference
devices: [mac, iphone, ipad, web]
description: What the sidebar holds, in what order, which groups start on or off, and how read and unread show.
---

# The sidebar

The sidebar is beside what you open on the Mac and the iPad. On an iPhone, and on a narrow
web page, it is the first screen, and what you open goes over it.

The Mac has one sidebar for all projects (#10019, epic #10005). The iPhone, the iPad and the
web page still have the sidebar that the rest of this page tells about, until they change too
(#10020).

## On the Mac

The Mac has one **main window**. It opens at start-up and comes back after a restart. Its
sidebar holds, in order:

| Part | What it is |
| --- | --- |
| **+ New session** | The start form, in the project of the session you picked, else the project filter's, else the project of the newest session. ⌘N does the same. |
| **Search** | Finds sessions by their words. |
| **Needs you** | Every ask that waits on you, in one flat list, oldest first, with an orange count. The row is hidden while nothing waits. See [Needs you](#needs-you). |
| **Messages** | The messages of your connectors. |
| **Work** | The tabs **Next** (with the Autopilot card), **Issues**, **Pull requests**, **Releases** and **Deploys**. |
| **Connectors**, **Workflows**, **Machines** | A list page each: a project filter, **Find**, a table and one **+** button. |
| **Reports** | The tabs **Cost** (the daily limit at the top), **Velocity**, **Cycle time** and **Achievements**. |
| **Artifacts** | The project's artifacts, with its docs. |
| **Pinned** | The sessions you pinned. |
| **Recent** | The sessions of all projects, newest first. A row is a dot and the title. |

⌘1 to ⌘8 open the pages, from **Needs you** to **Artifacts**.

### Needs you

The page has a list and a detail column. A row has an orange dot, the title, the project and machine, the ask in two lines and its age. The detail column holds the card with its buttons (Approve, Deny and the rest). The card leaves when you answer it; when another client answers it, a settled line shows for 4 seconds.

With nothing picked, the detail column shows how many of each kind wait as big numbers: Machines, Sign-ins, Secrets, Connectors, Approvals and Agent questions, and all. There is no sub-menu.

The kinds are: a machine joining, the machine lock cards, a sign-in, a channel link, a secret offer, a cap reached, every approval (connector, workflow, plugin, guarded file, archive, deploy, a failed workflow) and an agent's permission asks and questions. An agent's ask stays in its chat too. The project filter limits the approvals and the agents' asks; the machine and account cards belong to no project. The Dock badge and notifications keep their counts. Messages stays for people's conversations (#10398).

- **The project filter** is one pop-up button in the toolbar, shared by every page. It always
  names one project (#10223): the last one, else the newest session's. It never changes the sidebar.
- **A project window** has the same layout, with the filter locked to its project, and
  **Pinned** and **Recent** of that project only. Open one from the filter's menu. A project
  has at most one project window.
- **A session can open in a window of its own.** Use **Session ▸ Open in New Window**.
- **Runtimes**, **Secrets**, **Accounts** and **Environment** are in **Settings**.

The Mac has no section rail, no **Needs You**, **For Review**, **Working** or **Unread** groups,
no folder groups, no **Status** and no **Events**. It has no **Open Project…**, no **Open
Recent** and no **Welcome to Dragon Rider** window.

## On the iPhone, the iPad and the web page

### What it holds, in order

| Part | What it is |
| --- | --- |
| **Work** | **Docs**, **Messages**, then a row for each list: **Issues**, **Pull Requests** and the rest. On the web page, Work is a section of the bar, with the same pages. |
| **Status** | On the iPhone, the iPad and the web page: what is going on, and no settings: **Runtimes** (each runtime once, with your accounts and a line per machine), **Events**, **Secrets** and **Accounts** (what happened to them last). The Mac has no Status (#10025): **Runtimes** is in **Settings ▸ Runtimes ▸ Overview**, and **Secrets**, **Accounts** and **Environment** are in **Settings ▸ You**. |
| **Machines** | A page for each machine: its disks, CPU and memory, **Runtimes** installed, **Resources** and **Worktrees**. |
| **Reports** | Pages about past work: **Achievements** (the Multiplier and the badges), **Cost** (with the tabs **Spend**, **Tokens** and **Time**), **Velocity**, **Cycle time** and **Follow-on commits** (Mac and web: the commits added to a PR after it opened, a mean per bar with P50, P85 and P95, #10090, #10448). On the iPhone and the iPad, Reports has **Achievements** and **Velocity** only. |
| Smart groups | **Pinned**, **Needs You**, **For Review**, **Working** and **Unread**, each across every folder and host. See [Smart groups](#smart-groups). |
| One group per project | Each project's sessions on every machine, and its folder's workflows. A project with one folder is that folder's group. See [A folder's group](#a-folders-group) and [A project with folders on several machines](#a-project-with-folders-on-several-machines). |
| **Archived folders** | Folders you put away. The heading stays folded until you open it. Each has **Unarchive**. |
| The foot | Lines about this Mac's host and the servers, when there is something to say. On iPhone and iPad, **Settings…**. On the web page, **Settings** and **Help**. |

There is no heading for each host. Pinned folders come first, then the rest. In each of
the two, this Mac's folders come first, then each server's, in the order you added them.
A server's folder shows the server's name before its own, such as `devbox:api`. A row
stays in its place however busy its folder is.

The folders of one project are one group, in the place of the first of them. See
[A project with folders on several machines](#a-project-with-folders-on-several-machines).

**Work**, **Machines** and **Reports** each fold. All start open. The Remote also has a **Status** group.
They are in this order on the Mac, the iPhone and the iPad. On the web page, each is a
section of the bar. **Status** is the same on all three clients. On the iPhone and the iPad,
**Resources** is on This Mac's page only, and a chat's lease line opens it there. **Runtimes** shows its icon in red when no runtime
can start. When one of your connectors does not answer or one of your connections ended
(for example, a GitLab token that expired), **Settings ▸ You ▸ Connectors** shows a warning
sign in the Settings rail, and its tooltip says which. A project's **Connectors** row keeps
its own red mark. A machine's row is red when one of its disks is low.

## Smart groups

The smart groups gather sessions from every folder and host, so you can see what wants
you without opening each folder.

| Group | What it lists | At first |
| --- | --- | --- |
| **Pinned** | The sessions and workflows you pinned, in the order you pinned them. | On, open |
| **Needs You** | Sessions that asked you something, are blocked, or ask to be archived. Also each approval that waits for you: a connector, a workflow, a plugin, a guarded file, and a workflow that failed. | On, open |
| **For Review** | Finished sessions that showed you a file you have not opened yet, such as a report. After them, each folder's open pull requests on GitHub with a review requested from you, until you review one, or it is closed. These do not block an agent. | On, open |
| **Working** | Sessions with a turn in progress. | Off |
| **Unread** | Finished sessions you have not opened since they finished. | Off |

**Working** and **Unread** start off, so the sidebar first shows only what needs you.

- **Each session is in one smart group at most.** It goes in the first group it fits, in the
  order of the table. Its folder's **Sessions** lists it as well, so one session can have two
  rows. An archived session is in no smart group.
- **A group with nothing in it is not shown.** While you search, a group shows only when
  something in it matches.
- **A row in a smart group shows its folder's name** after its title, in grey.
- **A session you open from Unread or For Review stays there,** read, until you open
  another one. This keeps the row from moving away under the pointer.
- **To dismiss a row in For Review,** use **Mark as Read**: right-click on the Mac and the
  web page, swipe left on iPhone and iPad. Opening the session dismisses it too.
- **A pull request in For Review opens its page** on GitHub, with its screenshots. To take
  it out, use **Dismiss**: point at the row on the Mac and the web page, or swipe left on
  iPhone and iPad. A dismissed pull request does not come back. The host reads the list
  each two minutes from the GitHub connection, so a new label can take that long to show.


### Turn a smart group on or off

Turn **Pinned**, **Working** and **Unread** on or off under **Smart groups** in **Settings ▸ This app ▸ Sidebar** on the Mac,
in **Settings…** at the foot of the sidebar on iPhone and iPad (under **This app**), and under
**Sidebar** in **Settings ▸ This browser** on the web page. The choice is kept on your Mac, so every
client shows the same groups. A group that is off is not shown. Its sessions go to the next
group they fit, if there is one.

**Needs You** and **For Review** are always on (#6835). They are your to-do list, so they
have no switch: with **Needs You** off, an approval would not be in the sidebar at all, and
an agent could wait for ever. A choice kept from before that turned one of them off is
passed over, and the next change drops it.

The choice is kept on your Mac, with your other display choices, so every client shows
the same groups.

## The + button

The **+** over the sidebar is always there. On the Mac it is in the toolbar. On the
iPhone and the iPad it is in the sidebar's top bar. On the web page it is at the head of
the folders column. It holds:

- **New Session.** It starts a session in the folder that you last started one in, or in
  the folder that you chose. It puts the cursor in the prompt.
- **Add Folder…** and **Clone Folder from Git URL…**, for this Mac or a server.
- **New Machine…**. With two or more machine providers, **New Machine on** lets you
  choose the provider.

The sidebar has no **New Session** or **New Machine** row. On the Mac, ⌘N and the
**File** menu also start a session. A folder's own window has a **New Session** button
over its sidebar.

## A folder's group

The folder's name is the group's heading. The heading has no count: the **Sessions**
fold counts the sessions. A folder starts folded. Click or tap its
heading to open it. In order, an open folder holds:

- **Its pinned pages,** when it has some.
- **Sessions,** a fold with a grey count of the folder's live sessions, newest started
  first. A folder with no live session has no fold. To start a session in the folder, use
  the folder's menu, or **New Session** in the **+**. A session in a smart group is here
  too, until it is archived, and each list counts it. Each row's mark says its state. See
  [Statuses and groups](statuses.md).
- **Workflows,** a fold with a grey count of the folder's workflows. It is closed at
  first, and each folder keeps its own fold. A search opens it to show what matched. It
  shows only when the folder has a workflow that is not archived and not pinned. Pinned
  workflows are in **Pinned**.
- **Connectors,** a row that opens the project's connectors, with how many it has: its
  set-up, its slots and its repository's `.agents/mcp.json`. A project with folders on
  several machines has one row, for the folder on this machine, else the first one that is
  online. It is red when a connector does not answer, or when the connection that its
  slots use ended.
- **Archived Sessions,** a row that opens a page of the folder's archived sessions, the
  newest archived first, under a heading for each day. It shows only when the folder has an
  archived session.
- **Archived Workflows,** a row that opens a page of the folder's archived workflows, by
  name. It shows only when the folder has an archived workflow.

While you search, the archived sessions and workflows that match show in the folder's
group instead, the first 10 with **Show all** for the rest.

## A project with folders on several machines

Each folder is in a project. A folder is in a project of its own name until you put two
folders in one project (Folder Settings ▸ General ▸ **Project**). A project with one
folder looks as that folder does: the same group, the same name and the same menu.

The folders of one project, on every machine, are **one group**:

- **The heading** is the project's name. The group's pages, workflows and archive are
  those of its folder on this machine, or of its first folder when this machine has
  none.
- **Its sessions** are the sessions of all its folders, newest started first. When the
  folders are on more than one machine, a session on another machine shows that
  machine's name after its title, such as `devbox`. On the iPhone, the iPad and the web
  page, "this machine" is the Mac whose folders show by name alone.
- **Folders,** in the group's menu, lists each folder with its machine and state:
  *Agents — devbox, online*. The state is online, offline or stopped. On the Mac, each
  folder has **Open Folder** and **Folder Settings…**. On the iPhone, the iPad and the
  web page, a folder only opens.
- **The smart groups** show the project's name after a session's title, where they show
  a folder's name for a folder alone.

## Sessions under the session that started them

A session that another session started is listed one step in, under the session at the
top of its chain. A lead's lanes and the lanes' helpers all sit one step in under the
lead, oldest first. This keeps the sidebar to a fixed depth however deep the chain is.

- **A parent shows a count and a chevron** at the end of its row. Click or tap the count to
  show or hide the sessions it started. A parent starts folded, and the sidebar keeps the fold
  of each row.
- **A folded parent shows the most urgent mark** of itself and the live sessions under
  it, so a folded child that needs you is not hidden.
- **A child is under its parent only when the same list holds the parent.** When the
  list does not hold the parent, the child is a row of its own, with a mark that says which
  agent started it.
- **Archive takes the children too.** Archive on a parent, from its menu, its swipe or
  the Delete key, archives its live children as well.
- **Stop All** is in a parent's menu while it or a session under it can stop. It stops
  them all.
- **A lead shows its epic's progress** after its title (#3270): a lead that works on an
  epic shows how many of the epic's children are closed, such as `Work pages lead · 5/7`.
  A session is a lead when it has the Lead persona or a lead target (#9860); a `lead`
  label does not make one. It is asked again each time the lead wakes.

## Read and unread

A session that finishes while you are not looking at it is unread. Its row stays where
it is in its folder, or goes to **Unread** when that group is on.

- **In the sidebar, the mark is a bold title.** A finished session has the same empty
  ring as its mark, read or unread. Only an unread one has a bold title, and a screen
  reader reads it as "unread". The dot before the title is on the folder's page, not in
  the sidebar.
- **Only a finished session is bold.** A session that asked you something, is blocked or
  ended without a report is never bold, read or not, because its hand mark already asks
  for you. A finished session that asks to be archived stays bold, with its orange
  archive mark.
- **Opening the session reads it.**
- **Mark as Unread** leaves a finished session to come back to. **Mark as Read** clears
  the mark without opening it. On the Mac they are in the row's menu. On iPhone and iPad,
  swipe the row to the left. On the web page, right-click the row or press its menu key.

The counts, the Dock badge and the widget are on [Statuses and groups](statuses.md#unread).

## Where each client differs

| | Mac | iPhone and iPad | Web page |
| --- | --- | --- | --- |
| A row's actions | Right-click for its menu. Command-click to choose several rows, then press Delete to archive them all. | Long press for its menu. Swipe left for **Archive** and **Mark as Read** or **Mark as Unread**; a long swipe archives. Swipe right to pin. | Right-click, the menu key or Shift-F10 for its menu. |
| Keys | The arrow keys move through every row. Return renames the session you chose. | | Up Arrow and Down Arrow move through every row and open it. Right Arrow unfolds and Left Arrow folds. |

## See also

- [Statuses and groups](statuses.md)
- [Rename a session](../how-to/rename-a-session.md)
- [Stop and archive agents](../how-to/archive-and-stop.md)
- [Settings](settings.md)
