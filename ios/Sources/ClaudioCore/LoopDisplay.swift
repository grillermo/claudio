import Foundation

/// Semantic badge rendered in Loops list and run rows (no usage numbers).
public struct LoopBadge: Hashable, Sendable, Identifiable {
    public enum Tone: String, Hashable, Sendable {
        case gray
        case blue
        case indigo
        case teal
        case green
        case orange
        case red
    }

    public var text: String
    public var tone: Tone

    public var id: String { "\(tone.rawValue):\(text)" }

    public init(text: String, tone: Tone) {
        self.text = text
        self.tone = tone
    }
}

/// Pure formatting for Loops list rows, detail settings, and run history rows.
public enum LoopDisplay {
    private static let weekdayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
    private static let monthNames = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

    /// Short time formatted like `9:00` or `14:05`.
    public static func timeLabel(hour: Int, minute: Int) -> String {
        String(format: "%d:%02d", hour, minute)
    }

    /// Human-readable trigger summary for list subtitles and detail rows.
    public static func triggerSummary(for loop: ClaudioLoop) -> String {
        switch loop.trigger {
        case .event:
            return "Event"
        case .schedule:
            guard let schedule = loop.schedule else { return "Schedule" }
            return scheduleSummary(schedule)
        }
    }

    public static func scheduleSummary(_ schedule: LoopSchedule) -> String {
        let time = timeLabel(hour: schedule.hour, minute: schedule.minute)
        switch schedule.kind {
        case .daily:
            return "Every day at \(time)"
        case .weekly:
            let days = Array(Set((schedule.weekdays ?? []).filter { (0...6).contains($0) })).sorted()
            if days.count == 7 {
                return "Every day at \(time)"
            }
            if days == [1, 2, 3, 4, 5] {
                return "Weekdays at \(time)"
            }
            let names = days.map { weekdayNames[$0] }.joined(separator: ", ")
            return names.isEmpty ? "Weekly at \(time)" : "\(names) at \(time)"
        case .monthly:
            let day = schedule.day ?? 1
            return "Monthly on day \(day) at \(time)"
        }
    }

    /// Second line in the Loops list row (e.g. `"Every day at 9:00 · runs in server"`).
    public static func listSubtitle(for loop: ClaudioLoop) -> String {
        let trigger = triggerSummary(for: loop)
        if loop.trigger == .schedule {
            return "\(trigger) · runs in \(loop.app)"
        }
        return "\(trigger) · \(loop.app)"
    }

    /// Relative date + 24-hour time label: `"Today 9:00"`, `"Yesterday 9:00"`, `"Tomorrow 9:00"`,
    /// `"Dec 30, 8:33"`, or `"Dec 30, 2026, 8:33"` across years.
    /// Only `calendar`'s time zone is used: the month names are English Gregorian, so the
    /// numbers must be Gregorian too.
    public static func dateTimeLabel(
        _ date: Date,
        now: Date = .now,
        calendar: Calendar = .current,
        lowercaseRelativeDay: Bool = false
    ) -> String {
        var gregorian = Calendar(identifier: .gregorian)
        gregorian.timeZone = calendar.timeZone
        let comps = gregorian.dateComponents([.year, .month, .day, .hour, .minute], from: date)
        let time = timeLabel(hour: comps.hour ?? 0, minute: comps.minute ?? 0)
        if gregorian.isDate(date, inSameDayAs: now) {
            return "\(lowercaseRelativeDay ? "today" : "Today") \(time)"
        }
        if let yesterday = gregorian.date(byAdding: .day, value: -1, to: now),
           gregorian.isDate(date, inSameDayAs: yesterday) {
            return "\(lowercaseRelativeDay ? "yesterday" : "Yesterday") \(time)"
        }
        if let tomorrow = gregorian.date(byAdding: .day, value: 1, to: now),
           gregorian.isDate(date, inSameDayAs: tomorrow) {
            return "\(lowercaseRelativeDay ? "tomorrow" : "Tomorrow") \(time)"
        }
        let monthIndex = max(1, min(12, comps.month ?? 1)) - 1
        let day = comps.day ?? 1
        let year = comps.year ?? 0
        let nowYear = gregorian.component(.year, from: now)
        if year == nowYear {
            return "\(monthNames[monthIndex]) \(day), \(time)"
        }
        return "\(monthNames[monthIndex]) \(day), \(year), \(time)"
    }

