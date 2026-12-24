import SwiftUI
import ClaudioCore

/// The "Add follow-up task" section shown at the bottom of a task's form, for every status but
/// cancelled. It opens VoiceTaskSheet as a follow-up to `task` (which links the new task to `task`
/// on the graph, and makes it wait on `task` when that is not done yet); once that sheet has closed on a created task, `onCreated`
/// gets it.
struct FollowUpButton: View {
    var task: ClaudioTask
    /// Owned by the screen, so the Mac Task menu (⇧⌘N) can open the sheet too.
    @Binding var showingFollowUp: Bool
    var onCreated: (ClaudioTask) -> Void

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
