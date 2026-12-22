import SwiftUI
import ClaudioCore

/// "Fix this problem": shown on a task in needs_review or with an error. It opens the voice
/// New Task sheet with the task's app preselected and the problem's context appended to the
/// prompt; once that sheet has closed on a created task, `onCreated` gets it.
struct FixProblemButton: View {
    var task: ClaudioTask
    var onCreated: (ClaudioTask) -> Void

    @State private var showingSheet = false
    /// The fix task the sheet created, handed to onCreated after dismissal so navigation does
    /// not fight the sheet closing.
    @State private var created: ClaudioTask?

    var body: some View {
        if FixProblemContext.offersFix(for: task) {
            Section {
                Button {
                    showingSheet = true
                } label: {
                    Label("Fix this problem", systemImage: "wrench.and.screwdriver")
                        .font(.headline)
                        .frame(maxWidth: .infinity, minHeight: 36)
                }
                .buttonStyle(.borderedProminent)
                .tint(.orange)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            .sheet(isPresented: $showingSheet, onDismiss: {
                guard let task = created else { return }
                created = nil
                onCreated(task)
            }) {
                VoiceTaskSheet(origin: .fixProblem(task)) { task in
                    created = task
                }
            }
        }
    }
}
