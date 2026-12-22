import SwiftUI
import ClaudioCore

/// The "Add follow-up task" section shown at the bottom of a done task's form. It opens
/// VoiceTaskSheet as a follow-up to `task`; once that sheet has closed on a created task,
/// `onCreated` gets it. Shows nothing for a task that is not done.
struct FollowUpButton: View {
    var task: ClaudioTask
    var onCreated: (ClaudioTask) -> Void

    @State private var showingFollowUp = false
    /// The follow-up task the sheet created, handed to onCreated after dismissal so navigation
    /// does not fight the sheet closing.
    @State private var createdFollowUp: ClaudioTask?

    var body: some View {
        if FollowUpContext.offersFollowUp(for: task) {
            Section {
                Button {
                    showingFollowUp = true
                } label: {
                    Label("Add follow-up task", systemImage: "mic.fill")
                        .font(.headline)
                        .frame(maxWidth: .infinity, minHeight: 36)
                }
                .buttonStyle(.borderedProminent)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            .sheet(isPresented: $showingFollowUp, onDismiss: {
                guard let created = createdFollowUp else { return }
                createdFollowUp = nil
                onCreated(created)
            }) {
                VoiceTaskSheet(followUpTo: task) { created in
                    createdFollowUp = created
                }
            }
        }
    }
}
