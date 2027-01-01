import SwiftUI
import ClaudioCore
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

func taskStatusColor(_ status: String) -> Color {
    switch status {
    case "draft": return .gray
    case "queued": return .blue
    case "on_hold": return .yellow
    case "running": return .indigo
    case "waiting": return .orange
    case "completing": return .teal
    case "done": return .green
    case "needs_review": return .red
    case "cancelled": return .secondary
    default: return .secondary
    }
}

func taskStatusLabel(_ status: String) -> String {
    TaskStatusText.label(status)
}

func projectStatusColor(_ status: String) -> Color {
    switch status {
    case "draft": return .gray
    case "active": return .indigo
    case "done": return .green
    default: return .secondary
    }
}

private var nodeCardBackground: Color {
    #if canImport(UIKit)
    Color(uiColor: .secondarySystemBackground)
    #elseif canImport(AppKit)
    Color(nsColor: .controlBackgroundColor)
    #else
    Color.gray.opacity(0.12)
    #endif
}

struct StatusPill: View {
    var text: String
    var color: Color

    var body: some View {
        Text(text)
            .font(.caption2.weight(.semibold))
            .foregroundStyle(color)
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(color.opacity(0.16), in: Capsule())
            .lineLimit(1)
            .fixedSize()
    }
}

/// An icon for a plan, execute, deploy or explainer task. A plain task gets none, so the card's header
/// row keeps its room for the Approve button.
struct TaskKindBadge: View {
    var kind: TaskKind

    private var symbol: String? {
        switch kind {
        case .plan: return "doc.text"
        case .execute: return "hammer"
        case .deploy: return "shippingbox"
        case .explainer: return "text.bubble"
        case .task: return nil
        }
    }

    var body: some View {
        if let symbol {
            Image(systemName: symbol)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.purple)
                .padding(.horizontal, 5)
                .padding(.vertical, 2)
                .background(Color.purple.opacity(0.16), in: Capsule())
                .accessibilityLabel("\(kind.rawValue) task")
        }
    }
}

/// The title band of a project cluster on the graph: its title and status, an Approve button
/// while it has draft tasks, and a Give feedback button to send whole-project feedback.
struct ProjectClusterHeader: View {
    var project: Project
    var draftCount: Int = 0
    var onApprove: (@MainActor () -> Void)? = nil
    var onGiveFeedback: (@MainActor () -> Void)? = nil

    private var displayTitle: String {
        let trimmed = project.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Project #\(project.id)" : trimmed
    }

    var body: some View {
        HStack(spacing: 0) {
            content
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                // Edges cross the title band; the backing keeps the text readable.
                .background(nodeCardBackground.opacity(0.92), in: Capsule())
                .contextMenu {
                    if let onGiveFeedback {
                        Button("Give feedback", systemImage: "text.bubble") {
                            onGiveFeedback()
                        }
                    }
                }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 6)
    }

    private var content: some View {
        HStack(spacing: 6) {
            Image(systemName: "square.stack.3d.up")
                .font(.caption)
                .foregroundStyle(.secondary)
            Text(displayTitle)
                .font(.caption.weight(.semibold))
                .lineLimit(1)
                .truncationMode(.tail)
            StatusPill(text: project.status, color: projectStatusColor(project.status))
            if project.isApproved {
                Image(systemName: "checkmark.seal.fill")
                    .font(.caption)
                    .foregroundStyle(.green)
                    .accessibilityLabel("Approved: new tasks run without asking")
            }
            if draftCount > 0, let onApprove {
                Button("Approve \(draftCount)") {
                    onApprove()
                }
                .font(.caption2.weight(.semibold))
                .buttonStyle(.borderedProminent)
                .controlSize(.mini)
                .fixedSize()
                .accessibilityLabel("Approve all \(draftCount) draft tasks of this project")
            }
            if let onGiveFeedback {
                Button {
                    onGiveFeedback()
                } label: {
                    Image(systemName: "text.bubble")
                }
                .font(.caption2.weight(.semibold))
                .buttonStyle(.bordered)
                .controlSize(.mini)
                .fixedSize()
                .help("Give feedback")
                .accessibilityLabel("Give feedback on \(displayTitle)")
            }
        }
    }
}

/// The dot on a card's edge where a drag-to-connect starts. Only a picture: GraphView's drag
/// gesture does the hit testing, and VoiceOver has tap-to-connect in the task details.
struct GraphAnchorDot: View {
    /// The drag in progress started here.
    var isActive: Bool = false

