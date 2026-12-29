import Foundation

/// Which app groups of the Inbox outline are open, combining per-status starting rules,
/// user toggles (keyed by status and app), and Mac reveal/selection preservation.
public struct InboxExpansion: Hashable, Sendable {
    private struct RevealedTarget: Hashable, Sendable {
        let itemID: String
        let appKey: InboxAppKey
    }

    private var overrides: [InboxAppKey: Bool] = [:]
    private var revealed: RevealedTarget?

    public init() {}

    /// Whether `key` is expanded, given whether it is the first app in its status group.
    public func isExpanded(_ key: InboxAppKey, isFirst: Bool) -> Bool {
        if let choice = overrides[key] { return choice }
        switch key.status.defaultExpansion {
        case .allOpen: return true
        case .allClosed: return false
        case .firstOpen: return isFirst
        }
    }

    /// Whether `key` is expanded inside `outline`.
    public func isExpanded(_ key: InboxAppKey, in outline: InboxOutline) -> Bool {
        let isFirst = outline.group(for: key.status)?.apps.first?.key == key
        return isExpanded(key, isFirst: isFirst)
    }

    /// Toggles an app group's expanded state and records the user's explicit choice.
    public mutating func toggle(_ key: InboxAppKey, in outline: InboxOutline) {
        overrides[key] = !isExpanded(key, in: outline)
    }

    /// Returns `app`'s items when it is expanded in `group`, or `[]` when collapsed.
    public func visibleItems(in app: InboxAppGroup, of group: InboxStatusGroup) -> [InboxOutlineItem] {
        let isFirst = group.apps.first?.key == app.key
        return isExpanded(app.key, isFirst: isFirst) ? app.items : []
    }

    /// Opens the app group of a newly selected (or newly moved) item so its row is visible
    /// in the Mac list. Repeating the same item in the same app group is a no-op so a
    /// subsequent user collapse is respected, and an already-open default group is not locked open.
    public mutating func reveal(_ location: InboxOutline.Location?, in outline: InboxOutline) {
        let target = location.map { RevealedTarget(itemID: $0.itemID, appKey: $0.appKey) }
        guard target != revealed else { return }
        revealed = target
        if let location, !isExpanded(location.appKey, in: outline) {
            overrides[location.appKey] = true
        }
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
        if !isExpanded(location.appKey, in: outline) || location.rowRoute != current {
            return location.rowRoute
        }
        return nil
    }
}
