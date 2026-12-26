# Task details: redesigning the Summary section

Today every row in `Summary` — State, App, Kind, Created, Started, Runner, Model, Branch,
Worktree, Plan, tmux — reads at the same visual weight. The goal here is a hierarchy: **Status**
first, **App** second, **Kind** always visible but quiet, the dates lowest, Branch gone, and
Worktree/Plan/tmux tucked behind a collapsed accordion. `Open in VVTerm` stays easy to reach;
`Copy attach command` is dropped (see the note at the end). Runner is treated differently in each
version below — it's almost always the same value, so each design finds its own way to shrink it
rather than hiding it the same way twice.

Three versions follow, all buildable in SwiftUI with `List`/`Form` + `LabeledContent` +
`DisclosureGroup`, matching how the rest of the screen is already built. Sample data stands in for
a real task; all three use the same four task states so only the layout differs.

To keep this document to a readable number of images, the **Running** state is shown both with
the accordion collapsed and expanded (to show the mechanic once), while **Draft**, **Needs
review** and **Done** are shown collapsed only — that's how they'd normally be seen, and it's
enough to judge the design for each state.

## My recommendation: Version 2, Compact rows

It gets the full hierarchy — big colored status, bold app, quiet kind, de-emphasized runner,
tucked-away dates and internals — without inventing a new container. It's still `LabeledContent`
rows in a `List`/grouped `Form`, so it costs the least to build, stays visually consistent with
every other section on this screen (Details, Dependencies, Open questions), and the Mac's grouped
`Form` style already renders rows like this today. Version 1's hero card reads great but is a
bigger visual departure from the rest of the app; Version 3's colored status banner is the boldest
statement but risks reading as a persistent alert banner, especially in red for "Needs review".

```radio
Which Summary layout should we build?
- **B. Compact rows** (recommended)
  Same row-based layout as today, re-weighted: status is bigger and bold, app is bold, kind and
  runner shrink to quiet caption text, dates and internals move to the bottom/accordion. Lowest
  implementation risk, most consistent with the rest of the screen.
  ![Version 2, Running, collapsed](images/task-details-redesign/v2-rows-running-collapsed.png)
- **A. Hero card**
  Status becomes a large pill at the top of its own card, app is a big headline next to a small
  kind tag, `Open in VVTerm` sits right inside the card. Runner and Model move entirely into the
  accordion. The boldest redesign of the three.
  ![Version 1, Running, collapsed](images/task-details-redesign/v1-hero-running-collapsed.png)
- **C. Status banner**
  A full-width colored banner carries the status and a small "via `<runner>`" tag. App and kind
  sit below it, dates as two small side-by-side tiles. Most colorful, most opinionated.
  ![Version 3, Running, collapsed](images/task-details-redesign/v3-banner-running-collapsed.png)
```

---

## Version 1 — Hero card

A rounded card opens the section: a large colored status pill alone on its own line, then the app
name as a bold headline with the kind as a small tag beside it, any orchestrator/runtime error
banner, then `Open in VVTerm` as a full-width button built into the card. A quiet caption line
below holds the dates (`Created yesterday · Started 10 minutes ago`). **Runner and Model move
entirely into the accordion** labeled "Runner & session details" — on a task that is "almost
always the same" runner, this hides it until someone asks. Branch is gone; Worktree, Plan and tmux
(with its copy icon) live in the same accordion, in that order. A draft's App row becomes the app
picker with the "Not placed yet" tag, right in the same spot.

| State | Collapsed | Expanded |
|---|---|---|
| Running | ![Running, collapsed](images/task-details-redesign/v1-hero-running-collapsed.png) | ![Running, expanded](images/task-details-redesign/v1-hero-running-expanded.png) |

![Draft](images/task-details-redesign/v1-hero-draft.png)
![Needs review](images/task-details-redesign/v1-hero-needs-review.png)
![Done](images/task-details-redesign/v1-hero-done.png)

A done task with no live tmux session shows no `Open in VVTerm` button and no accordion row for
tmux, same as today's logic — the accordion only appears when it has something to hold.

