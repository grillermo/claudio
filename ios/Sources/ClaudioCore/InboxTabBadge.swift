import Foundation

/// The count on the Tasks tab icon: what needs the user's attention (InboxSections.attentionCount).
public enum InboxTabBadge {
    /// Counts above this show as "99+", so the badge stays a small capsule.
    public static let cap = 99

    /// The badge text for `count` things that need attention: nil (no badge) at 0 or below,
    /// "99+" above `cap`, otherwise the number.
    public static func text(count: Int) -> String? {
        if count <= 0 { return nil }
        if count > cap { return "\(cap)+" }
        return String(count)
    }
}
