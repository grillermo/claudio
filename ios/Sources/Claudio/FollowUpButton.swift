import SwiftUI
import ClaudioCore

/// The floating "Follow-up task" button in a task's bottom bar. Tapping it sets `showingFollowUp`,
/// which presents the follow-up sheet attached to the form via `followUpSheet(task:isPresented:)`.
struct FollowUpButton: View {
    /// Owned by the screen, so the Mac Task menu (⇧⌘N) can open the sheet too.
    @Binding var showingFollowUp: Bool

    var body: some View {
        Button {
            showingFollowUp = true
        } label: {
            Label("Follow-up task", systemImage: "mic.fill")
        }
        .floatingActionStyle()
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

    /// Presents `VoiceTaskSheet(followUpTo:)`. Attached to the form (not the floating button)
    /// so the Mac Task menu (⇧⌘N) still opens it while a field is focused or dictating.
    /// Sending runs asynchronously in `InboxStore`, so the sheet closes without navigating away.
    func followUpSheet(
        task: ClaudioTask,
        isPresented: Binding<Bool>
    ) -> some View {
        sheet(isPresented: isPresented) {
            VoiceTaskSheet(followUpTo: task)
        }
    }
}
