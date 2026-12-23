import SwiftUI
import ClaudioCore

extension View {
    /// Pins the capsule "New Task" (voice) button to the bottom of the view. It opens
    /// VoiceTaskSheet; once the sheet has closed on a created task, `onCreated` gets that task.
    ///
    /// The button is an overlay plus a bottom content margin on the view's scroll content, not a
    /// `safeAreaInset`: on a NavigationStack's root an inset leaked into every pushed screen,
    /// which then ended ~60pt above the tab bar with its last rows cut off behind a blank band.
    /// Apply it to the list itself, not to a view that declares `navigationDestination`.
    func newTaskButton(onCreated: @escaping (ClaudioTask) -> Void) -> some View {
        modifier(NewTaskButtonModifier(onCreated: onCreated))
    }

    /// Presents VoiceTaskSheet while `isPresented` is true; once the sheet has closed on a
    /// created task, `onCreated` gets that task. Shared by the capsule button and the tab bar's
    /// New Task item.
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

private struct NewTaskButtonModifier: ViewModifier {
    var onCreated: (ClaudioTask) -> Void
    @State private var showingVoiceTask = false
    /// Room left under the last row so it can scroll clear of the button: its 44pt height,
    /// 8pt bottom padding and 8pt of air.
    private static let reservedHeight: CGFloat = 60

    func body(content: Content) -> some View {
        content
            .contentMargins(.bottom, Self.reservedHeight, for: .scrollContent)
            .overlay(alignment: .bottom) {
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
            .newTaskSheet(isPresented: $showingVoiceTask, onCreated: onCreated)
    }
}
