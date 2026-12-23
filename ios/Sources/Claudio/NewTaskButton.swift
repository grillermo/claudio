import SwiftUI
import ClaudioCore

extension View {
    /// Presents VoiceTaskSheet while `isPresented` is true; once the sheet has closed on a
    /// created task, `onCreated` gets that task. Used by the tab bar's New Task item.
    func newTaskSheet(isPresented: Binding<Bool>, onCreated: @escaping (ClaudioTask) -> Void) -> some View {
        modifier(NewTaskSheetModifier(isPresented: isPresented, onCreated: onCreated))
    }
}

private struct NewTaskSheetModifier: ViewModifier {
    @Binding var isPresented: Bool
    var onCreated: (ClaudioTask) -> Void
    /// The task the sheet created, handed to onCreated after the sheet is gone so navigation
    /// does not fight the dismissal.
    @State private var created: ClaudioTask?

    func body(content: Content) -> some View {
        content
            .sheet(isPresented: $isPresented, onDismiss: {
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
