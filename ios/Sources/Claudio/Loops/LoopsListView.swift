import ClaudioCore
import SwiftUI

/// The Loops list screen: shared between the iPhone fifth tab and the Mac sidebar's list column.
struct LoopsListView: View {
    /// Set on Mac (drives the detail column); nil on iPhone (rows push onto the Loops stack).
    var selection: Binding<String?>? = nil
    @Environment(InboxStore.self) private var store
    @State private var showingNewLoop = false
    @State private var togglingSlugs: Set<String> = []

    var body: some View {
        SelectableList(selection: selection) {
            ForEach(store.loops) { loop in
                rowLink(for: loop)
            }
        }
        .overlay { emptyOrUnsupportedState }
        .navigationTitle("Loops")
        .refreshable { await store.reloadLoops() }
        #if os(iOS)
        .statusToolbar {
            Button("New Loop", systemImage: "plus") { showingNewLoop = true }
                .disabled(store.loopsUnsupported)
        }
        #else
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button("New Loop", systemImage: "plus") { showingNewLoop = true }
                    .disabled(store.loopsUnsupported)
            }
        }
        #endif
        .sheet(isPresented: $showingNewLoop) {
            LoopEditView(mode: .create) { created in
                if let selection {
                    selection.wrappedValue = created.slug
                }
            }
            .environment(store)
        }
    }

    @ViewBuilder
    private func rowLink(for loop: ClaudioLoop) -> some View {
        if selection != nil {
            NavigationLink(value: loop.slug) {
                rowContent(for: loop)
            }
        } else {
            NavigationLink(value: LoopsRoute.loop(loop.slug)) {
                rowContent(for: loop)
            }
        }
    }

    private func rowContent(for loop: ClaudioLoop) -> some View {
        let badges = LoopDisplay.listBadges(for: loop)
        return VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .center, spacing: 12) {
                Text(loop.name)
                    .font(.headline)
                    .lineLimit(2)
                Spacer(minLength: 4)
                Toggle(isOn: enabledBinding(for: loop)) {
                    Text("Enable \(loop.name)")
                }
                .labelsHidden()
                .toggleStyle(.switch)
                .disabled(togglingSlugs.contains(loop.slug))
                .accessibilityLabel("Enable \(loop.name)")
            }
            Text(LoopDisplay.listSubtitle(for: loop))
                .font(.subheadline)
                .foregroundStyle(.secondary)
            Text(LoopDisplay.lastRunLine(for: loop))
                .font(.subheadline)
                .foregroundStyle(.secondary)
            if !badges.isEmpty {
                PillFlowLayout(spacing: 6) {
                    ForEach(badges) { badge in
                        LoopBadgeView(badge: badge)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(.vertical, 3)
    }

    @ViewBuilder
    private var emptyOrUnsupportedState: some View {
        if store.loopsUnsupported {
            ContentUnavailableView(
                "Loops unavailable",
                systemImage: "repeat",
                description: Text("Update claudio-server to use recurring loops.")
            )
        } else if !store.loops.isEmpty {
            EmptyView()
        } else if store.loopsLoadFailed {
            ContentUnavailableView {
                Label("Couldn't load loops", systemImage: "exclamationmark.triangle")
            } actions: {
                Button("Retry") { Task { await store.reloadLoops() } }
            }
        } else if !store.loopsLoaded {
            ProgressView()
        } else {
            ContentUnavailableView(
                "No loops yet",
                systemImage: "repeat",
                description: Text("Create a scheduled or event-driven loop with +.")
            )
        }
    }

    private func enabledBinding(for loop: ClaudioLoop) -> Binding<Bool> {
        Binding(
            get: { loop.enabled },
            set: { newValue in
                guard newValue != loop.enabled, togglingSlugs.insert(loop.slug).inserted else { return }
                Task {
                    defer { togglingSlugs.remove(loop.slug) }
                    do {
                        try await store.toggleLoopEnabled(loop, enabled: newValue)
                    } catch {
                        store.notice = "Couldn't update \(loop.name): \(error.localizedDescription)"
                    }
                }
            }
        )
    }
}