    var body: some View {
        Circle()
            .fill(isActive ? Color.accentColor : nodeCardBackground)
            .strokeBorder(Color.accentColor.opacity(isActive ? 1 : 0.7), lineWidth: 2)
            .frame(width: 11, height: 11)
            .scaleEffect(isActive ? 1.4 : 1)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }
}

struct TaskNodeCard: View {
    var task: ClaudioTask
    var isSelected: Bool = false
    var isConnectTarget: Bool = false
    /// Flashed for a moment when the graph opens on this task (just created).
    var isHighlighted: Bool = false
    var onApprove: (@MainActor () -> Void)? = nil

    private var statusColor: Color {
        taskStatusColor(task.badgeStatus)
    }

    private var hasError: Bool {
        !(task.error ?? "").isEmpty || !(task.orchestratorError ?? "").isEmpty
    }

    private var displayTitle: String {
        let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedTitle.isEmpty { return trimmedTitle }
        let trimmedPrompt = task.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmedPrompt.isEmpty ? "Untitled task" : trimmedPrompt
    }

    private var borderColor: Color {
        if isConnectTarget || isSelected || isHighlighted { return .accentColor }
        return statusColor.opacity(0.35)
    }

    private var borderWidth: CGFloat {
        if isHighlighted { return 3 }
        if isConnectTarget { return 2.5 }
        if isSelected { return 2 }
        return 1
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 5) {
                Text("#\(task.id)")
                    .font(.caption2.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)

                StatusPill(text: taskStatusLabel(task.badgeStatus), color: statusColor)

                TaskKindBadge(kind: task.taskKind)

                if hasError {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.caption2)
                        .foregroundStyle(!(task.error ?? "").isEmpty ? .red : .orange)
                        .accessibilityLabel("Error")
                }

                Spacer(minLength: 2)

                if task.actions.contains(where: { $0.trigger == "approve" }), let onApprove {
                    Button("Approve") {
                        onApprove()
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                    .fixedSize()
                    .contentShape(Rectangle())
                }
            }

            Text(displayTitle)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(.primary)
                .lineLimit(task.resumeSessionLabel == nil ? 2 : 1)
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)

            TaskSessionLabel(task: task)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .frame(
            width: CGFloat(GraphLayout.taskNodeSize.width),
            height: CGFloat(GraphLayout.taskNodeSize.height),
            alignment: .topLeading
        )
        .background(nodeCardBackground, in: shape)
        .overlay(shape.strokeBorder(borderColor, lineWidth: borderWidth))
        .contentShape(shape)
        .shadow(color: .black.opacity(0.08), radius: 3, y: 1)
        .shadow(color: isHighlighted ? Color.accentColor.opacity(0.6) : .clear, radius: 12)
        .scaleEffect(isHighlighted ? 1.06 : 1)
    }
}

struct QuestionNodeCard: View {
    var question: Question
    var isSelected: Bool = false
    var isConnectTarget: Bool = false

    private var tintColor: Color {
        question.isOpen ? .orange : .green
    }

    private var headerText: String {
        let trimmed = question.header.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Question" : trimmed
    }

    private var snippetText: String {
        if !question.isOpen, let answer = question.answer {
            let summary = AnswerSummary.text(answer)
            if !summary.isEmpty { return summary }
        }
        return question.question
    }

    private var borderColor: Color {
        if isConnectTarget || isSelected { return .accentColor }
        return tintColor.opacity(0.45)
    }

    private var borderWidth: CGFloat {
        if isConnectTarget { return 2.5 }
        if isSelected { return 2 }
        return 1.25
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 5) {
                Image(systemName: question.isOpen ? "questionmark.circle.fill" : "checkmark.circle.fill")
                    .font(.caption)
                    .foregroundStyle(tintColor)

                Text(headerText)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.primary)
                    .lineLimit(1)

                Spacer(minLength: 4)

                StatusPill(text: question.isOpen ? "open" : "answered", color: tintColor)
            }

            Text(snippetText)
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(2)
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .frame(
            width: CGFloat(GraphLayout.questionNodeSize.width),
            height: CGFloat(GraphLayout.questionNodeSize.height),
            alignment: .topLeading
        )
        .background(nodeCardBackground, in: shape)
        .background(tintColor.opacity(0.10), in: shape)
        .overlay(shape.strokeBorder(borderColor, lineWidth: borderWidth))
        .contentShape(shape)
        .shadow(color: .black.opacity(0.06), radius: 2, y: 1)
    }
}
