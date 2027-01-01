import ClaudioCore
import SwiftUI

/// The app dropdown of the New Task sheet and the task details: a button with the app's name that
/// opens a filter field over the app folders, ready to type in.
struct AppDropdown: View {
    /// The app folders; the selected app is added when they lack it.
    var apps: [String]
    /// Nil is "Automatic".
    var selected: String?
    /// Whether "Automatic" can be picked.
    var offersAutomatic = true
    @Binding var isOpen: Bool
    /// Called before it opens, while the focus is still where it was.
    var onOpen: () -> Void = {}
    var onClose: () -> Void = {}
    /// Gets the app of the row tapped, nil for "Automatic", once the dropdown is told to close.
    var onPick: (String?) -> Void

    var body: some View {
        Button {
            onOpen()
            isOpen = true
        } label: {
            HStack(spacing: 4) {
                Text(selected ?? (offersAutomatic ? "Automatic" : "Choose app")).lineLimit(1)
                Image(systemName: "chevron.up.chevron.down").font(.caption)
            }
        }
        .popover(isPresented: $isOpen, arrowEdge: .bottom) {
            AppDropdownList(apps: apps, selected: selected, offersAutomatic: offersAutomatic) { app in
                isOpen = false
                onPick(app)
            }
            .presentationCompactAdaptation(.popover)
        }
        .onChange(of: isOpen) { _, open in
            if !open { onClose() }
        }
    }
}

/// What the dropdown's popover shows. It owns the filter's focus and takes it when it appears: on
/// iOS, setting it from outside the popover comes too early (the field isn't on screen yet), and
/// fails even later on when another field has the focus. Each opening starts with an empty filter.
private struct AppDropdownList: View {
    var apps: [String]
    var selected: String?
    var offersAutomatic: Bool
    var onPick: (String?) -> Void

    @State private var query = ""
    @FocusState private var filterFocused: Bool

    var body: some View {
        let shown = VoiceAppAutoPick.filteredApps(
            VoiceAppAutoPick.menuApps(folders: apps, selected: selected), query: query)
        let showsAutomatic = offersAutomatic && VoiceAppAutoPick.showsAutomatic(query: query)
        return VStack(alignment: .leading, spacing: 0) {
            TextField("Filter apps", text: $query)
                .focused($filterFocused)
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .padding(10)
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    if showsAutomatic {
                        row("Automatic", checked: selected == nil) { onPick(nil) }
                        if !shown.isEmpty { Divider() }
                    }
                    ForEach(shown, id: \.self) { app in
                        row(app, checked: app == selected) { onPick(app) }
                    }
                    if shown.isEmpty && !showsAutomatic {
                        Text("No matching apps")
                            .foregroundStyle(.secondary)
                            .padding(12)
                    }
                }
            }
            .frame(maxHeight: 320)
        }
        .frame(minWidth: 240, idealWidth: 280)
        .onAppear { filterFocused = true }
    }

    private func row(_ title: String, checked: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Image(systemName: "checkmark")
                    .opacity(checked ? 1 : 0)
                    .foregroundStyle(Color.accentColor)
                Text(title).lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}

/// The dropdown in a task's details, which moves the task to the app picked. It loads the app
/// folders itself, and closes when the screen stops offering it.
struct TaskAppDropdown: View {
    @Environment(InboxStore.self) private var store
    var task: ClaudioTask
    var onPick: (String) -> Void

    @State private var apps: [String] = []
    @State private var isOpen = false

    var body: some View {
        AppDropdown(
            apps: apps,
            selected: task.app,
            offersAutomatic: false,
            isOpen: $isOpen,
            onPick: { if let app = $0 { onPick(app) } }
        )
        // Its own tap target: a plain button in a form row takes the taps of the whole row.
        .buttonStyle(.borderless)
        .accessibilityLabel("App: \(task.app)")
        .accessibilityHint("Moves the task to another app")
        .task(id: store.serverURL) {
            if apps.isEmpty { apps = store.cachedAppFolders }
            let loaded = await store.appFolders()
            if !Task.isCancelled { apps = loaded }
        }
    }
}
