import Foundation

/// One skill or slash command from `GET /api/skills`: a global one from `agents-configs/skills`
/// or a local one from the selected app's `.claude` folder.
public struct Skill: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var description: String

    public var id: String { name }

    public init(name: String, description: String) {
        self.name = name
        self.description = description
    }
}

/// `GET /api/skills` response body.
public struct SkillList: Codable, Hashable, Sendable {
    public var skills: [Skill]

    public init(skills: [Skill]) {
        self.skills = skills
    }
}

/// The last skills fetched for each server and app, kept in memory for New Task autocomplete.
public struct SkillCache: Equatable, Sendable {
    /// What a skill list belongs to. No app (Automatic) and New App both mean the global list.
    public struct Key: Hashable, Sendable {
        public let server: URL
        public let app: String?

        public init(server: URL, app: String?) {
            self.server = server
            let app = VoiceAppAutoPick.normalizedApp(app)
            self.app = app == VoiceAppAutoPick.newAppName ? nil : app
        }
    }

    private var lists: [Key: [Skill]] = [:]

    public init() {}

    public mutating func store(_ skills: [Skill], for key: Key) {
        lists[key] = skills
    }

    /// The list to show while `key`'s own is loading or out of reach: its last copy, else the
    /// same server's global skills, which every app has. Never another app's or server's.
    public func skills(for key: Key) -> [Skill] {
        lists[key] ?? lists[Key(server: key.server, app: nil)] ?? []
    }
}

/// Pure word detection, filtering, replacement and keyboard-selection logic for `/skill`
/// autocomplete in the New Task prompt.
public enum SkillAutocomplete {
    /// A `/skill` word at the caret, in UTF-16 offsets (matching `NSRange` on UIKit and AppKit).
    public struct Token: Equatable, Sendable {
        public var rangeUTF16: Range<Int>
        public var query: String

        public init(rangeUTF16: Range<Int>, query: String) {
            self.rangeUTF16 = rangeUTF16
            self.query = query
        }
    }

    /// The text and UTF-16 caret offset after inserting a completed `/skill-name `.
    public struct Replacement: Equatable, Sendable {
        public var text: String
        public var caretUTF16: Int

        public init(text: String, caretUTF16: Int) {
            self.text = text
            self.caretUTF16 = caretUTF16
        }
    }

    /// Detects a `/skill` word at `caretUTF16` in `text`.
    /// Returns `nil` when the word does not start with `/`, when the caret is before the `/`,
    /// or when the word looks like a path or URL (contains another `/`, `:`, or `\`).
    public static func token(in text: String, caretUTF16: Int) -> Token? {
        let utf16 = text.utf16
        let count = utf16.count
        guard caretUTF16 > 0, caretUTF16 <= count else { return nil }

        let caretIdx = utf16.index(utf16.startIndex, offsetBy: caretUTF16)
        guard let caretStrIdx = caretIdx.samePosition(in: text) else { return nil }

        // Walk back to the start of the whitespace-delimited word.
        var wordStart = caretStrIdx
        while wordStart > text.startIndex {
            let prev = text.index(before: wordStart)
            if text[prev].isWhitespace { break }
            wordStart = prev
        }

        // Require the caret to be strictly after the leading `/`.
        guard wordStart < caretStrIdx, text[wordStart] == "/" else { return nil }

        // Walk forward to the end of the whitespace-delimited word.
        var wordEnd = caretStrIdx
        while wordEnd < text.endIndex, !text[wordEnd].isWhitespace {
            wordEnd = text.index(after: wordEnd)
        }

        let afterSlash = text.index(after: wordStart)
        let query = String(text[afterSlash..<wordEnd])
        // A `/` inside a path or URL (e.g. /usr/bin, //comment) does not trigger.
        if query.contains("/") || query.contains(":") || query.contains("\\") {
            return nil
        }

        let startUTF16 = utf16.distance(from: utf16.startIndex, to: wordStart.samePosition(in: utf16)!)
        let endUTF16 = utf16.distance(from: utf16.startIndex, to: wordEnd.samePosition(in: utf16)!)
        return Token(rangeUTF16: startUTF16..<endUTF16, query: query)
    }

    /// Filters `skills` by `query` (case-insensitive): prefix matches on `name` come first,
    /// then substring matches on `name`, preserving each group's order.
    public static func matching(_ skills: [Skill], query: String) -> [Skill] {
        guard !query.isEmpty else { return skills }
        let q = query.lowercased()
        var prefix: [Skill] = []
        var contains: [Skill] = []
        for skill in skills {
            let lower = skill.name.lowercased()
            if lower.hasPrefix(q) {
                prefix.append(skill)
            } else if lower.contains(q) {
                contains.append(skill)
            }
        }
        return prefix + contains
    }

    /// Replaces `token` in `text` with `/<skill.name>` followed by a space, keeping the caret
    /// immediately after the space. Reuses an existing trailing space to avoid doubling it.
    public static func replacing(_ token: Token, in text: String, with skill: Skill) -> Replacement {
        let utf16 = text.utf16
        let startUTF16 = max(0, min(token.rangeUTF16.lowerBound, utf16.count))
        let endUTF16 = max(startUTF16, min(token.rangeUTF16.upperBound, utf16.count))
        let startIdx = utf16.index(utf16.startIndex, offsetBy: startUTF16)
        let endIdx = utf16.index(utf16.startIndex, offsetBy: endUTF16)

        let prefix = String(text[..<startIdx])
        let suffix = String(text[endIdx...])
        let inserted = "/\(skill.name)"

        if suffix.first == " " {
            let result = prefix + inserted + suffix
            return Replacement(text: result, caretUTF16: startUTF16 + inserted.utf16.count + 1)
        }
        let withSpace = inserted + " "
        let result = prefix + withSpace + suffix
        return Replacement(text: result, caretUTF16: startUTF16 + withSpace.utf16.count)
    }

    /// Estimates the UTF-16 caret offset right after a user edit from `old` to `new` by
    /// finding the end of the changed region between their common prefix and common suffix.
    public static func caretUTF16AfterEdit(old: String, new: String) -> Int {
        let a = Array(old.utf16)
        let b = Array(new.utf16)
        var prefix = 0
        let minLen = min(a.count, b.count)
        while prefix < minLen, a[prefix] == b[prefix] {
            prefix += 1
        }
        var suffix = 0
        while suffix < minLen - prefix, a[a.count - 1 - suffix] == b[b.count - 1 - suffix] {
            suffix += 1
        }
        return b.count - suffix
    }

    /// Moves keyboard selection in `matches` by `step` (+1 down, -1 up), clamping at the ends.
    public static func moveSelection(current: String?, step: Int, in matches: [Skill]) -> String? {
        guard !matches.isEmpty else { return nil }
        let idx = current.flatMap { id in matches.firstIndex { $0.id == id } } ?? -1
        let next = max(0, min(matches.count - 1, idx + step))
        return matches[next].id
    }
}