    /// Third line in the Loops list row summarizing `loop.lastRun`.
    public static func lastRunLine(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        guard let last = loop.lastRun else { return "No runs yet" }
        let when = dateTimeLabel(last.createdAt, now: now, calendar: calendar, lowercaseRelativeDay: true)
        let outcome = briefStatusLabel(last)
        return "Last run \(when): \(outcome)"
    }

    /// Badges shown under a loop in the Loops list.
    public static func listBadges(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> [LoopBadge] {
        var badges: [LoopBadge] = []
        if !loop.enabled {
            badges.append(LoopBadge(text: "Paused", tone: .gray))
        }
        if let open = loop.openRun {
            badges.append(openRunBadge(open))
        }
        if loop.enabled, let next = loop.nextRunAt {
            let when = dateTimeLabel(next, now: now, calendar: calendar, lowercaseRelativeDay: true)
            badges.append(LoopBadge(text: "Next: \(when)", tone: .gray))
        }
        return badges
    }

    /// Value shown in the detail screen's "Next run" row for scheduled loops.
    public static func nextRunDetailLabel(
        for loop: ClaudioLoop,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        guard loop.enabled else { return "Paused" }
        guard let next = loop.nextRunAt else { return "—" }
        return dateTimeLabel(next, now: now, calendar: calendar)
    }

    /// Friendly display name for a Claude model identifier or empty default.
    public static func modelLabel(_ raw: String, availableLabels: [String: String]) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "Default" }
        if let label = availableLabels[trimmed]?.trimmingCharacters(in: .whitespacesAndNewlines), !label.isEmpty {
            return label
        }
        switch trimmed.lowercased() {
        case "sonnet": return "Sonnet"
        case "opus": return "Opus"
        case "haiku": return "Haiku"
        default: return trimmed
        }
    }

    /// Title of one run row in `LoopDetailView`.
    public static func runTitle(
        _ run: LoopRun,
        now: Date = .now,
        calendar: Calendar = .current
    ) -> String {
        let when = dateTimeLabel(run.scheduledAt ?? run.startedAt ?? run.createdAt, now: now, calendar: calendar)
        var parts = [when]
        let subject = run.subject.trimmingCharacters(in: .whitespacesAndNewlines)
        if !subject.isEmpty {
            parts.append(subject)
        }
        if run.cause == "manual" {
            parts.append("Manual")
        }
        return parts.joined(separator: " · ")
    }

    /// First-line subtitle of one run row: the task summary's first line, error's first line,
    /// or a plain explanation for non-started runs.
    public static func runSubtitle(_ run: LoopRun) -> String? {
        switch run.status {
        case "started":
            if run.taskStatus == "needs_review", let line = firstNonEmptyLine(run.taskError) {
                return line
            }
            if let line = firstNonEmptyLine(run.taskSummary) {
                return line
            }
            if run.taskStatus == "needs_review" {
                return "Needs review. Tap to open the task"
            }
            return nil
        case "waiting":
            return "Waiting for the open run to finish"
        case "missed":
            return "The server was off at the scheduled time"
        case "skipped":
            switch run.reason {
            case "still_open": return "Skipped: previous run was still open"
            case "paused": return "Skipped while paused"
            case "covered": return "Skipped: already covered by an earlier run"
            default: return "Skipped"
            }
        default:
            return nil
        }
    }

    /// Status pill shown on a run row when no created-task pills already communicate the result,
    /// or when the run itself needs review / is still active / did not start.
    public static func runStatusPill(_ run: LoopRun) -> LoopBadge? {
        switch run.status {
        case "missed":
            return LoopBadge(text: "Missed", tone: .gray)
        case "waiting":
            return LoopBadge(text: "Waiting", tone: .gray)
        case "skipped":
            switch run.reason {
            case "paused": return LoopBadge(text: "Skipped · paused", tone: .gray)
            case "covered": return LoopBadge(text: "Skipped · covered", tone: .gray)
            case "still_open": return LoopBadge(text: "Skipped · still open", tone: .gray)
            default: return LoopBadge(text: "Skipped", tone: .gray)
            }
        case "started":
            switch run.taskStatus {
            case "needs_review": return LoopBadge(text: "Needs review", tone: .red)
            case "running": return LoopBadge(text: "Running", tone: .indigo)
            case "completing": return LoopBadge(text: "Completing", tone: .teal)
            case "queued": return LoopBadge(text: "Queued", tone: .blue)
            case "draft", "on_hold": return LoopBadge(text: "Draft", tone: .gray)
            case "cancelled": return LoopBadge(text: "Cancelled", tone: .gray)
            case "done":
                return (run.tasks.isEmpty && run.skippedTasks.isEmpty)
                    ? LoopBadge(text: "Done", tone: .green)
                    : nil
            default:
                return nil
            }
        default:
            return nil
        }
    }

    /// Pill representing one task created by a run via `add_loop_task`.
    public static func taskPill(_ task: LoopRunTask) -> LoopBadge {
        let name = task.subject.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? task.app : task.subject
        switch task.taskStatus {
        case "draft", "on_hold":
            return LoopBadge(text: "\(name): needs approval", tone: .orange)
        case "needs_review":
            return LoopBadge(text: "\(name): needs review", tone: .red)
        case "cancelled":
            return LoopBadge(text: "\(name): cancelled", tone: .gray)
        case "done":
            if let ds = task.deployStatus, ds == "needs_review" {
                return LoopBadge(text: "\(name): deploy review", tone: .red)
            }
            if task.deployStatus == nil || task.deployStatus == "done" {
                return LoopBadge(text: "\(name): done", tone: .green)
            }
            return LoopBadge(text: name, tone: .teal)
        default:
            return LoopBadge(text: name, tone: .blue)
        }
    }

    /// True when a skipped-while-paused event run can be manually started from its row (spec §2 rule 2).
    public static func canStartPausedRun(_ run: LoopRun) -> Bool {
        run.status == "skipped" && run.reason == "paused" && run.cause == "event"
    }

    private static func briefStatusLabel(_ brief: LoopRunBrief) -> String {
        switch brief.status {
        case "started":
            return humanizedTaskStatus(brief.taskStatus)
        case "waiting":
            return "Waiting for open run"
        case "missed":
            return "Missed"
        case "skipped":
            switch brief.reason {
            case "still_open": return "Skipped (still open)"
            case "paused": return "Skipped (paused)"
            case "covered": return "Skipped (already covered)"
            default: return "Skipped"
            }
        default:
            return brief.status.capitalized
        }
    }

    private static func openRunBadge(_ brief: LoopRunBrief) -> LoopBadge {
        switch brief.taskStatus {
        case "running": return LoopBadge(text: "Running", tone: .indigo)
        case "completing": return LoopBadge(text: "Completing", tone: .teal)
        case "queued": return LoopBadge(text: "Queued", tone: .blue)
        default: return LoopBadge(text: "Run open", tone: .blue)
        }
    }

    private static func humanizedTaskStatus(_ status: String?) -> String {
        switch status {
        case "done": "Done"
        case "running": "Running"
        case "completing": "Completing"
        case "queued": "Queued"
        case "draft", "on_hold": "Draft"
        case "needs_review": "Needs review"
        case "cancelled": "Cancelled"
        default: "Started"
        }
    }

    private static func firstNonEmptyLine(_ text: String) -> String? {
        for line in text.split(whereSeparator: \.isNewline) {
            let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return nil
    }
}

