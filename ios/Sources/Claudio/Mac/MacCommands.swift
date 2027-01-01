#if os(macOS)
import ClaudioCore
import SwiftUI

/// File › New Task, the View menu's places and the Task menu. Each acts on the key window
/// (`macWindow`) or the task on screen in it (`focusedTask`).
struct MacCommands: Commands {
    @FocusedValue(\.macWindow) private var window
    @FocusedValue(\.focusedTask) private var task
    let store: InboxStore

    var body: some Commands {
        SidebarCommands()
        CommandGroup(replacing: .newItem) {
            Button("New Task") { window?.showingNewTask = true }
                .keyboardShortcut("n")
                .disabled(window == nil)
        }
        CommandGroup(before: .sidebar) {
            Button("Inbox") { window?.state.sidebar = .inbox }
                .keyboardShortcut("1")
                .disabled(window == nil)
            Button("Queued") { window?.state.sidebar = .queued }
                .keyboardShortcut("2")
                .disabled(window == nil)
            Button("Completed") { window?.state.sidebar = .completed }
                .keyboardShortcut("3")
                .disabled(window == nil)
            Button("Cards") { window?.state.sidebar = .cards }
                .keyboardShortcut("4")
                .disabled(window == nil)
            Button("Orchestrator Queue") { window?.state.sidebar = .queue }
                .keyboardShortcut("5")
                .disabled(window == nil)
            Button("Loops") { window?.state.sidebar = .loops }
                .keyboardShortcut("6")
                .disabled(window == nil)
            Button("Command Palette") { window?.showingPalette.toggle() }
                .keyboardShortcut("k")
                .disabled(window == nil)
            Divider()
            Button("Refresh") { Task { try? await store.refresh() } }
                .keyboardShortcut("r")
            Button("Reconnect to Server") { store.reconnect() }
                .keyboardShortcut("r", modifiers: [.command, .option])
            Divider()
        }
        CommandMenu("Task") {
            Button("Show in App Graph") { task?.showInGraph?() }
                .keyboardShortcut("g")
                .disabled(task?.showInGraph == nil)
            Button("Add Follow-up Task") { task?.addFollowUp?() }
                .keyboardShortcut("n", modifiers: [.command, .shift])
                .disabled(task?.addFollowUp == nil)
            Button("Approve Draft") { task?.approve?() }
                .disabled(task?.approve == nil)
            Divider()
            Button("Delete Task…") { task?.delete?() }
                .keyboardShortcut(.delete)
                .disabled(task?.delete == nil)
        }
    }
}
#endif
