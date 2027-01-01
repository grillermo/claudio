import Foundation

/// The title and one-line subtitle a task row shows in the Inbox and Completed lists.
///
/// Every project ends with a deploy task titled "Integrate, deploy and notify" whose prompt
/// opens with the same "Final task of the project ..." sentence, so rows built from the raw
/// title and prompt all looked alike. These name the project instead and skip the boilerplate.
public enum TaskDisplay {
    /// Longest subtitle before it is cut with an ellipsis.
    public static let subtitleLimit = 120

    /// What opens a project's final task prompt (finalTaskPrompt in internal/store/projects.go).
    static let finalTaskPrefix = "Final task of the project"

    /// A deploy task is "Deploy: <project title>", the title coming from `projectTitle` (the
    /// app's projects, when loaded) or else the prompt's opening "Final task of the project
    /// "..."" sentence. Any other task keeps its own title; an empty one is "Task #id".
    public static func title(for task: ClaudioTask, projectTitle: String?) -> String {
        let own = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if task.taskKind == .deploy {
            let fromProject = projectTitle?.trimmingCharacters(in: .whitespacesAndNewlines)
            if let name = nonEmpty(fromProject) ?? projectTitleInPrompt(task.prompt) {
                return "Deploy: \(name)"
            }
        }
        return own.isEmpty ? "Task #\(task.id)" : own
    }