/// Collapse/expand rules for showing a loop's action prompt on `LoopDetailView`.
public enum LoopPromptDisplay {
    /// Maximum lines shown when a long prompt is collapsed.
    public static let collapsedLineLimit = 6
    /// Maximum characters shown when a long prompt is collapsed.
    public static let collapsedCharacterLimit = 320

    /// True when `prompt` is long enough to start collapsed so it does not bury Run now
    /// and the run history.
    public static func shouldCollapse(_ prompt: String) -> Bool {
        let trimmed = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        if trimmed.count > collapsedCharacterLimit {
            return true
        }
        let lineCount = trimmed.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).count
        return lineCount > collapsedLineLimit
    }

    /// Preview text shown while a long prompt is collapsed. Short prompts are returned
    /// trimmed without an ellipsis.
    public static func collapsedPreview(for prompt: String) -> String {
        let trimmed = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard shouldCollapse(trimmed) else { return trimmed }

        let lines = trimmed.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline)
        var preview = lines.prefix(collapsedLineLimit).joined(separator: "\n")
        if preview.count > collapsedCharacterLimit {
            let cutoff = preview.index(preview.startIndex, offsetBy: collapsedCharacterLimit)
            let head = preview[..<cutoff]
            if let space = head.lastIndex(where: \.isWhitespace),
               head.distance(from: head.startIndex, to: space) > collapsedCharacterLimit / 2 {
                preview = String(head[..<space])
            } else {
                preview = String(head)
            }
        }
        preview = preview.trimmingCharacters(in: .whitespacesAndNewlines)
        return preview + "…"
    }
}

