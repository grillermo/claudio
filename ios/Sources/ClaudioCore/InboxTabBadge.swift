import Foundation

/// The count on the Tasks tab icon: the rows of its Inbox subtab.
public enum InboxTabBadge {
    /// Counts above this show as "99+", so the badge stays a small capsule.
    public static let cap = 99

    /// The badge text for `count` rows in the Inbox's Next list: nil (no badge) at 0 or below,
    /// "99+" above `cap`, otherwise the number.
    public static func text(count: Int) -> String? {
        if count <= 0 { return nil }
        if count > cap { return "\(cap)+" }
        return String(count)
    }
}
