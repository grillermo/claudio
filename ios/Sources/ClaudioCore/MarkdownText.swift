import Foundation

/// Pure Markdown helpers behind the task details screen's read-only summary and prompt.
///
/// The app renders each block with SwiftUI Text: block structure (headings, lists, code
/// blocks, quotes, tables) comes from `blocks(_:)`, and the inline text of each block goes
/// through `linkified(_:)` and then AttributedString(markdown:) with
/// .inlineOnlyPreservingWhitespace, so line breaks inside a paragraph stay. Links are only
/// kept when `sanitize(_:)` allows their scheme. Tap-to-copy always copies the raw source.
public enum MarkdownText {
    /// The only URL schemes a link may open.
    public static let allowedSchemes: Set<String> = ["http", "https", "mailto"]

    /// The URL when its scheme is allowed (http, https, mailto) and it has a target, else nil.
    public static func sanitize(_ url: URL?) -> URL? {
        guard let url, let scheme = url.scheme?.lowercased(), allowedSchemes.contains(scheme) else { return nil }
        if scheme == "mailto" {
            return url.absoluteString.count > "mailto:".count ? url : nil
        }
        guard let host = url.host, !host.isEmpty else { return nil }
        return url
    }

    /// Whether a link target string may be opened.
    public static func isAllowed(_ string: String) -> Bool {
        sanitize(URL(string: string)) != nil
    }

    // MARK: Blocks

    /// One block of a Markdown document. Text payloads are still inline Markdown, except a
    /// code block's code, which is shown as is.
    public enum Block: Hashable, Sendable {
        /// `# Title`, level 1–6.
        case heading(level: Int, text: String)
        /// Consecutive non-blank lines, joined with their line breaks.
        case paragraph(String)
        /// A bullet ("•"), numbered ("3.") or task ("☐" / "☑") item; `indent` counts nesting.
        case listItem(marker: String, indent: Int, text: String)
        /// A fenced code block (``` or ~~~), with its info string's language when given.
        case code(language: String?, code: String)
        /// Lines starting with `>`, without the markers.
        case quote(String)
        /// A pipe table: the header row first, every row padded to the header's width.
        case table([[String]])
        /// `---`, `***` or `___`.
        case rule
    }

    /// Splits Markdown into blocks. Never fails: anything it does not recognize is a
    /// paragraph, and an unclosed code fence runs to the end.
    public static func blocks(_ source: String) -> [Block] {
        let lines = source.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        var blocks: [Block] = []
        var paragraph: [String] = []
        var i = 0
        /// Under a list item, where a fence may be indented by four spaces or more.
        var inList = false

        func flushParagraph() {
            if !paragraph.isEmpty {
                blocks.append(.paragraph(paragraph.joined(separator: "\n")))
                paragraph = []
            }
        }

        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)

            if trimmed.isEmpty {
                flushParagraph()
                i += 1
                continue
            }

            if leadingSpaces(line) == 0, listItem(line) == nil { inList = false }

            if let fence = fenceMarker(line, inList: inList) {
                flushParagraph()
                let indent = leadingSpaces(line)
                let info = trimmed.dropFirst(fence.count).trimmingCharacters(in: .whitespaces)
                var code: [String] = []
                i += 1
                while i < lines.count {
                    let inner = lines[i].trimmingCharacters(in: .whitespaces)
                    if inner.hasPrefix(fence), inner.allSatisfy({ $0 == fence.first }) {
                        i += 1
                        break
                    }
                    code.append(droppingIndent(lines[i], upTo: indent))
                    i += 1
                }
                blocks.append(.code(language: info.isEmpty ? nil : info, code: code.joined(separator: "\n")))
                continue
            }

            if let heading = heading(trimmed), leadingSpaces(line) < 4 {
                flushParagraph()
                blocks.append(heading)
                i += 1
                continue
            }

            if isRule(trimmed) {
                flushParagraph()
                blocks.append(.rule)
                i += 1
                continue
            }

            if trimmed.contains("|"), i + 1 < lines.count, isTableDelimiter(lines[i + 1]) {
                flushParagraph()
                var rows = [tableCells(trimmed)]
                i += 2
                while i < lines.count {
                    let row = lines[i].trimmingCharacters(in: .whitespaces)
                    guard !row.isEmpty, row.contains("|") else { break }
                    rows.append(tableCells(row))
                    i += 1
                }
                let width = rows[0].count
                rows = rows.map { row in
                    row.count >= width ? Array(row.prefix(width)) : row + Array(repeating: "", count: width - row.count)
                }
                blocks.append(.table(rows))
                continue
            }