**iOS vs. Mac:** the card and its button render the same in a `Form` on both; macOS's grouped
`Form` style (from the December 2026 change) already draws rows this way, so the card is just one
more `Section`.

## Version 2 — Compact rows (recommended)

Stays a plain row list, the same shape the screen uses everywhere else, but re-weights each row:
**State** is the only row with a large bold pill. **App** is bold, same size as today. **Kind**
drops to a small caption-weight row directly under it — always visible, never hidden, just quiet.
**Runner shows as one small muted caption row** (`PC · gemini-4-hydrogen`, Runner and Model
together) right there in the flow — visible at a glance but clearly de-emphasized by size and
color rather than tucked away. `Open in VVTerm` is a distinct tinted row placed right after that,
before the dates. Created/Started/Completed become small muted rows at the bottom. An accordion,
"Worktree, plan & session", holds only Worktree/Plan/tmux (Runner and Model stay above, so nothing
repeats). Branch is gone. A draft's App row becomes the picker inline, same position as today.

| State | Collapsed | Expanded |
|---|---|---|
| Running | ![Running, collapsed](images/task-details-redesign/v2-rows-running-collapsed.png) | ![Running, expanded](images/task-details-redesign/v2-rows-running-expanded.png) |

![Draft](images/task-details-redesign/v2-rows-draft.png)
![Needs review](images/task-details-redesign/v2-rows-needs-review.png)
![Done](images/task-details-redesign/v2-rows-done.png)

**iOS vs. Mac:** identical row structure; this is the version closest to what grouped `Form`
already renders on the Mac today, so there's effectively no Mac-specific work.

## Version 3 — Status banner

The boldest option. A full-bleed, tinted banner (colored to match the status, e.g. indigo wash for
Running, red wash for Needs review) opens the card with the status label large on the left and a
small "via `<runner>`" tag on the right — **Runner's only appearance is this one quiet tag**; Model
moves to the accordion along with Worktree, Plan and tmux. Below the banner: app as a bold
headline with the kind tag beside it, then any error banner, then `Open in VVTerm`. Dates render
as two (or three) small side-by-side stat tiles, clearly the quietest thing on the card. An
accordion labeled "More" holds Model/Worktree/Plan/tmux. Branch is gone. A draft's App row becomes
the picker in the same spot; a draft has no runner yet, so the banner shows status alone.

| State | Collapsed | Expanded |
|---|---|---|
| Running | ![Running, collapsed](images/task-details-redesign/v3-banner-running-collapsed.png) | ![Running, expanded](images/task-details-redesign/v3-banner-running-expanded.png) |

![Draft](images/task-details-redesign/v3-banner-draft.png)
![Needs review](images/task-details-redesign/v3-banner-needs-review.png)
![Done](images/task-details-redesign/v3-banner-done.png)

**iOS vs. Mac:** the only version where I'd consider a Mac-specific tweak — a full-bleed tinted
banner reads naturally in iOS's edge-to-edge `List` rows, but macOS's grouped `Form` draws rows
with margins on both sides, so the banner would sit inset inside the row rather than bleeding to
the window edge. Visually close enough that I wouldn't treat it as a real difference, just a minor
inset.

---

## What happens to "Copy attach command"

All three designs drop the `Copy attach command` button as a copy-to-clipboard action. For
reference, here's what it did: it's **Mac-only**
(`ios/Sources/Claudio/Mac/CopyAttachCommandButton.swift`) and renders only next to
`Open in VVTerm` when a task has a tmux session. Tapping it copies `tmux attach -t '<session>'` to
the clipboard, so you can paste it into any terminal window — useful on a Mac if you'd rather
attach by hand (iTerm, Terminal.app, over SSH) than let the VVTerm Shortcut do it.

Rather than bring it back as-is, it's being replaced with an **"Open in Herdr"** action — Herdr
is your terminal emulator, so tapping it opens Herdr attached to the task's tmux session directly,
instead of copying a command for you to paste. That's filed as its own follow-up task
(Claudio task 952), to land in this project once this design is approved; all three accordions
have an obvious spot for it, in the same place `Copy attach command` used to sit, next to
`Open in VVTerm`.
