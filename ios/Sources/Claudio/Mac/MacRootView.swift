#if os(macOS)
import ClaudioCore
import SwiftUI

/// The Mac window: sidebar · list · detail for the Tasks lists; sidebar · content for the
/// Orchestrator Queue and an app's graph, which need the full width (SidebarItem.hasListColumn).
struct MacRootView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @Environment(\.openSettings) private var openSettings
    @Environment(\.openWindow) private var openWindow
    @State private var window = MacWindowModel()
    @Environment(UpdateChecker.self) private var updateChecker
    @State private var installingUpdate = false
    /// The three-dot menu's Change Log item.
    @State private var showingChangeLog = false
    /// The task on screen in the detail column, for ⌫ in the list (Edit › Delete).
    @FocusedValue(\.focusedTask) private var focusedTask

    var body: some View {
        splitView
            .safeAreaInset(edge: .top, spacing: 0) { banners }
            .toolbar { toolbar }
            .overlay(alignment: .top) { palette }
            .newTaskSheet(isPresented: $window.showingNewTask)
            .sheet(isPresented: $showingChangeLog) {
                NavigationStack {
                    ChangeLogView()
                        .toolbar {
                            ToolbarItem(placement: .confirmationAction) {
                                Button("Done") { showingChangeLog = false }
                            }
                        }
                }
            }
            .focusedSceneValue(\.macWindow, window)
            .task { await updateChecker.checkIfNeeded() }
            .onAppear { MacRouter.shared.openWindow = openWindow }
            .onChange(of: MacRouter.shared.pending, initial: true) { applyPendingRoute() }
            .onChange(of: scenePhase) {
                guard scenePhase == .active else { return }
                Task { await updateChecker.checkIfNeeded() }
                Task { try? await store.refresh() }
            }
    }

    /// Downloads, verifies and installs the release, then relaunches (MacUpdateInstaller).
    private func installUpdate(fallback url: URL) {
        guard let manifest = updateChecker.macManifest else {
            openURL(url)
            return
        }
        guard !installingUpdate else { return }
        installingUpdate = true
        store.notice = "Downloading Claudio \(manifest.version)…"
        Task {
            do {
                try await MacUpdateInstaller.install(manifest)
            } catch {
                installingUpdate = false
                store.notice = "Couldn't install the update: \(error.localizedDescription)"
            }
        }
    }

    /// A clicked notification: the same destination an iOS push tap resolves to.
    private func openNotification(_ route: PushRoute) {
        var question: Question?
        if case .question(let id) = route {
            question = store.open.first { $0.id == id } ?? store.answered.first { $0.id == id }
        }
        var review: Review?
        if case .review(let id) = route { review = store.review(id: id) }
        window.state.open(PushDestination.resolve(route, question: question, review: review))
    }

    @ViewBuilder private var splitView: some View {
        if window.state.sidebar.hasListColumn {
            NavigationSplitView {
                sidebar
            } content: {
                listColumn
                    .navigationSplitViewColumnWidth(min: 300, ideal: 380)
                    // ⌫ on the selected task's row: the same confirmation as Task › Delete Task….
                    .onDeleteCommand(perform: focusedTask?.delete)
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

    /// The Inbox, Queued and Completed lists; their rows set the selection MacDetailView shows.
    @ViewBuilder private var listColumn: some View {
        switch window.state.sidebar {
        case .inbox:
            OpenInboxList(
                outline: store.inboxOutline,
                selection: $window.state.inboxSelection,
                openRequests: window.state.inboxOpenRequests
            )
                .navigationTitle("Inbox")
                .refreshable { try? await store.refresh() }
        case .queued:
            QueuedTasksList(selection: $window.state.queuedSelection)
                .navigationTitle("Queued")
        case .completed:
            CompletedTasksView(selection: $window.state.completedSelection)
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
        case .inbox, .queued, .completed:
            EmptyView()
        }
    }

    @ViewBuilder private var banners: some View {
        VStack(spacing: 0) {
            if let version = updateChecker.availableVersion, let url = updateChecker.installURL {
                UpdateBannerView(version: version, onInstall: { installUpdate(fallback: url) }, onDismiss: { updateChecker.dismiss() })
            }
            if let notice = store.notice {
                NoticeBannerView(message: notice) { if store.notice == notice { store.notice = nil } }
            }
            FailedTaskSendsBannerView()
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

    /// A question picked in the menu bar item, a task made in the hotkey panel, or a clicked
    /// notification.
    private func applyPendingRoute() {
        guard let route = MacRouter.shared.pending else { return }
        MacRouter.shared.pending = nil
        window.showingPalette = false
        switch route {
        case .question(let q): window.state.open(question: q)
        case .notification(let route): openNotification(route)
        }
    }

    private func runCommand(_ command: PaletteCommand) {
        switch command {
        case .newTask: window.showingNewTask = true
        case .inbox: window.state.sidebar = .inbox
        case .queued: window.state.sidebar = .queued
        case .completed: window.state.sidebar = .completed
        case .queue: window.state.sidebar = .queue
        case .settings: openSettings()
        case .refresh: Task { try? await store.refresh() }
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .primaryAction) {
            // ⌘K lives on View › Command Palette (MacCommands).
            Button("Search", systemImage: "magnifyingglass") { window.showingPalette.toggle() }
                .help("Search or run a command (⌘K)")
        }
        ToolbarItem(placement: .primaryAction) {
            Button("New Task", systemImage: "plus") { window.showingNewTask = true }
        }
        ToolbarItem(placement: .primaryAction) {
            MoreMenu(
                onSettings: { openSettings() },
                onChangeLog: { showingChangeLog = true },
                onQueue: { window.state.sidebar = .queue },
                onRefresh: { Task { try? await store.refresh() } }
            )
        }
    }
}
#endif
