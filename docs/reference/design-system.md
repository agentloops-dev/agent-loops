---
diataxis: reference
description: The look of the app, the docs site and the website — A · Paper, sharpened — its principles, tokens, type steps, components, windows and words.
---

# The design system

The app has one look, **A · Paper, sharpened**. It is Paper (warm paper, rules not shadows,
Atkinson Hyperlegible, one cobalt accent), with the structure, density and one shape for
each kind of thing that the Mac redesign added. Alex approved it in the design epic #8556,
gate by gate, on 2026-12-05 and 2026-12-06. This page writes it down: the principles, every
token with its light and dark value, the type steps, the components, the windows and the
words.

The Mac window, the iPhone and iPad app, the web page and the forge connector pages draw
Paper today: the connector pages read `Go/internal/forgepages`, which maps their MCP Apps
variables onto the tokens (#4607). The docs site and the website (agentloops.dev) move onto
it next (#4600).

## What is built and what is approved

This page has two kinds of content:

- **Built:** the token tables (Colour, Shape, Space, Sizes, Motion, Reading spacing, Fonts, Type) and the
  Components table. `scripts/design.sh gen` makes them from `design/tokens.json` and
  `design/components.json`, and `scripts/design.sh check` checks that they agree with those
  files. They are what the clients draw now.
- **Approved, not built yet:** the sections marked **Approved (#8556)**. They give the
  design that Alex approved for the redesign: the new tokens, the new components and the
  rules for each surface. The build epics (Mac first, each behind a feature flag, #6254)
  write each new token into `design/tokens.json` and each new component into
  `design/components.json`. Then the generated tables show them, and the Approved section
  only says how to use them.

When a built table and an approved section do not agree, the approved section is the
target, and the built table is the truth for today's code.

### The approved designs

Each gate has a closing comment that lists what Alex approved, and a spec or wireframes on
#8556 with the pictures. The table names each comment by its issue and comment number: the
address is the issue's address with `#issuecomment-<number>` after it. The wireframes and
their HTML are not in this repository.

| Gate | What | Approved | Spec and pictures |
|---|---|---|---|
| #8579 | Audit of every Mac surface and card | 2026-12-05, comment 7445996916 | Audit, #8556 comment 7444700778 |
| #8580 | The look: A · Paper, sharpened, and its foundations | 2026-12-05, comment 7450971161 | Three directions, #8556 comment 7449569939 |
| #8581 | Cards: requests and Needs you | 2026-12-05, comment 7451420924 | Card spec, #8556 comment 7451105739 |
| #8583 | Rows: session, folder and list rows | 2026-12-05, comment 7451744760 | Row spec, #8556 comment 7451596029 |
| #8558 | The section rail and each section's list | 2026-12-05, comment 7452274823 | Wireframes, #8556 comment 7451911899 |
| #8582 | Chat, transcript and inspector | 2026-12-05, comment 7452776414 | Card spec, #8556 comment 7452480892 |
| — | One Mac window per project (Alex's decision) | 2026-12-05 | "One Mac window per project", #8556 comment 7452494229 |
| #8584 | Pages: Work, Machines, Reports and Status | 2026-12-05, comment 7453006067 | Card spec, #8556 comment 7452930595 |
| #8585 | Forms, sheets, settings, messages, chrome, the copy rule | 2026-12-06, comment 7460134805 | Spec, #8556 comment 7453149958 |
| #8586 | The chat window | 2026-12-06, comment 7460617896 | Wireframes, #8556 comment 7460269132 |
| #8587 | Work | 2026-12-06, comment 7461588318 | Wireframes, #8556 comment 7461030983 |
| #8588 | Machines, Reports and Status | 2026-12-06, comment 7461835637 | Wireframes, #8556 comment 7461757578 |
| #8589 | Settings, Open Project and the other windows | 2026-12-06, comment 7462406633 | Wireframes, #8556 comment 7462046138 |

The "Decided" lines in each spec and wireframe comment stand, as Alex approved them. The
pictures draw the Mac only. The web follows in the port epic #8560, in the same look. The
iPhone and iPad have their own design epic, #9120: see "iPhone and iPad" below.

## Principles

- **Paper, not glass (Paper v2, #4926).** Most of what the app shows is prose: a report, a
  transcript, a document that an agent writes. The ground is a warm near-white, not pure
  white, and the ink is a deep charcoal (17:1), not pure black.
- **Rules and fills.** A rule (1.5:1) sets surfaces apart. A scrim dims the page behind a
  modal surface. Fields, checkboxes and toggle tracks use an edge of 3:1 or more (WCAG 1.4.11).
  Standard buttons use a rule. Their text or icon identifies the control.
- **Flat, with light greys.** There are no gradients. The large greys (the rail, the
  sidebar, a well, hover, the selection) are one small step from the page.
- **Colour never fills.** Colour is only in text, icons and lines (a state's edge, the
  selection's bar). There are two exceptions: a switch that is on, and the primary button
  (the accent fill).
- **One sans-serif and one monospace.** Atkinson Hyperlegible Next and Mono, from
  `design/fonts`, with the system's fonts behind them. Nothing is loaded from the network.
- **One accent.** The cobalt of the app icon is for links, focus, controls, the primary
  button and the selection's bar. A label hue never sits on a filled selection.
- **Four state tints, and only Needs you in colour in a list.** Yellow means that a
  person is needed, orange is a warning, red means that something failed, and green means
  an ending that the app can vouch for (approved, done) (#5016). In a list, only **Needs
  you** is drawn in colour.
- **Label hues never read as a state.** A session label that names an issue (`#12`) is
  teal, and one that names a pull request (`P#12`) is violet. Neither is a tint.
- **Chart colours are data.** `chart.1`–`chart.3` (Approved, below) show series, never a
  state; a state tint never shows a series.
- **Every text colour can be read.** Each one (ink, secondary, tertiary, the accent, the
  tints and the label hues) clears 4.5:1 on every surface (ground, rail, sidebar, raised,
  well, wash and selection), in light and in dark. `DesignTokensTests` checks each pair.
- **Never colour alone.** Each state has an icon and words: an offline machine is a
  `cloud-off` icon and "build-01 offline", a missing folder is `folder-x` and "Folder is
  missing".
- **One shape for each kind of thing (#8579).** One card (`AskCard`), one row (`PaperRow`),
  one group header (`PaperGroupHeader`), one empty state, one banner, one sheet. A surface
  never draws its own copy.
- **Structure before density.** A section rail separates the places to go (pages) from the
  things to act on (Needs you) and the sessions. One density for the Mac: compact lists,
  roomy reading.
- **One window, one project.** A main Mac window shows one project. Only machine and
  account items are the same in every window, and they say so ("Same in every window").
- **Marketing is a size of the system, not a second look.** The website keeps its hero
  title with the two `display` type steps.

## Copy

The words on every surface follow the project's writing rules (ASD-STE100, Simplified
Technical English) and the one word list (#8643).

**Approved (#8585): the case rule changes.**

- **Buttons and menu items are in title case**, as Apple's HIG says: "Add Folder", "Try
  Again", "Mark as Unread", "Show Window", "Open Project…".
- **Titles, headings, labels, group headers and switch labels are in sentence case:**
  "Add a folder", "Needs you", "Waiting for you", "Same in every window". Never upper case.
- Keep the capitalization of proper names and of the system's own menu items.
- Use full words, such as *cannot*, *could not* and *has not*.
- A button is a verb that says what happens: "Remove Machine", never "Yes" or "Delete"
  alone. "…" when more input follows. "Cancel" leaves a form; "Done" closes what applies at
  once. "OK" only to acknowledge an alert.
- A failure says "Failed:", then what failed, then one fix: "Failed: could not archive the
  session." with **Try Again**.

| Words | When to use them |
|---|---|
| Try Again | Run the same action again after a failure, such as a failed read or send. Never "Retry". |
| Re-run | Run a machine's set-up step again, or its setup.sh (#8552). Not for a failed read: that is *Try Again*. Never "Retry" or "Run Again". |
| Needs you | A question, approval or other state that needs the person to act. Use *Waiting* for a wait that can end without their action. A row that waits on you starts its VoiceOver label with "Needs you". |
| Required | A field or answer that must have a value. Not "needed". |
| Session | The record of work with an agent. Use *agent* for the worker and *transcript* for the messages and tool calls in a session. |
| Sidebar | The list on the left, beside the rail. Use *rail* for the column of section icons, and *inspector* for the files, shell and other panes on the right. |
| Section | One of the rail's eight places: Sessions, Work, Workflows, Artifacts, Connectors, Machines, Reports, Status. |
| Project window | The main window of one project. Its title is the project; its subtitle is "section · page". |
| Same in every window | A machine or account item, or an app-wide page part, that every project window shows the same. |
| Dragon Rider | The name of the app. |
| Cost | The report and its related settings. The *Spend* tab shows money spent. |
| Add Machine… | Open the form to add a machine, in app Settings ▸ Machines. Replaces the File menu's *New machine…* and *Machine setup…*. |
| New | Open a form for a new item. Use *Create* to submit it, and *Add* to include an existing item. |
| Show more | Load or show more items in the same list. "Show all N lines" opens a folded result. |
| Refresh | Read the latest data again (⌘R). |
| Dismiss | Clear a notice or card. A question's Dismiss sends the wire's decline; "No thanks" is not used. Use *OK* to acknowledge an alert. |
| No longer exists | Say that a record is no longer available after a successful lookup. Use a failure with *Try Again* when the lookup fails. |
| Last update | How fresh a page's data is. See [How fresh the data is](#how-fresh-the-data-is). |

**Numbers (Approved, #8584).** Money in whole units from $10, with 2 decimals under $10,
"under $1" for less, never "$0". Tokens as "1.2M". Durations as "6.2 h". One Last update a
page.

## Windows (Approved, #8556, #8585, #8589)

**One main Mac window per project** (Alex, 2026-12-05). A project can have several folders
on several machines. There are no cross-project features: sessions, search, Needs you, For
review, Work, workflows and reports show only the window's project. There is no shared
inbox, no cross-project Work view and no All Folders window.

| Window | What it is |
|---|---|
| **Project window** | The rail, the section's list, the page or chat, the inspector. Title: the project. Subtitle: "section · page". |
| **Open Project… (⌘O)** | A small window of its own (560 × 480, level 2), never a sheet. Two groups: **Open** (chip "Open") and **Recent**. The primary is **Show Window** for an open project (it brings that window to the front), else **Open**. Foot link: New Project…. States: search, no match, first load, failed (a banner; the projects this Mac knows stay), empty. A project that is gone shows but cannot be chosen. |
| **Welcome to Dragon Rider (⇧⌘1)** | The no-project window. It shows at start-up with nothing to restore, on the first run, from ⇧⌘1, or from a machine or account notification when there is no project yet. It has recent projects and actions to open, create or clone a project. The Get started card helps a newcomer set up and run a first session. No sessions. Its rail has four sections for the app (#9548). Projects lists recent projects. Open a project and select Status for Autopilot and Connectors. Workflows lists personal workflows. Machines lists all machines. Status shows app-wide pages, with a red dot only when the runtime list confirms that none can start. ⌘1–⌘4 show the sections in rail order. |
| **App Settings (⌘,)** | One window for the app, "Same in every window": You (Account, Sign-ins, Connectors, Secrets), This app, Agents, Machines (This Mac, Machines with Add Machine…, Machine Providers, Warm pools, Runtimes, …), Control plane. Its rail uses the grey selection, not the accent fill. |
| **Project Settings (⌥⌘,)** | A `settings` sheet (820) on the project's window, titled "shop · General", chip "shop only", Done. |
| **Folder Settings (⌃⌥⌘,)** | From the folder's ⋯ menu: a `wide` sheet (640). Move… is the only picker that moves a folder to another project. |

- **Add Folder… (⇧⌘A)** has no project picker: the folder joins the window's project. A
  folder from another project gets a warning and "Move to shop".
- **New Session (⌘N)** always starts in the window's project. When the project has more
  than one folder or machine, the folder pill opens **Start in** (⌃⌘P): folders as
  headers, their machines as rows, one choice sets both; an offline machine is off, with
  `cloud-off` and words; Add Folder… at the foot. A new session starts in the folder of the
  selected session, else the last folder used. The draft is a "New session" row at the top
  of its folder until you send. **New Session in Background (⇧⌘N)** uses the same heading and
  prompt bar in a small window. It opens in the front project. The Project menu changes where
  the draft starts. The prompt stays through a change of project, folder or persona (#9437).
- **Closing the last window** does not quit. The items that need a project are off, with
  the help tag "Open a project first". The badge and notifications continue. ⌘Q quits.
- **Restore at start-up:** each project window that was open opens again, at its place,
  section and page, with the shape of its rows until its data loads. A project whose
  machines are offline opens with the warning banner. A removed project does not open, and
  a failure toast says so. With nothing to restore, the no-project window shows.
- **Menu bar:** File has New Project…, Open Project… ⌘O, Open Recent (the last 10, then
  Clear Menu) and Add Folder… ⇧⌘A, as well as Folder Settings…. Window has one item
  per window, "project — section · page", and Welcome to Dragon Rider (⇧⌘1); "Dragon Rider
  (All folders)" and "Open folder…" go. The Dragon Rider menu has Add Machine….
- **Dock:** the badge counts each card once, over all projects. The menu lists the project
  windows, then New Session (in the last-used project), Open Project… and Open Recent. A
  click with no window open opens the last-used project window.
- **Notifications:** the title is the session; the subtitle is "project · folder", or
  "Your machines" / "Your account" for a machine or account card. A click opens the
  project's window at the card, also when that window is closed. Notification Centre
  groups by project. Quick answers are for questions only; a notification answers nothing
  else.
- **A link to another project's item** is accent words with ↗ and a help tag that names
  the project. It opens that project's window at the item.

**Machine and account cards** (join, machine lock and recovery key, sign-in, secret offer,
cap reached, channel link) show in Needs you of every open project window, marked "Same in
every window", and in their home section (Machines ▸ Needs you, or Status ▸ App-wide).
Answered once, they leave every window, with a settled line for 4 s in the others. They
count in each window's Sessions badge and once in the Dock badge. A secret offer shows in
the windows of projects with folders on that machine, else in every window. Every other
count (rail badges, Needs you) counts only the window's project.

## Layout (Approved, #8558, #8586)

From left to right: the **rail** (56), the **sidebar** with the section's list (290, from
240 to 360), the **page or chat** (a reading column of at most 760), and the **inspector**.

- **The rail** never hides in the main window. Eight items, each 40 × 44 with an icon of 20
  and a one-word label (`fine`): **Sessions, Work, Workflows, Artifacts, Connectors,
  Machines, Reports, Status** (#8909): project work first, then the app's places. When space
  is limited, the section items scroll. The Settings cog stays at the bottom of each rail (#9586). It opens Project
  Settings in a project window and App Settings in Welcome. The chosen
  item has `selection`, with no accent bar (#9993). The window's close, minimise and zoom
  buttons are wider than the rail, so the title bar is one band in the rail's colour with
  the buttons on it, and the list and the page start under it, with a rule (#9005). Number badges (Sessions, Machines) are a
  ring in `tint.attention`, "99+" over 99. A dot badge (Status) is in the failure or
  warning tint, with the words in the help tag and VoiceOver. Reports has no dot: the daily
  limit is app-wide, so its warning is the Status dot. A badge or a dot always has its
  reason in words on a row. VoiceOver says the name and count ("Sessions, 2 need you").
- **The list:** a top line with the section's name and New Session (+), the search field, the
  rows, and a foot line ("shop · 2 folders · 40 sessions").
  - **Sessions** (the default): Needs you (at most 3 cards, then "N more requests"; "Nothing
    needs you now" when empty, not yellow), then one flat list with no headers (#9131): the
    sessions that need you, newest first, pinned or not (#9214); then the pinned sessions in
    their own order; then every other session by creation time, newest first, so a row does not
    move when its session writes a line (#9217). No smart groups, no folder groups, no page rows. With quiet rows
    (`dot-rows`, #9968) the list has two headed groups only: **Pinned** (the pinned sessions in
    their order) and **Recent** (the Needs you cards and request rows, then every other session,
    the ones that need you too, newest created first); each session is in it once, and no line
    says "Nothing needs you now". The Remote has the same two groups (#9838); a device's ask
    stays a card at the top of Recent. When the project has more than
    one folder, a row's second line starts with its folder ("api · …"). A row that waits on
    you says so on its second line.
  - **Work:** Plan (Goals, Next, Lanes, Timeline, Autopilot activity) · Forge (Issues and
    pull requests, Releases, Deploys; the header names the forge) · Team (Messages, Docs).
  - Each section shows only the project's items (#9218). What is not the project's is on
    Welcome's rail (Projects, Workflows, Machines and Status, #9548).
  - **Workflows:** each folder's workflows (by the folder's name when the project has
    several), then Archived Workflows. A row opens the workflow. Your own workflows are on
    Welcome ▸ Workflows.
  - **Artifacts:** All artifacts, the project's artifact page.
  - **Connectors:** All connectors, with how many, red when one does not answer: the project's
    folders' connectors only. Your own connectors are on Welcome ▸ Status.
  - **Machines:** Needs you, **This project** (machines with this project's folders, or that
    Auto machine picks for it). The badge counts only this project's machines' needs. + opens
    app Settings ▸ Machines. Every other machine, and All Machines, are on Welcome ▸ Machines.
  - **Reports:** Cost, Velocity, Cycle time, Achievements.
  - **Status:** the project's group, under its name (Autopilot, Connectors, Events; #8774),
    with no badge. Events has only the project's folders and what its sessions wait for. The
    **App-wide** group (Runtimes and allowances, Secrets, Accounts, Environment, Your
    connectors) is on Welcome ▸ Status. Its rail dot is red when no runtime can start
    and orange when a runtime allowance is low. The Runtimes and allowances row gives the
    reason. The daily limit for all projects is on the first card of the detail page.
- **Search** searches only the section on show. When nothing matches, it lists the other
  sections that match. ⌘K searches everything in the project.
- **Narrow window (under 860 pt):** the list hides and the rail stays. A press on the rail
  shows the list over the page (level 1). Toolbar actions go to ». **Hidden list (⌃⌘S):**
  the rail and its badges stay, and the column stays at most 760.
- **The inspector** sits beside the chat from 1060 pt, and opens over it under 1060 pt.
  ⌥⌘0 shows or hides it.
- **Toolbar:** 44 high: the title, actions as icon buttons, at most one segmented control,
  ⋯, the inspector toggle last.

## Keyboard (Approved, #8558, #8581, #8582, #8584, #8589)

| Key | Does |
|---|---|
| ⌘1–⌘8 | Sessions, Work, Workflows, Artifacts, Connectors, Machines, Reports, Status (#8909) |
| ⌘1–⌘3 | In Welcome to Dragon Rider: Projects, Machines, Status (#9092) |
| ⌃Tab, ⌃⇧Tab | Next or previous section, when the list has focus |
| ⌥⌘1–⌥⌘8, ⌥⌘0 | Inspector panes; show or hide the inspector |
| ⌥1–⌥9 | A chat question's options, when it has 3 or more (as on the web; replaces ⌘1–⌘9) |
| ⌥⌘F | Show Sessions and its search field |
| ⌘J | Show Sessions first |
| ⌘K | Search everything in the project |
| ⌃⌘S | Hide or show the list |
| ⌘N, ⇧⌘N, ⌃⌘P | New Session; New Session in Background; the Start in picker |
| ⌘O, ⇧⌘A, ⇧⌘1 | Open Project…; Add Folder…; Welcome to Dragon Rider |
| ⌘,, ⌥⌘,, ⌃⌥⌘, | App Settings; Project Settings; Folder Settings |
| ⌘↩ | The primary of the selected card (never on join, sign-in, lock or channel link) |
| ⌘L, Delete | Later on a card; dismiss a Notice |
| ⌥↑, ⌥↓ | Previous or next turn in the transcript |
| ⌘., ⌥⌘↓ | Stop the agent; open the Now card |
| ⌘R | Read the page again (Work, Machines, Reports, Status) |
| ⌥⌘T | Show a chart as a table, or the table as a chart |
| ← → on a chart | Move between bars |
| ⌥⌘S, ⌥⌘R, ⌥⌘E, ⌘0 | Cost, Runtimes, Events, Achievements (stay) |
| Return, Esc, ⌘. | In a sheet: the primary; Cancel. In an alert with a destructive button, Return is Cancel |

The web uses **g then s / w / m / r / t** for the sections, because the browser takes
⌘1–⌘8. An iPad with a keyboard uses the Mac's keys (#9126).

## iPhone and iPad (Approved, #9120)

The Remote (the iPhone and iPad app) draws the same look as the Mac: **one Paper, switched
on for iOS** (#9123). It has no iOS variant. Every colour, font, shape, rule, card and pill
of #8580 stays. Only three things change: **sizes for touch**, **the system's own iOS 26
chrome**, and **Dynamic Type**. This section gives only what the Remote does differently.
Where it says nothing, the rest of this page applies to the Remote too. Alex approved it in
the design epic #9120 on 2026-12-10, gate by gate:

| Gate | What | Approved | Spec and pictures |
|---|---|---|---|
| #9121 | Audit of every iPhone and iPad screen and card | 2026-12-10 | Audit, #9120 comment 7577844706 |
| #9123 | Look and feel on iOS: one Paper, switched on for iOS | 2026-12-10, comment 7586683971 | Board, #9120 comment 7578343004 |
| #9124 | iPhone: navigation, Sessions, chat, asks, the prompt bar | 2026-12-10, comments 7591574087 and 7591608027 | Wireframes, #9120 comment 7586863003 |
| #9126 | iPad: rail, list, chat, inspector, Settings | 2026-12-10, comment 7591577409 | Wireframes, #9120 comment 7586930334 |
| #9127 | Work, Machines, Reports and Status on iPhone and iPad | 2026-12-10, comment 7591547535 | Wireframes, #9120 comment 7586925934 |

The "Decided" lines in each wireframe comment stand. The port has no feature flag (Alex,
2026-12-10).

### Look on iOS

- **One Paper.** `PaperSharpened.isOn` and `chatSharpened` are on for iOS, as on the Mac.
  The shared views (`AskCard`, `NowCard`, the chat lines, the pills) then draw the approved
  look on the Remote too.
- **The system's chrome over Paper content.** Nav bars, the tab bar, toolbars, menus,
  sheet frames and swipe buttons are the iOS 26 glass. Under them is Paper. Do not paint
  the glass.
- **Titles.** A large title on a section's root, with the project as a **title menu** above
  it. An inline title on a pushed page and on every sheet.
- **Dynamic Type.** Every text uses a step of the Type table, and grows with the
  person's text size. At the accessibility sizes, rows grow and wrap; nothing is cut off.

### Touch sizes

The `-touch` tokens in the Sizes table and `radius.row-touch` in the Shape table are the
Remote's values. The Mac and the web use the token without `-touch`.

| What | Mac | iPhone and iPad | Token |
|---|---|---|---|
| Least hit area | 24 × 24 | **44 × 44** | `size.hit` |
| One-line row | 28 | **44** | `size.row.height-touch` |
| Two-line row (a session, #8914) | 46 | **60** | `size.row.height-two-line-touch` |
| A card's or a sheet's button | — | **44**; small **32** with a 44 hit area | `size.button.touch`, `size.button.touch-small` |
| Pill (model, level, Charge to, Reach, work ref) | — | **28**, with a 44 hit area | `size.pill.touch` |
| A page's edge | `space.xxxl` on a wide page | **16** compact, **20** regular | `space.page`, `space.page-regular` |
| Row radius | 6 | **10** | `radius.row-touch` |
| Rail (iPad) | 56, items 40 × 44 | **72**, items **60 × 56** | `size.rail.width-touch`, `size.rail.item-width-touch`, `size.rail.item-height-touch` |
| Section's list (iPad) | 290 (240–360) | **320** | `size.list.width-touch` |

In code (#9233): shared views read `Paper.Metrics.current` (`pointer` on the Mac, `touch` on
iPhone and iPad) for a row's height and radius, a pill's height and a button's size. A pill or
a small button that you press takes `paperHitArea()` inside its label, so the space round it
takes the press. A Remote page puts `paperPageEdge()` on its content. A padding is a
`Paper.Space` step, not a number of the screen's own.

### Navigation

- **iPhone (#9124, #9585):** four tabs, **Sessions, Work, Machines, More**. More lists
  Workflows, Artifacts, Connectors, Reports and Status in the
  rail's order (#8909), then Settings and All Projects. The More tab shows one dot when any
  of them needs the person. Each tab keeps its own navigation stack. There is no tab bar on
  a pushed page.
  In code (#9239): `RemotePhoneTabs` (the decisions in `PhoneTabs`); Sessions is the split
  view collapsed to its list, and a pick for another tab (`PhoneTabs.open`) goes to that
  tab's stack. More draws Artifacts and Connectors once the Remote has their pages (#9269,
  #9270).
- **iPad (#9126):** the Mac's project window in four columns: the **rail** (72; never
  hides at a regular width), the section's **list** (320), the **chat**, and the
  **inspector**. The list hides when the chat would be narrower than
  `size.chat.width-min-touch` (380). **Hide Sidebar** and **Show Sidebar** on the rail
  use the same action as ⌃⌘S. With less space, Show Sidebar opens the list over the chat.
  The list fills the available height from the top in both positions. **Home** on the
  rail opens All Projects. When the chat and the inspector cannot each have
  `size.inspector.width-min-touch` (320), the inspector opens over the chat at
  `size.inspector.overlay-width-touch` (360). The inspector takes half when it opens, each
  column keeps at least a third (#8903), and a drag stays for that window.
  In code (#9240): `RemotePadColumns` (the decisions in `PadColumns`); the chat's `PaneHost`
  puts the inspector where `PadColumns` says, and a list's row opens its page in the chat's
  column (`PlaceLink`).
- **Project badges (#9242):** Sessions and Machines use the cached counts for the project
  in view. The number is in a Paper attention ring (`SectionRailBadge`), with the count in
  the VoiceOver label. A failed read adds no badge. The app-wide Status dot is for All
  Projects, as on the Mac's Welcome rail.
- **Compact widths on iPad** (Slide Over, a third, half of an 11-inch, a narrow Stage
  Manager window) use the tab layout with the separate Search tab.
- **The project** is the title menu on each section's root. It holds the project picker
  (`ProjectPicker`), **All Projects**, **Project Settings…** and, on iPad only, Open in New
  Window. All Projects opens the view with no project (#9092): Projects, Machines and
  Status. A new pairing shows it before a project is picked.
  In code (#9241): `projectTitleMenu()` (`R/Tabs/ProjectTitleMenuView.swift`, the rules in
  `ProjectTitleMenu`) puts the project under the large title (iOS 26's `largeSubtitle` place,
  as iOS has none above it) and in the title's own menu once the title goes inline.
  On iPhone Sessions, the project picker is immediately before New (#9585).
  Open in New Window opens a scene of the whole project (#9521): the scene has a model of
  its own (`RemoteScenes`, the rules in `ProjectScenes`), so its project is on its calls.
  `RemoteNoProjectView` is the view with no project: tabs on iPhone, a sidebar on iPad.
- **A section's root lists its pages** (Work: Plan · Forge · Team, one count for each page).
  On iPad, that list is the list column. A page pushes with an inline title.
- **A link to another project's item** is accent text with ↗ and the project's name. A
  press switches the app to that project at the item, with a "Back to <project>" toast.
- **Search** searches only the project in view, with a scope bar (Sessions, Work,
  Workflows). Archived sessions come after the live ones, with an **Archived** mark. An
  archived session opens with a banner that has **Unarchive**; a message sent from its
  prompt bar unarchives it and starts a turn (#9436). There is no Archived page (#9132).
  In code (#9243): `RemotePhoneSearch` (the words and the order in `SectionSearch`, Remote's
  part). Search is at the top of the iPhone Sessions list (#9585). A compact iPad has a
  Search tab. ⌘K on an iPad lists only the project in view.

### Sessions and chat

- **Sessions is one flat list** (#9131): the Needs you card first (**one** card on a phone
  and on a compact list, then "N more"), then the sessions that need you (#9214), then pinned
  sessions (a pin mark, no header), then newest created (#9217). Rows have two lines, with "–" when the agent wrote none (#8914). A folder chip
  shows only when the project has more than one folder, on the row’s second line
  (`PaperRow` with `placeOnDetail`). A divider follows Needs you when it and the pinned
  or recent rows both have content (#9246).
- **Selection:** on iPhone a press is `selection` grey and no selection stays. On iPad the
  rail and the list keep the Mac's grey, with no accent bar (#9993).
- **Swipes** use token fills. Leading: Pin (accent), Mark as Unread. Trailing: Archive (a
  full swipe, with an Undo toast), More. Every swipe is also in the long-press menu,
  because a swipe alone cannot be found.
- **The ask foot keeps the Mac order:** links on the left (Deny, Skip, Dismiss, Later), at
  most two buttons, the primary last. When they do not fit, the buttons stack full width
  with the primary at the bottom, and the links stay on one line above them. A failed
  answer keeps the card open with "… Again". An answer from another device settles into a
  line.
- **The Now card** has one line with "Tasks n of m".
- **The session's panes.** On iPad, the inspector has the Mac's icon panes in the Mac's
  order: Files, Changes, Terminal, Browser, Exchanged, Background, Simulator, **Tasks**
  (#9094). Tasks shows a count badge when the plan changes out of view.
  pane. On iPhone, **one panes sheet** with Tasks first (then Changes, Files, Terminal,
  More) opens from the Now card's "Tasks n of m" or the panel-right button in the chat's
  bar, at the medium detent. There is no pull from the right edge.
- **The prompt bar** floats above the home indicator and rides the keyboard. On iPhone the
  mic is in the field's row, and one row of pills (model, level, Charge to with the cost
  centre, Reach) scrolls sideways; its right edge fades. Charge to and Reach open
  medium-detent sheets. `PromptPillRow` draws the scroll and trailing fade in both
  chat and New Session. Work refs have a separate row above the prompt. Each pill opens
  its item on the forge. The row scrolls sideways when it is too narrow. An Ask card is
  never under the keyboard. A message that was not
  sent shows "Not sent", Try Again and Edit.

### Sheets and Settings

- **Sheets have detents:** medium for one question, large for a form or settings. Paper's
  `raised` fill, Cancel top left, the primary top right. On iPad, a form sheet at
  `sheet-width.regular` (520) or `sheet-width.wide` (640).
  In code (#9234): `PaperSheet(title:note:busy:size:primary:)` draws this on iOS, with
  `PaperSheetSize` (`question`, `form`, `wide`) for the detents and the width; a sheet that
  keeps a bar of its own (a picker) takes `.paperSheet(_:)`.
- **Settings** uses `PaperSettingsSection` and `PaperSettingsRow` on iOS too, not a `Form`:
  inset groups in a large-detent sheet, label-step headers, a help line under each switch,
  and the locked and failed states. On iPad, Settings is at the rail's foot (⌘,): a 640
  form sheet whose groups push pages. Project Settings is in the title menu.
  In code (#9235): `RemoteSettings` in `.paperSheet(.wide)`, the `SettingsScope` groups as
  `PaperSettingsSection`, each row a `PaperSettingsLink` that pushes its page; Policy shows
  the locked state, the control plane row the failed state with Try Again.
- **New Session** (⌘N on iPad) starts in the chat column with pills, as on the Mac (#8736).
- Alerts only for what cannot be undone, as on the Mac (`.heldAlert`, not
  `confirmationDialog`).

### Work, Machines, Reports and Status (#9127)

The Mac's approved pages (#8587, #8588) at touch sizes. Each shows only the project in view:
no Project filter, no "All projects", no total over projects, no Dashboard (#8894).

- **Work:** Next with the Autopilot card, the Timeline as a list of cards in one hue with
  Show as Table, Goals and Lanes that push their detail, Deploys by environment with a
  failure card (Open Job, Try Again), Messages and Docs for the project's connectors and
  folders. On a phone, Label and Assignee fold into More.
- **Machines:** Needs you (one card on a phone, then "N more"), This project, Other machines
  (folded). The badge counts only the project's machines. + opens machine actions in Machines (#9261). A
  machine page shows its need with one fix, tiles (2 across on iPhone, 4 on iPad), only the
  project's folders (the others are a count), and Runtimes. **Offline is words and
  `cloud-off`, never red and never faded.**
- **Reports:** a locked project chip first. "By" is Folder · Runtime · Feature · Epic. On a
  phone a chart shows 14 days, a press (not a hover) shows the tip in words, and Feature and
  Epic fold into More. Velocity reads a Repo filter with the project's repos (no "All
  repositories").
- **Status:** the project group (Autopilot, Connectors, Events) and the App-wide group,
  marked "Same in every project". The daily limit for all projects is the first card of
  Runtimes and allowances.

### States on every page

- **First load:** placeholder rows in the shape of what comes, with what it reads in words.
- **Updating:** the rows stay; "Updating…" or "Last update …" over the cached data.
- **Failed update:** a banner in words that names the machine, the age of the data and Try
  Again; the last values stay. Never "Retry", never a raw error, no tab or rail badge.
- **Failed change:** the row comes back, with a toast and Try Again.
- **Empty:** an icon of 28, a title, one line in the project's words, at most one action.
- **Offline** (this device has no connection): a neutral banner, not a failure; the page
  stays with its age. An action that needs the connection says so in words when pressed.

### Keyboard on iPad

A hardware keyboard gets the Mac's keys (the Keyboard table above): ⌘1–⌘8, ⌃⇥, ⌥⌘1–⌥⌘8,
⌥⌘0, ⌃⌘S, ⌥1–⌥9, ⌘N, ⌘K, ⌘F, ⌥⌘F and ⌘,. They are in the iPadOS 26 menu bar and in the
list that shows while ⌘ is held.

### Only on iOS

Widgets, the Live Activity, notification actions, the pairing scan and full-screen covers
are the Remote's own. Widgets and the Live Activity follow the project in view (#9129).

## Components

Use the standard component for each need. Use Paper tokens when you style it.
If you need a new component, add it to the shared design system, list it here,
and explain the need in the pull request.

The table is made from `design/components.json` by `scripts/design.sh gen`: change the file,
not the table. Swift file paths start at `Shared/UI` and web file paths at `Web/src/views`
unless given in full. An entry with no file uses a platform control. The tier is the
parity tier (#2796).

`scripts/lint.sh design-tokens` (`scripts/check-design-tokens.py`) allows only the standard
components (#8628). The `lint` block of `design/components.json` gives each rule's allow-list:
a button style that is not a Paper one, a toggle style that is not `.switch`, a
`.confirmationDialog` (use `.heldAlert`), a literal `.opacity(` on a colour, and a raw web
`<dialog>` (use `Modal` or `Alerts`). The files that draw a standard component are not checked.
`design/lint-baseline.json` holds the uses that `main` had, as a count per file and rule, and the
count only goes down: CI fails when a count goes up or a new file has one, and when a count goes
down, until you lower it in the same pull request with `scripts/lint.sh --baseline design-tokens`.
Each child of #8607 lowers it for what it moves. A `design-token-ignore <rule>: <reason>` comment
lets one use through.

<!-- design.sh gen: components -->
| Component | For | Mac and Remote | Web | States | Tier |
|---|---|---|---|---|---|
| Button | An action. | `paper` (`PaperControls.swift`). SwiftUI `Button` with `.buttonStyle(.paper)`. On the Mac (#8720): 24 high, `radius.control` 7, a 1 pt `rule`; small 20 in a row, large 28 only for an empty state's one way forward; `.paperBusy(isOn, verb: "Adding…")` while it works. | `button` (`Web/src/styles/base.css`). Native `<button>` with the shared button styles. See `Ask.tsx` and `Cards.tsx`. | normal, hover, pressed, disabled, focused | Core |
| Primary button | The primary action: at most one in a place, and it is last. | `paperProminent` (`PaperControls.swift`). `.buttonStyle(.paperProminent)`. On the Mac (#8720): the `accent` fill with `on-accent` words, semibold. | `button.prominent` (`Web/src/styles/base.css`). `<button class="prominent">`. | normal, hover, pressed, disabled, focused | Core |
| Destructive button | An action that removes or deletes: Remove, Delete, Start a New Lock. | `paper` (`PaperControls.swift`). `Button(role: .destructive)` with `.buttonStyle(.paper)`. On the Mac (#8720): `tint.failure` words, an icon only when it helps (`trash-2`), never a red fill. | Not yet: the port epic of #8718. | normal, disabled | Mac only |
| Link | The ways to say no or not now, help, navigation, or showing more in a line of text. It never starts work. | `AskDecline` (`Chat/AskCard.swift`). `AskDecline(title, action:)` for a way to say no or not now on a card or a sheet's foot: `accent` words, no edge, underline on hover (#8720). A SwiftUI `Link` for a URL, or `.paperLink()` (`PaperControls.swift`) on a `Button` with a local action in a line of text. On iOS it is a borderless button in the tint. | `button.link` (`Web/src/styles/status-marks.css`). An anchor for a URL, or `<button class="link">` for a local action. | normal, disabled, focused | Core |
| Icon button | A compact action with an icon and an accessible name. | `PaperIconButton` (`PaperControls.swift`). `PaperIconButton(title, icon:, shortcut:, isOn:)`: a label and a help tag with its key. `.paperIconButton()` on an icon-only button with its own label; `.paperIconButton(.borderless)` for the native borderless treatment; `.paperIconButton(.inField)` for a glyph in a field, chip or tab. On the Mac: icon 16 in 28 × 28 (24 small), `wash` on hover, `selection` pressed or on (#8721). | `button.icon` (`Web/src/styles/status-marks.css`). `<button class="icon">` with an `Icon` and an `aria-label`. | normal, hover, pressed, disabled, focused | Core |
| Menu and split button | A choice of actions under one button (Later ▾), or the primary action with its other forms (Approve ▸ Approve for This Session). | `PaperSplitButton` (`PaperControls.swift`). `Menu { … } label: { PaperMenuLabel("Later") }.paperMenu()` for a menu button: the words and a `chevron-down` of 12. `PaperSplitButton(title, menuLabel:, action:) { … }` for a split button: one accent fill with a rule between the parts (#8720). | Not yet: the port epic of #8718. | menu, split | Mac only |
| Card button | A button whose label wraps. | `paperCard` (`PaperControls.swift`). `.buttonStyle(.paperCard)`, or `.paperProminentCard` for the primary action. | `button` (`Web/src/styles/base.css`). The same `<button>`: its label wraps. | normal, hover, pressed, disabled, focused | Core |
| Row | One item in a list (#8583): a session, folder, request, page, machine, work item or inspector row, in the sidebars and the settings rails too. It takes the place of `.paperRow()` and `PaperSelectionRow`. | `PaperRow` (`PaperRow.swift`). `PaperRow(title, icon:, tint:, time:)`, or `lead:` and `trailing:` views of its own. `dot:` and `.paperRowDots()` (a quiet row: the title on the left and the 8 pt `PaperRowDot` on the right, with `pullRequest:` one pull request icon between them, #9943; the rest in the help tag; `PaperRowSkeleton` while it loads; `QuietNeedRow` for a Needs-you row; flag `dot-rows`, #9832; the Remote too, #9838, with the help tag's words above the long-press menu), `.paperRowSelected()`, `.paperRowDropTarget()`, `.paperRowMatch(words)` (a search, #8739) and `.paperRowTree(depth:isOpen:)` (a tree: 16 a level and a chevron, the inspector's Files and Changes, #8748) from the list; `size: .reading` for a page's list (#8722). The Remote keeps `.paperRow()` and `PaperSelectionRow` (`Paper.swift`, `PaperControls.swift`) until the port epic of #8718. | `SessionRow` (`SessionRow.tsx`). Reuse `SessionRow` for sessions (`chosen` marks the chosen row) and `RequestRow` (`RequestRow.tsx`) for requests, until the port epic of #8718. With the flag `dot-rows` (#9839): `QuietRow` (`Web/src/views/QuietRow.tsx`), the title on the left and `RowDotMark` (8 px, `.row-dot`) on the right, with `pull:` one `PullMark` between them, or `icon:` a grey icon and the title; the rest in its `title`. `QuietSessionRow`, and `quiet` on `RequestRow`, `ApprovalRow`, `FailedWorkflowRow`, `WorkflowRow` and `MachineRow`, draw it; the dot is `Web/src/model/rowDot.ts`. | normal, hover, selected, selected, window behind, unread, place and marks, needs you, indented, drop target, machine offline, folder missing, search match, reading size | Mac + web |
| Group header | The header of a group of rows in a list (#8722): a project, a folder, a smart group, Needs you. | `PaperGroupHeader` (`PaperRow.swift`). `PaperGroupHeader(title, kind:, isExpanded:, count:)`; `PaperGroupHeader.gap` between groups. | Not yet: the port epic of #8718. | project, folder, smart group, needs you, folded, folded, needs you, hover, pinned, machine offline, folder missing, drop target, focused | Mac only |
| Request card | A question or an approval. | `AskCard` (`Chat/AskCard.swift`). `size: .sidebar` at the top of the sidebar (#8611). In Mac project Sessions with `dot-rows`, Needs you uses a `PaperRow` with the title and a yellow dot on the right. The row opens the card, and its context menu has the actions. Ways to say no are `AskDecline` links on the left; the primary button is last. On the Mac (#8723): `askKind(.notice(_:))` for a Notice, `askAnswer(_:)` for answering, a failed answer and answered elsewhere, `askVoiceOverActions(_:)`, and `AskCode` for a code to compare. | `Ask` (`Ask.tsx`). See the question and approval cards in `Cards.tsx`. | waiting, answered, inert | Core |
| Section | A group of fields or rows with a heading. | SwiftUI `Section` in a `Form` or `List`. See `SignIn/SignInsSection.swift`. | `.section-head` (`Web/src/styles/status-marks.css`). A labelled `<section>` with a `.section-head` heading. See `MachineSetup.tsx`. | normal | Core |
| Switch | One setting that is on or off. | SwiftUI `Toggle` with `.toggleStyle(.switch)` and its label shown (on the Remote, the default style): one setting that applies at once. `.toggleStyle(.checkbox)` to pick items in a list. On a settings page, `PaperSettingsRow` (below). See the On hold switch in `Work/WorkTimelineView.swift`. | `.switch-row` (`Web/src/styles/sheets.css`). `<label class="switch-row"><input type="checkbox" role="switch">` and the label's words, drawn as a track and a knob, the accent when it is on (#8020). See `WorkTimeline.tsx`. | on, off, disabled | Core |
| Picker | One choice from a set: a menu, a radio group or a segmented control. | `ProjectPicker` (`ProjectPicker.swift`). SwiftUI `Picker` for a set of choices; `.pickerStyle(.radioGroup)` for 2–5 choices that need words; `.pickerStyle(.segmented)`, at most one in a toolbar. `ProjectPicker` only in Folder Settings ▸ Move…. | `MachinePicker` (`MachinePicker.tsx`). A labelled `<select>` for a set of choices. Reuse `MachinePicker` for machines and `ProjectModal` for projects (`ProjectPicker.tsx`). | normal, disabled | Core |
| Field | Words or a value that the person types, or a search. | A labelled SwiftUI `TextField`, `SecureField` or `TextEditor`: 26 high, the label always shown, checked on blur or on the primary. `.searchable` for a search field. | `class="field"` (`Cards.tsx`). A labelled native `<input>` or `<textarea>` in a `<label class="field">`; `base.css` draws it. | normal, focused, disabled, failure | Core |
| Popover | More about one thing, next to it: a machine chip, a meter. | `paperPopover` (`PopoverAndHelpTag.swift`). `.paperPopover(isPresented:) { … }` in place of a bare `.popover` (#8724): `raised`, `space.l` padding; at most one primary, never a form of more than 2 fields (then it is a sheet). | Not yet: the port epic of #8718. | open | Mac only |
| Help tag | The name, the key and why it is off, for every icon-only control and every off control. | `helpTag` (`PopoverAndHelpTag.swift`). `.helpTag(name, key:, off:)`, the system's tool tip: "Archive (⌘⌫)", with the reason on a second line (#8724). | Not yet: the port epic of #8718. | normal | Mac only |
| Sheet | A form or a choice over the window. | `PaperSheet` (`PaperControls.swift`). On the Mac, a sentence-case title (action + object), content, a sheet note when there is one (`note:`), and one footer: a link on the left (`link:`), Cancel, then the primary. Return is the primary, Esc and ⌘. Cancel. Busy (`busy:` and `.paperBusy` on the primary), failed (a failure note, the choices stay, the primary says Try Again) and warning (a warning note, the primary says what will happen). `Paper.SheetWidth` for the width: `narrow` 420, `regular` 520, `wide` 640, and `settings` 820 for a sheet with a rail. On iPhone and iPad (#9234), the platform's sheet: an inline title, Cancel top left and the primary top right (`primary:` with `PaperSheetPrimary`), the note and the link at the foot, and `size:` (`PaperSheetSize`): `question` opens at the medium detent, `form` and `wide` at the large one, a form sheet of 520 or 640 on iPad. A Remote sheet with a bar of its own takes `.paperSheet(_:)` for the same detents and widths. | `dialog` (`Web/src/styles/sheets.css`). The shared web dialog styles. | open, busy, failed, warning | Core |
| Alert | A message that stops the person until they answer. | `heldAlert` (`HeldAlert.swift`). `.heldAlert`, which uses SwiftUI's native alert. | `Alerts` (`MessageKinds.tsx`). `Alerts` and `ask`, which use a native `<dialog>`. | open | Core |
| Banner | A message about a whole pane. | `PaneBanner` (`Messages.swift`). On the Mac (#8724): the 3 pt state edge and one of the tones (failure, warning, needs you as the only yellow, info, success) or busy; only info has a ×. | `MessageBanner` (`MessageKinds.tsx`). | info, success, warning, failure, busy | Core |
| Field note | A message about one field. | `FieldNote` (`Messages.swift`). | `FieldNote` (`MessageKinds.tsx`). Give the note an ID and use the [screen reader rules](#screen-readers) below. | info, warning, failure | Core |
| Sheet note | A message about a sheet's or a card's action. | `SheetNote` (`Messages.swift`). | `.sheet-note` (`Web/src/styles/sheets.css`). `.sheet-note` in the sheet. See `AddMachineDialog.tsx`. | info, warning, failure | Core |
| Toast | A short message that goes away by itself. | `Toast` (`Messages.swift`). A success goes after 4 seconds, a toast with Undo (`undo: true`) after 8, and a failure stays until it is closed. | `Toasts` (`MessageKinds.tsx`). | info, success, failure | Core |
| Empty state | A pane or a list with nothing in it. | `ContentUnavailableView` (`PaperIcon.swift`). `ContentUnavailableView` with the shared `icon:` initializer. | `.chat.empty` (`Web/src/styles/chat.css`). The `.chat.empty` pattern for an empty pane (see `Review.tsx`). Reuse `EmptyFolders` for the folder list (`NewFolder.tsx`). | empty | Core |
| Loading | Data that is not here yet. See [Loading and failed reads](#loading-and-failed-reads). | `WorkPlaceholderRows` (`Work/WorkListStates.swift`). `WorkPlaceholderRows` for a list's first load; a centered `ProgressView` with "Loading…" for a whole page; `SyncedSpinner` (`SyncedSpinner.swift`) for a working mark. | `.spinner` (`Web/src/theme/paper.css`). `<span class="spinner">` beside the words. | first load, refresh | Core |
| Last update | How fresh a page's data is. See [How fresh the data is](#how-fresh-the-data-is). | `LastUpdateText` (`LastUpdateText.swift`). | `LastUpdate` (`LastUpdate.tsx`). `HeadWithUpdate` for a page's heading. | just now, minutes, hours, days | Core |
| Chip | A short tag on a row: a label, a state or a count. | `PageChip` (`UserScope/PageParts.swift`). A filter chip with its count. | `.chip` (`Web/src/styles/columns.css`). `<span class="chip">`. | normal, attention | Core |
| Machine project choices | The projects a machine gets. | `MachineProjectsSection` (`MachineProjectsSection.swift`). In the New machine and Warm pool forms, with native checkboxes and `LastUpdateText`. New Machine also has a name filter and shows up to eight project rows at a time. Press Return in the filter to select or clear a single available match. | `ProjectChoices` (`NewMachineSheet.tsx`). In the New Machine sheet (#7625): a name filter, pages of eight, and Return selects or clears the one available match. | normal, filtered | Mac + web |
| Stored file preview | A file that the project keeps. | `StoredArtifactPreview` (`Page/StoredArtifactPreview.swift`). On Mac and Remote, the document and image views, system PDF view, and selectable text. For other formats, it shows a message that tells the user to save the file. | The web preview is #8790. | document, image, PDF, text, other | Core |
| Settings section | A group of settings with a heading, on a settings page. | `PaperSettingsSection` (`PaperSettings.swift`). In place of `Form` + `Section` on a settings page (#8725): a sentence-case header, the rows on one raised card with a rule between them, and a note under it. The Remote draws it too (#9235): inset groups in a large-detent sheet, rows at the touch height. The tier stays Mac until the web has one (the port epic of #8718). | Not yet: the port epic of #8718. | normal | Mac only |
| Settings row | One setting: the label on the left, a help line under it, the control on the right. | `PaperSettingsRow` (`PaperSettings.swift`). A switch (`isOn:`), a checkbox before the words (`checked:`), a radio group or a segmented control (`selection:` and `style:`), or a control of your own. `PaperSettingState`: locked (a lock and who set it), saving (a spinner after the control), failed (the caller puts the value back, and a field note says why). `PaperSettingsLink(label, icon:, help:, value:, state:)` for a row that opens a page: the words, a short value and a chevron (#9235). On iPhone and iPad (#9235), the row is 44 high, a checkbox is a ticked `square` and a radio group is a menu. The tier stays Mac until the web has one (the port epic of #8718). | Not yet: the port epic of #8718. | off, on, focused, locked, saving, failed, checkbox, radio group, segmented | Mac only |
| Toolbar | The window's actions, as icon buttons in the unified toolbar. | `paperToolbarButton` (`PaperControls.swift`). `.paperToolbarButton(isOn:)` on each icon button and `.paperToolbarBackground()` on its `ToolbarItem` (#8866). Keep `Image(toolbarIcon:)` for the icon. A split menu, a picker, the sidebar button and a button with words keep the system's look. | Not yet: the port epic of #8718. | normal, on | Mac only |
| Notice or transcript row | One entry in a chat. | `TranscriptRow` (`Chat/TranscriptRows.swift`). `TranscriptRow` and `TurnView`. | `EntryRow` (`chat/Rows.tsx`). `EntryRow` and `TurnView`. | normal, working, failure | Core |
| Start in picker | Where a new session in a project's window starts (#8746): the folder pill, and its list of the project's folders and the machines that have them. | `StartInList` (`Chat/StartInPicker.swift`). `StartInPillLabel` in the prompt bar's tools, `StartInList` in its popover (⌃⌘P). The App's `StartInPill` gives them the window's project; `StartIn` (AgentsKitCore) groups the folders and says the words. | Not yet: the port epic of #8741. | one place, pill, narrow, open | Mac only |
| Chat line | A tool call, its result, a diff or a plan in the chat, on the approved design (#8582). | `ResultWell` (`Chat/ChatLineViews.swift`). On the Mac (#8743): a run's counts by kind and "Failed:" with the exit code (`TranscriptRow`), the `ResultWell` of 260, the `ChatDiff` box folded at 40 lines and the plan's `PlanSteps`. | Not yet: the port epic of #8741. | tool run, failed call, result well, diff, plan | Mac only |
| Stat tile | One figure on a page (#8770): Reports, a machine page, Status. A key, the value and a detail. | `StatTile` (`PageFigures.swift`). `StatTile(key:value:detail:)`: the value 22, semibold, tabular figures; VoiceOver reads it as one sentence (`StatTileWords`, AgentsKitCore). Put tiles in a `StatTileGrid`: one line, 2 across under 860 pt. On Remote, Reports use one column at accessibility sizes. | Not yet: the port epic of #8769. | one line, two across | Mac only |
| Bar chart | The one bar chart shape on a page (#8770): one series over days, weeks or items. | `BarChart` (`PageFigures.swift`). `BarChart(BarSeries, format:)`: `chart.1` bars, a 2 pt gap, `radius.bar`, a dashed average or P85 rule with its value, a tip on hover, ← → between bars, and Show as Table (⌥⌘T while it has focus). One VoiceOver element with a summary; each bar a child. With `selection:` a click picks a bar, drawn with an accent outline, so the page's tiles can show it (#8773); a second click puts it down. On Remote, tap a bar to select it and show its tip. Show as Table is a button. | Not yet: the port epic of #8769. | average, P85, tip, table, picked | Mac only |
| Report project chip | The window's project, locked, first in a report's filter bar (#8588, #8773): the report counts only that project. | `ReportProjectChip` (`ReportParts.swift`). `ReportProjectChip(name:)`: a pill with the folder icon, the name and a lock; its help tag says another project's reports are in its own window. `ReportHead(title:scope:)` is a report's title and scope line. On Remote, choose another project from the project menu. | Not yet: the port epic of #8769. | locked | Mac only |
| Project achievement card | One achievement in a project report (#8773, #9264). | `ProjectAchievementCard` (`Achievements/ProjectAchievementCard.swift`). Shows the earned date or how to earn the achievement. Remote uses one column on iPhone and at accessibility sizes. | Not yet: the web port of #8769. | earned, unearned | Mac only |
| Stacked bar chart | A total made of up to 3 parts over days or hours (#8772): the Tokens chart of Reports ▸ Cost (Input, Output, Cache writes). | `StackedBarChart` (`PageFigures.swift`). `StackedBarChart(StackedBarSeries)`: `chart.1`–`chart.3` stacked, a 2 pt gap, `radius.bar`, a legend above (`chart.3` is under 3:1 on light paper), a tip with each part, ← → between bars, and Show as Table (⌥⌘T while it has focus). No rule. One VoiceOver element with a summary; each part a child. | Not yet: the port epic of #8769. | legend, tip, table | Mac only |
| Allowance meter | How much of an allowance is used and what is left (#8770): a plan window, a daily limit. | `AllowanceMeter` (`PageFigures.swift`). `AllowanceMeter(AllowanceMeterWords)`: it fills with what is used, and the words say what is left. The accent, `tint.warning` from 80 %, `tint.failure` when out, always with an icon and words. The name is above its meter, or beside it when the window says it is 860 pt or wider (`windowIsNarrow`, #8775). | Not yet: the port epic of #8769. | normal, nearly out, out, beside | Mac only |
| Page states | The states of every page (#8775): Machines, Reports and Status. The first load, a refresh, an offline machine, empty. | `PageFirstLoad` (`PageStates.swift`). `PageFirstLoad(.rows \| .tiles(n) \| .bars, reading:)`: the shape of what comes, with "Reading 7 of 12 machines…". `PageUpdating(machines:)`: the rows or bars stay, "Updating…". A failed update is `ChartReadFailureBanner` (Try Again, the last values with their age, no rail badge). `MissingMachinesStrip`: a warning strip, "Without gpu-01: it is offline. The chart has 3 of 4 machines." `PageEmpty`: an icon of 28, a title, one line, at most one action. Words in `PageStateWords` (AgentsKitCore). Remote Reports use the first-load shapes, updating, Try Again, empty and offline states. | Not yet: the port epic of #8769. | first load rows, first load tiles, first load bars, updating, offline machine, empty | Mac only |
<!-- /design.sh gen -->

### Approved components (#8585)

The table above is the approved one (#8726): each row names the Mac component that the
redesign built (#8720–#8725, #8866). The Mac draws only this look (#8727). Use them so:

- **Mac first.** A row with the tier Mac only, or a Remote or web cell that says "Not yet",
  is the port epic's work (#8560). Until then the Remote keeps `.paperRow()` and
  `PaperSelectionRow`, and the web keeps what its cell names.
- **One component for each kind of thing.** A list's item is a `PaperRow`, a group's head a
  `PaperGroupHeader`, every request and notice an `AskCard`, every settings group a
  `PaperSettingsSection`. Do not draw your own in a feature.
- **The rules for each are below:** [Buttons](#buttons-approved-8585),
  [Controls](#controls-approved-8585), [Rows and group headers](#rows-and-group-headers-approved-8583),
  [Cards](#cards-approved-8581) and [Sheets and settings](#sheets-and-settings-approved-8585).
- **The pages' figures (#8584):** the stat tile, the bar chart and the allowance meter are
  `StatTile`, `BarChart` and `AllowanceMeter` (#8770, `Shared/UI/PageFigures.swift`), with
  their rows in the table above. Machines, Reports and Status use them; they draw no figure of
  their own.

### Buttons (Approved, #8585)

| Kind | Anatomy | Use |
|---|---|---|
| Standard `.paper` | 24 high, `radius.control` 7, padding 0 × 10, `supporting`, `raised`, 1 pt `rule` | Every action that is not the primary. |
| Primary `.paperProminent` | The same size, `accent` fill, `on-accent` words, semibold | At most one in a place; it is last. |
| Destructive | `tint.failure` words; an icon only when it helps (`trash-2`); never a red fill | Remove, Delete, Start a New Lock. |
| Menu | Words + `chevron-down` 12 | Later ▾, a choice of answers. |
| Split | Primary + menu, a rule between | Approve ▸ Approve for This Session. |
| Link | `accent` words, no edge, underline on hover | The ways to say no or not now, help, "Show all". |
| Icon only `PaperIconButton` | Icon 16 in 28 × 28 (24 in a row), `secondary`; hover `wash`, pressed `selection`; a toggle that is on: `selection` + `accent` icon | The toolbar, a row's hover controls. A label, and a help tag with its key. |
| Card `.paperCard` | `radius.card` 10, the words wrap | An option row in a question. |

- **States:** normal, hover (`wash`), pressed (`selection`), focused (the focus ring), off
  (the reason in the help tag), busy (a spinner of 12 and the verb, "Adding…"; the width
  stays; the other buttons are off).
- **Sizes:** regular 24; small 20 in a row, a table or a strip; large 28 only for an empty
  state's one way forward. A hit area of 24 × 24 or more. With a large text size a button
  grows; its words are never cut.
- **Order:** links on the left; at most two buttons on the right; the primary last. In a
  sheet: Cancel, then the primary.
- **Built on the Mac (#8720):** `.paper`, `.paperProminent` and the
  card styles draw this look on the Mac (`PaperSharpenedButton`,
  `Shared/UI/PaperControls.swift`); `Menu { … } label: { PaperMenuLabel("Later") }.paperMenu()`;
  `PaperSplitButton`; `.paperBusy(isOn, verb: "Adding…")`; `AskDecline` underlines on hover.
  The Mac's gallery draws the sharpened look; the Remote's draws today's until the port epic.
- **Icon buttons built on the Mac (#8721):** `.paperIconButton()` draws
  `PaperIconButtonStyle` on the Mac, so every icon-only button in a pane, a strip or a
  row's hover controls takes this look; `.paperIconButton(isOn:)` is a toggle. A new one is
  `PaperIconButton("Reload", icon: "arrow.clockwise", shortcut: KeyboardShortcut("r"))`, with its
  label and the help tag "Reload (⌘R)". A glyph in a field, a chip, a tab or a picture keeps
  the plain look with `.paperIconButton(.inField)`.
- **The window toolbar's icon buttons (#8866):** `.paperToolbarButton(isOn:)`
  on each toolbar button draws `PaperIconButtonStyle`, icon only, and `.paperToolbarBackground()` on
  its `ToolbarItem` or `ToolbarItemGroup` takes away the system's shared glass under it. Keep
  `Image(toolbarIcon:)` for the icon. A split
  menu (New), a picker, the system's sidebar button and a button with words keep the system's look.

### Controls (Approved, #8585)

- **Switch** (`Toggle` + `.switch`, label shown, #8617): one setting that applies at once.
  Label on the left, a help line under it, the switch on the right. States: off, on,
  focused, locked (a lock and who set it: "Set by the policy of Acme"), saving (a spinner
  after it), failed (it goes back, and a field note says why).
- **Checkbox** (`.checkbox`): to pick items in a list. **Radio group**: one of 2–5 choices
  that need words. **Segmented**: at most one in a toolbar.
- **Built on the Mac (#8725):** `PaperSettingsSection` and `PaperSettingsRow`
  (`Shared/UI/PaperSettings.swift`) draw a settings page's groups and rows: a switch, a
  checkbox, a radio group or a segmented control, each with a `PaperSettingState` (locked,
  saving, failed). The settings epic moves Settings to them.
- **Field:** 26 high, the label always shown, checked on blur or on the primary; a failed
  field has the failure edge and a field note.
- **Menus** are the system's own. An item that cannot run is off, not hidden.
- **Popover:** level 1, at most one primary, never more than 2 fields. On the Mac,
  `.paperPopover` (`Shared/UI/PopoverAndHelpTag.swift`, #8724) puts the content on `raised`
  with `space.l` padding; the system draws the arrow, the shadow and the motion.
- **Help tag:** the system's tool tip. Every icon-only control and every off control has
  one: its name, its key, and why it is off. On the Mac, `.helpTag(name, key:, off:)`
  writes "Archive (⌘⌫)", with the reason on a second line.

### Rows and group headers (Approved, #8583)

**`PaperRow`** is every row in a list: session, folder, request, For review, page, machine,
work item, inspector rows.

- `row.height` 28 (one line) or `row.height-two-line` 46; `radius.row` 6; padding `space.s`.
- Lead mark 16. Title `supporting` (semibold when unread). Place `fine` tertiary, at most
  40 % of the line. Marks 12 tertiary, at most 3. Time `fine` tertiary, never cut. An indent
  is 16 a level, at most 3 levels.
- **Sidebar session rows are one line.** Only a row that waits on you, a move, a failed
  action or a search match in the text has a second line. "What it said" goes to the help
  tag and the folder page.
- **States:** hover `wash`; selected `selection` only, with no accent bar (#9993); drop target a 2 pt accent line, no fill; an offline machine `cloud-off`
  + words in tertiary (no opacity, no red); a missing folder `folder-x` + "Folder is
  missing".
- **Reading size** (the folder page's agent list, Work item rows): 46 or more, title
  `reading`, up to 2 lines of what it said, chips on line 3, at most 760 wide.
- **Work item row (#8584):** the forge glyph in its `forge.*` colour, the title and at most
  3 label chips; line 2 the facts and the cost; on the right at most 3 marks (who waits,
  the only yellow; checks; the review word).
- **Machine row (#8584):** a second line only when it needs you, is being made, or failed.

**`PaperGroupHeader`:** 28 pt, `label` step, a chevron of 12 in the lead column, the count
on the right, 8 pt between groups, sentence case. Projects in `ink`; folders and smart
groups in `secondary`; Needs you in `tint.attention`, the only yellow header. On hover:
New Session (+) and the folder menu (…). Folded: its contents on one line ("1 working · 1
unread").

**Search** filters in place: a match is semibold on `well` with a 2 pt accent line under
it; a text match gets a second line; counts say "2 of 15"; archived matches fold at the
end; "More matches on …"; no match is `ContentUnavailableView` and names an offline machine
that was not searched.

**Drag and drop:** reorder pins; a drop on the "Drop here to pin" line at the list's top pins; files go to the drop box; a folder
from Finder is added to the project. The dragged row lifts (level 1); a 2 pt insertion
line and a note line say what the drop does.

**Menus:** groups in the order open · state · how it shows · organise · archive · files.
Mark as Unread for every session. A folder's "Export Sessions…", "Import Sessions…" and
"Archive Folder" are in its Folder Settings (#9131).

### Cards (Approved, #8581)

**One card, `AskCard`,** for every request and notice: the 7 sidebar cards (join,
sign-in, machine lock and recovery key, secret offer, channel link, cap reached,
achievement) and the chat's asks (question, permission, approval, archive ask, form,
hand-off, sandbox and policy stops).

- **Two sizes:** compact in the sidebar (274 at `sidebar.width` 290, `space.m` inside,
  title `supporting` semibold) and full in the chat (up to 760, `space.l` inside, title
  `reading` semibold). `radius.card` 10, `raised` + `rule`, no shadow, the 3 pt state edge
  (see [Edges](#edges)).
- **Two kinds:** **Ask** (edge `tint.attention`, counts in the Sessions and Dock badges)
  and **Notice** (edge `rule`, the icon in its own tint, never counts). Cap reached and
  the achievement are Notices.
- **One foot:** Deny / Skip / Dismiss / Cancel, then Later ▾, as links on the left; at
  most two buttons on the right, the primary last. On a secret offer, Keep Yours is the
  primary.
- **Five states:** loaded; answering (spinner + verb); failed answer (a sheet note above
  the foot); answered elsewhere (a settled line for 4 s, then it leaves); dismissed or
  answered here (a toast, Undo for a dismiss). In the chat an answer becomes a Line.
- **VoiceOver:** the state first, then title, source and body; actions as custom actions;
  codes spelt out.
- **Needs you:** at most 3 cards (1 on a phone); the rest fold under "N more requests".
- **Built on the Mac (#8723):** `AskCard` draws this look on the Mac: `size: .sidebar` is the compact size; `.askKind(.notice(.failure))` makes
  a Notice; `.askAnswer(.answering(verb:))`, `.failed(_:)` and `.answeredElsewhere(_:)`
  (with `onSettled`, which takes the card away after 4 s) are the states; answered here
  and dismissed are a `Toast`. `.askVoiceOverActions(_:)` gives the rotor the foot's
  actions; `AskCode` is a code to compare. The gallery's sharpened Request card pictures
  show each size, kind and state. The sidebar cards and the chat's asks move to it in #8559
  and the chat epic.

The Get started card uses `ChecklistRow` for each setup step in the Mac welcome window.

### Chat (Approved, #8582, #8586)

The five families stay: **Strip, Line, Object, Ask, Now**.

| Part | Rule |
|---|---|
| Column | Centred, at most `reading.width` 760, `space.xl` at each side. A table or a code well can reach into the margins (#3895). |
| Prose | `reading`, line 1.5, the reading spacing. 14 between the parts of a turn; `space.xxl` and a `rule` between turns. |
| Motion | Nothing in the transcript moves except the spinner and `motion.quick` on hover. A fold opens with no animation (#5189). |
| Your message | Not a card: a `well` at the right, `radius.card` 10, `space.m`, at most 600 wide, a meta line under it. States: sent; sending (dashed); **not sent** (`line.failure` edge, the reason, Try Again, Edit); queued (Send Now, Edit, Remove). |
| Agent reply | Prose on the ground. "From the app" and other agents' messages are named. Streaming has no caret, no blink, no fade-in; the Now card says "Writing a reply". |
| Tool calls | Lines. A run shows counts by kind and a spinner while it runs. A failure says "Failed:" in red with the exit code. Results open in a `well` of one height, **260**, with "Show all N lines" and Open in Terminal. Labels "Input" and "Output". |
| Diff | A raised box with a rule; its head has the path, +N −N and Open in Changes. Each line has a + or − sign as well as the `diff.*` colours. It folds after **40 lines**. |
| Plan | A Line that opens to its steps; each step has an icon and a word for its state. |
| Artifacts, Turn changes | Objects: preview 44, name, kind, ⋯. A gone file shows `file-x` and words. |
| Events and errors | A Line with a bold head, a quiet detail and one action. A runtime note has the head "Note". Sandbox and policy stops are full-size Ask cards. |
| Strips | One at a time, under the toolbar, an orange icon, words, at most 2 buttons and "+N more". A Strip never pushes the transcript. Cost and allowance stops are Strips. |
| Turn | The head is your message and "#n · time" (a VoiceOver heading). A foot line shows the ending, the time it took, the steps and the changes, with no cost. The live turn has no foot. |
| Now card | On `ground` with a rule, one line. It opens to leases, background jobs and the plan's current step. Only "Waiting for you" is yellow. |
| Prompt bar | Level 1, `radius.floating` 16, 760 wide, the field `reading`. Tools: Attach, model, level, folder pill, context meter, Dictate, Send. While the agent works: Stop (⌘.) and a Queue pill. Suggestions (`/`, `@`) are a level-1 list of 28 pt rows. Attachment chips: `well`, 28 high, a labelled Remove, uploading and failed states. Refusal notes have an icon and no fill. |
| Long | Load Steps, the find bar (⌘F, level 1), Go to the End (level 1). |
| Inspector | "Inspector". 8 icon-only panes with labels and ⌥⌘1–⌥⌘8. Every pane uses `PaperRow` and the standard loading, empty and failed states. Changes has Previous Change / Next Change in words. |

### Pages (Approved, #8584, #8587, #8588)

- **Page head:** a scope line, the range, Last update. Reports carry a locked project chip
  first in the filter bar.
- **Stat tile:** a key, the value (22, semibold, tabular figures), a detail. VoiceOver
  reads "This month, $612, 30 days, Nov 6 to Dec 5". Tiles go 2 across under 860 pt.
- **Bar chart (one shape):** `chart.1`, a 2 pt gap, `radius.bar`, a dashed average or P85
  rule with its value written on it, a hover tip, and **Show as Table** on every chart. One
  element with a summary for VoiceOver; each bar is a child.
- **Tokens chart:** stacked `chart.1`–`chart.3` with a legend and Show as Table (`chart.3`
  is under 3:1 in light); cache reads as words.
- **Timeline:** one hue (`chart.1`), one band per goal: solid for closed children, outline
  for open ones, a dashed forecast; the Now line in the accent. Under 860 pt, a list of
  cards.
- **Allowance meter:** it fills with what is used, and the words say what is left. `accent`,
  `tint.warning` from 80 %, `tint.failure` when out, always with an icon and words.
- **Connector row:** a health icon, the name and its kind, the health line, one action.
  On the Mac (#9290): `MCPHealthRow` (`Shared/UI`) with `MCPHealthMark` on the project's
  Connectors and Your connectors. The icon is green when it works, orange when it does not
  answer or is signed out, yellow (`attention`) when it needs a secret, a turning ring while
  it is checked, and a dashed circle when it is not started. The one action is Try Again,
  Set Secret…, Sign In… or Open (approval); the levels are the help tag.
- **Secret row:** the name, its description or where it is, and which projects used it
  ("Used by shop and ops", "Not used by a session", #9290), from the sessions that read it.
- **Need card:** the Ask card on top of the machine page, one fix, and the working, failed
  and settled states. On the Mac (#8771): `MachineNeedCard` (AgentsKitCore) says the fix of
  each need; a project window's machine page has the card, the tiles CPU, Memory, Disk (with
  its meter) and Working, "Folders of shop on this machine" with the `ProjectOnlyChip`, and
  Runtimes with "Same in every window". Other projects' folders are not counted there.
- **Autopilot card:** On · High only · Off, and Paused. **Next** rows: place, title,
  detail, the state with its reason, at most one fix.
- **States on every page:** refreshing (the rows or bars stay, "Updating…", "Reading 7 of
  12 machines…"); first load (the shape of 6 rows, tiles or bars); a failed update (a
  banner with Try Again, the last values stay with their age, no rail badge); an offline
  machine (a warning strip that says what is missing); empty (an icon of 28, a title, one
  line in the project's words, at most one action). On the Mac (#8775) they are the Page
  states parts in `PageStates.swift`.
- **Narrow window (under 860 pt):** a project's window sets `windowIsNarrow`; stat tiles go
  2 across and each allowance's name is above its meter (beside it when wider).

### Sheets and settings (Approved, #8585)

- **Sheet** (`PaperSheet`): `raised`, `radius.floating`, over
  the dimmed window (`scrim`), with the system's motion. Widths `narrow` 420, `regular`
  520, `wide` 640, and `settings` 820 for a sheet with a rail. Padding `space.xl`, gap
  `space.m`.
- **Title:** action + object in sentence case. **Foot:** one link on the left, Cancel, then
  the primary. States: busy, failed (a sheet note, the choices stay, Try Again), warning.
- **Alerts** only for what cannot be undone.
- **Settings** apply at once and close with Done. The settings rail is 220: a search field,
  then `PaperGroupHeader` + `PaperRow` with the grey selection and no bar (#9993; this
  replaces the accent fill). A count is yellow only when it needs you. States: empty,
  failed, a search with no match (it names other places to look), narrow at 860 × 600.

## Colour

Each colour has a light and a dark value; the surface follows the system's appearance. The
CSS name is the custom property that the token files declare. The Swift name is where the
Mac window and the iPhone and iPad app hold the same value.

<!-- design.sh gen: colour -->
| Token | CSS | Swift | Light | Dark | For |
|---|---|---|---|---|---|
| ground | `--paper-ground` | `Paper.ground` | `#fcfbf9` | `#1a1a19` | The page every column sits on: near-white paper. |
| sidebar | `--paper-sidebar` | `Paper.sidebar` | `#f8f7f4` | `#171716` | The folders column, one small step from the page; a rule sets it apart. |
| rail | `--paper-rail` | `Paper.rail` | `#f3f2ee` | `#141413` | The section rail: one step darker than the sidebar, with a rule between them. Every text colour clears 4.5:1 on it. |
| raised | `--paper-raised` | `Paper.raised` | `#ffffff` | `#212120` | Cards, the prompt bar, menus, sheets. Set apart by a rule, not a shadow. |
| well | `--paper-well` | `Paper.well` | `#f6f5f2` | `#262625` | What is set into the page: code, your own message, a filled field. |
| wash | `--paper-wash` | `Paper.wash` | `#f1f0ec` | `#2e2e2c` | Hover; a pressed quiet button. |
| rule | `--paper-rule` | `Paper.rule` | `#d6d2c9` | `#3d3d3a` | The line that sets things apart, in place of a shadow (1.5:1): rows, cards, columns. |
| edge | `--paper-edge` | `Paper.edge` | `#7d786e` | `#85817a` | The outline of a field, checkbox or toggle track. It gives at least 3:1 contrast (WCAG 1.4.11). Standard buttons use rule. |
| ink | `--paper-ink` | `Paper.ink` | `#1a1918` | `#f4f2ed` | Text and icons: deep charcoal, 17:1 on the ground. |
| secondary | `--paper-secondary` | `Paper.secondary` | `#4a4741` | `#bdb9b0` | A row's second line, a speaker's name, a section heading. |
| tertiary | `--paper-tertiary` | `Paper.tertiary` | `#625e57` | `#a29e95` | Timestamps, counts, placeholders. |
| selection | `--paper-selection` | `Paper.selection` | `#ebe9e4` | `#363633` | The picked row: this grey only, with no accent bar at its edge (#9993). Every text colour is 4.5:1 or more on it. |
| accent | `--accent` | `AccentColor.colorset` | `#1a52c0` | `#86b4ff` | The app icon's cobalt: links, focus, the chosen control, a switch that is on. |
| line.accent | `--line-accent` | `Paper.lineAccent` | `#a9c2ee` | `#3d5687` | The chosen thing, a link card. |
| line.attention | `--line-attention` | `Paper.lineAttention` | `#e3d196` | `#615326` | Needs you: the yellow's line (#5016). |
| line.warning | `--line-warning` | `Paper.lineWarning` | `#ebbf9f` | `#6b4a33` | A warning: the orange's line (#5016). |
| line.vouched | `--line-vouched` | `Paper.lineVouched` | `#a9d3bb` | `#36614d` | Done, approved. |
| line.failure | `--line-failure` | `Paper.lineFailure` | `#eeb0b3` | `#6b3a3d` | Failed. |
| tint.attention | `--tint-attention` | `StateTint.yellow` | `#7a6200` | `#e6c04f` | Needs you: a question, a request, a wait only the person can settle; the only tint drawn in a list. Yellow, never the warning's orange (#5016). |
| tint.warning | `--tint-warning` | `StateTint.orange` | `#a3400e` | `#f3a672` | A warning: something is wrong or nearly so, and a person should know. Not a request (#5016). |
| tint.failure | `--tint-failure` | `StateTint.red` | `#b0222a` | `#f4878d` | Failed. |
| tint.vouched | `--tint-vouched` | `StateTint.green` | `#25684f` | `#92ccad` | Approved, done: an ending the app can vouch for. |
| priority.urgent | `--paper-priority-urgent` | `Paper.priorityUrgent` | `#8c2354` | `#f0a0c5` | Text for the Urgent priority chip. |
| priority.urgent-line | `--paper-priority-urgent-line` | `Paper.linePriorityUrgent` | `#d9a1ba` | `#79445e` | Border for the Urgent priority chip. |
| priority.lowest | `--paper-priority-lowest` | `Paper.priorityLowest` | `#426172` | `#a5bdca` | Text for the Lowest priority chip. |
| priority.lowest-line | `--paper-priority-lowest-line` | `Paper.linePriorityLowest` | `#b5c5ce` | `#455b67` | Border for the Lowest priority chip. |
| label.issue | `--label-issue` | `Paper.issue` | `#0c6278` | `#73cbe0` | A label naming an issue, #12. |
| label.pull | `--label-pull` | `Paper.pull` | `#6c3cae` | `#bea3f2` | A label naming a pull request, P#12. |
| on-fill | `--paper-on-fill` | `none: SwiftUI's Color.white` | `#ffffff` | `#ffffff` | What is drawn on a filled mark: a state's badge, a swipe's action. |
| on-accent | `--paper-on-accent` | `Paper.onAccent` | `#ffffff` | `#1a1918` | The words on the accent's fill: the primary button. 4.5:1 or more on the accent, light and dark. |
| scrim | `--paper-scrim` | `none: SwiftUI's Color.black` | `#000000` | `#000000` | Behind a sheet or a viewer, mixed with transparent to the strength it needs. |
| forge.open | `--forge-open` | `Paper.forgeOpen` | `#1a7f37` | `#3fb950` | Open; a check that passed; running. |
| forge.done | `--forge-done` | `Paper.forgeDone` | `#8250df` | `#a371f7` | A closed issue, a merged pull request. |
| forge.closed | `--forge-closed` | `Paper.forgeClosed` | `#cf222e` | `#f85149` | A pull request closed unmerged; a check that failed; changes asked for. |
| forge.draft | `--forge-draft` | `Paper.forgeDraft` | `#6e7781` | `#8b949e` | A draft, an issue not planned. |
| forge.waiting | `--forge-waiting` | `Paper.forgeWaiting` | `#9a6700` | `#d29922` | A check still running; an agent that waits on the person. |
| forge.waiting-wash | `--forge-waiting-wash` | `Paper.forgeWaitingWash` | `#fff8c5` | `#2f2a1a` | Under a notice in the forge's amber. |
| forge.waiting-rule | `--forge-waiting-rule` | `Paper.forgeWaitingRule` | `#d4a72c` | `#6b5a1e` | The edge of a notice in the forge's amber. |
| forge.mark | `--forge-mark` | `Paper.forgeMark` | `#212121` | `#212121` | The near-black disc under a connector's letters (GH, GL) in its set-up sheet. |
| forge.fill.open | `--forge-fill-open` | `Paper.forgeFillOpen` | `#1f883d` | `#238636` | An open badge; the merge button. |
| forge.fill.done | `--forge-fill-done` | `Paper.forgeFillDone` | `#8250df` | `#8957e5` | A merged or closed badge. |
| forge.fill.closed | `--forge-fill-closed` | `Paper.forgeFillClosed` | `#cf222e` | `#da3633` | A closed pull request's badge. |
| forge.fill.draft | `--forge-fill-draft` | `Paper.forgeFillDraft` | `#59636e` | `#6e7681` | A draft's or a not planned issue's badge. |
| diff.added.wash | `--paper-diff-added-wash` | `Paper.diffAddedWash` | `#e6ffec` | `#1d2e1f` | Under an added line. |
| diff.added.bar | `--paper-diff-added-bar` | `Paper.diffAddedBar` | `#4ac26b` | `#2ea043` | The bar at an added line's edge. |
| diff.added.word | `--paper-diff-added-word` | `Paper.diffAddedWord` | `#abf2bc` | `#22502a` | Under the words that an added line changed. |
| diff.removed.wash | `--paper-diff-removed-wash` | `Paper.diffRemovedWash` | `#ffebe9` | `#3b2220` | Under a removed line. |
| diff.removed.bar | `--paper-diff-removed-bar` | `Paper.diffRemovedBar` | `#ff8182` | `#f85149` | The bar at a removed line's edge. |
| diff.removed.word | `--paper-diff-removed-word` | `Paper.diffRemovedWord` | `#ffcecb` | `#73302c` | Under the words that a removed line changed. |
| code.comment | `--code-comment` | `InkValues.comment` | `#64707a` | `#a3adb8` | A comment, in italic. |
| code.keyword | `--code-keyword` | `InkValues.keyword` | `#2b4c8c` | `#8fb0e8` | A keyword, true, false, null. |
| code.string | `--code-string` | `InkValues.string` | `#4e6420` | `#a9c27a` | A string. |
| code.number | `--code-number` | `InkValues.number` | `#7a3e7a` | `#d5a3d5` | A number. |
| code.type | `--code-type` | `InkValues.type` | `#1f6a6a` | `#7cc4c0` | A type. |
| code.function | `--code-function` | `InkValues.function` | `#5b4bb5` | `#b3a6f0` | A function. |
| code.property | `--code-property` | `InkValues.property` | `#52627a` | `#bac5d7` | A property. |
| code.punctuation | `--code-punctuation` | `InkValues.punctuation` | `#5e6470` | `#a9b2bd` | Punctuation and operators. |
| chart.1 | `--chart-1` | `Paper.chart1` | `#2a78d6` | `#3987e5` | Every one-series chart, Input, the Timeline's bands. |
| chart.2 | `--chart-2` | `Paper.chart2` | `#eb6834` | `#d95926` | Output. |
| chart.3 | `--chart-3` | `Paper.chart3` | `#1baf7a` | `#199e70` | Cache writes. Under 3:1 on ground in light, so its chart has a legend and a table view. |
| timeline.plot | `--timeline-plot` | `none: WorkTimelinePane.plot` | `#ffffff` | `#0d1429` | The plot behind the lines. |
| timeline.faint | `--timeline-faint` | `none: WorkTimelinePane.faint` | `#8c8c8c` | `#999999` | The axis's marks. |
| timeline.trunk | `--timeline-trunk` | `none: WorkTimelinePane's trunk` | `#999999` | `#e7e8ea` | The trunk every feature leaves from. |
| timeline.release | `--timeline-release` | `none: WorkTimelinePane's release` | `#000000` | `#ffffff` | A release's ring on the trunk. |
| timeline.now | `--timeline-now` | `none: WorkTimelinePane.nowGrey` | `#8c8c8c` | `#8c8c8c` | The Now line. |
| timeline.feature.blue | `--timeline-feature-blue` | `Paper.timelineBlue` | `#007aff` | `#007aff` | A feature's blue. |
| timeline.feature.purple | `--timeline-feature-purple` | `Paper.timelinePurple` | `#af52de` | `#af52de` | A feature's purple. |
| timeline.feature.pink | `--timeline-feature-pink` | `Paper.timelinePink` | `#ff2d55` | `#ff2d55` | A feature's pink. |
| timeline.feature.orange | `--timeline-feature-orange` | `Paper.timelineOrange` | `#ff9500` | `#ff9500` | A feature's orange. |
| timeline.feature.green | `--timeline-feature-green` | `Paper.timelineGreen` | `#34c759` | `#34c759` | A feature's green. |
| timeline.feature.teal | `--timeline-feature-teal` | `Paper.timelineTeal` | `#30b0c7` | `#30b0c7` | A feature's teal. |
| timeline.feature.indigo | `--timeline-feature-indigo` | `Paper.timelineIndigo` | `#5856d6` | `#5856d6` | A feature's indigo. |
| timeline.feature.mint | `--timeline-feature-mint` | `Paper.timelineMint` | `#00c7be` | `#00c7be` | A feature's mint. |
| timeline.feature.brown | `--timeline-feature-brown` | `Paper.timelineBrown` | `#a2845e` | `#a2845e` | A feature's brown. |
| timeline.feature.cyan | `--timeline-feature-cyan` | `Paper.timelineCyan` | `#32ade6` | `#32ade6` | A feature's cyan. |
| timeline.feature.red | `--timeline-feature-red` | `Paper.timelineRed` | `#ff3b30` | `#ff3b30` | A feature's red. |
| timeline.feature.grey | `--timeline-feature-grey` | `Paper.timelineGrey` | `#8e8e93` | `#8e8e93` | An epic with no feature, or on hold. |
<!-- /design.sh gen -->

### New colours (Approved, #8580, #8584, #8585)

`rail`, `chart.1`–`chart.3` and `on-accent` are in the Colour table above (#8719).
`DesignTokensTests` checks that every text colour clears 4.5:1 on `rail`, and that
`on-accent` clears 4.5:1 on `accent` in light and dark: it is white in light and the ink's
`#1a1918` in dark, because white on the dark accent `#86b4ff` is only 2.1:1.

The chart colours pass the `dataviz` validator on `ground` and `raised`, light and dark
(worst colour-blind pair ΔE 9.1 light, 8.4 dark). The Mac's Timeline draws in `chart.1`
(#8764); the `timeline.*` colours stay only for the web's Timeline, and go with its port.

## Shape

<!-- design.sh gen: shape -->
| Token | CSS | Swift | Value | For |
|---|---|---|---|---|
| code | `--radius-code` | `Paper.Radius.code` | `5px` | Code, inline and in a block. |
| row | `--radius-row` | `Paper.Radius.row` | `6px` | A row, and the rail's chosen item. |
| row-touch | `--radius-row-touch` | `Paper.Radius.rowTouch` | `10px` | A row and the rail's chosen item on iPhone and iPad (#9123). |
| control | `--radius-control` | `Paper.Radius.control` | `7px` | Chips, the rail, inputs. |
| card | `--radius-card` | `Paper.Radius.card` | `10px` | Rows, wells, cards. |
| floating | `--radius-floating` | `Paper.Radius.floating` | `16px` | Sheets, menus, and the prompt bar. |
| bar | `--radius-bar` | `Paper.Radius.bar` | `2px` | A bar in a chart: a little round at the corners, square in shape. |
| pill | `--radius-pill` | `Paper.Radius.pill` | `99px` | A state badge: round ends. |
| focus.width | `--focus-width` | `Paper.Focus.width` | `2px` | The ring's width. |
| focus.gap | `--focus-gap` | `Paper.Focus.gap` | `2px` | The gap between the control and the ring. |
<!-- /design.sh gen -->

**Approved (#8580):** **`radius.row` 6** (in the table above, #8719) is for rows and the
rail's chosen item. `card` 10 is then for cards and wells only, not rows; `control` 7 is
also for every button.

### Edges

A card or banner that has a tint (the Ask card's yellow of needs you, a notice's tone) shows it
as a 3px **edge** on its leading side (#5669). The edge is a band of the card's own rounded
shape: it follows the corner radius and becomes thin to nothing round the corners, so it
touches the border along all its length. Never draw it as a straight bar on a rounded card:
a 3px bar cannot have the card's radius, so it stops before the corners.

- **Web:** `box-shadow: inset 3px 0 0 var(--tint-…)` on the card, with its border radius.
  Not `border-left`, which makes a diagonal join with the other borders at the corners.
- **Swift:** `.paperEdge(color, cornerRadius:)` (`Shared/UI/PaperControls.swift`) after the card's
  border.

A picked row (`selection`) has no edge (#9993): it is the grey of `selection` only. Keyboard
focus, a search match, a status or warning tint and a drop target keep their own marks.

## Space

Padding, gaps and a sheet's width come from these tokens (#8608), in place of a number of
the screen's own: Swift `Paper.Space` and `Paper.SheetWidth`, CSS `var(--space-…)` and
`var(--sheet-width-…)`. The space scale is in steps of 4px. Use the step the row says; when
no row says it, use the nearest step. A sheet takes one of the three widths; its height comes
from its content.

<!-- design.sh gen: space -->
| Token | CSS | Swift | Value | For |
|---|---|---|---|---|
| space.xs | `--space-xs` | `Paper.Space.xs` | `4px` | Between an icon and its words; inside a chip. |
| space.s | `--space-s` | `Paper.Space.s` | `8px` | Between the parts of a row or a control group. |
| space.m | `--space-m` | `Paper.Space.m` | `12px` | Inside a row or a small card (a sidebar card). |
| space.l | `--space-l` | `Paper.Space.l` | `16px` | Inside a card or a toast; between the groups of a pane. |
| space.xl | `--space-xl` | `Paper.Space.xl` | `20px` | Inside a sheet or a dialog: its edge to its content. |
| space.xxl | `--space-xxl` | `Paper.Space.xxl` | `24px` | Between the sections of a sheet or a pane. |
| space.xxxl | `--space-xxxl` | `Paper.Space.xxxl` | `32px` | Around an empty state; the edge of a wide page. |
| space.page | `--space-page` | `Paper.Space.page` | `16px` | A page's edge to its content on a compact width: iPhone, and iPad in Slide Over or a third (#9123). |
| space.page-regular | `--space-page-regular` | `Paper.Space.pageRegular` | `20px` | A page's edge to its content on iPad at a regular width (#9123). |
| sheet-width.narrow | `--sheet-width-narrow` | `Paper.SheetWidth.narrow` | `420px` | A sheet that asks one thing: a confirmation, a name, one field. |
| sheet-width.regular | `--sheet-width-regular` | `Paper.SheetWidth.regular` | `520px` | A sheet with a form: set-up, a connector, a new session. |
| sheet-width.wide | `--sheet-width-wide` | `Paper.SheetWidth.wide` | `640px` | A sheet with a list or a long form: settings pages, a picker of many items. |
| sheet-width.settings | `--sheet-width-settings` | `Paper.SheetWidth.settings` | `820px` | A sheet with a rail: Project Settings. |
<!-- /design.sh gen -->

### Sizes (Approved, #8580, #8585)

The sizes of the window's parts (#8719): Swift `Paper.Size`, CSS `var(--size-…)`.
`sheet-width.settings` (820, a sheet with a rail: Project Settings) is in the Space table above.

<!-- design.sh gen: size -->
| Token | CSS | Swift | Value | For |
|---|---|---|---|---|
| row.height | `--size-row-height` | `Paper.Size.rowHeight` | `28px` | A one-line row in the sidebar or a list. |
| row.height-two-line | `--size-row-height-two-line` | `Paper.Size.rowHeightTwoLine` | `46px` | A row with a second line: a request, a machine. |
| row.height-touch | `--size-row-height-touch` | `Paper.Size.rowHeightTouch` | `44px` | A one-line row on iPhone and iPad (#9123). |
| row.height-two-line-touch | `--size-row-height-two-line-touch` | `Paper.Size.rowHeightTwoLineTouch` | `60px` | A two-line row on iPhone and iPad: a session (#8914), a request, a machine (#9123). |
| rail.width | `--size-rail-width` | `Paper.Size.railWidth` | `56px` | The section rail. |
| rail.item-width | `--size-rail-item-width` | `Paper.Size.railItemWidth` | `40px` | A rail button: icon 20, the label under it in fine. |
| rail.item-height | `--size-rail-item-height` | `Paper.Size.railItemHeight` | `44px` | A rail button's height. |
| rail.width-touch | `--size-rail-width-touch` | `Paper.Size.railWidthTouch` | `72px` | The section rail on iPad (#9126). |
| rail.item-width-touch | `--size-rail-item-width-touch` | `Paper.Size.railItemWidthTouch` | `60px` | A rail button on iPad: icon 20, the label under it in fine (#9126). |
| rail.item-height-touch | `--size-rail-item-height-touch` | `Paper.Size.railItemHeightTouch` | `56px` | A rail button's height on iPad (#9126). |
| sidebar.width | `--size-sidebar-width` | `Paper.Size.sidebarWidth` | `290px` | The sidebar column. |
| sidebar.width-min | `--size-sidebar-width-min` | `Paper.Size.sidebarWidthMin` | `240px` | The narrowest the sidebar column gets. |
| sidebar.width-max | `--size-sidebar-width-max` | `Paper.Size.sidebarWidthMax` | `360px` | The widest the sidebar column gets. |
| reading.width | `--size-reading-width` | `Paper.Size.readingWidth` | `760px` | The widest a transcript, a doc or a page's column gets. |
| toolbar.label-width-max | `--size-toolbar-label-width-max` | `Paper.Size.toolbarLabelWidthMax` | `160px` | The widest a toolbar button's words get, as Back's place name; longer words are cut in the middle (#9475). |
| hit | `--size-hit` | `Paper.Size.hit` | `44px` | The least hit area of a control on iPhone and iPad, both ways: Apple's 44 pt (#9123). A smaller control keeps this area round it. |
| button.touch | `--size-button-touch` | `Paper.Size.buttonTouch` | `44px` | A card's or a sheet's button on iPhone and iPad (#9123). |
| button.touch-small | `--size-button-touch-small` | `Paper.Size.buttonTouchSmall` | `32px` | A small button on iPhone and iPad; its hit area stays size.hit (#9123). |
| pill.touch | `--size-pill-touch` | `Paper.Size.pillTouch` | `28px` | A pill on iPhone and iPad: model, level, Charge to, Reach (#9123); its hit area stays size.hit. |
| list.width-touch | `--size-list-width-touch` | `Paper.Size.listWidthTouch` | `320px` | The section's list column on iPad (#9126). |
| chat.width-min-touch | `--size-chat-width-min-touch` | `Paper.Size.chatWidthMinTouch` | `380px` | The narrowest the chat gets on iPad before the list hides (#9126). |
| inspector.width-min-touch | `--size-inspector-width-min-touch` | `Paper.Size.inspectorWidthMinTouch` | `320px` | The narrowest the chat and the inspector each get on iPad before the inspector opens over the chat (#9126). |
| inspector.overlay-width-touch | `--size-inspector-overlay-width-touch` | `Paper.Size.inspectorOverlayWidthTouch` | `360px` | The inspector's width on iPad when it opens over the chat (#9126). |
<!-- /design.sh gen -->

The window's break points are rules, not tokens: under **860 pt** the list hides; under
**1060 pt** the inspector opens over the chat; under **700 pt** a split page (Goals, Lanes)
shows the list or the detail.

## Depth and focus

Use fills and rules to separate app-owned surfaces. Do not draw drop shadows.
Use a scrim behind modal surfaces. Draw a focus ring of `focus.width` in the accent,
`focus.gap` from the control.

| Surface | Treatment |
|---|---|
| Page, cards, rows and pills | Use a rule where surfaces meet. Use `raised` for cards and pills. |
| Prompt bar, menus, popovers, toasts, suggestions, floating panes, buttons and drag previews | Use `raised` with a rule. |
| Sheets and dialogs | Use `raised` over `scrim`. |

The system draws the chrome for native menus, popovers, alerts, drag previews, and
Remote toolbar and tab bar controls. Keep that presentation where the system has no
separate shadow control.

The web uses sharp, zero-blur shadows for focus rings, status bars, and rules that
follow corners or leave the layout in place. Their tokens are in the `web` group in `design/tokens.json`. The web uses gradient
tokens to draw the spinner, show context use and hatch the queue wait in build reports.

## Icons (Approved, #8580)

Lucide at a 1.5 stroke (`Image(icon:)`, `design/icons.json`; `Image(toolbarIcon:)` in a
toolbar). Sizes: **12** in a group header (chevron, pin) and a row's marks, **16** in a row,
a button and the toolbar, **20** in the rail, **28** in an empty state. An icon takes the
colour of its text; a state's icon takes its tint. An icon-only control has a label and a
help tag.

## Motion (Approved, #8580)

Few and short; nothing moves without a reason. No bounce, no spring overshoot.

<!-- design.sh gen: motion -->
| Token | CSS | Swift | Value | For |
|---|---|---|---|---|
| motion.quick | `--motion-quick` | `Paper.Motion.quick` | `120ms ease-out` | Hover, press, a badge that changes. |
| motion.standard | `--motion-standard` | `Paper.Motion.standard` | `200ms ease-in-out` | A group that folds, a rail section that changes (a cross-fade, no slide), a banner that comes or goes, a settled card that leaves. |
<!-- /design.sh gen -->

**motion.sheet** is the system's own motion for sheets, popovers and the inspector, so it
has no token: draw them with the platform's presentation and add no animation of your own.

**Reduce motion** (the system setting, CSS `prefers-reduced-motion`): no movement and no
change of size; a change that moved becomes a cross-fade of `motion.quick` or less, or no
animation. Never animate the height of the chat's top inset or the transcript's layout
(#5189). A spinner stays, but it does not pulse.

## Density (Approved, #8580)

One density for the Mac, with no setting. The rail, sidebar and lists are compact (28 pt
rows, the `label` step for headers, 8 pt between groups). The chat, docs and pages are for
reading (15 pt, line 1.5, a 760 pt column). Cards have `space.l` inside (`space.m` in the
sidebar), sheets `space.xl`.

## Accessibility floor (Approved, #8580)

- **Contrast:** every text colour 4.5:1 on every surface, `rail` too (WCAG 1.4.3); a
  control's edge and a state's icon 3:1 (1.4.11). `DesignTokensTests` checks each pair.
  The one exception is `chart.3` in light; its legend and table view stand in for it.
- **Never colour alone:** each state has an icon and words (1.4.1).
- **Hit size:** 24 × 24 pt or more for every control (2.5.8); rail items 40 × 44; rows the
  full width. On iPhone and iPad, 44 × 44 (`size.hit`, #9123).
- **Text size:** every text uses a step, never a fixed size. At the largest size, rows grow
  and wrap; nothing is cut off.
- **Focus and keyboard:** the focus ring is 2 pt of accent, 2 pt from the control. Every
  rail section, row and card action can be reached and used with the keyboard.
- **VoiceOver:** one element a row; a row or card that waits on you starts with "Needs
  you", every other row with its title; a rail item says its name and count; a chart has a
  summary and its bars as children; a scope label ("Same in every window") is read once,
  on the page's heading.
- **Reading:** line 1.5 and a little letter and word spacing for prose (WCAG 1.4.12);
  sentence case for headings; full words.

## Reading spacing

Reading text (prose, messages) has a line height of 1.5 and a little letter and word
spacing, from the British Dyslexia Association's style guide and WCAG 1.4.12.

<!-- design.sh gen: spacing -->
| Token | CSS | Swift | Value | For |
|---|---|---|---|---|
| leading.reading | `--type-leading-reading` | `TextStep.readingLeading` | `1.5` | Reading text: prose, messages. |
| tracking.reading | `--type-tracking-reading` | `TextStep.readingTracking` | `0.01em` | Reading text: a little letter spacing. |
| word-spacing.reading | `--type-word-spacing-reading` | `none: SwiftUI has no word spacing` | `0.06em` | Reading text: a little word spacing. |
<!-- /design.sh gen -->

## Fonts

<!-- design.sh gen: font -->
| Token | CSS | Stack | For |
|---|---|---|---|
| text | `--font-text` | `Atkinson Hyperlegible Next, -apple-system, BlinkMacSystemFont, system-ui, sans-serif` | Atkinson Hyperlegible Next (SIL OFL 1.1, design/fonts/), for everything a person reads; the system's sans-serif where it is not loaded. Nothing is loaded from another origin (#4975). |
| mono | `--font-mono` | `Atkinson Hyperlegible Mono, ui-monospace, SF Mono, Menlo, monospace` | Atkinson Hyperlegible Mono (SIL OFL 1.1, design/fonts/), for code; the system's monospace where it is not loaded. |
<!-- /design.sh gen -->

## Type

A step is a place on each platform's own scale, not one size for all. On the Mac and on
the iPhone and iPad it is a SwiftUI text style, so it follows Dynamic Type. On the web it
is in `rem`, so it follows the browser's font size and zoom. The `display` steps are for
the website only.

<!-- design.sh gen: type -->
| Step | CSS | Mac | iPhone and iPad | Web | For |
|---|---|---|---|---|---|
| title | `--type-title` | `.title` | `.title` | `1.375rem` | A page's title. |
| reading | `--type-reading` | `.title3` | `.body` | `1rem` | Prose: what everything is read at unless there is a reason otherwise. |
| supporting | `--type-supporting` | `.body` | `.subheadline` | `0.875rem` | A row's second line. |
| fine | `--type-fine` | `.subheadline` | `.footnote` | `0.75rem` | A timestamp, a count. |
| label | `--type-label` | `.callout` | `.footnote` | `0.75rem` | A group header in a list, a card's state line: semibold, in sentence case, never upper case. |
| code | `--type-code` | `.body` | `.subheadline` | `0.875rem` | Code, paths, commands, in the monospace. |
| display.1 | `--type-display-1` | — | — | `clamp(2rem, 5vw, 3.2rem)` | www's hero title. |
| display.2 | `--type-display-2` | — | — | `1.8rem` | www's section titles. |
<!-- /design.sh gen -->

**Approved (#8580):** the `label` step (in the table above, #8719) is semibold on every
client: `TextStep.label` sets the weight on the Mac and the Remote, and the web sets
`font-weight: 600` with `var(--type-label)`. `supporting` is also a row's title and a
card's body.

## Messages

A message tells the person about a status, a warning, a failure or a success. Every client
uses the same six kinds, and each kind has one place on the screen. A message never pushes
the content that the person reads or types into (#4737).

### The kinds

| Kind | Use it for | Where it goes | Reflow | Goes away |
|---|---|---|---|---|
| **Field note** | One field: a value that is not correct, a hint for that field. | Under the field, on a line that is kept for it. Show a failure after Submit, not while the person types. | None: the line is always there. | When the value is correct. |
| **Sheet note** | The action of a sheet or a form: it failed, or it is in progress. | Beside or above the sheet's buttons, in a space that is kept for it (two lines, as the web's `.sheet-note`). | None. | When the action starts again, or the sheet closes. |
| **Banner** | A condition of a pane or a page: offline, stale, a read that failed, a limit that is reached, a folder that has gone. | Across the top of the pane that it is about, inset, under the toolbar. Never over the content. At most 2. | Only when the condition starts or ends, with a short animation. | When the condition ends. The person cannot close it. |
| **Toast** | The result of an action that the person did outside a sheet: copied, archived, sent, or that it failed. | Floats at the bottom centre of the window (the web page: of the viewport), above the prompt bar. One at a time: a new toast replaces the last one. | None: it floats. | A success after 4 seconds; a toast with Undo after 8 seconds. A failure stays until the person closes it. The time stops while the pointer, the focus or VoiceOver is on the toast. |
| **Alert** | A choice that blocks the work and cannot be undone: the person must decide before the app can continue (Delete? Let it use this sign-in?). | Modal, from the platform (`HeldAlert` on Mac and Remote, `<dialog>` on the web). | None. | When the person chooses. |
| **Notice or transcript row** | Work that the person did not start now: an agent's `notify`, a turn that failed, background work that failed. | Not on the page: the Notices list, the system notification, or a row in the transcript. | None. | As the notice or the transcript does. |

To choose a kind, ask these questions in this order:

1. Must the person choose something before the work can continue? Use an **alert**.
2. Is it about one field? Use a **field note**.
3. Is it about the action of an open sheet? Use a **sheet note**.
4. Does it stay true until something changes (a condition)? Use a **banner**.
5. Is it the result of something that the person did now? Use a **toast**.
6. If not, use a **notice or transcript row**.

A button that copies something changes its own label for 2 seconds ("Copied"), and keeps
its width. It shows no toast. A copy from a menu item or a keyboard shortcut shows a toast,
because no control is in view to change.

**Approved (#8585):** a banner has the 3 pt state edge and one of six tones (failure,
warning, needs you as the only yellow, info, success, busy). An empty state has at most one
action. A failed read with nothing to show uses the empty shape; with data, it is a banner
and the data stays. Loading is the shape of the rows; a refresh keeps the rows.

**Built on the Mac (#8724):** `PaneBanner` has the `rule` round
it, the 3 pt edge in the tone's tint (the `rule` for info), the icon at 16 and a bold head.
`MessageTone.warning` is the orange warning tone; `.attention` is Needs you. Only an info
banner has a ×, with `closes(_:)`. The toast already has its times: 4 seconds, 8 seconds
with Undo, and a failure stays until it is closed (`ToastTime`).

### Tone, colour and icon

| Tone | Means | Tint | Mac and Remote icon (SF Symbol) | Web icon |
|---|---|---|---|---|
| **Neutral** | A status: offline, stale, in progress, set by your organisation. | None: `ink` on the `well`. | `info.circle`, or `wifi.slash` when offline | ⓘ |
| **Attention** (Needs you) | A person is needed: pair, sign in, approve, choose the folder again. | `tint.attention` | `exclamationmark.circle.fill` | ⚠︎ |
| **Warning** | Not right, and not a request: the session's place (a Strip, specs/session-cards, #5029), a machine that is offline while changes wait (#8585). | `tint.warning` | `exclamationmark.triangle.fill` (#8724) | ⛔ |
| **Failure** | Something failed: a read, an action, a limit that stopped the work. | `tint.failure` | `xmark.octagon.fill` | ✕ |
| **Success** | An ending that the app can vouch for: done, sent, archived. | `tint.vouched` | `checkmark.circle.fill` | ✓ |

- **The warning tone is for a Strip and the approved banner's warning kind** (specs/session-cards,
  Decided; #8585). The web's account move strip has it first (#5029); #5034 moves the other
  strips, on all three clients. Outside
  messages, a warning line (a field that would fail, an allowance nearly spent, a disk
  that runs low) draws `tint.warning`, the orange.
- **Yellow means only that a person is needed** (specs/018 FR-006a; #5016). Orange is a
  warning, red is a failure: a request never reads as a warning. A cost limit that stopped
  the work is a failure, not attention.
- **The tint is on the icon only.** The words are in `ink`, the ground is `well` (a banner)
  or `raised` (a toast). A message never fills its ground with a tint.
- **Never colour alone.** Each message has an icon and words.

### Words

- The words say what happened, then what to do: "Failed: could not archive the session."
  with Try Again. Follow [Copy](#copy).
- A banner or a toast has at most two actions, as buttons (Try Again, Undo, Open
  Account). A field note has none.

### Screen readers

| Kind | Web | Mac and Remote |
|---|---|---|
| Field note | `aria-describedby` from the field; `aria-invalid` on a failure | `.accessibilityHint` on the field |
| Sheet note, banner, toast | `role="status"` (`role="alert"` for a failure), in a live region that is always in the page | An announcement (`AccessibilityNotification.Announcement`) when it appears |
| Alert | `<dialog>` | The platform's alert |

### Where each pattern goes

The client stories (#4600) move each pattern to its kind. Inline error text in a form (about
130 SwiftUI sites and 45 on the web) is a field note or a sheet note, by the questions above.

| Pattern today | Client | Kind | Tone |
|---|---|---|---|
| `WindowAlert.problem` ("Could not finish that"), `.makeFailed` (`ContentView.swift`) | Mac | Toast | Failure |
| Delete archived agents now? | Mac | Alert (no change) | — |
| `.alert` for a failed action (`RemoteApp.swift`, `RuntimesView.swift`) | Remote | Toast | Failure |
| `.problem` strip (`Errors.tsx`), with OK | Web | Toast | Failure |
| `ControlAwayStrip` | Mac | Banner | Neutral; attention when the address refused and Open Account shows |
| `StaleBanner` (reach) | Remote | Banner | Neutral; attention when it must pair |
| `.banner` (`Banner.tsx`), control plane away | Web | Banner | Neutral; attention when refused |
| `OfflineStrip`, `MacHostDownNotice` | Mac | Banner | Neutral |
| `HostOfflineStrip` | Remote | Banner | Neutral |
| `.offline-strip` (`OfflineStrip.tsx`), its orange dot | Web | Banner | Neutral (the dot is not orange) |
| `ArchivedStaleStrip`, `.offline-strip.archived-stale` | All | Banner | Neutral |
| `MissingFolderStrip`, `RemoteMissingFolderStrip`, `.problem.folder-gone` | All | Banner | Attention |
| `AccountMoveStrip`, `RemoteAccountMoveStrip` | Mac, Remote | Banner | Attention (warning in #5034) |
| `.account-move-strip` (`AccountMove.tsx`) | Web | Banner | Warning |
| `ContinueWhenBackStrip`, `RemoteContinueWhenBackStrip` | Mac, Remote | Banner | Neutral |
| `CostLimitBanner` | Mac, Remote | Banner | Failure |
| `OrgPolicyStrip`, `.policy-banner` | All | Banner | Neutral |
| `WorkErrorStrip` (amber, the `forge.waiting` wash), `ErrorStrip` in `.work-problem` | All | Banner | Failure |
| `ArchiveUndoStrip` (a card at the foot of the list) | Mac, Remote | Toast with Undo | Success |
| `.archive-undo` foot line (`Sidebar.tsx`) | Web | Toast with Undo | Success |
| A turn's Undo These Changes result ("↩︎ undone", its failure) | All | Sheet note in the card (no change) | Success, failure |
| A button's "Copied" label | All | Its own label (no change) | — |
| `.sheet-note`, `.sheet-note.failure` | Web | Sheet note (no change) | Neutral, failure |
| `.hint.failure`, `.hint.attention` beside a field | Web | Field note | Failure, attention |
| Inline red, orange or grey error `Text` | Mac, Remote | Field note or sheet note | Failure (never orange or grey) |
| `SentNotice`, the Notices list, `TurnError` rows | All | Notice or transcript row (no change) | — |

On the web, the fallbacks `--tint-success` and `--danger`, which no token declares, become
`--tint-vouched` and `--tint-failure`.

On the web, the kinds are components in `Web/src/views/MessageKinds.tsx` (#4740): `MessageBanner`,
`FieldNote`, the one toast (`Toasts`), and `ask`, which asks a choice in the page's own `<dialog>` in place of
`window.confirm`. Their tones, times and button words are in `Web/src/model/messageKinds.ts`.

On the Mac and the Remote, the kinds are `PaneBanner`, `FieldNote`, `SheetNote` and `Toast` in
`Shared/UI/Messages.swift` (#4738). Each has one toast host: the window's `WindowToasts`
(`App/Sources/WindowToast.swift`) and the Remote scene's `RemoteToasts`
(`Remote/Sources/RemoteToast.swift`, #4739), whose prompt bar says how high to float it.

## Loading and failed reads

On the Mac, show `WorkPlaceholderRows` during the first load of a list. Keep existing rows
visible during a refresh. For a page that loads as a whole, use a centered `ProgressView`
with the label “Loading…”.

Show a failed read once in a `PaneBanner` with failure tone and a **Try Again** button.
The button repeats the failed read. Keep any results from the last successful read visible.
Use `FieldNote` for a field error and `SheetNote` for a sheet or card action.

## Where each surface reads it

| Surface | Reads | How it stays the same as `design/tokens.json` |
|---|---|---|
| Mac window | `Shared/UI/Paper.swift`, `Shared/UI/StateTint.swift`, `Shared/UI/TypeScale.swift`, `App/Resources/Assets.xcassets/AccentColor.colorset` | Written by hand. `DesignTokensTests` fails and says what to change when one differs from the file. `ConsistencyTests` makes sure no other Swift file names a colour or a font. |
| iPhone and iPad app | The same `Shared/UI` files, and `Remote/Resources/Assets.xcassets/AccentColor.colorset` | As the Mac window. |
| Web page | `Web/src/theme/tokens.css`, which `Web/src/theme/paper.css` imports | Made by `scripts/design.sh gen`. |
| Website (agentloops.dev) | `www/tokens.css` | Made by `scripts/design.sh gen`. `www/style.css` still has its own values until #4606. |
| Docs site | `docs/stylesheets/tokens.css`; the dark values follow the theme's `slate` scheme | Made by `scripts/design.sh gen`. The site still uses its theme's own colours and fonts until #4605. |
| Forge connector pages | `Go/internal/forgepages/tokens.css`, as `light-dark()` pairs | Made by `scripts/design.sh gen`. Each page's `common.css` still has its own values until #4607. In the app, the host gives a page the app's own colours and fonts, which it then uses. |
| Hosted sign-in pages, connector sign-in loopback page, org OIDC page | `Go/internal/paperpage/tokens.css` and `page.css`, inlined in each page's `<style>` | Made by `scripts/design.sh gen`. `page.css` names colours and fonts only by the tokens; the package's test fails when it names one raw. The OIDC page's policy lets in only the style's hash. |
| OAuth hand-back pages (oauth.agentloops.dev) | `deploy/site/www/oauth/tokens.css`, which each page links before `callback.css` | Made by `scripts/design.sh gen`. The site's policy is `style-src 'self'`, so the file is served from the same origin. |
| This page | The tables above | Made by `scripts/design.sh gen`. |

`scripts/lint.sh` runs `scripts/design.sh check`, so CI fails when a made file is stale.

### To change a token

1. Change `design/tokens.json`.
2. Run `scripts/design.sh gen`, and commit the files that it writes.
3. Run `DesignTokensTests`, and change the Swift files or the AccentColor assets that it
   names.
4. The pull request auto-merges when CI is green, like any other (#9184). Alex chooses a
   design at the design epic's gates (`epic-lifecycle` gates 1 and 2), not in a PR review.

## How fresh the data is

Alex, 2026-11-12 (#5139): every page that shows cached data says how old it is, with
**"Last update <time ago>"**. Then the person knows how fresh the data is.

- **Cached data** is data from an earlier read: the local copy, a read that is shown while
  its source does not answer, a read when the page opens, or a poll of 30 s or more. A
  page that reads again every 5 s or less shows the line only after a read fails.
- **The time is the time of the read,** not the time of the content (a PR's `updatedAt`)
  and not the time the link went down. When parts of a page were read at different
  times, show the oldest.
- **The words are the same on every client:** "Last update just now" (under 1 minute),
  "Last update 5 min ago", "Last update 2 h ago", "Last update yesterday", then "Last
  update 3 Nov". Do not show a clock time ("Updated 14:02") for the age of a list.
- **It ticks:** every 10 s for the first minute, then once a minute.
- **Where:** in the pane's banner, after its words, when the pane has one; when not, at
  the top of the pane in `ink.secondary` at the caption step (at the trailing end of the
  pane's header when it has one). It is a status line, not a control. **Work's lists** put
  it in the footer bar under the list, after the count, with what runs or failed on the
  left; they have no strip above the rows (#5968, #5967's rule in epic #6348). Work ▸ Deploys
  and Work ▸ Timeline have the same footer bar (#5969); a read of several machines says
  *Reading 1 of 3 machines…*. An item's page, a release's page and Files changed have it
  too (#5970): an item with its Plan says the older of the two reads; a release's page says
  *No machine keeps lineage.* there; Files changed says no age, because its diff is not kept.
  The web page has the same bar on every Work page (#5971), Work ▸ Next too, with the same
  words; it sticks to the bottom of the pane. A doc's page and a conversation's page of Messages have it too
  (#7076); a folder doc, read every 5 s, has it only after a read fails. The Docs and Messages lists have the bar
  too (#7095); Docs leaves it out while it shows a search's matches.
- **One line per page (#8616):** draw it with `LastUpdateText`. A page whose parts are read
  apart says it once, the oldest read: each part sends its read up with `.lastUpdateRead(_:)`
  and the header draws it (Cost's tabs: the charts and the totals under them). A section of a
  form that is read on its own (a machine's Worktrees) has it at the trailing end of the
  section's header.

The pages and the plan are in `specs/5139-last-update/spec.md`.

## Marks

The Blob, the app's mark, has one source: `scripts/design.sh marks` draws it, and writes
every app icon, favicon and touch icon from it. `scripts/design.sh marks --check` fails
when a committed mark differs.

## Not on this page

- The full word list (#8643) and the approval words (`docs/reference/approval-words.md`).
- The controls that each platform draws for itself, such as a Mac menu or an iPhone
  switch.
- The looks of the app on Windows, Linux and Android, which follow each platform.
- The wireframes and their HTML: they are on #8556 (links above), not in this repository.
