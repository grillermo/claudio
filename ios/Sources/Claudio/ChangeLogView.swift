import SwiftUI
import ClaudioCore

/// The three-dot menu's Change Log item: every release's notes, newest first, one section per
/// version, with the version currently running highlighted. No navigation chrome of its own —
/// the sheet that presents it (InboxView, MacRootView) adds the title bar's Done button.
struct ChangeLogView: View {
    private var platform: String {
        #if os(macOS)
        "macos"
        #else
        "ios"
        #endif
    }

    private var runningVersion: String? {
        AppUpdateCheck.runningVersion(infoDictionary: Bundle.main.infoDictionary)
    }

    private var entries: [ChangelogEntry] {
        Array(Changelog.entries(platform: platform).prefix(Changelog.limit))
    }

    var body: some View {
        List {
            if entries.isEmpty {
                Section {
                    Text("No release notes yet.").foregroundStyle(.secondary)
                }
            }
            ForEach(entries, id: \.version) { entry in
                let isCurrent = entry.version == runningVersion
                Section {
                    Text(entry.notes)
                        .textSelection(.enabled)
                } header: {
                    ChangeLogEntryHeader(entry: entry, isCurrent: isCurrent)
                }
            }
        }
        .navigationTitle("Change Log")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

private struct ChangeLogEntryHeader: View {
    var entry: ChangelogEntry
    var isCurrent: Bool

    var body: some View {
        HStack(spacing: 6) {
            Text("Version \(entry.version)")
            if isCurrent {
                StatusPill(text: "Current", color: .green)
            }
            Spacer()
            Text(entry.date)
        }
    }
}
