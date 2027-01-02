import Foundation

/// One release's published notes. `./deploy` and `./deploy-mac` add an entry on every release
/// (`scripts/deploy/release.rb`'s `append_changelog_entry`, editing the JSON at the bottom of
/// this file in place); `ChangeLogView` shows them, newest first, split by platform.
public struct ChangelogEntry: Codable, Hashable, Sendable {
    public var platform: String
    public var version: String
    public var build: String?
    /// yyyy-MM-dd.
    public var date: String
    public var notes: String

    public init(platform: String, version: String, build: String? = nil, date: String, notes: String) {
        self.platform = platform
        self.version = version
        self.build = build
        self.date = date
        self.notes = notes
    }
}

public enum Changelog {
    /// Entries kept per platform, and shown in the sheet: generous enough for a real history,
    /// small enough that the committed JSON and the list both stay a reasonable size.
    public static let limit = 50

    /// Every entry below, decoded once. Empty if the JSON a release script wrote is somehow
    /// broken, rather than a crash over something the app itself never writes.
    public static let all: [ChangelogEntry] = decode(embeddedJSON) ?? []

    /// `all`, filtered to one platform ("ios" or "macos") and sorted newest version first.
    public static func entries(platform: String) -> [ChangelogEntry] {
        filtered(all, platform: platform)
    }

    /// `entries`, pulled out so a test can check the filter/sort against its own sample data
    /// instead of whatever `./deploy` has written into `all` so far.
    public static func filtered(_ entries: [ChangelogEntry], platform: String) -> [ChangelogEntry] {
        entries.filter { $0.platform == platform }
            .sorted { AppUpdateCheck.compareVersions($0.version, $1.version) == .orderedDescending }
    }

    static func decode(_ json: String) -> [ChangelogEntry]? {
        try? JSONDecoder().decode([ChangelogEntry].self, from: Data(json.utf8))
    }
}

