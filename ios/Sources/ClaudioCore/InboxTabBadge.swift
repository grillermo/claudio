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

    /// The same count rendered in Unicode subscript digits (e.g. "₃", "₉₉₊") for plain-text
    /// controls such as the iOS segmented picker; nil at 0 or below.
    public static func subscriptText(count: Int) -> String? {
        guard let plain = text(count: count) else { return nil }
        return String(plain.map(subscriptCharacter))
    }

    private static func subscriptCharacter(_ ch: Character) -> Character {
        switch ch {
        case "0": "₀"
        case "1": "₁"
        case "2": "₂"
        case "3": "₃"
        case "4": "₄"
        case "5": "₅"
        case "6": "₆"
        case "7": "₇"
        case "8": "₈"
        case "9": "₉"
        case "+": "₊"
        default: ch
        }
    }
}
