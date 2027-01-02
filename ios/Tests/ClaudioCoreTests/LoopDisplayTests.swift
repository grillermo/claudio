import Foundation
import Testing
import ClaudioCore

@Suite struct LoopDisplayTests {
    private let calendar: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(secondsFromGMT: -6 * 3600)!
        return c
    }()

    private func date(_ y: Int, _ m: Int, _ d: Int, _ h: Int, _ min: Int) -> Date {
        calendar.date(from: DateComponents(year: y, month: m, day: d, hour: h, minute: min))!
    }

    @Test func triggerSummariesCoverDailyWeeklyWeekdaysMonthlyAndEvent() {
        let daily = ClaudioLoop(
            id: 1, slug: "a", name: "App updates", trigger: .schedule,
            schedule: LoopSchedule(kind: .daily, hour: 9, minute: 0),
            app: "server", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: daily) == "Every day at 9:00")
        #expect(LoopDisplay.listSubtitle(for: daily) == "Every day at 9:00 · runs in server")

        let weekdays = ClaudioLoop(
            id: 2, slug: "b", name: "B", trigger: .schedule,
            schedule: LoopSchedule(kind: .weekly, hour: 14, minute: 5, weekdays: [1, 2, 3, 4, 5]),
            app: "claudio", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: weekdays) == "Weekdays at 14:05")

        let customDays = ClaudioLoop(
            id: 3, slug: "c", name: "C", trigger: .schedule,
            schedule: LoopSchedule(kind: .weekly, hour: 10, minute: 30, weekdays: [4, 1]),
            app: "claudio", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: customDays) == "Mon, Thu at 10:30")

        let monthly = ClaudioLoop(
            id: 4, slug: "d", name: "D", trigger: .schedule,
            schedule: LoopSchedule(kind: .monthly, hour: 8, minute: 0, day: 15),
            app: "server", prompt: "p"
        )
        #expect(LoopDisplay.triggerSummary(for: monthly) == "Monthly on day 15 at 8:00")

        let event = ClaudioLoop(
            id: 5, slug: "sentry", name: "Sentry investigations", trigger: .event,
            app: "daisolar-chat", prompt: "Investigate {{issue_id}}", placeholders: ["issue_id"]
        )
        #expect(LoopDisplay.triggerSummary(for: event) == "Event")
        #expect(LoopDisplay.listSubtitle(for: event) == "Event · daisolar-chat")
    }

    @Test func relativeDateTimeLabelsHandleTodayYesterdayTomorrowAndDates() {
        let now = date(2027, 1, 2, 12, 0)
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 2, 9, 0), now: now, calendar: calendar) == "Today 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 1, 9, 0), now: now, calendar: calendar) == "Yesterday 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 3, 9, 0), now: now, calendar: calendar) == "Tomorrow 9:00")
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 15, 8, 33), now: now, calendar: calendar) == "Jan 15, 8:33")
        #expect(LoopDisplay.dateTimeLabel(date(2026, 12, 30, 8, 33), now: now, calendar: calendar) == "Dec 30, 2026, 8:33")
    }

    @Test func dateTimeLabelIsGregorianWhateverTheCallersCalendar() {
        var buddhist = Calendar(identifier: .buddhist)
        buddhist.timeZone = calendar.timeZone
        let now = date(2027, 1, 2, 12, 0)
        #expect(LoopDisplay.dateTimeLabel(date(2026, 12, 30, 8, 33), now: now, calendar: buddhist) == "Dec 30, 2026, 8:33")

        var islamic = Calendar(identifier: .islamicUmmAlQura)
        islamic.timeZone = calendar.timeZone
        #expect(LoopDisplay.dateTimeLabel(date(2027, 1, 15, 8, 33), now: now, calendar: islamic) == "Jan 15, 8:33")
    }

    @Test func liveListStateKeepsALoopThatReusesADeletedLoopsSlug() {
        let old = ClaudioLoop(id: 1, slug: "a", name: "Old", trigger: .event, app: "x", prompt: "p", createdAt: Date(timeIntervalSince1970: 100))
        let reused = ClaudioLoop(id: 2, slug: "a", name: "New", trigger: .event, app: "x", prompt: "p", createdAt: Date(timeIntervalSince1970: 200))
        var oldDeleted = old
        oldDeleted.deletedAt = Date(timeIntervalSince1970: 150)

        let list = LoopsListState.applying(oldDeleted, deleted: true, to: [reused])
        #expect(list.map(\.id) == [2])
    }

    @Test func listLastRunLineAndBadgesReflectLoopState() {
        let now = date(2027, 1, 1, 11, 0)
        let running = ClaudioLoop(
            id: 1, slug: "app-updates", name: "App updates", enabled: true, trigger: .schedule,
            schedule: LoopSchedule(kind: .daily, hour: 9, minute: 0),
            app: "server", prompt: "p",
            nextRunAt: date(2027, 1, 2, 9, 0),
            lastRun: LoopRunBrief(id: 10, status: "started", taskId: 450, taskStatus: "done", createdAt: date(2027, 1, 1, 9, 0))
        )
        #expect(LoopDisplay.lastRunLine(for: running, now: now, calendar: calendar) == "Last run today 9:00: Done")
        #expect(LoopDisplay.listBadges(for: running, now: now, calendar: calendar) == [
            LoopBadge(text: "Next: tomorrow 9:00", tone: .gray),
        ])

        var paused = running
        paused.enabled = false
        paused.nextRunAt = nil
        paused.lastRun = nil
        #expect(LoopDisplay.lastRunLine(for: paused, now: now, calendar: calendar) == "No runs yet")
        #expect(LoopDisplay.listBadges(for: paused, now: now, calendar: calendar) == [
            LoopBadge(text: "Paused", tone: .gray),
        ])

        var open = running
        open.openRun = LoopRunBrief(id: 11, status: "started", taskId: 455, taskStatus: "running", createdAt: now)
        #expect(LoopDisplay.listBadges(for: open, now: now, calendar: calendar) == [
            LoopBadge(text: "Running", tone: .indigo),
            LoopBadge(text: "Next: tomorrow 9:00", tone: .gray),
        ])
    }

    @Test func runLabelsAndPillsCoverCreatedTasksNoTasksMissedSkippedWaitingAndNeedsReview() {
        let now = date(2027, 1, 1, 11, 0)

        let withTasks = LoopRun(
            id: 1, loopId: 1, cause: "schedule", scheduledAt: date(2027, 1, 1, 9, 0),
            status: "started", taskId: 450, taskStatus: "done",
            taskSummary: "31 apps checked, 2 tasks created\nSecond line ignored",
            tasks: [
                LoopRunTask(id: 1, taskId: 451, app: "readitsoon", title: "Update readitsoon", subject: "readitsoon", fingerprint: "a@1", taskStatus: "queued"),
                LoopRunTask(id: 2, taskId: 452, app: "devin", title: "Update devin", subject: "devin", fingerprint: "b@2", taskStatus: "draft"),
            ],
            createdAt: date(2027, 1, 1, 9, 0)
        )
        #expect(LoopDisplay.runTitle(withTasks, now: now, calendar: calendar) == "Today 9:00")
        #expect(LoopDisplay.runSubtitle(withTasks) == "31 apps checked, 2 tasks created")
        #expect(LoopDisplay.runStatusPill(withTasks) == nil)
        #expect(LoopDisplay.taskPill(withTasks.tasks[0]) == LoopBadge(text: "readitsoon", tone: .blue))
        #expect(LoopDisplay.taskPill(withTasks.tasks[1]) == LoopBadge(text: "devin: needs approval", tone: .orange))

        let quietDone = LoopRun(
            id: 2, loopId: 1, cause: "schedule", scheduledAt: date(2026, 12, 31, 9, 0),
            status: "started", taskId: 440, taskStatus: "done",
            taskSummary: "31 apps checked, 0 tasks created",
            tasks: [],
            createdAt: date(2026, 12, 31, 9, 0)
        )
        #expect(LoopDisplay.runStatusPill(quietDone) == LoopBadge(text: "Done", tone: .green))

        let missed = LoopRun(
            id: 3, loopId: 1, cause: "schedule", scheduledAt: date(2026, 12, 30, 9, 0),
            status: "missed", createdAt: date(2026, 12, 30, 9, 15)
        )
        #expect(LoopDisplay.runSubtitle(missed) == "The server was off at the scheduled time")
        #expect(LoopDisplay.runStatusPill(missed) == LoopBadge(text: "Missed", tone: .gray))

        let stuck = LoopRun(
            id: 4, loopId: 1, cause: "manual", status: "started", taskId: 430,
            taskStatus: "needs_review", taskError: "Session lost\nMore detail",
            createdAt: date(2027, 1, 1, 10, 0)
        )
        #expect(LoopDisplay.runTitle(stuck, now: now, calendar: calendar) == "Today 10:00 · Manual")
        #expect(LoopDisplay.runSubtitle(stuck) == "Session lost")
        #expect(LoopDisplay.runStatusPill(stuck) == LoopBadge(text: "Needs review", tone: .red))

        let pausedEvent = LoopRun(
            id: 5, loopId: 2, cause: "event", subject: "7922990008",
            vars: ["issue_id": "7922990008"], status: "skipped", reason: "paused",
            createdAt: date(2027, 1, 1, 10, 5)
        )
        #expect(LoopDisplay.runTitle(pausedEvent, now: now, calendar: calendar) == "Today 10:05 · 7922990008")
        #expect(LoopDisplay.runSubtitle(pausedEvent) == "Skipped while paused")
        #expect(LoopDisplay.canStartPausedRun(pausedEvent))

        let waitingEvent = LoopRun(
            id: 6, loopId: 2, cause: "event", subject: "7922990009",
            status: "waiting", createdAt: date(2027, 1, 1, 10, 10)
        )
        #expect(LoopDisplay.runSubtitle(waitingEvent) == "Waiting for the open run to finish")
        #expect(LoopDisplay.runStatusPill(waitingEvent) == LoopBadge(text: "Waiting", tone: .gray))
        #expect(!LoopDisplay.canStartPausedRun(waitingEvent))
    }

    @Test func modelLabelUsesAvailableLabelsOrHumanizesAliases() {
        #expect(LoopDisplay.modelLabel("", availableLabels: [:]) == "Default")
        #expect(LoopDisplay.modelLabel("sonnet", availableLabels: [:]) == "Sonnet")
        #expect(LoopDisplay.modelLabel("claude-sonnet-4-6", availableLabels: ["claude-sonnet-4-6": "Sonnet 4.6"]) == "Sonnet 4.6")
        #expect(LoopDisplay.modelLabel("custom-model", availableLabels: [:]) == "custom-model")
    }

    @Test func liveListStateAppliesUpdatedAndDeletedEventsInStableOrder() {
        let t1 = Date(timeIntervalSince1970: 100)
        let t2 = Date(timeIntervalSince1970: 200)
        let a = ClaudioLoop(id: 1, slug: "a", name: "A", trigger: .event, app: "x", prompt: "p", createdAt: t1, updatedAt: t1)
        let b = ClaudioLoop(id: 2, slug: "b", name: "B", trigger: .event, app: "y", prompt: "p", createdAt: t2, updatedAt: t2)

        var list = LoopsListState.applying(b, deleted: false, to: [])
        list = LoopsListState.applying(a, deleted: false, to: list)
        #expect(list.map(\.slug) == ["a", "b"])

        var aEdited = a
        aEdited.name = "A edited"
        list = LoopsListState.applying(aEdited, deleted: false, to: list)
        #expect(list.map(\.name) == ["A edited", "B"])

        var aDeleted = aEdited
        aDeleted.deletedAt = Date(timeIntervalSince1970: 300)
        list = LoopsListState.applying(aDeleted, deleted: true, to: list)
        #expect(list.map(\.slug) == ["b"])

        #expect(LoopsListState.isDeletion(ServerEvent(type: "loop.deleted", loop: aDeleted)))
        #expect(LoopsListState.isDeletion(ServerEvent(type: "loop.updated", loop: aDeleted)))
        #expect(!LoopsListState.isDeletion(ServerEvent(type: "loop.updated", loop: b)))
    }

    @Test func liveListStateIgnoresUpdatesForADeletedLoop() {
        let old = ClaudioLoop(id: 1, slug: "a", name: "Old", trigger: .event, app: "x", prompt: "p", createdAt: Date(timeIntervalSince1970: 100))
        let reused = ClaudioLoop(id: 2, slug: "a", name: "New", trigger: .event, app: "x", prompt: "p", createdAt: Date(timeIntervalSince1970: 200))
        var oldDeleted = old
        oldDeleted.deletedAt = Date(timeIntervalSince1970: 150)

        var state = LoopsListState()
        var list = state.merging(old, deleted: false, into: [])
        list = state.merging(oldDeleted, deleted: true, into: list)
        // The server read this before the delete and published it after.
        list = state.merging(old, deleted: false, into: list)
        #expect(list.isEmpty)
        #expect(state.isDeleted(old.id))
        #expect(state.excludingDeleted([old, reused]).map(\.id) == [2])
        // A new loop with the same slug has its own id.
        #expect(state.merging(reused, deleted: false, into: list).map(\.id) == [2])
    }
}

