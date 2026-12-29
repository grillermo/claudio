import Foundation

/// Which app groups of the Inbox outline are open, combining per-status starting rules,
/// user toggles (keyed by status and app), and Mac reveal/selection preservation.
public struct InboxExpansion: Hashable, Sendable {
    private struct RevealedTarget: Hashable, Sendable {
        let itemID: String
        let appKey: InboxAppKey
        let request: Int
    }

    private var overrides: [InboxAppKey: Bool] = [:]
    private var revealed: RevealedTarget?

    public init() {}

    /// Whether `key` is expanded, given whether it is the first app in its status group.
    /// The revealed item's app stays open unless the user closed it, also when it was open only
    /// by default and another app has since become first.
    public func isExpanded(_ key: InboxAppKey, isFirst: Bool) -> Bool {
        if let choice = overrides[key] { return choice }
        if revealed?.appKey == key { return true }
        switch key.status.defaultExpansion {
        case .allOpen: return true
        case .allClosed: return false
        case .firstOpen: return isFirst
        }
    }

    /// Whether `key` is expanded inside `outline`.
    public func isExpanded(_ key: InboxAppKey, in outline: InboxOutline) -> Bool {
        let isFirst = outline.group(for: key.status)?.isFirst(key) ?? false
        return isExpanded(key, isFirst: isFirst)
    }

    /// Toggles an app group's expanded state and records the user's explicit choice.
    public mutating func toggle(_ key: InboxAppKey, in outline: InboxOutline) {
        overrides[key] = !isExpanded(key, in: outline)
    }

    /// Returns `app`'s items when it is expanded in `group`, or `[]` when collapsed.
    public func visibleItems(in app: InboxAppGroup, of group: InboxStatusGroup) -> [InboxOutlineItem] {
        isExpanded(app.key, isFirst: group.isFirst(app.key)) ? app.items : []
    }

    /// Opens the app group of a newly selected (or newly moved) item so its row is visible
    /// in the Mac list. Repeating the same item in the same app group is a no-op so a
    /// subsequent user collapse is respected, unless `request` changed: the item was opened
    /// again from elsewhere (MacWindowState.inboxOpenRequests). An already-open default group
    /// is not locked open.
    public mutating func reveal(
        _ location: InboxOutline.Location?, request: Int = 0, in outline: InboxOutline
    ) {
        let target = location.map {
            RevealedTarget(itemID: $0.itemID, appKey: $0.appKey, request: request)
        }
        guard target != revealed else { return }
        // Asked before `revealed` changes: another row of the selected item's app records nothing.
        let opens = location.map { !isExpanded($0.appKey, in: outline) } ?? false
        revealed = target
        if let location, opens {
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
        // The List can clear the selection of a moved row before `reveal` has seen the move.
        let moved = revealed.map {
            $0.itemID == location.itemID && $0.appKey != location.appKey
        } ?? false
        if moved || !isExpanded(location.appKey, in: outline) || location.rowRoute != current {
            return location.rowRoute
        }
        return nil
    }
}
