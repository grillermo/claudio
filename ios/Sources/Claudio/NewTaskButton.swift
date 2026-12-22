import SwiftUI
import ClaudioCore

extension View {
    /// Pins the capsule "New Task" (voice) button to the bottom of the view. It opens
    /// VoiceTaskSheet, and for a few seconds after a task is queued shows which app it went to.
    func newTaskButton() -> some View {
        modifier(NewTaskButtonModifier())
    }
}

private struct NewTaskButtonModifier: ViewModifier {
    @State private var showingVoiceTask = false
    @State private var queued: ClaudioTask?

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
            .overlay(alignment: .bottom) {
                if let queued {
                    QueuedNotice(task: queued)
                        .padding(.bottom, 72)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                        .task(id: queued.id) {
                            try? await Task.sleep(for: .seconds(4))
                            withAnimation { self.queued = nil }
                        }
                }
            }
            .sheet(isPresented: $showingVoiceTask) {
                VoiceTaskSheet { task in
                    withAnimation { queued = task }
                }
            }
    }
}

/// Names the app a voice task was queued in, for a few seconds after the sheet closes.
struct QueuedNotice: View {
    var task: ClaudioTask

    var body: some View {
        VStack(spacing: 2) {
            Text(task.app).font(.title2.bold())
            Text("Task #\(task.id) queued; the orchestrator places it").font(.caption).foregroundStyle(.secondary)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 12)
        .background(.regularMaterial, in: .rect(cornerRadius: 16))
        .shadow(radius: 4)
    }
}
