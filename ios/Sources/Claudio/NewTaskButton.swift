import SwiftUI
import ClaudioCore

extension View {
    /// Pins the capsule "New Task" (voice) button to the bottom of the view. It opens
    /// VoiceTaskSheet; once the sheet has closed on a created task, `onCreated` gets that task.
    func newTaskButton(onCreated: @escaping (ClaudioTask) -> Void) -> some View {
        modifier(NewTaskButtonModifier(onCreated: onCreated))
    }
}

private struct NewTaskButtonModifier: ViewModifier {
    var onCreated: (ClaudioTask) -> Void
    @State private var showingVoiceTask = false
    /// The task the sheet created, handed to onCreated after the sheet is gone so navigation
    /// does not fight the dismissal.
    @State private var created: ClaudioTask?

    func body(content: Content) -> some View {
        content
            .safeAreaInset(edge: .bottom) {
                Button {
                    showingVoiceTask = true
                } label: {
                    Label("New Task", systemImage: "mic.fill")
                        .font(.headline)
                        .frame(maxWidth: .infinity, minHeight: 44)
                }
                .buttonStyle(.borderedProminent)
                .buttonBorderShape(.capsule)
                .padding(.horizontal)
                .padding(.bottom, 8)
            }
            .sheet(isPresented: $showingVoiceTask, onDismiss: {
                guard let task = created else { return }
                created = nil
                onCreated(task)
            }) {
                VoiceTaskSheet { task in
                    created = task
                }
            }
    }
}
