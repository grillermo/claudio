import Foundation

/// A global hotkey as Carbon's RegisterEventHotKey wants it, parsed from what Settings stores
/// ("ctrl+opt+space") or from symbols ("⌃⌥Space"). Pure, so the PC can test it; the Mac's
/// GlobalHotKey registers it.
public struct HotKeySpec: Hashable, Sendable {
    // Carbon's modifier masks (cmdKey, shiftKey, optionKey, controlKey in Events.h).
    public static let cmdKey: UInt32 = 1 << 8
    public static let shiftKey: UInt32 = 1 << 9
    public static let optionKey: UInt32 = 1 << 11
    public static let controlKey: UInt32 = 1 << 12
    /// ⌃⌥Space, the New Task panel's default.
    public static let defaultStored = "ctrl+opt+space"
    /// The UserDefaults key Settings and the launch registration share.
    public static let storageKey = "newTaskHotKey"

    public var keyCode: UInt32
    public var carbonModifiers: UInt32
    /// The key's name in `keys`; same key code ⇔ same name, so equality is unaffected.
    private var keyName: String

    /// Virtual key codes (kVK_* in Events.h) for the keys Settings accepts.
    private static let keys: [String: UInt32] = [
        "space": 49, "return": 36, "tab": 48,
        "a": 0, "b": 11, "c": 8, "d": 2, "e": 14, "f": 3, "g": 5, "h": 4, "i": 34, "j": 38,
        "k": 40, "l": 37, "m": 46, "n": 45, "o": 31, "p": 35, "q": 12, "r": 15, "s": 1,
        "t": 17, "u": 32, "v": 9, "w": 13, "x": 7, "y": 16, "z": 6,
        "0": 29, "1": 18, "2": 19, "3": 20, "4": 21, "5": 23, "6": 22, "7": 26, "8": 28, "9": 25,
    ]
    private static let modifierNames: [String: UInt32] = [
        "cmd": cmdKey, "command": cmdKey, "⌘": cmdKey,
        "shift": shiftKey, "⇧": shiftKey,
        "opt": optionKey, "option": optionKey, "alt": optionKey, "⌥": optionKey,
        "ctrl": controlKey, "control": controlKey, "⌃": controlKey,
    ]
    /// Display and storage order, as macOS menus show modifiers.
    private static let order: [(mask: UInt32, symbol: String, name: String)] = [
        (controlKey, "⌃", "ctrl"), (optionKey, "⌥", "opt"), (shiftKey, "⇧", "shift"), (cmdKey, "⌘", "cmd"),
    ]

    /// Modifiers and exactly one known key, in any order and case, joined by "+" or written as
    /// symbols. Nil for anything else (no modifier, no key, two keys, an unknown key).
    public init?(parsing raw: String) {
        var s = raw.lowercased()
        for sym in ["⌘", "⇧", "⌥", "⌃"] { s = s.replacingOccurrences(of: sym, with: "+\(sym)+") }
        let tokens = s.split(separator: "+")
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        var mods: UInt32 = 0
        var key: String?
        for token in tokens {
            if let mask = Self.modifierNames[token] { mods |= mask; continue }
            guard key == nil, Self.keys[token] != nil else { return nil }
            key = token
        }
        guard let key, let code = Self.keys[key], mods != 0 else { return nil }
        keyCode = code
        carbonModifiers = mods
        keyName = key
    }

    /// "⌃⌥Space", for menus and Settings.
    public var display: String {
        let mods = Self.order.filter { carbonModifiers & $0.mask != 0 }.map(\.symbol).joined()
        return mods + (keyName.count == 1 ? keyName.uppercased() : keyName.capitalized)
    }

    /// "ctrl+opt+space", what Settings stores; parses back to the same spec.
    public var stored: String {
        (Self.order.filter { carbonModifiers & $0.mask != 0 }.map(\.name) + [keyName]).joined(separator: "+")
    }
}
