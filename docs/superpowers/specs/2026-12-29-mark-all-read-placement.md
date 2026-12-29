# Mark All Completed Tasks as Read — Placement Options

Three ways to place a "Mark all as read" button in the iPhone and Mac apps, with the recommended option first.

---

## Option 1: Toolbar button on the Completed screen (Recommended)

**Where it lives**
- **iPhone:** In the top navigation bar on the Completed subtab, just to the left of the connection plug (the same `statusToolbar` slot `GraphView` and `ReviewWebView` already use for screen-specific actions). Uses a single icon (for example `checkmark.circle` or `checklist.checked`) with accessibility label "Mark all as read".
- **Mac:** In the toolbar beside the filter button above the Completed list (and optionally in `View` / `⌘K`).

**When it shows**
- Only while on the Completed screen and `unseenCompletedCount > 0`. Hidden when caught up (and while searching), so it adds zero chrome the rest of the time.

**Mockup**

iPhone:
```text
[ Filter ]                         [ ✓ ] [ 🔌 ] [ ••• ]
┌─────────────────────────────────────────────────────┐
│ [    Inbox    |   Queued   |     Completed₃     ]   │
├─────────────────────────────────────────────────────┤
│ Project Alpha                                       │
│   Fix login redirect                      2m ago    │
│   Deploy: Project Alpha                   5m ago    │
│ ──────────────────────────────────────────── NEW    │
│ Project Beta                                        │
│   Add dark mode icons                     1h ago    │
└─────────────────────────────────────────────────────┘
```

Mac:
```text
┌──────────────┬───────────────────────────┬──────────┐
│ Tasks        │ Completed  [Filter] [✓]   │ [🔍][+][•••]
│   Inbox    2 ├───────────────────────────┤          │
│   Queued     │ Project Alpha             │  Detail  │
│ > Completed 3│   Fix login redirect   2m │  column  │
│              │   Deploy: Project Alpha   │          │
│ Apps         │ ─────────────────── NEW   │          │
│   claudio    │ Project Beta              │          │
└──────────────┴───────────────────────────┴──────────┘
```

**Pros**
- One tap or click to clear a whole backlog without scrolling.
- Always in reach regardless of scroll position, flat vs. grouped-by-project layout, or whether a `NEW` divider is present (there is no divider when every loaded task is unseen).
- Matches the app's existing toolbar pattern on both iPhone and Mac.
- Disappears completely when `unseenCompletedCount == 0`.

**Cons**
- Temporarily adds a third trailing icon on iPhone next to the plug and `•••` while unseen tasks exist.
- Icon-only button: less self-explanatory than a text label on first glance, and easier to tap by accident than a menu item (though marking read is low-stakes).

---

## Option 2: Compact banner at the top of the Completed list

**Where it lives**
- **iPhone:** A slim bar at the top of the Completed list, right below the `Inbox | Queued | Completed₃` segmented control, showing the count and a text button (`"3 new   [Mark all read]"`).
- **Mac:** The same slim bar pinned at the top of the Completed list column.

*(Placing the button on the `NEW` divider itself is avoided here: when many tasks are unseen, the divider sits below the fold—scrolling down to reach it marks rows viewed along the way—and when all loaded tasks are unseen, `CompletedNewDivider` renders no line at all.)*

**When it shows**
- Only on the Completed screen while `unseenCompletedCount > 0` and not searching.

**Mockup**

iPhone:
```text
[ Filter ]                               [ 🔌 ] [ ••• ]
┌─────────────────────────────────────────────────────┐
│ [    Inbox    |   Queued   |     Completed₃     ]   │
├─────────────────────────────────────────────────────┤
│  3 new completed                [ Mark all read ]   │
├─────────────────────────────────────────────────────┤
│ Project Alpha                                       │
│   Fix login redirect                      2m ago    │
│   Deploy: Project Alpha                   5m ago    │
│ ──────────────────────────────────────────── NEW    │
│ Project Beta                                        │
│   Add dark mode icons                     1h ago    │
└─────────────────────────────────────────────────────┘
```

Mac:
```text
┌──────────────┬───────────────────────────┬──────────┐
│ Tasks        │ Completed  [Filter]       │ [🔍][+][•••]
│   Inbox    2 ├───────────────────────────┤          │
│   Queued     │ 3 new     [Mark all read] │  Detail  │
│ > Completed 3├───────────────────────────┤  column  │
│              │ Project Alpha             │          │
│ Apps         │   Fix login redirect   2m │          │
│   claudio    │ ─────────────────── NEW   │          │
└──────────────┴───────────────────────────┴──────────┘
```

**Pros**
- Clear text button—no icon to guess.
- Sits right above the unseen rows it clears and shows the exact count.
- Leaves the iPhone navigation bar and Mac toolbar untouched.
- Works the same in flat and grouped-by-project views.

**Cons**
- Uses a row of vertical space above the list while unseen tasks exist—especially tight on iPhone, which already stacks the nav bar, segmented control, and occasional update or notice banners.
- Visually competes with `NoticeBannerView`, `UpdateBannerView`, and `FailedTaskSendsBannerView`.