            if trimmed.hasPrefix(">") {
                flushParagraph()
                var quoted: [String] = []
                while i < lines.count {
                    let q = lines[i].trimmingCharacters(in: .whitespaces)
                    guard q.hasPrefix(">") else { break }
                    var rest = q.dropFirst()
                    if rest.first == " " { rest = rest.dropFirst() }
                    quoted.append(String(rest))
                    i += 1
                }
                blocks += quoteBlocks(quoted)
                continue
            }

            if let item = listItem(line) {
                flushParagraph()
                inList = true
                var text = item.text
                i += 1
                // Indented lines right after an item continue it.
                while i < lines.count {
                    let next = lines[i]
                    let nextTrimmed = next.trimmingCharacters(in: .whitespaces)
                    guard !nextTrimmed.isEmpty, leadingSpaces(next) > item.spaces,
                          listItem(next) == nil, fenceMarker(next, inList: true) == nil else { break }
                    text += "\n" + nextTrimmed
                    i += 1
                }
                blocks.append(.listItem(marker: item.marker, indent: item.spaces / 2, text: text))
                continue
            }

            paragraph.append(line)
            i += 1
        }
        flushParagraph()
        return blocks
    }

    /// A quote's lines as quotes, with its fenced code as code blocks of their own.
    private static func quoteBlocks(_ lines: [String]) -> [Block] {
        guard lines.contains(where: { fenceMarker($0) != nil }) else {
            return [.quote(lines.joined(separator: "\n"))]
        }
        var out: [Block] = []
        var text: [String] = []
        func flush() {
            if text.contains(where: { !$0.trimmingCharacters(in: .whitespaces).isEmpty }) {
                out.append(.quote(text.joined(separator: "\n")))
            }
            text = []
        }
        var i = 0
        while i < lines.count {
            guard let fence = fenceMarker(lines[i]) else {
                text.append(lines[i])
                i += 1
                continue
            }
            flush()
            // From the fence to its end (or the quote's), parsed as usual.
            var end = i + 1
            while end < lines.count {
                let inner = lines[end].trimmingCharacters(in: .whitespaces)
                end += 1
                if inner.hasPrefix(fence), inner.allSatisfy({ $0 == fence.first }) { break }
            }
            out += blocks(lines[i..<end].joined(separator: "\n"))
            i = end
        }
        flush()
        return out
    }

    /// The line without the indentation it shares with its opening fence.
    private static func droppingIndent(_ line: String, upTo indent: Int) -> String {
        var rest = Substring(line)
        var dropped = 0
        while dropped < indent, let ch = rest.first, ch == " " || ch == "\t" {
            dropped += ch == "\t" ? 4 : 1
            rest = rest.dropFirst()
        }
        return String(rest)
    }

    private static func leadingSpaces(_ line: String) -> Int {
        var count = 0
        for ch in line {
            if ch == " " { count += 1 } else if ch == "\t" { count += 4 } else { break }
        }
        return count
    }

    /// "```" or "~~~" (or longer) when the line opens a fenced code block.
    private static func fenceMarker(_ line: String, inList: Bool = false) -> String? {
        guard inList || leadingSpaces(line) < 4 else { return nil }
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        for ch: Character in ["`", "~"] {
            let run = trimmed.prefix { $0 == ch }
            if run.count >= 3 {
                // A backtick fence's info string may not hold backticks (that is inline code).
                if ch == "`", trimmed.dropFirst(run.count).contains("`") { return nil }
                return String(run)
            }
        }
        return nil
    }

    private static func heading(_ trimmed: String) -> Block? {
        let hashes = trimmed.prefix { $0 == "#" }
        guard (1...6).contains(hashes.count) else { return nil }
        let rest = trimmed.dropFirst(hashes.count)
        guard rest.isEmpty || rest.first == " " || rest.first == "\t" else { return nil }
        var text = rest.trimmingCharacters(in: .whitespaces)
        // Optional closing hashes: "## Title ##".
        if let range = text.range(of: #"\s+#+$"#, options: .regularExpression) {
            text.removeSubrange(range)
        } else if text.allSatisfy({ $0 == "#" }) {
            text = ""
        }
        return .heading(level: hashes.count, text: text)
    }

    private static func isRule(_ trimmed: String) -> Bool {
        let chars = trimmed.filter { $0 != " " }
        guard chars.count >= 3, let first = chars.first, "-*_".contains(first) else { return false }
        return chars.allSatisfy { $0 == first }
    }

    private static func isTableDelimiter(_ line: String) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.contains("-") else { return false }
        let cells = tableCells(trimmed)
        guard !cells.isEmpty else { return false }
        return cells.allSatisfy { cell in
            cell.range(of: #"^:?-+:?$"#, options: .regularExpression) != nil
        }
    }

    /// The cells of a table row, split on unescaped pipes, without the outer pipes.
    private static func tableCells(_ trimmed: String) -> [String] {
        var cells: [String] = []
        var current = ""
        var escaped = false
        for ch in trimmed {
            if escaped {
                current.append(ch == "|" ? "|" : "\\\(ch)")
                escaped = false
            } else if ch == "\\" {
                escaped = true
            } else if ch == "|" {
                cells.append(current)
                current = ""
            } else {
                current.append(ch)
            }
        }
        if escaped { current.append("\\") }
        cells.append(current)
        if trimmed.hasPrefix("|") { cells.removeFirst() }
        if trimmed.hasSuffix("|"), !trimmed.hasSuffix("\\|"), !cells.isEmpty { cells.removeLast() }
        return cells.map { $0.trimmingCharacters(in: .whitespaces) }
    }

    private static func listItem(_ line: String) -> (marker: String, spaces: Int, text: String)? {
        let spaces = leadingSpaces(line)
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var marker: String
        var rest: Substring
        if let first = trimmed.first, "-*+".contains(first), trimmed.dropFirst().first == " " {
            marker = "•"
            rest = trimmed.dropFirst(2)
        } else {
            let digits = trimmed.prefix { $0.isASCII && $0.isNumber }
            guard (1...9).contains(digits.count) else { return nil }
            let after = trimmed.dropFirst(digits.count)
            guard let delimiter = after.first, delimiter == "." || delimiter == ")",
                  after.dropFirst().first == " " else { return nil }
            marker = "\(digits)."
            rest = after.dropFirst(2)
        }
        if marker == "•" {
            if rest.hasPrefix("[ ] ") {
                marker = "☐"
                rest = rest.dropFirst(4)
            } else if rest.hasPrefix("[x] ") || rest.hasPrefix("[X] ") {
                marker = "☑"
                rest = rest.dropFirst(4)
            }
        }
        return (marker, spaces, rest.trimmingCharacters(in: .whitespaces))
    }

    // MARK: Inline text

    /// A piece of a block's inline Markdown. `raw` is the source it came from.
    enum InlineToken: Hashable {
        case text(String)
        /// Inline code; `content` is what it shows.
        case code(raw: String, content: String)
        /// `<…>` without spaces: an autolink or an HTML tag.
        case angle(raw: String, content: String)
        /// `[label](target)`.
        case link(raw: String, label: String, target: String)
        /// A bare http(s) or mailto URL, without trailing punctuation.
        case url(String)
    }

    /// The inline Markdown with every bare http(s) or mailto URL wrapped as an autolink
    /// (`<https://…>`), so the parser makes it a link. URLs already in a link (`[t](url)`,
    /// `<url>`) or in inline code are left alone, as is trailing punctuation.
    public static func linkified(_ source: String) -> String {
        inlineTokens(source).map { token in
            switch token {
            case let .text(raw), let .code(raw, _), let .angle(raw, _), let .link(raw, _, _): raw
            case let .url(url): "<" + url + ">"
            }
        }.joined()
    }

    static func inlineTokens(_ source: String) -> [InlineToken] {
        let chars = Array(source)
        var tokens: [InlineToken] = []
        var text = ""
        var i = 0

        func add(_ token: InlineToken) {
            if !text.isEmpty { tokens.append(.text(text)) }
            text = ""
            tokens.append(token)
        }

        while i < chars.count {
            let ch = chars[i]

            // Inline code: through the matching backtick run.
            if ch == "`" {
                var run = 0
                while i + run < chars.count, chars[i + run] == "`" { run += 1 }
                if let close = closingBackticks(chars, from: i + run, count: run) {
                    let content = codeSpanContent(String(chars[(i + run)..<close]))
                    add(.code(raw: String(chars[i..<(close + run)]), content: content))
                    i = close + run
                } else {
                    text += String(chars[i..<(i + run)])
                    i += run
                }
                continue
            }

            // Backslash escape: keep the pair as is.
            if ch == "\\", i + 1 < chars.count {
                text.append(ch)
                text.append(chars[i + 1])
                i += 2
                continue
            }

            // An autolink or inline HTML: through ">".
            if ch == "<", let close = chars[(i + 1)...].firstIndex(of: ">"),
               !chars[(i + 1)..<close].contains(where: { $0 == " " || $0 == "\n" || $0 == "<" }) {
                add(.angle(raw: String(chars[i...close]), content: String(chars[(i + 1)..<close])))
                i = close + 1
                continue
            }

            // A Markdown link or image: `[text](target)` whole.
            if ch == "[", let link = inlineLink(chars, from: i) {
                add(.link(
                    raw: String(chars[i..<link.end]),
                    label: String(chars[(i + 1)..<link.closeBracket]),
                    target: linkTarget(String(chars[(link.closeBracket + 2)..<(link.end - 1)]))
                ))
                i = link.end
                continue
            }

            if let length = bareURLLength(chars, at: i) {
                add(.url(String(chars[i..<(i + length)])))
                i += length
                continue
            }

            text.append(ch)
            i += 1
        }
        if !text.isEmpty { tokens.append(.text(text)) }
        return tokens
    }

    /// What a code span shows (CommonMark): line breaks are spaces, and one space of padding
    /// on both sides is dropped.
    private static func codeSpanContent(_ inner: String) -> String {
        let line = inner.replacingOccurrences(of: "\n", with: " ")
        guard line.count > 2, line.hasPrefix(" "), line.hasSuffix(" "), line.contains(where: { $0 != " " }) else { return line }
        return String(line.dropFirst().dropLast())
    }

    /// The URL inside a link's parentheses, without its `<>`, title and backslash escapes.
    private static func linkTarget(_ inner: String) -> String {
        let trimmed = inner.trimmingCharacters(in: .whitespacesAndNewlines)
        let url = if trimmed.hasPrefix("<"), let close = trimmed.firstIndex(of: ">") {
            String(trimmed[trimmed.index(after: trimmed.startIndex)..<close])
        } else {
            String(trimmed.prefix { !$0.isWhitespace })
        }
        return url.replacingOccurrences(of: #"\\([!-/:-@\[-`{-~])"#, with: "$1", options: .regularExpression)
    }

    private static func closingBackticks(_ chars: [Character], from start: Int, count: Int) -> Int? {
        var j = start
        while j < chars.count {
            if chars[j] == "`" {
                var run = 0
                while j + run < chars.count, chars[j + run] == "`" { run += 1 }
                if run == count { return j }
                j += run
            } else {
                j += 1
            }
        }
        return nil
    }

    /// `[text](target)` starting at `start`: where its "]" is and the index just past it, or nil
    /// when it is not one.
    private static func inlineLink(_ chars: [Character], from start: Int) -> (closeBracket: Int, end: Int)? {
        var depth = 0
        var j = start
        var closeBracket: Int?
        while j < chars.count {
            let c = chars[j]
            if c == "\\" { j += 2; continue }
            if c == "[" { depth += 1 }
            if c == "]" {
                depth -= 1
                if depth == 0 { closeBracket = j; break }
            }
            if c == "\n", j + 1 < chars.count, chars[j + 1] == "\n" { return nil }
            j += 1
        }
        guard let close = closeBracket, close + 1 < chars.count, chars[close + 1] == "(" else { return nil }
        var parens = 0
        j = close + 1
        while j < chars.count {
            let c = chars[j]
            if c == "\\" { j += 2; continue }
            if c == "(" { parens += 1 }
            if c == ")" {
                parens -= 1
                if parens == 0 { return (close, j + 1) }
            }
            if c == "\n" { return nil }
            j += 1
        }
        return nil
    }

    private static let urlPrefixes = ["https://", "http://", "mailto:"]

    /// The length of the bare URL starting at `index`, or nil when none starts there.
    private static func bareURLLength(_ chars: [Character], at index: Int) -> Int? {
        if index > 0 {
            let before = chars[index - 1]
            if before.isLetter || before.isNumber || "/:@.-_".contains(before) { return nil }
        }
        let prefix = urlPrefixes.first { prefix in
            guard index + prefix.count <= chars.count else { return false }
            return String(chars[index..<(index + prefix.count)]).lowercased() == prefix
        }
        guard let prefix else { return nil }
        var end = index + prefix.count
        while end < chars.count, !chars[end].isWhitespace, !"<>\"`".contains(chars[end]) { end += 1 }
        // Trailing punctuation ends the sentence, not the URL; a ")" stays when it closes one in the URL.
        while end > index + prefix.count {
            let last = chars[end - 1]
            if ".,;:!?'*_~".contains(last) {
                end -= 1
            } else if last == ")" {
                let body = chars[index..<end]
                let opens = body.filter { $0 == "(" }.count
                let closes = body.filter { $0 == ")" }.count
                if closes > opens { end -= 1 } else { break }
            } else {
                break
            }
        }
        guard end > index + prefix.count else { return nil }
        let candidate = String(chars[index..<end])
        return isAllowed(candidate) ? end - index : nil
    }
}