/// The tasks an open loop screen shows. The tasks a run creates do not announce their loop, so the
/// screen watches their statuses itself.
public enum LoopTaskWatch {
    /// The status of each task shown in `runs`; empty when `tasks` does not hold it.
    public static func statuses(of runs: [LoopRun], in tasks: [ClaudioTask]) -> [Int64: String] {
        var statuses: [Int64: String] = [:]
        for run in runs {
            let ids = [run.taskId] + run.tasks.flatMap { [$0.taskId, $0.deployTaskId] }
            for id in ids.compactMap({ $0 }) { statuses[id] = "" }
        }
        for task in tasks where statuses[task.id] != nil {
            statuses[task.id] = task.status
        }
        return statuses
    }

    /// True when a task watched before now has another status. Tasks that only start or stop
    /// being shown do not count, so a reload that brings new ones does not cause another.
    public static func changed(from old: [Int64: String], to new: [Int64: String]) -> Bool {
        old.contains { id, status in new[id].map { $0 != status } ?? false }
    }
}

/// Pure rules for keeping `InboxStore.loops` current from `loop.updated` and `loop.deleted` events.
public struct LoopsListState: Sendable {
    /// Loops known to be deleted. The server can publish a `loop.updated` it read before the
    /// delete after `loop.deleted`; ids are never reused, so such an update is always stale.
    private var deletedIDs: Set<Int64> = []

    public init() {}

    public func isDeleted(_ id: Int64) -> Bool { deletedIDs.contains(id) }

    /// `applying`, remembering deletions so that no later update brings a deleted loop back.
    public mutating func merging(
        _ loop: ClaudioLoop,
        deleted: Bool,
        into loops: [ClaudioLoop]
    ) -> [ClaudioLoop] {
        if deleted || loop.isDeleted { deletedIDs.insert(loop.id) }
        return Self.applying(loop, deleted: isDeleted(loop.id), to: loops)
    }

    /// A fetched list without the loops deleted since it was read.
    public func excludingDeleted(_ loops: [ClaudioLoop]) -> [ClaudioLoop] {
        loops.filter { !isDeleted($0.id) }
    }

    public static func isDeletion(_ event: ServerEvent) -> Bool {
        event.type == "loop.deleted" || event.loop?.isDeleted == true
    }

    public static func applying(
        _ loop: ClaudioLoop,
        deleted: Bool,
        to loops: [ClaudioLoop]
    ) -> [ClaudioLoop] {
        var next = loops.filter { $0.id != loop.id }
        if !deleted && !loop.isDeleted {
            next.append(loop)
        }
        return next.sorted { lhs, rhs in
            if lhs.createdAt != rhs.createdAt { return lhs.createdAt < rhs.createdAt }
            return lhs.id < rhs.id
        }
    }
}