    /// The short name of the task's project shown on its row: the task's own project_title,
    /// else `fallback` (the store's loaded project titles), each trimmed; nil when neither has
    /// any text, so the result is never empty.
    public static func projectName(for task: ClaudioTask, fallback: String?) -> String? {
        nonEmpty(task.projectTitle?.trimmingCharacters(in: .whitespacesAndNewlines))
            ?? nonEmpty(fallback?.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    /// The two parts of an Inbox task row's first line: an optional project name (shown before a
    /// colon in secondary gray) and the task title (shown in heavier primary text).
    public struct InboxHeading: Hashable, Sendable {
        public var project: String?
        public var title: String

        public init(project: String?, title: String) {
            self.project = project
            self.title = title
        }
    }

    /// Returns the project and title separately for an Inbox row.
    ///
    /// - Deploy tasks show `project: "Deploy"` using the task's project name or, failing that,
    ///   the project name parsed from its prompt. If neither has one, `project` is nil and `title`
    ///   is the task's own title (or `"Task #id"` when empty).
    /// - All other tasks show their project name (when known) and their own title (or `"Task #id"`).
    public static func inboxHeading(for task: ClaudioTask, projectTitle: String?) -> InboxHeading {
        let own = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let fallbackTitle = own.isEmpty ? "Task #\(task.id)" : own
        let resolvedProject = projectName(for: task, fallback: projectTitle)
        if task.taskKind == .deploy {
            if let name = resolvedProject ?? projectTitleInPrompt(task.prompt) {
                return InboxHeading(project: name, title: "Deploy")
            }
            return InboxHeading(project: nil, title: fallbackTitle)
        }
        return InboxHeading(project: resolvedProject, title: fallbackTitle)
    }

    /// Returns the project and title separately for a task group in "Waiting for your answer".
    /// Falls back to `group.title` (`"Task #id"`) with no project when the task is not loaded.
    public static func inboxHeading(for group: InboxTaskGroup, projectTitle: String?) -> InboxHeading {
        if let task = group.task {
            return inboxHeading(for: task, projectTitle: projectTitle)
        }
        return InboxHeading(project: nil, title: group.title)
    }

    /// The tag shown on a task the orchestrator has not placed in a project yet.
    public static let awaitingOrchestratorText = "Not placed yet"

    /// The same tag while the running orchestrator pass places it.
    public static let beingPlacedText = "Being placed"

    /// True for a draft (or a held task) that still waits for an orchestrator pass to place it:
    /// orchestrator_needed is set and it has no project yet.
    public static func isAwaitingOrchestrator(_ task: ClaudioTask) -> Bool {
        task.orchestratorNeeded && task.projectId == nil && task.displayStatus == "draft"
    }

    /// The trigger the Inbox's swipe-right approval of one task fires.
    public static let approveTrigger = "approve"

    /// True when an Inbox row may offer the swipe-right approvals (ApproveSwipe): the server lists
    /// `approve` among the task's actions, and the task is not still waiting for the
    /// orchestrator to place it (approving an unplaced draft races the orchestrator).
    public static func canSwipeApprove(_ task: ClaudioTask) -> Bool {
        task.actions.contains { $0.trigger == approveTrigger } && !isAwaitingOrchestrator(task)
    }

    /// The trigger that runs a queued task past the agent limit.
    public static let forceRunTrigger = "force_run"

    /// The label of the Queued list's swipe, menu item and accessibility action.
    public static let forceRunText = "Force run"

    /// True when a Queued row may offer to force the task: only when the server lists the
    /// trigger, so never for an older server or a task already forced.
    public static func canForceRun(_ task: ClaudioTask) -> Bool {
        task.actions.contains { $0.trigger == forceRunTrigger }
    }

    /// The tag on a queued or running task that was forced.
    public static let forcedText = "Forced"
    /// The tag on a recurring loop run's own task in Tasks.
    public static let loopTagText = "Loop"

    /// The first meaningful line of the summary when the task is done (cut to its first
    /// sentence and about 120 characters), otherwise of the prompt, skipping the "Final task of
    /// the project" boilerplate. A line that only repeats the title is skipped; nil when no
    /// line is left.
    public static func subtitle(for task: ClaudioTask, projectTitle: String? = nil) -> String? {
        let title = title(for: task, projectTitle: projectTitle)
        var sources: [String] = []
        if task.status == "done", let summary = task.summary {
            sources.append(summary)
        }
        sources.append(task.prompt)
        for source in sources {
            if let line = firstUsefulLine(source, notRepeating: [title, task.title]) {
                return line
            }
        }
        return nil
    }

    /// The project title quoted in a prompt that opens with `Final task of the project "..."`.
    /// The server writes it with Go's %q, so \" and \\ are unescaped.
    public static func projectTitleInPrompt(_ prompt: String) -> String? {
        let text = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard text.hasPrefix(finalTaskPrefix) else { return nil }
        var rest = text.dropFirst(finalTaskPrefix.count).drop(while: { $0 == " " })
        guard rest.first == "\"" else { return nil }
        rest = rest.dropFirst()
        var name = ""
        var escaped = false
        for ch in rest {
            if escaped {
                name.append(ch)
                escaped = false
            } else if ch == "\\" {
                escaped = true
            } else if ch == "\"" {
                return nonEmpty(name.trimmingCharacters(in: .whitespacesAndNewlines))
            } else if ch.isNewline {
                return nil
            } else {
                name.append(ch)
            }
        }
        return nil
    }

    private static func firstUsefulLine(_ text: String, notRepeating titles: [String]) -> String? {
        let repeated = Set(titles.map(comparable).filter { !$0.isEmpty })
        for raw in text.split(whereSeparator: \.isNewline) {
            var line = raw.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix(finalTaskPrefix) || line.hasPrefix("#") { continue }  // boilerplate, section headings
            line = stripMarkdownMarker(line)
            guard !line.isEmpty, line.contains(where: { $0.isLetter || $0.isNumber }) else { continue }
            line = firstSentence(line)
            if repeated.contains(comparable(line)) { continue }
            return truncate(line)
        }
        return nil
    }

    /// Drops a leading, quote or "1." list marker.
    private static func stripMarkdownMarker(_ line: String) -> String {
        var s = Substring(line)
        s = s.drop(while: { $0 == ">" })
        if let first = s.first, "-*+".contains(first), s.dropFirst().first == " " {
            s = s.dropFirst()
        } else {
            let digits = s.prefix(while: \.isNumber)
            let after = s.dropFirst(digits.count)
            if !digits.isEmpty, let mark = after.first, mark == "." || mark == ")", after.dropFirst().first == " " {
                s = after.dropFirst()
            }
        }
        return s.trimmingCharacters(in: .whitespaces)
    }

    /// The line up to and including its first ". ", "! " or "? ".
    private static func firstSentence(_ line: String) -> String {
        var previous: Character?
        for i in line.indices {
            let ch = line[i]
            if ch == " ", let p = previous, ".!?".contains(p) {
                return String(line[..<i])
            }
            previous = ch
        }
        return line
    }

    private static func truncate(_ line: String) -> String {
        guard line.count > subtitleLimit else { return line }
        let cut = line.prefix(subtitleLimit - 1)
        let atWord = cut.lastIndex(of: " ").map { cut[..<$0] } ?? cut
        return atWord.trimmingCharacters(in: .whitespaces.union(.punctuationCharacters)) + "…"
    }

    private static func comparable(_ s: String) -> String {
        s.lowercased().trimmingCharacters(in: .whitespacesAndNewlines.union(.punctuationCharacters))
    }

    private static func nonEmpty(_ s: String?) -> String? {
        guard let s, !s.isEmpty else { return nil }
        return s
    }
}
