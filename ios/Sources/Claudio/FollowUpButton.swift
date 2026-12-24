import SwiftUI
import ClaudioCore

/// The floating "Add follow-up" button in a task's bottom bar. Tapping it sets `showingFollowUp`,
/// which presents the follow-up sheet attached to the form via `followUpSheet(task:isPresented:onCreated:)`.
struct FollowUpButton: View {
    /// Owned by the screen, so the Mac Task menu (⇧⌘N) can open the sheet too.
    @Binding var showingFollowUp: Bool

    var body: some View {
        Button {
            showingFollowUp = true
        } label: {
            Label("Add follow-up", systemImage: "mic.fill")
        }
        .floatingActionStyle()
    }
}

/// Presents `VoiceTaskSheet(followUpTo:)` and hands the created task to `onCreated` after dismissal
/// so navigation does not fight the sheet closing. Attached to the form (not the floating button)
/// so the Mac Task menu (⇧⌘N) still opens it while a field is focused or dictating.
private struct FollowUpSheetModifier: ViewModifier {
    var task: ClaudioTask
    @Binding var isPresented: Bool
    var onCreated: (ClaudioTask) -> Void

    @State private var createdFollowUp: ClaudioTask?

    func body(content: Content) -> some View {
        content.sheet(isPresented: $isPresented, onDismiss: {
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

extension View {
    /// The look of a button in the task details' floating bar. Two of them share one line on a
    /// narrow iPhone, so the text stops growing at .xLarge and shrinks before it truncates.
    func floatingActionStyle() -> some View {
        font(.subheadline.weight(.semibold))
            .lineLimit(1)
            .minimumScaleFactor(0.6)
            .dynamicTypeSize(...DynamicTypeSize.xLarge)
            .buttonStyle(.borderedProminent)
            .buttonBorderShape(.capsule)
            .controlSize(.large)
            .shadow(color: .black.opacity(0.25), radius: 8, y: 3)
    }

    func followUpSheet(
        task: ClaudioTask,
        isPresented: Binding<Bool>,
        onCreated: @escaping (ClaudioTask) -> Void
    ) -> some View {
        modifier(FollowUpSheetModifier(task: task, isPresented: isPresented, onCreated: onCreated))
    }
}