@Suite struct LoopTaskWatchTests {
    @Test func countsOnlyStatusChangesOfTasksAlreadyShown() {
        #expect(!LoopTaskWatch.changed(from: [:], to: [1: "queued"]))
        #expect(!LoopTaskWatch.changed(from: [1: "queued"], to: [1: "queued", 2: "draft"]))
        #expect(!LoopTaskWatch.changed(from: [1: "queued"], to: [:]))
        #expect(LoopTaskWatch.changed(from: [1: "queued"], to: [1: "running"]))
        #expect(LoopTaskWatch.changed(from: [1: "running"], to: [1: ""]))
    }

    @Test func watchesRunCreatedAndDeployTasks() {
        let created = LoopRunTask(id: 1, taskId: 11, deployTaskId: 12, app: "web", title: "t", subject: "s", fingerprint: "f", taskStatus: "draft")
        let run = LoopRun(id: 1, loopId: 1, status: "started", taskId: 10, tasks: [created])
        #expect(LoopTaskWatch.statuses(of: [run], in: []) == [10: "", 11: "", 12: ""])
    }
}

@Suite struct LoopPromptDisplayTests {
    @Test func shortPromptsDoNotCollapse() {
        #expect(!LoopPromptDisplay.shouldCollapse(""))
        #expect(!LoopPromptDisplay.shouldCollapse("   \n  "))
        #expect(!LoopPromptDisplay.shouldCollapse("Investigate {{issue_id}} in Sentry."))
        let sixLines = (1...LoopPromptDisplay.collapsedLineLimit).map { "Line \($0)" }.joined(separator: "\n")
        #expect(!LoopPromptDisplay.shouldCollapse(sixLines))
        #expect(LoopPromptDisplay.collapsedPreview(for: "  Short prompt  ") == "Short prompt")
    }

