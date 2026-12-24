import SwiftUI

/// Keeps something on this screen live: the store counts the screens that show it, and refetches
/// it on events while there is at least one. Several windows can show the same thing.
extension View {
    /// The app's graph (nil: none yet).
    func watchesGraph(of app: String?, in store: InboxStore) -> some View {
        task(id: app) {
            guard let app else { return }
            store.watchedApps.add(app)
            defer { store.watchedApps.remove(app) }
            await untilCancelled()
        }
    }

    /// The orchestrator queue.
    func watchesQueue(in store: InboxStore) -> some View {
        task {
            store.queueWatchers += 1
            defer { store.queueWatchers -= 1 }
            await untilCancelled()
        }
    }
}

private func untilCancelled() async {
    while !Task.isCancelled {
        try? await Task.sleep(for: .seconds(3600))
    }
}