---

## Option 3: Inside the filter menu (plus Mac sidebar right-click)

**Where it lives**
- **iPhone:** Inside the Completed screen's existing `filterMenu` (top-left filter icon), below `Group by project` after a divider: `"Mark all as read"`.
- **Mac:** In the same toolbar `filterMenu`, plus a right-click context menu item on the `Completed` row in `MacSidebar`.

**When it shows**
- Shown (or enabled) only while `unseenCompletedCount > 0`.

**Mockup**

iPhone:
```text
[ Filter ]                               [ 🔌 ] [ ••• ]
┌─────────────────────────┐───────────────────────────┐
│  ✓ All                  │  Queued   |  Completed₃ ] │
│    Tasks                │───────────────────────────┤
│    Questions            │                           │
│    Documents            │ login redirect    2m ago  │
│ ─────────────────────── │ oy: Project Alpha 5m ago  │
│  ✓ Group by project     │ ─────────────────── NEW   │
│ ─────────────────────── │                           │
│  ✓ Mark all as read     │ dark mode icons   1h ago  │
└─────────────────────────┘───────────────────────────┘
```

Mac (sidebar context menu):
```text
┌──────────────┬───────────────────────────┬──────────┐
│ Tasks        │ Inbox                     │          │
│   Inbox    2 │   ...                     │  Detail  │
│   Queued     │                           │  column  │
│   Completed 3│                           │          │
│  ┌────────────────────┐                  │          │
│  │ Mark all as read   │                  │          │
│  └────────────────────┘                  │          │
└──────────────┴───────────────────────────┴──────────┘
```

**Pros**
- Zero extra buttons or bars on screen.
- Full text label; impossible to trigger by accident.
- On Mac, right-clicking `Completed` in the sidebar lets you clear the badge without leaving Inbox or an app graph.

**Cons**
- Two taps on iPhone (open menu → tap action), which feels slow if you clear completed tasks frequently.
- The filter menu is otherwise purely about *how* the list is displayed (kind filter + grouping), so a state-changing action is slightly out of place there.
- Low discoverability—hidden until you open the menu or right-click the sidebar.

---

## Recommendation

Go with **Option 1 (Toolbar button on the Completed screen)**. Clearing a batch of finished tasks is a quick, routine action where one tap matters, and hiding the button whenever `unseenCompletedCount == 0` keeps the bar clean once you are caught up. It also fits both flat and grouped layouts without taking vertical list space. (Adding the Mac sidebar right-click from Option 3 as a small extra shortcut pairs nicely with it.)

```radio
Which placement do you want?
- Option 1: Toolbar button on the Completed screen (recommended)
  One tap on iPhone and Mac; hidden when there are no unseen tasks.
- Option 2: Compact banner at the top of the Completed list
  Explicit "Mark all read" text button above the rows; hidden when caught up.
- Option 3: Inside the filter menu (+ Mac sidebar right-click)
  Zero added chrome; two taps on iPhone.
```

---

## State Model Notes & Open Choice

Today `CompletedRowState` (`ios/Sources/ClaudioCore/CompletedRowState.swift`) has three states:

| State | Backed by | Counts in badge? | Row opacity | Deploy row wash |
| --- | --- | --- | --- | --- |
| `unseen` | Neither set, after `completedStatesBaseline` | Yes | `1.0` | Full mint |
| `unopened` | `viewedTaskIDs` (or at/before baseline) | No | `1.0` | Full mint |
| `opened` | `seenTaskIDs` (details opened on any device) | No | `0.65` | Softer mint |

Both `viewedTaskIDs` (`ViewedTasks`) and `seenTaskIDs` (`SeenTasks`) are oldest-first lists capped at 2,000 IDs and synced across devices via `TaskViews` (`POST /api/task-views`).

What **"Mark all as read"** would change immediately:
- **Count badge:** `unseenCompletedCount` drops to `0`, removing the `Completed₃` subscript on iPhone and the `Completed` sidebar badge on Mac, and syncing the new marks to other devices.
- **`NEW` divider:** `CompletedDividerVisit` normally holds the divider in place during the current visit as you scroll past rows (`markedHere`). An explicit "Mark all as read" should reset the divider visit so the `NEW` line disappears right away.
- **Row opacity & deploy wash:** depends on the choice below.

**Open choice to settle:** should "Mark all as read" mark tasks as **viewed** (`unopened`) or as **opened** (`opened`)—and should it touch already-unopened rows?

```radio
What should "Mark all as read" do to row state?
- Mark unseen tasks as viewed / unopened (recommended)
  Clears the badge and NEW divider, keeps row opacity at 1.0 and deploy wash full so you can still spot tasks you never opened.
- Mark unseen tasks as opened
  Clears the badge and NEW divider, and dims those rows (0.65 opacity, softer deploy wash). Already-unopened rows stay bright.
- Mark all completed tasks (unseen + unopened) as opened
  Clears the badge and NEW divider, and dims every completed row. Note: marking a large history could push older marks past the 2,000-ID cap in SeenTasks.
```
