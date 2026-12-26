import Foundation

/// Finds the strings in an agent's Markdown that the user may have to paste somewhere else:
/// fenced code blocks, inline code, URLs and lines that are plainly a shell command. The app
/// places an inline copy button beside each one. Built on MarkdownText's parser, so what a
/// button copies is what the screen shows as code or as a link.
public enum CopyableText {
    public enum Kind: Hashable, Sendable {
        /// A fenced block's content: no fences, language or added line break.
        case code
        case inlineCode
        case url
        /// A line outside any code mark that reads as a shell command. Agents often write a
        /// question as plain text ("1) sudo ufw allow …").
        case command
    }

    public struct Snippet: Hashable, Identifiable, Sendable {
        public var kind: Kind
        /// Exactly what goes on the clipboard.
        public var text: String

        public init(kind: Kind, text: String) {
            self.kind = kind
            self.text = text
        }

        /// Unique in a list of snippets, which has no two with the same text.
        public var id: String { text }

        /// The text on one line for a button; "…" when there is more than one.
        public var title: String {
            let lines = text.components(separatedBy: "\n")
                .map { $0.trimmingCharacters(in: .whitespaces) }
                .filter { !$0.isEmpty }
            guard let first = lines.first else { return "" }
            return lines.count > 1 ? first + " …" : first
        }
    }

    /// Everything worth copying in `source`, in order, each text once.
    public static func snippets(in source: String) -> [Snippet] {
        chips(in: source, includingCode: true)
    }

    /// The snippets to list under a text. Leave the code out where its blocks are drawn with
    /// their own copy button.
    public static func chips(in source: String, includingCode: Bool) -> [Snippet] {
        var seen: Set<String> = []
        return MarkdownText.blocks(source).flatMap(snippets(in:)).filter { snippet in
            (includingCode || snippet.kind != .code)
                && !isBlank(snippet.text)
                && seen.insert(snippet.text).inserted
        }
    }

    /// Whether there is nothing to copy.
    public static func isBlank(_ text: String) -> Bool { text.allSatisfy(\.isWhitespace) }

    /// A line of a paragraph or list item that consists of shell commands, after an optional
    /// intro line ending in ":".
    public enum CommandLine: Hashable, Sendable {
        case intro(String)
        /// `line` is the text as written (including any `$ ` prompt or line continuations);
        /// `command` is what the copy button puts on the clipboard.
        case command(line: String, command: String)
    }

    /// Removes the invisible characters used to anchor inline copy buttons in attributed text,
    /// so a manual text selection copies clean text.
    public static func strippingInlineArtifacts(_ text: String) -> String {
        text.replacingOccurrences(of: "\u{2060}", with: "")
            .replacingOccurrences(of: "\u{FFFC}", with: "")
    }

    /// A question option as text to copy: its label, then its description.
    public static func text(for option: Option) -> String {
        [option.label, option.description ?? ""].filter { !$0.isEmpty }.joined(separator: "\n\n")
    }

    // MARK: Blocks

    private static func snippets(in block: MarkdownText.Block) -> [Snippet] {
        switch block {
        case let .code(_, code): [Snippet(kind: .code, text: code)]
        case let .paragraph(text), let .listItem(_, _, text): commandSnippets(in: text) ?? inlineSnippets(in: text)
        case let .heading(_, text), let .quote(text): inlineSnippets(in: text)
        case let .table(rows): rows.joined().flatMap(inlineSnippets(in:))
        case .rule: []
        }
    }

    private static func inlineSnippets(in text: String) -> [Snippet] {
        MarkdownText.inlineTokens(text).flatMap { token -> [Snippet] in
            switch token {
            case .text: []
            case let .code(_, content): [Snippet(kind: .inlineCode, text: content)]
            case let .url(url): [Snippet(kind: .url, text: url)]
            case let .angle(_, content): MarkdownText.isAllowed(content) ? [Snippet(kind: .url, text: content)] : []
            case let .link(_, label, target):
                inlineSnippets(in: label) + (MarkdownText.isAllowed(target) ? [Snippet(kind: .url, text: target)] : [])
            }
        }
    }

    // MARK: Command lines

    /// Splits a paragraph or list item into an optional intro line and its command lines, or
    /// returns nil when any non-intro line is not a command (so a wrapped command is never
    /// offered in half).
    public static func commandLines(in text: String) -> [CommandLine]? {
        var lines: [String] = []
        for line in text.components(separatedBy: "\n") {
            // A trailing backslash continues the command on the next line.
            if let last = lines.last, last.hasSuffix("\\") {
                lines[lines.count - 1] = last + "\n" + line
            } else {
                lines.append(line)
            }
        }
        var result: [CommandLine] = []
        if lines.count > 1, let first = lines.first, first.trimmingCharacters(in: .whitespaces).hasSuffix(":") {
            result.append(.intro(first))
            lines.removeFirst()
        }
        for line in lines {
            guard let cmd = command(line) else { return nil }
            result.append(.command(line: line, command: cmd))
        }
        return result
    }

    /// The commands (and URLs) of a text whose lines are all commands, after an optional
    /// "Run this:" line. Nil when any other line is there: the text may be a command wrapped
    /// over two lines, and half a command must never be offered.
    private static func commandSnippets(in text: String) -> [Snippet]? {
        guard let lines = commandLines(in: text) else { return nil }
        return lines.flatMap { item -> [Snippet] in
            switch item {
            case let .intro(line): inlineSnippets(in: line)
            case let .command(line, cmd): [Snippet(kind: .command, text: cmd)] + inlineSnippets(in: line)
            }
        }
    }

    /// Words that start a sentence about a command rather than the command itself.
    private static let proseWords: Set<String> = [
        "a", "add", "also", "an", "and", "but", "do", "for", "if", "in", "it", "just", "no", "on", "or", "pass", "run",
        "see", "so", "the", "then", "this", "to", "try", "use", "using", "when", "with", "you",
    ]

    /// The line's shell command, or nil when it does not plainly hold one: it has a "$ " prompt,
    /// starts with sudo, or starts with a lowercase program name and has an option (-x, --long).
    private static func command(_ line: String) -> String? {
        var text = line.trimmingCharacters(in: .whitespaces)
        guard !text.contains("`") else { return nil }
        let hasPrompt = text.hasPrefix("$ ")
        if hasPrompt { text = text.dropFirst(2).trimmingCharacters(in: .whitespaces) }

        var words = text.split(whereSeparator: \.isWhitespace).map(String.init)
        guard let last = words.last else { return nil }
        if let end = last.last, ".,:;!?".contains(end), ![".", "..", "\\;"].contains(last) { return nil }
        // FOO=1 make build
        while let first = words.first, first.range(of: #"^[A-Z_][A-Z0-9_]*="#, options: .regularExpression) != nil {
            words.removeFirst()
        }
        guard let program = words.first,
              program.range(of: #"^(?=.*[a-z])[a-z0-9_.~/][A-Za-z0-9_.+/-]*$"#, options: .regularExpression) != nil
        else { return nil }
        if hasPrompt { return text }
        guard words.count > 1, !proseWords.contains(program) else { return nil }
        let hasOption = words.dropFirst().contains {
            $0.range(of: #"^--?[A-Za-z][A-Za-z0-9-]*(=.*)?$"#, options: .regularExpression) != nil
        }
        return program == "sudo" || hasOption ? text : nil
    }
}
