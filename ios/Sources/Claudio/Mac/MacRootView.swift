#if os(macOS)
import ClaudioCore
import SwiftUI

/// The Mac window: sidebar · list · detail for Inbox and Completed; sidebar · content for the
/// Orchestrator Queue and an app's graph, which need the full width (SidebarItem.hasListColumn).
struct MacRootView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @Environment(\.openWindow) private var openWindow
    @State private var window = MacWindowModel()
    @State private var updateChecker = UpdateChecker()

    var body: some View {
        splitView
            .safeAreaInset(edge: .top, spacing: 0) { banners }
            .toolbar { toolbar }
            .overlay(alignment: .top) { palette }
            .newTaskSheet(isPresented: $window.showingNewTask) { window.showCreated($0, store: store) }
            // A sheet until the Settings scene exists (plan Task 12).
            .sheet(isPresented: $window.showingSettings) {
                NavigationStack {
                    SettingsView()
                        .toolbar {
                            ToolbarItem(placement: .confirmationAction) {
                                Button("Done") { window.showingSettings = false }
                            }
                        }
                }
                .frame(minWidth: 460, minHeight: 520)
                .environment(store)
            }
            .task { await updateChecker.checkIfNeeded() }
            .onAppear { MacRouter.shared.openWindow = openWindow }
            .onChange(of: MacRouter.shared.pending, initial: true) { applyPendingRoute() }
            .onChange(of: scenePhase) {
                guard scenePhase == .active else { return }
                Task { await updateChecker.checkIfNeeded() }
                Task { try? await store.refresh() }
            }
    }

    @ViewBuilder private var splitView: some View {
        if window.state.sidebar.hasListColumn {
            NavigationSplitView {
                sidebar
            } content: {
                listColumn
                    .navigationSplitViewColumnWidth(min: 300, ideal: 380)
            } detail: {
                MacDetailView(window: window)
            }
        } else {
            NavigationSplitView {
                sidebar
            } detail: {
                NavigationStack { wideColumn }
            }
        }
    }

    private var sidebar: some View {
        MacSidebar(selection: $window.state.sidebar)
            .navigationSplitViewColumnWidth(min: 190, ideal: 220)
    }

    /// Inbox and Completed lists; their rows set the selection MacDetailView shows.
    @ViewBuilder private var listColumn: some View {
        switch window.state.sidebar {
        case .inbox:
            OpenInboxList(sections: store.inboxSections, selection: $window.state.inboxSelection)
                .navigationTitle("Inbox")
                .refreshable { try? await store.refresh() }
        case .completed:
            CompletedTasksView(
                onCreated: { window.showCreated($0, store: store) },
                onShowInGraph: { window.showInGraph($0, store: store) },
                onReviewClosed: { window.state.reviewClosed($0) },
                selection: $window.state.completedSelection
            )
            .navigationTitle("Completed")
        case .queue, .app:
            EmptyView()
        }
    }

    /// The Orchestrator Queue or an app's graph, across the list and detail columns.
    @ViewBuilder private var wideColumn: some View {
        switch window.state.sidebar {
        case .queue:
            OrchestratorQueueView()
        case .app(let name):
            GraphView(app: name, onCreated: { window.showCreated($0, store: store) })
                .navigationTitle(name)
                .id(name)
        case .inbox, .completed:
            EmptyView()
        }
    }

    @ViewBuilder private var banners: some View {
        VStack(spacing: 0) {
            if let version = updateChecker.availableVersion, let url = updateChecker.installURL {
                UpdateBannerView(version: version, onInstall: { openURL(url) }, onDismiss: { updateChecker.dismiss() })
            }
            if let notice = store.notice {
                NoticeBannerView(message: notice) { if store.notice == notice { store.notice = nil } }
            }
        }
    }

    /// ⌘K. Clicking outside closes it; a query left in it stays the Completed list's search.
    @ViewBuilder private var palette: some View {
        if window.showingPalette {
            ZStack(alignment: .top) {
                Color.black.opacity(0.12)
                    .ignoresSafeArea()
                    .onTapGesture { window.showingPalette = false }
                CommandPaletteView(window: window, run: runCommand)
                    .padding(.top, 60)
                    .shadow(radius: 20)
            }
        }
    }

    /// A question picked in the menu bar item, or a task made in the hotkey panel.
    private func applyPendingRoute() {
        guard let route = MacRouter.shared.pending else { return }
        MacRouter.shared.pending = nil
        window.showingPalette = false
        switch route {
        case .question(let q): window.state.open(question: q)
        case .created(let task): window.showCreated(task, store: store)
        }
    }

    private func runCommand(_ command: PaletteCommand) {
        switch command {
        case .newTask: window.showingNewTask = true
        case .inbox: window.state.sidebar = .inbox
        case .completed: window.state.sidebar = .completed
        case .queue: window.state.sidebar = .queue
        case .settings: window.showingSettings = true
        case .refresh: Task { try? await store.refresh() }
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .primaryAction) {
            Button("Search", systemImage: "magnifyingglass") { window.showingPalette.toggle() }
                .keyboardShortcut("k", modifiers: .command)
                .help("Search or run a command (⌘K)")
        }
        ToolbarItem(placement: .primaryAction) {
            Button("New Task", systemImage: "plus") { window.showingNewTask = true }
        }
        ToolbarItem(placement: .primaryAction) {
            MoreMenu(onSettings: { window.showingSettings = true })
        }
    }
}
#endif