// Edited in place by scripts/deploy/release.rb (append_changelog_entry) on every release: it
// matches these exact marker comments, so keep them as they are.
// CHANGELOG-JSON-START
private let embeddedJSON = #"""
[
  {
    "platform": "ios",
    "version": "0.75.0",
    "build": "133",
    "date": "2027-01-02",
    "notes": "Read and edit each loop's prompt\n\n• A loop's screen has a Prompt section with the instructions it runs, and a button to copy them\n• Edit prompt changes just the prompt, by typing or dictating, without the full settings form\n• Long prompts start collapsed; Show full prompt opens them"
  },
  {
    "platform": "ios",
    "version": "0.74.0",
    "build": "132",
    "date": "2027-01-01",
    "notes": "The Apps tab is gone from the bottom bar\n\n• Show in app graph still works: the graph now opens on top of the tab you are in, and Back returns you there\n• Orchestrator Queue moved to the three-dot menu at the top right"
  },
  {
    "platform": "ios",
    "version": "0.73.0",
    "build": "131",
    "date": "2027-01-01",
    "notes": "Recurring loops and weekly limit stats\n\n• New Loops tab to create, edit, pause, and run scheduled or event loops\n• Statistics now shows weekly plan percentages instead of API cost\n• New Loops section and Loop filter chip in Statistics with per-loop and per-run drill-downs\n• Loop tag on loop run tasks and quiet runs hidden from Cards"
  },
  {
    "platform": "ios",
    "version": "0.72.0",
    "build": "130",
    "date": "2027-01-01",
    "notes": "Notification bell and history\n\n• Tap the bell between the connection plug and the three-dot menu to see every notification Claudio pushed\n• Live unread badge, read/unread styling, and Mark all read\n• Tap any notification to open its link, question, review, or task; tapping a system push marks it read"
  },
  {
    "platform": "ios",
    "version": "0.71.0",
    "build": "129",
    "date": "2027-01-01",
    "notes": "Connect and re-point tasks by dragging in the graph\n\n• Drag from a dot on a card's edge to another card to make one task wait on the other\n• Drag an arrow's tip to another card to re-point the dependency, or to empty space to remove it\n• The graph has one layout now, the column view; the branching view is gone\n• Pinned cards keep their place, oldest first"
  },
  {
    "platform": "ios",
    "version": "0.70.0",
    "build": "128",
    "date": "2027-01-01",
    "notes": "/ now offers the selected app's own skills\n\n• In New Task, typing / also lists the skills and slash commands that live in the selected app\n• Switch the app and the suggestions follow it, whether you pick it or it is picked for you\n• If an app's list can't be loaded, you still see its last list or your global skills"
  },
  {
    "platform": "ios",
    "version": "0.69.0",
    "build": "127",
    "date": "2026-12-31",
    "notes": "Paste images into a new task\n\n• Copy a screenshot, open New Task or Follow-up and press Cmd+V, or choose Paste in the edit menu\n• Up to 10 images per task, shown as thumbnails you can remove; the agent gets them with your text\n• Images stay with your draft and with a send you need to retry\n• The Cards screen opens faster and loads more cards as you scroll"
  },
  {
    "platform": "ios",
    "version": "0.68.8",
    "build": "126",
    "date": "2026-12-31",
    "notes": "Stuck task takes over its project card\n\n• In the Cards view, a newly stuck (Needs review) task becomes the card's cover with its Retry merge or Open task button."
  },
  {
    "platform": "ios",
    "version": "0.68.7",
    "build": "125",
    "date": "2026-12-31",
    "notes": "See which Claude account a task runs on\n\n• Task details show an Account row with the email of the Claude account the task uses\n• The row follows account switches within about 30 seconds and copies on tap"
  },
  {
    "platform": "ios",
    "version": "0.68.6",
    "build": "124",
    "date": "2026-12-31",
    "notes": "One card per project\n\n• Each project now shows a single card in Cards; tap it to view and answer its open questions"
  },
  {
    "platform": "ios",
    "version": "0.68.5",
    "build": "123",
    "date": "2026-12-31",
    "notes": "What's new in 0.68.5:\n\n• Give Done project cards slight transparency so they look archived"
  },
  {
    "platform": "ios",
    "version": "0.68.4",
    "build": "122",
    "date": "2026-12-31",
    "notes": "Open running cards in VVTerm\n\n• Tap Open in VVTerm on a running project card to jump straight into its terminal session\n• Long-press a card to reach Complete in its context menu"
  },
  {
    "platform": "ios",
    "version": "0.68.3",
    "build": "121",
    "date": "2026-12-31",
    "notes": "Cards search and app filter\n\n• Pull down on the Cards view to search by app, project, task, question, or review\n• Filter Cards by app from the toolbar menu"
  },
  {
    "platform": "ios",
    "version": "0.68.2",
    "build": "120",
    "date": "2026-12-30",
    "notes": "Cards is now the default view\n\n• Claudio opens on the Cards view at launch\n• Tab order and explicit navigation stay the same"
  },
  {
    "platform": "ios",
    "version": "0.68.1",
    "build": "119",
    "date": "2026-12-30",
    "notes": "Cards puts what needs you first\n\n• Cards that need you are pinned to the top, then the active ones, then everything else, newest first in each group\n• The filter pills are gone: every project is always in one grid"
  },
  {
    "platform": "ios",
    "version": "0.68.0",
    "build": "118",
    "date": "2026-12-30",
    "notes": "Project Cards: every project at a glance\n\n• New Cards tab: each project is a card with a Draft, Plan, Run, Deploy and Done track, and you swipe inside the card to see its tasks\n• Filter cards by All, Needs me, Active or Done, and approve, answer, review or follow up right from the card\n• Give feedback on a whole project from Cards, the app graph or the Inbox, by voice or text"
  },
  {
    "platform": "ios",
    "version": "0.67.2",
    "build": "117",
    "date": "2026-12-29",
    "notes": "Inbox groups start expanded and remember collapses\n\n• Every app group in the Inbox outline now starts expanded by default\n• Collapsed app groups stay collapsed across app restarts and server switches"
  },
  {
    "platform": "ios",
    "version": "0.67.1",
    "build": "116",
    "date": "2026-12-29",
    "notes": "Wrap Tasks tab edge swipes around\n\n• Swipe from the left edge on Inbox to jump to Completed\n• Swipe from the right edge on Completed to jump back to Inbox\n• Pin apps with Inbox or Queued work to the top of the Apps list"
  },
  {
    "platform": "ios",
    "version": "0.67.0",
    "build": "115",
    "date": "2026-12-29",
    "notes": "Swipe from the screen edge to switch Tasks lists\n\n• On the Tasks tab, swipe inward from the left or right screen edge to move between Inbox, Queued, and Completed\n• Edge swipes work alongside list scrolling and row swipe actions without interfering with the system back gesture on pushed screens"
  },
  {
    "platform": "ios",
    "version": "0.66.1",
    "build": "114",
    "date": "2026-12-29",
    "notes": "The Inbox segment shows how many items need you\n\n• Tasks > Inbox now has a small count, like Inbox₆, that matches the badge on the Tasks tab\n• The count disappears when nothing needs you, and shows ₉₉₊ above 99\n• VoiceOver reads it as \"Inbox, 6 needing attention\""
  },
  {
    "platform": "ios",
    "version": "0.66.0",
    "build": "113",
    "date": "2026-12-29",
    "notes": "Mark all completed tasks as read\n\n• Open the filter menu in Completed and tap Mark all as read to clear every unseen item at once\n• Clears the unseen badge and NEW divider across all your devices via server watermark sync\n• Handles backlogs larger than 2,000 tasks without losing read state"
  },
  {
    "platform": "ios",
    "version": "0.65.1",
    "build": "112",
    "date": "2026-12-29",
    "notes": "Unseen count on the Completed subtab\n\n• The Completed subtab now shows how many finished tasks you have not seen yet as a subscript (e.g. Completed₃, capped at ₉₉₊)\n• Updates live as tasks finish or are viewed, without changing the Tasks tab badge or app icon badge"
  },
  {
    "platform": "ios",
    "version": "0.65.0",
    "build": "111",
    "date": "2026-12-29",
    "notes": "The Inbox is now an outline, grouped by status and app\n\n• Status groups split into collapsible app groups, beside a colored status line\n• Tasks read Project: Title, with outlined tags for what each one needs\n• Completing tasks have their own group, apart from Running\n• Drafts: swipe halfway to approve the task, all the way to approve its project"
  },
  {
    "platform": "ios",
    "version": "0.64.1",
    "build": "110",
    "date": "2026-12-28",
    "notes": "Task details stay open after you approve\n\n• Approving a task from its details keeps the screen open and scrolls to the top\n• Its status and buttons update live as the task is queued, runs and finishes\n• If the approval fails, the error shows at the top of the screen"
  },
  {
    "platform": "ios",
    "version": "0.64.0",
    "build": "109",
    "date": "2026-12-28",
    "notes": "Force a queued task to run now\n\n• Swipe right on a task in the Queued list to force it past the agent limit; it shows a Forced tag.\n• Forced tasks do not take one of the agent slots. They still wait for the tasks they depend on.\n• The Queued list also shows new tasks waiting to be placed, and you can drag them to change the order.\n• The app dropdown opens with the filter focused, ready to type."
  },
  {
    "platform": "ios",
    "version": "0.63.1",
    "build": "108",
    "date": "2026-12-28",
    "notes": "The Tasks tab number counts only what needs you\n\n• The number on the Tasks tab now counts tasks with open questions, documents to review, tasks that need review, drafts you can approve and new tasks that failed to send.\n• Running tasks no longer add to it, so no number means nothing is waiting for you.\n• A task that needs you for several reasons counts once."
  },
  {
    "platform": "ios",
    "version": "0.63.0",
    "build": "107",
    "date": "2026-12-27",
    "notes": "Inbox is now Tasks, with Inbox, Queued and Completed\n\n• The Inbox tab is now Tasks: switch between Inbox, Queued and Completed at the top\n• Queued lists the tasks waiting to run, in the order they will run\n• Long press a queued task and drag it to change when it runs\n• Notifications open Tasks on the matching list"
  },
  {
    "platform": "ios",
    "version": "0.62.0",
    "build": "106",
    "date": "2026-12-27",
    "notes": "Verification in task details\n\n• The details of a finished Claude task now have a Verification section, below Result\n• It lists the tests, type checks, linters and builds the agent ran, and how each one last ended\n• Unknown means the agent's command hid the result, so it is never counted as a pass\n• Only tasks merged from now on have it"
  },
  {
    "platform": "ios",
    "version": "0.61.9",
    "build": "105",
    "date": "2026-12-27",
    "notes": "Clearer follow-up button\n\n• The \"Add follow-up\" button in a task's details is now called \"Follow-up task\"."
  },
  {
    "platform": "ios",
    "version": "0.61.8",
    "build": "104",
    "date": "2026-12-27",
    "notes": "Inbox projects collapse into accordions\n\n• Each project's drafts in the Inbox start collapsed, showing the title and how many drafts it has\n• Tap a project header to show or hide its drafts\n• Approve project is its own button, so it works without opening the section\n• Sections you open stay open while you read a task and come back"
  },
  {
    "platform": "ios",
    "version": "0.61.7",
    "build": "103",
    "date": "2026-12-27",
    "notes": "New tasks send in the background\n\n• New Task closes as soon as you tap Send, so you can keep using the app\n• A failed send shows a banner with Retry, Copy and Dismiss, and your text is kept\n• Retrying never creates the same task twice"
  },
  {
    "platform": "ios",
    "version": "0.61.6",
    "build": "102",
    "date": "2026-12-27",
    "notes": "A smaller emblem on the app icon\n\n• The white emblem on the Home Screen icon is 25% smaller, with more green around it."
  },
  {
    "platform": "ios",
    "version": "0.61.5",
    "build": "101",
    "date": "2026-12-27",
    "notes": "The New line sits above the project name\n\n• Completed with Group by project on: one New line now sits above the name of the first project with nothing new, outside the cards\n• A project with both new and seen tasks stays whole above the line"
  },
  {
    "platform": "ios",
    "version": "0.61.4",
    "build": "100",
    "date": "2026-12-27",
    "notes": "The New line shows in Completed\n\n• Completed draws a New line between tasks you have not seen and the ones you have, every time you open the tab, come back to the app or pull to refresh\n• Grouped by project, each project gets its own New line\n• The line no longer goes missing when an opened task, question or document is on top, or when all the first tasks are new"
  },
  {
    "platform": "ios",
    "version": "0.61.3",
    "build": "99",
    "date": "2026-12-26",
    "notes": "Green app icon\n\n• Updated the Claudio app icon to a green (#006847) background with a white sunburst"
  },
  {
    "platform": "ios",
    "version": "0.61.2",
    "build": "98",
    "date": "2026-12-26",
    "notes": "New Task text now survives closes, crashes and freezes\n\n• If you close, crash, freeze or swipe down out of a half-written New Task, your text is still there when you reopen it\n• Cancel still discards it"
  },
  {
    "platform": "ios",
    "version": "0.61.1",
    "build": "97",
    "date": "2026-12-26",
    "notes": "Completed list now shows a NEW divider instead of per-row dots\n\n• A single NEW line marks where todays unseen tasks end, instead of a blue dot on each row\n• Works in both the flat and the grouped-by-project Completed list"
  },
  {
    "platform": "ios",
    "version": "0.61.0",
    "build": "96",
    "date": "2026-12-26",
    "notes": "Change Log menu item, plus task and copy-button polish\n\n• New Change Log item in the ••• menu lists every release's notes, highlighting the version you're running\n• Task details' project selector now gets its own line\n• Copy buttons are inline, one per piece of text, instead of a separate row of chips\n• On Mac, Open in VVTerm is now Open in Herdr"
  },
  {
    "platform": "ios",
    "version": "0.60.0",
    "build": "95",
    "date": "2026-12-26",
    "notes": "Current release."
  },
  {
    "platform": "macos",
    "version": "0.19.0",
    "build": "55",
    "date": "2027-01-02",
    "notes": "Read and edit each loop's prompt\n\n• A loop's screen has a Prompt section with the instructions it runs, and a button to copy them\n• Edit prompt changes just the prompt, by typing or dictating, without the full settings form\n• Long prompts start collapsed; Show full prompt opens them"
  },
  {
    "platform": "macos",
    "version": "0.18.0",
    "build": "54",
    "date": "2027-01-01",
    "notes": "Recurring loops and weekly limit stats\n\n• New Loops sidebar row (⌘6) to create, edit, pause, and run scheduled or event loops\n• Statistics now shows weekly plan percentages instead of API cost\n• New Loops section and Loop filter chip in Statistics with per-loop and per-run drill-downs\n• Loop tag on loop run tasks and quiet runs hidden from Cards"
  },
  {
    "platform": "macos",
    "version": "0.17.0",
    "build": "53",
    "date": "2027-01-01",
    "notes": "Notification bell and history\n\n• Click the bell in the toolbar before the three-dot menu to see every notification Claudio pushed\n• Live unread badge, read/unread styling, and Mark all read\n• Click any notification to open its link, question, review, or task; clicking a Mac notification marks it read"
  },
  {
    "platform": "macos",
    "version": "0.16.0",
    "build": "52",
    "date": "2027-01-01",
    "notes": "Connect and re-point tasks by dragging in the graph\n\n• Drag from a dot on a card's edge to another card to make one task wait on the other\n• Drag an arrow's tip to another card to re-point the dependency, or to empty space to remove it\n• The graph has one layout now, the column view; the branching view is gone\n• Pinned cards keep their place, oldest first"
  },
  {
    "platform": "macos",
    "version": "0.15.0",
    "build": "51",
    "date": "2027-01-01",
    "notes": "/ now offers the selected app's own skills\n\n• In New Task, typing / also lists the skills and slash commands that live in the selected app\n• Switch the app and the suggestions follow it, whether you pick it or it is picked for you\n• If an app's list can't be loaded, you still see its last list or your global skills"
  },
  {
    "platform": "macos",
    "version": "0.14.0",
    "build": "50",
    "date": "2026-12-31",
    "notes": "Paste images into a new task\n\n• Copy a screenshot, open New Task (or Follow-up) and press Cmd+V, in the window or the floating panel\n• Image files copied in Finder work too\n• Up to 10 images per task, shown as thumbnails you can remove; the agent gets them with your text\n• The Cards screen opens faster and loads more cards as you scroll"
  },
  {
    "platform": "macos",
    "version": "0.13.9",
    "build": "49",
    "date": "2026-12-31",
    "notes": "Open in Herdr works again\n\n• Open in Herdr opens the task in a new tab of one Herdr space named claudio\n• Tabs are named with the app, task number and title\n• Herdr starts by itself when it is closed, and a failed connection stays on screen so you can read why"
  },
  {
    "platform": "macos",
    "version": "0.13.8",
    "build": "48",
    "date": "2026-12-31",
    "notes": "What's new in 0.13.8:\n\n• Review page: a failed Revert does not send a held text over a newer save\n• docs: the runner commits a review's edits to main\n• api: tell a retried revision task not to apply the edits again\n• runner: skip writing a document that can never reach main\n• store: never plan or run a task from the text before a review's edits\n• Review page: keep unsent text when Revert fails, and draw nothing between a tap and its click\n• Review page: list comments again once a block is redrawn\n• api: list the edits in the approval note and the revision prompt"
  },
  {
    "platform": "macos",
    "version": "0.13.7",
    "build": "47",
    "date": "2026-12-31",
    "notes": "Stuck task takes over its project card\n\n• In the Cards view, a newly stuck (Needs review) task becomes the card's cover with its Retry merge or Open task button."
  },
  {
    "platform": "macos",
    "version": "0.13.6",
    "build": "46",
    "date": "2026-12-31",
    "notes": "One card per project\n\n• Each project now shows a single card in Cards; tap it to view and answer its open questions"
  },
  {
    "platform": "macos",
    "version": "0.13.5",
    "build": "45",
    "date": "2026-12-31",
    "notes": "What's new in 0.13.5:\n\n• Give Done project cards slight transparency so they look archived"
  },
  {
    "platform": "macos",
    "version": "0.13.4",
    "build": "44",
    "date": "2026-12-31",
    "notes": "Open running cards in Herdr\n\n• Click Open in Herdr on a running project card to jump straight into its terminal session\n• Right-click a card to reach Complete in its context menu"
  },
  {
    "platform": "macos",
    "version": "0.13.3",
    "build": "43",
    "date": "2026-12-31",
    "notes": "Cards search and app filter\n\n• Search Cards from the toolbar by app, project, task, question, or review\n• Filter Cards by app from the toolbar menu"
  },
  {
    "platform": "macos",
    "version": "0.13.2",
    "build": "42",
    "date": "2026-12-30",
    "notes": "Cards is now the default view\n\n• Claudio opens on the Cards view at launch\n• Sidebar order, shortcuts (⌘1–⌘5) and explicit navigation stay the same"
  },
  {
    "platform": "macos",
    "version": "0.13.1",
    "build": "41",
    "date": "2026-12-30",
    "notes": "Cards puts what needs you first\n\n• Cards that need you are pinned to the top, then the active ones, then everything else, newest first in each group\n• The filter pills are gone: every project is always in one grid (⌘4)"
  },
  {
    "platform": "macos",
    "version": "0.13.0",
    "build": "40",
    "date": "2026-12-30",
    "notes": "Project Cards: every project at a glance\n\n• New Cards view in the sidebar (⌘4): each project is a card with a Draft, Plan, Run, Deploy and Done track; Orchestrator Queue moved to ⌘5\n• Filter cards by All, Needs me, Active or Done, and approve, answer, review or follow up right from the card\n• Give feedback on a whole project from Cards, the app graph or the Inbox"
  },
  {
    "platform": "macos",
    "version": "0.12.2",
    "build": "39",
    "date": "2026-12-29",
    "notes": "Inbox groups start expanded and remember collapses\n\n• Every app group in the Inbox outline now starts expanded by default\n• Collapsed app groups stay collapsed across app restarts and server switches"
  },
  {
    "platform": "macos",
    "version": "0.12.1",
    "build": "38",
    "date": "2026-12-29",
    "notes": "Pin apps with pending work\n\n• Apps with draft, queued, running or review work stay pinned at the top of the sidebar"
  },
  {
    "platform": "macos",
    "version": "0.12.0",
    "build": "37",
    "date": "2026-12-29",
    "notes": "Mark all completed tasks as read\n\n• Open the filter menu in Completed or right-click Completed in the sidebar and choose Mark all as read\n• Clears the unseen sidebar badge and NEW divider across all your devices via server watermark sync\n• Handles backlogs larger than 2,000 tasks without losing read state"
  },
  {
    "platform": "macos",
    "version": "0.11.1",
    "build": "36",
    "date": "2026-12-29",
    "notes": "Unseen count on Completed in the sidebar\n\n• The Completed entry in the sidebar now shows a badge with how many finished tasks you have not seen yet\n• Updates live as tasks finish or are viewed, alongside the Inbox badge"
  },
  {
    "platform": "macos",
    "version": "0.11.0",
    "build": "35",
    "date": "2026-12-29",
    "notes": "The Inbox is now an outline, grouped by status and app\n\n• Status groups split into collapsible app groups, beside a colored status line\n• Tasks read Project: Title, with outlined tags for what each one needs\n• Completing tasks have their own group, apart from Running\n• Drafts: swipe to approve a task, or right-click to approve the task or its project"
  },
  {
    "platform": "macos",
    "version": "0.10.1",
    "build": "34",
    "date": "2026-12-28",
    "notes": "Task details stay open after you approve\n\n• Approving a task from its details keeps it selected and open, in Inbox and Queued, and scrolls to the top\n• Its status and buttons update live as the task is queued, runs and finishes\n• If the approval fails, the error shows at the top of the screen"
  },
  {
    "platform": "macos",
    "version": "0.10.0",
    "build": "33",
    "date": "2026-12-28",
    "notes": "Force a queued task to run now\n\n• Right-click a task in the Queued list and choose Force run (or swipe right) to run it past the agent limit; it shows a Forced tag.\n• Forced tasks do not take one of the agent slots. They still wait for the tasks they depend on.\n• The Queued list also shows new tasks waiting to be placed, and you can drag them to change the order."
  },
  {
    "platform": "macos",
    "version": "0.9.1",
    "build": "32",
    "date": "2026-12-28",
    "notes": "The Inbox number counts only what needs you\n\n• The number on Inbox in the sidebar now counts tasks with open questions, documents to review, tasks that need review, drafts you can approve and new tasks that failed to send.\n• Running tasks no longer add to it, so no number means nothing is waiting for you.\n• A task that needs you for several reasons counts once."
  },
  {
    "platform": "macos",
    "version": "0.9.0",
    "build": "31",
    "date": "2026-12-27",
    "notes": "Tasks in the sidebar, with Inbox, Queued and Completed\n\n• The sidebar has a Tasks group with Inbox, Queued and Completed\n• Queued lists the tasks waiting to run, in running order; drag one to change when it runs\n• Shortcuts changed: Cmd-1 Inbox, Cmd-2 Queued, Cmd-3 Completed, Cmd-4 Orchestrator Queue\n• The command palette has Open Queued"
  },
  {
    "platform": "macos",
    "version": "0.8.0",
    "build": "30",
    "date": "2026-12-27",
    "notes": "Verification in task details\n\n• The details of a finished Claude task now have a Verification section, below Result\n• It lists the tests, type checks, linters and builds the agent ran, and how each one last ended\n• Unknown means the agent's command hid the result, so it is never counted as a pass\n• Only tasks merged from now on have it"
  },
  {
    "platform": "macos",
    "version": "0.7.15",
    "build": "29",
    "date": "2026-12-27",
    "notes": "Clearer follow-up button\n\n• The \"Add follow-up\" button in a task's details is now called \"Follow-up task\"."
  },
  {
    "platform": "macos",
    "version": "0.7.14",
    "build": "28",
    "date": "2026-12-27",
    "notes": "Inbox projects collapse into accordions\n\n• Each project's drafts in the Inbox start collapsed, showing the title and how many drafts it has\n• Click a project header to show or hide its drafts\n• Approve project is its own button, so it works without opening the section\n• Sections you open stay open while you read a task and come back"
  },
  {
    "platform": "macos",
    "version": "0.7.13",
    "build": "27",
    "date": "2026-12-27",
    "notes": "New tasks send in the background\n\n• New Task closes as soon as you tap Send, so you can keep using the app\n• A failed send shows a banner with Retry, Copy and Dismiss, and your text is kept\n• Retrying never creates the same task twice"
  },
  {
    "platform": "macos",
    "version": "0.7.12",
    "build": "26",
    "date": "2026-12-27",
    "notes": "A smaller emblem on the app icon\n\n• The white emblem on the Dock icon is 25% smaller, with more green around it."
  },
  {
    "platform": "macos",
    "version": "0.7.11",
    "build": "25",
    "date": "2026-12-27",
    "notes": "The New line sits above the project name\n\n• Completed with Group by project on: one New line now sits above the name of the first project with nothing new, outside the cards\n• A project with both new and seen tasks stays whole above the line"
  },
  {
    "platform": "macos",
    "version": "0.7.10",
    "build": "24",
    "date": "2026-12-27",
    "notes": "The New line in Completed is more reliable\n\n• The New line between unseen and already seen tasks shows whenever there are new ones on top\n• Grouped by project, each project gets its own New line"
  },
  {
    "platform": "macos",
    "version": "0.7.9",
    "build": "23",
    "date": "2026-12-26",
    "notes": "Green app icon\n\n• Updated the Claudio app icon to a green (#006847) background with a white sunburst"
  },
  {
    "platform": "macos",
    "version": "0.7.8",
    "build": "22",
    "date": "2026-12-26",
    "notes": "New Task text now survives closes, crashes and freezes\n\n• If you close, crash, freeze or swipe down out of a half-written New Task, your text is still there when you reopen it\n• Cancel still discards it"
  },
  {
    "platform": "macos",
    "version": "0.7.7",
    "build": "21",
    "date": "2026-12-26",
    "notes": "Completed list now shows a NEW divider instead of per-row dots\n\n• A single NEW line marks where todays unseen tasks end, instead of a blue dot on each row\n• Works in both the flat and the grouped-by-project Completed list"
  },
  {
    "platform": "macos",
    "version": "0.7.6",
    "build": "20",
    "date": "2026-12-26",
    "notes": "Current release."
  }
]
"""#
// CHANGELOG-JSON-END
