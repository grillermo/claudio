#if os(macOS)
import ClaudioCore
import SwiftUI

/// The detail column for Inbox and Completed: the screen for the selected row, in a
/// NavigationStack so a task's question can still push. A new selection starts a fresh stack.
struct MacDetailView: View {
    @Environment(InboxStore.self) private var store
    @Bindable var window: MacWindowModel

    private struct StackKey: Hashable {
        var sidebar: SidebarItem
        var inbox: InboxRoute?
        var completed: CompletedRoute?
    }

    var body: some View {
        NavigationStack {
            content
                .navigationDestination(for: InboxRoute.self) { route in inboxScreen(route) }
                .navigationDestination(for: CompletedRoute.self) { route in completedScreen(route) }
        }
        .id(StackKey(
            sidebar: window.state.sidebar,
            inbox: window.state.inboxSelection,
            completed: window.state.completedSelection
        ))
    }

    @ViewBuilder private var content: some View {
        switch window.state.sidebar {
        case .inbox:
            if let route = window.state.inboxSelection { inboxScreen(route) } else { placeholder }
        case .completed:
            if let route = window.state.completedSelection { completedScreen(route) } else { placeholder }
        case .queue, .app:
            // MacRootView shows these in a two-column split view, never here.
            EmptyView()
        }
    }

    @ViewBuilder private func inboxScreen(_ route: InboxRoute) -> some View {
        switch route {
        case .task(let id), .taskDetail(let id): taskScreen(id)
        case .question(let q): QuestionDetailView(question: q)
        case .review(let id): ReviewScreen(reviewID: id) { window.state.reviewClosed(id) }
        }
    }

    @ViewBuilder private func completedScreen(_ route: CompletedRoute) -> some View {
        switch route {
        case .taskDetail(let id): taskScreen(id)
        case .question(let q): QuestionDetailView(question: q)
        case .review(let id): ReviewScreen(reviewID: id) { window.state.reviewClosed(id) }
        }
    }

    private func taskScreen(_ id: Int64) -> some View {
        TaskDetailsView(
            taskID: id,
            context: .list,
            onShowInGraph: { window.showInGraph($0, store: store) },
            onFollowUpCreated: { window.showCreated($0, store: store) },
            onDelete: { window.state.taskDeleted($0) }
        )
        .id(id)
    }

    private var placeholder: some View {
        ContentUnavailableView("Select an item", systemImage: "tray")
    }
}
#endif
