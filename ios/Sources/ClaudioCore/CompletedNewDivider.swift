import Foundation

/// Where the Completed list's "New" divider goes: Slack's new-messages line, adapted to a
/// newest-first list. Freshly completed tasks sort to the top, so a run of new rows starts at
/// the very top of `items`; the divider marks where that run ends and rows the user already
/// saw begin. Pure, so the Linux test run checks it.
public enum CompletedNewDivider {
    /// The id of the first item in `items` that is not new, as long as `items` itself starts
    /// with at least one new item (otherwise nothing is new, and there is nothing to mark).
    /// Nil when `items` is empty, starts with an already-seen row, or every row is new.
    public static func boundaryID(_ items: [CompletedItem], isNew: (CompletedItem) -> Bool) -> String? {
        guard let first = items.first, isNew(first) else { return nil }
        return items.first { !isNew($0) }?.id
    }
}
