#if os(macOS)
import ClaudioCore
import SwiftUI

/// The detail column for the Tasks lists (Inbox, Queued, Completed) and Loops: the screen for
/// the selected row, in a NavigationStack so a task's question or a loop run's task can push.
/// A new selection starts a fresh stack.
struct MacDetailView: View {
    @Bindable var window: MacWindowModel

    private struct StackKey: Hashable {
        var sidebar: SidebarItem
        var inbox: InboxRoute?
        var queued: InboxRoute?
        var completed: InboxRoute?
        var loop: String?
    }

    var body: some View {
        MacDetailStack(window: window)
            .id(StackKey(
                sidebar: window.state.sidebar,
                inbox: window.state.inboxSelection,
                queued: window.state.queuedSelection,
                completed: window.state.completedSelection,
                loop: window.state.loopSelection
            ))
    }
}

/// One selection's stack. It owns its path, so a push that arrives after the selection changed
/// (a loop's "Create anyway") cannot land on the next selection's stack.
private struct MacDetailStack: View {
    @Environment(InboxStore.self) private var store
    var window: MacWindowModel
    @State private var path: [InboxRoute] = []

    var body: some View {
        NavigationStack(path: $path) {
            content
                .navigationDestination(for: InboxRoute.self) { route in screen(route) }
        }
    }

    @ViewBuilder private var content: some View {
        switch window.state.sidebar {
        case .inbox:
            if let route = window.state.inboxSelection { screen(route) } else { placeholder }
        case .queued:
            if let route = window.state.queuedSelection { screen(route) } else { placeholder }
        case .completed:
            if let route = window.state.completedSelection { screen(route) } else { placeholder }
        case .loops:
            if let slug = window.state.loopSelection {
                LoopDetailView(
                    slug: slug,
                    onOpenTask: { path.append(.taskDetail($0)) },
                    onDeleted: { window.state.loopDeleted(slug) }
                )
            } else {
                ContentUnavailableView("Select a loop", systemImage: "repeat")
            }
        case .cards, .queue, .app:
            // MacRootView shows these in a two-column split view, never here.
            EmptyView()
        }
    }

    @ViewBuilder private func screen(_ route: InboxRoute) -> some View {
        switch route {
        case .task(let id), .taskDetail(let id): taskScreen(id)
        case .question(let q): QuestionDetailView(question: q)
        case .questionGroup(let group): QuestionGroupView(route: group)
        case .review(let id): ReviewScreen(reviewID: id) { window.state.reviewClosed(id) }
        case .appGraph(let app): GraphView(app: app, onCreated: { window.showCreated($0, store: store) })
        }
    }

    private func taskScreen(_ id: Int64) -> some View {
        TaskDetailsView(
            taskID: id,
            context: .list,
            onShowInGraph: { window.showInGraph($0, store: store) },
            onFollowUpCreated: { window.showCreated($0, store: store) },
            onDelete: { deletedID in
                // A task pushed from a loop is no selection: pop it.
                path.removeAll { $0 == .task(deletedID) || $0 == .taskDetail(deletedID) }
                window.state.taskDeleted(deletedID)
            }
        )
        .id(id)
    }

    private var placeholder: some View {
        ContentUnavailableView("Select an item", systemImage: "tray")
    }
}
#endif
