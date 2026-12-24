import Foundation

/// The Mac question screen's digit keys: 1–9 pick the question's first nine options.
public enum OptionShortcut {
    /// The option index a typed key picks, or nil when the key is not 1–9 or the question has
    /// fewer options.
    public static func index(for characters: String, optionCount: Int) -> Int? {
        guard characters.count == 1, let digit = Int(characters), (1...9).contains(digit),
              digit <= optionCount else { return nil }
        return digit - 1
    }
}
