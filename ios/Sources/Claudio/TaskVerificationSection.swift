import ClaudioCore
import SwiftUI

/// Task details' "Verification": the tests, type checks, linters and builds the agent ran and how
/// each last ended. Draws nothing without any.
struct TaskVerificationSection: View {
    var checks: [TaskCheck]

    var body: some View {
        if let verification = TaskVerification(checks: checks) {
            Section("Verification") {
                Label {
                    Text(verification.headline)
                } icon: {
                    icon(verification.result)
                }
                .font(.subheadline.weight(.semibold))
                // By position: nothing in a check is promised to be unique.
                ForEach(Array(verification.checks.enumerated()), id: \.offset) { _, check in
                    row(check)
                }
            }
        }
    }

    private func row(_ check: TaskCheck) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            icon(check.lastResult)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: check.command)
                    .font(.footnote.monospaced())
                    .lineLimit(2)
                Text(verbatim: [check.kindLabel, check.runsLabel].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 4)
            Text(check.lastResult.label)
                .font(.caption.weight(.medium))
                .foregroundStyle(color(check.lastResult))
        }
        .accessibilityElement(children: .combine)
    }

    /// Hidden from VoiceOver: the text beside it says the same.
    private func icon(_ result: TaskCheck.Result) -> some View {
        Image(systemName: symbol(result))
            .foregroundStyle(color(result))
            .accessibilityHidden(true)
    }

    private func symbol(_ result: TaskCheck.Result) -> String {
        switch result {
        case .passed: "checkmark.circle.fill"
        case .failed: "xmark.circle.fill"
        case .unknown: "questionmark.circle"
        }
    }

    private func color(_ result: TaskCheck.Result) -> Color {
        switch result {
        case .passed: .green
        case .failed: .red
        case .unknown: .secondary
        }
    }
}
