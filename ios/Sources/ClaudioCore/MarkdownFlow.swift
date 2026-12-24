import Foundation

/// How MarkdownText.blocks flow into one continuous text (SelectableMarkdownView), where a
/// selection can span blocks: the space between them, and tables without a grid view.
extension MarkdownText {
    /// Space a code block's background needs above and below its text.
    public static let codePadding = 6.0

    /// The space above `block` when it follows `previous`, code padding included; 0 for the first.
    public static func gap(above block: Block, after previous: Block?) -> Double {
        guard let previous else { return 0 }
        var gap = 8.0
        if case .listItem = block, case .listItem = previous { gap = 4 }
        if case .heading = block { gap = 14 }
        if case .code = block { gap += codePadding }
        if case .code = previous { gap += codePadding }
        return gap
    }

    /// One cell of a table shown as records: its column's header and its text, both inline Markdown.
    public struct TableField: Hashable, Sendable {
        public var label: String
        public var value: String

        public init(label: String, value: String) {
            self.label = label
            self.value = value
        }
    }

    public enum TableLayout: Hashable, Sendable {
        /// Narrow enough to line up as columns: the rows as given, header first.
        case columns([[String]])
        /// Too wide: one record per body row, one field per non-empty cell.
        case records([[TableField]])
    }

    /// Columns when the widest cells of every column fit side by side in `maxCharacters`, else records.
    public static func tableLayout(_ rows: [[String]], maxCharacters: Int) -> TableLayout {
        guard let header = rows.first else { return .columns([]) }
        let widths = header.indices.map { column in
            rows.map { visibleLength($0[column]) }.max() ?? 0
        }
        // Two characters between columns.
        let total = widths.reduce(0, +) + 2 * max(0, header.count - 1)
        if total <= maxCharacters || rows.count == 1 { return .columns(rows) }
        return .records(rows.dropFirst().map { row in
            zip(header, row).filter { !$1.isEmpty }.map { TableField(label: $0, value: $1) }
        }.filter { !$0.isEmpty })
    }

    /// Roughly how many characters an inline Markdown text shows: link targets and
    /// emphasis or code marks don't count.
    static func visibleLength(_ text: String) -> Int {
        text.replacingOccurrences(of: #"\[([^\]]*)\]\([^)]*\)"#, with: "$1", options: .regularExpression)
            .filter { $0 != "*" && $0 != "`" }
            .count
    }
}
