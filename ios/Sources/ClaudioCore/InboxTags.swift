import Foundation

/// A metadata tag rendered beneath an Inbox outline row.
public struct InboxTag: Identifiable, Hashable, Sendable {
    /// Semantic kind of tag; also serves as its stable identifier within a row.
    public enum Kind: String, Hashable, Sendable {
        case questions
        case needsApproval
        case notPlaced
        case beingPlaced
        case onHold
        case forced
        case version
        case comments
        case machine
        case revising
        case header
        case sessionGone
        case loop
    }

    /// Visual emphasis tone for the tag pill.
    public enum Tone: String, Hashable, Sendable {
        case gray
        case orange
        case purple
    }

    /// Leading indicator shown inside the tag pill.
    public enum Icon: Hashable, Sendable {
        case symbol(String)
        case spinner
    }

    public var kind: Kind
    public var text: String
    public var tone: Tone
    public var icon: Icon

    public var id: Kind { kind }

    public init(kind: Kind, text: String, tone: Tone, icon: Icon) {
        self.kind = kind
        self.text = text
        self.tone = tone
        self.icon = icon
    }
}

/// Rules computing the ordered metadata tags shown beneath Inbox rows.
/// Session names (`tmuxSession`) are intentionally never shown as tags.
public enum InboxTags {
    /// Returns the ordered tags for a task row (and optional open-question count).
    public static func forTask(_ task: ClaudioTask?, questionCount: Int = 0) -> [InboxTag] {
        var tags: [InboxTag] = []
        if questionCount > 0 {
            tags.append(InboxTag(
                kind: .questions,
                text: countText(questionCount, singular: "question"),
                tone: .orange,
                icon: .symbol("text.bubble")
            ))
        }
        guard let task else { return tags }
        if TaskApproval.isNeeded(task) {
            tags.append(InboxTag(
                kind: .needsApproval,
                text: TaskApproval.tagText,
                tone: .orange,
                icon: .symbol("hand.raised.fill")
            ))
        }
        if TaskDisplay.isAwaitingOrchestrator(task) {
            if task.beingPlaced {
                tags.append(InboxTag(
                    kind: .beingPlaced,
                    text: TaskDisplay.beingPlacedText,
                    tone: .purple,
                    icon: .symbol("sparkles")
                ))
            } else {
                tags.append(InboxTag(
                    kind: .notPlaced,
                    text: TaskDisplay.awaitingOrchestratorText,
                    tone: .gray,
                    icon: .symbol("hourglass")
                ))
            }
        }
        if task.status == TaskHold.onHoldStatus {
            tags.append(InboxTag(
                kind: .onHold,
                text: TaskHold.pillText,
                tone: .gray,
                icon: .symbol("lock")
            ))
        }
        if task.forced {
            tags.append(InboxTag(
                kind: .forced,
                text: TaskDisplay.forcedText,
                tone: .orange,
                icon: .symbol("bolt.fill")
            ))
        }
        if task.isLoopRun {
            tags.append(InboxTag(
                kind: .loop,
                text: TaskDisplay.loopTagText,
                tone: .gray,
                icon: .symbol("repeat")
            ))
        }
        return tags
    }

    /// Returns the ordered tags for a task group in the Inbox.
    public static func forTaskGroup(_ group: InboxTaskGroup) -> [InboxTag] {
        forTask(group.task, questionCount: group.questions.count)
    }

    /// Returns the ordered tags for a document review row.
    public static func forReview(_ review: Review) -> [InboxTag] {
        var tags: [InboxTag] = [
            InboxTag(
                kind: .version,
                text: "Version \(review.version)",
                tone: .gray,
                icon: .symbol("doc.text")
            ),
        ]
        if review.annotationCount > 0 {
            tags.append(InboxTag(
                kind: .comments,
                text: countText(review.annotationCount, singular: "comment"),
                tone: .gray,
                icon: .symbol("text.bubble")
            ))
        }
        if let machine = nonEmptyTrimmed(review.machine) {
            tags.append(InboxTag(
                kind: .machine,
                text: machine,
                tone: .gray,
                icon: .symbol("terminal")
            ))
        }
        if review.status == .revising {
            let text = review.revisionTaskId.map { "Revising · task #\($0)" } ?? "Revising"
            tags.append(InboxTag(
                kind: .revising,
                text: text,
                tone: .gray,
                icon: .spinner
            ))
        }
        return tags
    }

    /// Returns the ordered tags for a taskless question row.
    public static func forQuestion(_ question: Question) -> [InboxTag] {
        var tags: [InboxTag] = []
        if let header = nonEmptyTrimmed(question.header) {
            tags.append(InboxTag(
                kind: .header,
                text: header,
                tone: .gray,
                icon: .symbol("text.bubble")
            ))
        }
        if let machine = nonEmptyTrimmed(question.machine) {
            tags.append(InboxTag(
                kind: .machine,
                text: machine,
                tone: .gray,
                icon: .symbol("terminal")
            ))
        }
        if question.stale {
            tags.append(InboxTag(
                kind: .sessionGone,
                text: "session gone",
                tone: .orange,
                icon: .symbol("exclamationmark.triangle")
            ))
        }
        return tags
    }

    private static func countText(_ count: Int, singular: String) -> String {
        count == 1 ? "1 \(singular)" : "\(count) \(singular)s"
    }

    private static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
