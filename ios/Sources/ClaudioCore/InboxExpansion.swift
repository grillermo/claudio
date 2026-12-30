import Foundation

/// Which app groups of the Inbox outline are collapsed, persisted across relaunches via an
/// injectable `KeyValueStore`, together with Mac reveal/selection preservation. Every app group
/// starts expanded until the user collapses it.
public struct InboxExpansion {
    /// The `KeyValueStore` key holding the user's collapsed `(status, app)` groups.
    public static let storageKey = "inboxCollapsedGroups"

    private struct StoredKey: Codable {
        let status: String
        let app: String
    }

    private struct RevealedTarget: Hashable, Sendable {
        let itemID: String
        let appKey: InboxAppKey
        let request: Int
    }

    private let storage: KeyValueStore?
    private var collapsed: Set<InboxAppKey>
    private var revealed: RevealedTarget?

    public init(storage: KeyValueStore? = nil) {
        self.storage = storage
        self.collapsed = storage.map(Self.loadCollapsed(from:)) ?? []
    }

    /// Whether `key` is expanded. Every group starts expanded unless the user collapsed it.
    public func isExpanded(_ key: InboxAppKey) -> Bool {
        !collapsed.contains(key)
    }

    /// Toggles an app group's expanded state and persists the collapsed set.
    public mutating func toggle(_ key: InboxAppKey) {
        if collapsed.contains(key) {
            collapsed.remove(key)
        } else {
            collapsed.insert(key)
        }
        save()
    }

    /// Returns `app`'s items when it is expanded, or `[]` when collapsed.
    public func visibleItems(in app: InboxAppGroup) -> [InboxOutlineItem] {
        isExpanded(app.key) ? app.items : []
    }

    /// Opens the app group of a newly selected (or newly moved) item so its row is visible
    /// in the Mac list. Repeating the same item in the same app group is a no-op so a
    /// subsequent user collapse is respected, unless `request` changed: the item was opened
    /// again from elsewhere (MacWindowState.inboxOpenRequests).
    public mutating func reveal(_ location: InboxOutline.Location?, request: Int = 0) {
        let target = location.map {
            RevealedTarget(itemID: $0.itemID, appKey: $0.appKey, request: request)
        }
        guard target != revealed else { return }
        revealed = target
        if let location, collapsed.remove(location.appKey) != nil {
            save()
        }
    }

    /// Clears the tracked Mac reveal target (for example, on a server switch where item ids
    /// belong to another server) without erasing the user's persisted collapsed groups.
    public mutating func resetReveal() {
        revealed = nil
    }

    /// Resolves the Mac detail selection when the list proposes `proposed`.
    /// Collapsing an item's app group or changing its row route across status groups keeps the
    /// item open (updating to the new row route if it changed); only leaving the Inbox or
    /// clearing selection inside an open group drops it.
    public func selection(
        from current: InboxRoute?, to proposed: InboxRoute?, in outline: InboxOutline
    ) -> InboxRoute? {
        guard proposed == nil, let current, let location = outline.locate(current) else {
            return proposed
        }
        // The List can clear the selection of a moved row before `reveal` has seen the move.
        let moved = revealed.map {
            $0.itemID == location.itemID && $0.appKey != location.appKey
        } ?? false
        if moved || !isExpanded(location.appKey) || location.rowRoute != current {
            return location.rowRoute
        }
        return nil
    }

    private static func loadCollapsed(from store: KeyValueStore) -> Set<InboxAppKey> {
        guard let data = store.object(forKey: storageKey) as? Data,
              let entries = try? JSONDecoder().decode([StoredKey].self, from: data) else {
            return []
        }
        return Set(entries.compactMap { entry in
            InboxStatus(rawValue: entry.status).map { InboxAppKey(status: $0, app: entry.app) }
        })
    }

    private func save() {
        guard let storage else { return }
        if collapsed.isEmpty {
            storage.removeObject(forKey: Self.storageKey)
        } else {
            let entries = collapsed
                .sorted { ($0.status.rawValue, $0.app) < ($1.status.rawValue, $1.app) }
                .map { StoredKey(status: $0.status.rawValue, app: $0.app) }
            if let data = try? JSONEncoder().encode(entries) {
                storage.set(data, forKey: Self.storageKey)
            }
        }
    }
}
