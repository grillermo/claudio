import Testing
@testable import ClaudioCore

struct MarkdownFlowTests {
    @Test func gapsSeparateBlocksAndKeepListsTight() {
        let text = MarkdownText.Block.paragraph("a")
        let item = MarkdownText.Block.listItem(marker: "•", indent: 0, text: "a")
        let code = MarkdownText.Block.code(language: nil, code: "a")
        #expect(MarkdownText.gap(above: code, after: nil) == 0)
        #expect(MarkdownText.gap(above: item, after: item) < MarkdownText.gap(above: item, after: text))
        #expect(MarkdownText.gap(above: .heading(level: 2, text: "h"), after: text) > MarkdownText.gap(above: text, after: text))
        // The backgrounds of neighbouring code blocks must not touch.
        #expect(MarkdownText.gap(above: code, after: code) > 2 * MarkdownText.codePadding)
        #expect(MarkdownText.gap(above: text, after: code) > MarkdownText.codePadding)
    }

    @Test func narrowTablesKeepTheirColumns() {
        let rows = [["Name", "Value"], ["a", "1"]]
        #expect(MarkdownText.tableLayout(rows, maxCharacters: 11) == .columns(rows))
        #expect(MarkdownText.tableLayout([], maxCharacters: 11) == .columns([]))
    }

    @Test func wideTablesBecomeRecordsWithoutEmptyCells() {
        let rows = [["Name", "Value"], ["a", "a rather long value"], ["b", ""], ["", ""]]
        #expect(MarkdownText.tableLayout(rows, maxCharacters: 11) == .records([
            [.init(label: "Name", value: "a"), .init(label: "Value", value: "a rather long value")],
            [.init(label: "Name", value: "b")],
        ]))
        // A lone header has no records to become, and must not vanish.
        #expect(MarkdownText.tableLayout([rows[1]], maxCharacters: 3) == .columns([rows[1]]))
    }

    @Test func tableWidthIgnoresMarkup() {
        #expect(MarkdownText.visibleLength("**[PR](https://a.io/pr/1)** `x`") == 4)
    }
}
