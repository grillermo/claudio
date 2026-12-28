#if os(macOS)
import ClaudioCore
import SwiftUI

/// ⌘K: one field over the window. An empty field lists commands; typing searches commands,
/// apps, open questions and tasks locally (Palette) and done tasks through the server's fuzzy
/// search (InboxStore.setCompletedSearchText), which is also the Completed list's search: a
/// query left in the palette is still the Completed list's search when it closes.
struct CommandPaletteView: View {
    @Environment(InboxStore.self) private var store
    @Bindable var window: MacWindowModel
    var run: (PaletteCommand) -> Void
    @State private var query = ""
    @State private var highlighted: PaletteTarget?
    @FocusState private var fieldFocused: Bool

    private var groups: [PaletteGroup] {
        var input = PaletteInput()
        input.apps = store.apps.map(\.app)
        input.openQuestions = store.open
        input.openTasks = store.tasks.filter { $0.status != "done" }
        input.doneTasks = store.completedSearch.isActive ? store.completedSearch.results.tasks : []
        input.answered = store.answered
        input.reviews = store.answeredReviews
        return Palette.groups(query: query, input: input)
    }

    var body: some View {
        let groups = groups
        let flat = groups.flatMap(\.items)
        VStack(spacing: 0) {
            TextField("Search or run a command", text: $query)
                .textFieldStyle(.plain)
                .font(.title3)
                .padding(14)
                .focused($fieldFocused)
                .onSubmit { activate(highlighted ?? flat.first?.target) }
                .onKeyPress(.downArrow) { move(1, in: flat); return .handled }
                .onKeyPress(.upArrow) { move(-1, in: flat); return .handled }
                .onExitCommand { close() }
            Divider()
            ScrollViewReader { proxy in
                List {
                    ForEach(groups) { group in
                        Section(group.title) {
                            ForEach(group.items) { item in
                                PaletteRow(item: item, isHighlighted: item.target == highlighted)
                                    .id(item.target)
                                    .contentShape(Rectangle())
                                    .onTapGesture { activate(item.target) }
                                    .onAppear {
                                        if group.kind == .done, case .task(let id) = item.target {
                                            store.completedSearchRowAppeared(id)
                                        }
                                    }
                            }
                        }
                    }
                    if store.completedSearch.isActive, store.completedSearch.results.isLoading {
                        ProgressView().controlSize(.small).frame(maxWidth: .infinity)
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
                .onChange(of: highlighted) { _, target in
                    if let target { proxy.scrollTo(target) }
                }
            }
        }
        .frame(width: 620, height: 420)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .clipShape(RoundedRectangle(cornerRadius: 12))
        .onAppear {
            query = store.completedSearch.query
            fieldFocused = true
        }
        .onChange(of: query) {
            store.setCompletedSearchText(query)
            highlighted = groups.first?.items.first?.target
        }
    }

    private func move(_ step: Int, in items: [PaletteItem]) {
        guard !items.isEmpty else { return }
        let i = highlighted.flatMap { t in items.firstIndex { $0.target == t } } ?? -1
        highlighted = items[max(0, min(items.count - 1, i + step))].target
    }

    private func close() {
        window.showingPalette = false
    }

    private func activate(_ target: PaletteTarget?) {
        guard let target else { return }
        close()
        switch target {
        case .command(let command):
            run(command)
        case .app(let name):
            window.state.showGraph(app: name)
        case .task(let id):
            let subtab = store.tasks.first { $0.id == id }.map { TasksSubtab.listing($0) } ?? .completed
            window.state.open(taskID: id, in: subtab)
        case .question(let id):
            if let q = store.open.first(where: { $0.id == id }) ?? store.answered.first(where: { $0.id == id }) {
                window.state.open(question: q)
            }
        case .review(let id):
            window.state.open(reviewID: id, isDecided: true)
        }
    }
}

private struct PaletteRow: View {
    var item: PaletteItem
    var isHighlighted: Bool

    var body: some View {
        HStack {
            Text(Self.highlighted(item.title, item.ranges))
                .lineLimit(1)
            Spacer()
            if let subtitle = item.subtitle {
                Text(subtitle).foregroundStyle(.secondary).font(.caption)
            }
        }
        .padding(.vertical, 3)
        .padding(.horizontal, 6)
        .background(
            isHighlighted ? Color.accentColor.opacity(0.18) : .clear,
            in: RoundedRectangle(cornerRadius: 6)
        )
    }

    /// The title with FuzzyMatch's matched characters in bold accent color.
    static func highlighted(_ text: String, _ ranges: [Range<Int>]) -> AttributedString {
        var out = AttributedString(text)
        let count = out.characters.count
        for r in ranges where r.upperBound <= count {
            let lower = out.characters.index(out.characters.startIndex, offsetBy: r.lowerBound)
            let upper = out.characters.index(out.characters.startIndex, offsetBy: r.upperBound)
            out[lower..<upper].font = .body.bold()
            out[lower..<upper].foregroundColor = .accentColor
        }
        return out
    }
}
#endif
