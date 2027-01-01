import ClaudioCore
import SwiftUI

/// The Cards screen shared by iPhone (`InboxView`) and Mac (`MacRootView`):
/// adaptive grid of Proposal C cards (what needs the user first, then active work, then the
/// rest), CTA execution with `409` notice handling, Follow-up sheet, and confirmation dialog for
/// destructive context-menu actions.
struct ProjectCardsView: View {
    var onNavigate: (InboxRoute) -> Void
    var onShowInGraph: (GraphFocusTarget) -> Void
    var onShowAppGraph: (String) -> Void

    @Environment(InboxStore.self) private var store
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.openURL) private var openURL
    #endif

    /// Stable displayed page ID per card ID, preserved across live WebSocket refreshes until a
    /// task newly becomes stuck and takes its card over.
    @State private var selectedPages: [String: String] = [:]
    /// Card IDs with an in-flight transition or project approval (guards double-taps).
    @State private var busyCards: Set<String> = []
    /// Task opened in `VoiceTaskSheet(followUpTo:)` from a Done card's Follow up CTA.
    @State private var followUpTask: ClaudioTask?
    /// Project opened in `VoiceTaskSheet(origin: .projectFeedback(_))` from a card's context menu.
    @State private var feedbackTarget: ProjectFeedbackTarget?
    /// Context-menu secondary action waiting on user confirmation (e.g. Cancel while running).
    @State private var confirmingAction: PendingCardAction?
    /// Error message when opening a running task in VVTerm (iOS) or Herdr (macOS) fails.
    @State private var terminalProblem: String?
    /// Pull-down (iOS) or toolbar (Mac) search query over cards.
    @State private var searchText = ""
    /// Selected display app name from the toolbar app filter dropdown; nil means "All apps".
    @State private var selectedApp: String?
    /// How many of the filtered cards are rendered; grows as the user scrolls.
    @State private var cardsWindow = CardsWindow()
    @State private var scrollPosition = ScrollPosition()
    /// Size of the whole screen area the cards scroll in, bars included; nil before the first layout.
    @State private var viewport: CGSize?
    /// A card's usual height, until real ones are measured.
    @ScaledMetric(relativeTo: .caption) private var estimatedCardHeight: CGFloat = 215

    /// What decides the filtered cards; a change goes back to the first batch.
    private struct CardsFilter: Equatable {
        var query: String
        var app: String?
    }

    private struct GridFit: Equatable {
        var viewport: CGSize?
        var columns: Int
        var spacing: CGFloat
        var estimatedCardHeight: CGFloat
    }

    private struct PendingCardAction {
        var cardID: String
        var action: TaskAction
        var task: ClaudioTask
    }

    var body: some View {
        let allCards = store.projectCards
        let availableApps = ProjectCard.availableApps(in: allCards)
        let effectiveApp = ProjectCard.resolvedAppFilter(selectedApp, in: allCards)
        let query = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasSearch = !query.isEmpty
        let cards = store.filteredProjectCards(allCards, query: query, app: effectiveApp)

        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if allCards.isEmpty {
                    ContentUnavailableView(
                        "No projects yet",
                        systemImage: "square.grid.2x2",
                        description: Text("Project clusters and standalone tasks appear here newest first.")
                    )
                    .frame(maxWidth: .infinity)
                    .padding(.top, 48)
                } else if cards.isEmpty {
                    filteredEmptyState(hasSearch: hasSearch, effectiveApp: effectiveApp)
                        .frame(maxWidth: .infinity)
                        .padding(.top, 48)
                } else {
                    LazyVGrid(columns: gridColumns, spacing: gridSpacing) {
                        ForEach(cards.prefix(cardsWindow.visibleCount(of: cards.count))) { card in
                            ProjectCardView(
                                card: card,
                                selectedPageID: selectedPageBinding(for: card),
                                isBusy: busyCards.contains(card.id),
                                onCTA: { page in handleCTA(page.cta, card: card, page: page) },
                                onOpenBody: { page in onNavigate(page.route) },
                                onShowInGraph: { page in handleShowInGraph(card: card, page: page) },
                                onGiveFeedback: { target in feedbackTarget = target },
                                onSecondaryAction: { action, task in
                                    handleSecondaryAction(action, on: task, cardID: card.id)
                                }
                            )
                            .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) { height in
                                if cardsWindow.isNewMinimum(height) { cardsWindow.measured(rowHeight: height) }
                            }
                        }
                    }
                    .padding(.horizontal, gridHorizontalPadding)
                    .padding(.bottom, 16)
                }
            }
            .padding(.top, 4)
        }
        .scrollPosition($scrollPosition)
        // The bars' insets count, so the size stays the same while the large title collapses.
        .onGeometryChange(for: CGSize.self, of: { proxy in
            let insets = proxy.safeAreaInsets
            return CGSize(width: proxy.size.width, height: proxy.size.height + insets.top + insets.bottom)
        }) { viewport = $0 }
        .onChange(of: gridFit, initial: true) { _, fit in
            guard let viewport = fit.viewport else { return }
            cardsWindow.fit(
                viewportHeight: viewport.height,
                columns: fit.columns,
                spacing: fit.spacing,
                estimatedRowHeight: fit.estimatedCardHeight
            )
        }
        .onScrollGeometryChange(for: CardsWindow.Reach.self, of: { [cardsWindow, total = cards.count] geometry in
            let visible = geometry.visibleRect
            return cardsWindow.reach(visibleTop: visible.minY, visibleBottom: visible.maxY, total: total)
        }) { _, reach in
            if cardsWindow.isNews(reach) { cardsWindow.scrolled(to: reach) }
        }
        .onChange(of: CardsFilter(query: query, app: effectiveApp)) {
            cardsWindow.reset()
            scrollPosition.scrollTo(edge: .top)
        }
        .refreshable { try? await store.refresh() }
        #if os(iOS)
        .searchable(
            text: $searchText,
            placement: .navigationBarDrawer(displayMode: .automatic),
            prompt: "Search cards"
        )
        // Searching keeps the navigation bar, so the app filter, plug, and three-dot menu stay visible.
        .searchPresentationToolbarBehavior(.avoidHidingContent)
        #else
        .searchable(text: $searchText, placement: .toolbar, prompt: "Search cards")
        #endif
        .toolbar {
            #if os(iOS)
            ToolbarItem(placement: .topBarLeading) {
                appFilterMenu(availableApps: availableApps, effectiveApp: effectiveApp)
            }
            #else
            ToolbarItem(placement: .navigation) {
                appFilterMenu(availableApps: availableApps, effectiveApp: effectiveApp)
            }
            #endif
        }
        .navigationTitle("Cards")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.large)
        #endif
        .statusToolbar()
        .onChange(of: allCards) { previous, updated in
            if selectedApp != nil, ProjectCard.resolvedAppFilter(selectedApp, in: updated) == nil {
                selectedApp = nil
            }
            withAnimation(.snappy(duration: 0.25)) {
                selectedPages = ProjectCard.reconcileSelections(selectedPages, from: previous, to: updated)
            }
        }
        .sheet(item: $followUpTask) { task in
            VoiceTaskSheet(followUpTo: task)
        }
        .sheet(item: $feedbackTarget) { target in
            VoiceTaskSheet(origin: .projectFeedback(target))
        }
        .confirmationDialog(
            confirmingTitle,
            isPresented: Binding(
                get: { confirmingAction != nil },
                set: { if !$0 { confirmingAction = nil } }
            ),
            titleVisibility: .visible,
            presenting: confirmingAction
        ) { pending in
            let cancelsTask = pending.action.trigger == "cancel"
            Button(
                cancelsTask ? "Cancel task" : TaskStatusText.label(pending.action.trigger),
                role: pending.action.isDestructive ? .destructive : nil
            ) {
                fireTransition(pending.action.trigger, on: pending.task, cardID: pending.cardID)
            }
            if cancelsTask {
                Button("Keep it", role: .cancel) {}
            }
        } message: { pending in
            Text(pending.action.confirm ?? "")
        }
        .alert(
            terminalAlertTitle,
            isPresented: Binding(
                get: { terminalProblem != nil },
                set: { if !$0 { terminalProblem = nil } }
            )
        ) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(terminalProblem ?? "")
        }
    }

    // MARK: - Search & App Filter Views

    private func appFilterMenu(availableApps: [String], effectiveApp: String?) -> some View {
        let selection = Binding<String?>(
            get: { effectiveApp },
            set: { selectedApp = $0 }
        )
        return Menu {
            Picker("App", selection: selection) {
                Text("All apps").tag(String?.none)
                ForEach(availableApps, id: \.self) { app in
                    Text(app).tag(Optional(app))
                }
            }
        } label: {
            if let effectiveApp {
                HStack(spacing: 4) {
                    Image(systemName: "line.3.horizontal.decrease.circle.fill")
                    Text(effectiveApp)
                        .font(.subheadline.weight(.medium))
                        .lineLimit(1)
                }
            } else {
                Image(systemName: "line.3.horizontal.decrease.circle")
            }
        }
        .accessibilityLabel("Filter by app")
        .accessibilityValue(effectiveApp ?? "All apps")
        .disabled(availableApps.isEmpty)
    }

    @ViewBuilder
    private func filteredEmptyState(hasSearch: Bool, effectiveApp: String?) -> some View {
        ContentUnavailableView {
            Label(
                "No matching cards",
                systemImage: hasSearch ? "magnifyingglass" : "line.3.horizontal.decrease.circle"
            )
        } description: {
            if let effectiveApp, hasSearch {
                Text("No cards in \(effectiveApp) match your search.")
            } else if let effectiveApp {
                Text("No cards in \(effectiveApp).")
            } else {
                Text("Try a different search term.")
            }
        } actions: {
            if hasSearch && effectiveApp != nil {
                Button("Clear filters") {
                    searchText = ""
                    selectedApp = nil
                }
                .buttonStyle(.bordered)
            } else if hasSearch {
                Button("Clear search") {
                    searchText = ""
                }
                .buttonStyle(.bordered)
            } else if effectiveApp != nil {
                Button("Show all apps") {
                    selectedApp = nil
                }
                .buttonStyle(.bordered)
            }
        }
    }

    // MARK: - Grid Metrics (iPhone Compact, iPhone Landscape / iPad, Mac)

    /// Narrowest and widest card of the adaptive grid; nil for the two flexible columns of a
    /// compact iPhone.
    private var adaptiveCardWidth: ClosedRange<CGFloat>? {
        #if os(macOS)
        220...260
        #else
        horizontalSizeClass == .compact ? nil : 175...220
        #endif
    }

    private var gridColumns: [GridItem] {
        if let width = adaptiveCardWidth {
            [GridItem(.adaptive(minimum: width.lowerBound, maximum: width.upperBound), spacing: gridSpacing)]
        } else {
            [
                GridItem(.flexible(), spacing: gridSpacing),
                GridItem(.flexible(), spacing: gridSpacing),
            ]
        }
    }

    private var gridFit: GridFit {
        var columns = 2
        if let width = adaptiveCardWidth {
            columns = CardsWindow.adaptiveColumns(
                width: (viewport?.width ?? 0) - 2 * gridHorizontalPadding,
                minimum: width.lowerBound,
                spacing: gridSpacing
            )
        }
        return GridFit(
            viewport: viewport,
            columns: columns,
            spacing: gridSpacing,
            estimatedCardHeight: estimatedCardHeight
        )
    }

    private var gridSpacing: CGFloat {
        #if os(macOS)
        12
        #else
        horizontalSizeClass == .compact ? 10 : 12
        #endif
    }

    private var gridHorizontalPadding: CGFloat {
        #if os(macOS)
        16
        #else
        12
        #endif
    }

    // MARK: - Selection Binding

    private func selectedPageBinding(for card: ProjectCard) -> Binding<String?> {
        Binding(
            get: { card.resolvedPageID(selected: selectedPages[card.id]) },
            set: { newID in
                if let newID {
                    selectedPages[card.id] = newID
                }
            }
        )
    }

    // MARK: - CTA, Context Menu & 409 Handling

    private func handleCTA(_ cta: ProjectCardCTA, card: ProjectCard, page: ProjectCardPage) {
        switch cta {
        case .transition(let taskID, let trigger, _, _):
            guard let task = liveTask(id: taskID, fallback: page.task) else {
                onNavigate(.taskDetail(taskID))
                return
            }
            fireTransition(trigger, on: task, cardID: card.id)

        case .approveProject(let projectID, let app, let taskIDs):
            approveProject(projectID, app: app, taskIDs: taskIDs, cardID: card.id)

        case .answerTask(let taskID, _):
            let openForTask = store.open
                .filter { $0.isOpen && $0.taskId == taskID }
                .sorted { $0.id < $1.id }
            let questions = openForTask.isEmpty ? page.questions : openForTask
            if questions.count == 1, let only = questions.first {
                onNavigate(.question(only))
            } else {
                onNavigate(.task(taskID))
            }

        case .answerQuestion(let question):
            let live = store.open.first(where: { $0.id == question.id }) ?? question
            onNavigate(.question(live))

        case .answerQuestionGroup(let group):
            let live = group.openQuestions(in: store.open, tasks: store.tasks)
            let questions = live.isEmpty ? page.questions : live
            if questions.count == 1, let only = questions.first {
                onNavigate(.question(only))
            } else {
                onNavigate(.questionGroup(group))
            }

        case .openReview(let reviewID):
            onNavigate(.review(reviewID))

        case .openTask(let taskID):
            onNavigate(.taskDetail(taskID))

        case .openInTerminal(let taskID):
            guard let task = liveTask(id: taskID, fallback: page.task) else {
                onNavigate(.taskDetail(taskID))
                return
            }
            openInTerminal(task)

        case .followUp(let taskID):
            guard let task = liveTask(id: taskID, fallback: page.task) else {
                onNavigate(.taskDetail(taskID))
                return
            }
            followUpTask = task
        }
    }

    private func handleShowInGraph(card: ProjectCard, page: ProjectCardPage) {
        if let task = page.task ?? card.pages.compactMap(\.task).first,
           let target = GraphFocusTarget(task: task) {
            onShowInGraph(target)
            return
        }
        onShowAppGraph(card.app)
    }

    private func handleSecondaryAction(_ action: TaskAction, on task: ClaudioTask, cardID: String) {
        let live = liveTask(id: task.id, fallback: task) ?? task
        if action.confirm != nil {
            confirmingAction = PendingCardAction(cardID: cardID, action: action, task: live)
        } else {
            fireTransition(action.trigger, on: live, cardID: cardID)
        }
    }

    /// Fires a single-task transition via `InboxStore.fire`. On a `409`, `store.fire` swaps in the
    /// server's returned task and refreshes the app before rethrowing; this shows the server's
    /// refusal message in `store.notice` without retrying or mutating optimistically.
    private func fireTransition(_ trigger: String, on task: ClaudioTask, cardID: String) {
        guard busyCards.insert(cardID).inserted else { return }
        Task {
            defer { busyCards.remove(cardID) }
            do {
                try await store.fire(trigger, on: task)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }

    /// Approves the project's visible drafts via `InboxStore.approveProject`. On a `409`, shows
    /// the server's message in `store.notice` and refreshes from the server so the card updates.
    private func approveProject(_ projectID: Int64, app: String, taskIDs: [Int64], cardID: String) {
        guard busyCards.insert(cardID).inserted else { return }
        Task {
            defer { busyCards.remove(cardID) }
            do {
                try await store.approveProject(projectID, app: app, taskIDs: taskIDs)
            } catch {
                store.notice = error.localizedDescription
                if (error as? APIError)?.statusCode == 409 {
                    try? await store.refresh()
                }
            }
        }
    }

    private func liveTask(id: Int64, fallback: ClaudioTask?) -> ClaudioTask? {
        store.tasks.first(where: { $0.id == id }) ?? fallback
    }

    private var confirmingTitle: String {
        guard let pending = confirmingAction else { return "" }
        return "\(TaskStatusText.label(pending.action.trigger)) task #\(pending.task.id)?"
    }

    private func openInTerminal(_ task: ClaudioTask) {
        #if os(macOS)
        guard HerdrLink.canOpen(for: task) else {
            onNavigate(.taskDetail(task.id))
            return
        }
        terminalProblem = HerdrOpener.open(task)
        #else
        if !VVTermOpener.open(task, using: openURL, onProblem: { terminalProblem = $0 }) {
            onNavigate(.taskDetail(task.id))
        }
        #endif
    }

    private var terminalAlertTitle: String {
        #if os(macOS)
        HerdrOpener.alertTitle
        #else
        VVTermOpener.alertTitle
        #endif
    }
}