    @Test func multiLineLongPromptCollapsesToLineLimitWithEllipsis() {
        let lines = (1...12).map { "Step \($0): check service \($0)." }
        let prompt = lines.joined(separator: "\n")
        #expect(LoopPromptDisplay.shouldCollapse(prompt))

        let preview = LoopPromptDisplay.collapsedPreview(for: prompt)
        #expect(preview.hasSuffix("…"))
        let previewLines = preview.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline)
        #expect(previewLines.count == LoopPromptDisplay.collapsedLineLimit)
        #expect(preview.contains("Step 1:"))
        #expect(!preview.contains("Step 7:"))
    }

    @Test func singleLongLinePromptCollapsesOnWordBoundaryWhenPossible() {
        let repeated = Array(repeating: "update", count: 80).joined(separator: " ")
        #expect(repeated.count > LoopPromptDisplay.collapsedCharacterLimit)
        #expect(LoopPromptDisplay.shouldCollapse(repeated))

        let preview = LoopPromptDisplay.collapsedPreview(for: repeated)
        #expect(preview.hasSuffix("…"))
        #expect(preview.count <= LoopPromptDisplay.collapsedCharacterLimit + 1)
        // Word boundary check: does not chop "update" mid-word.
        #expect(preview.hasSuffix("update…"))
    }

    @Test func singleLongUnbrokenTokenCollapsesAtCharacterLimit() {
        let token = String(repeating: "x", count: LoopPromptDisplay.collapsedCharacterLimit + 50)
        #expect(LoopPromptDisplay.shouldCollapse(token))

        let preview = LoopPromptDisplay.collapsedPreview(for: token)
        #expect(preview == String(repeating: "x", count: LoopPromptDisplay.collapsedCharacterLimit) + "…")
    }
}
