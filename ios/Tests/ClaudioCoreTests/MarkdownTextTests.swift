import Foundation
import Testing
import ClaudioCore

struct MarkdownTextTests {
    // MARK: sanitize

    @Test func allowsOnlyWebAndMailLinks() {
        for good in ["https://example.com/a?b=1", "http://localhost:8080", "mailto:me@example.com", "HTTPS://EXAMPLE.COM"] {
            #expect(MarkdownText.isAllowed(good), "\(good)")
        }
        for bad in ["javascript:alert(1)", "file:///etc/passwd", "tel:5551234", "claudio://task/1",
                    "data:text/html,hi", "/relative/path", "example.com", "https://", "mailto:", ""] {
            #expect(!MarkdownText.isAllowed(bad), "\(bad)")
        }
        #expect(MarkdownText.sanitize(nil) == nil)
        let url = URL(string: "https://example.com")!
        #expect(MarkdownText.sanitize(url) == url)
    }

    // MARK: linkified

    @Test func wrapsBareURLsAsAutolinks() {
        #expect(MarkdownText.linkified("see https://example.com/x for more")
            == "see <https://example.com/x> for more")
        #expect(MarkdownText.linkified("http://a.io\nmailto:me@b.io")
            == "<http://a.io>\n<mailto:me@b.io>")
    }

    @Test func trailingPunctuationStaysOutsideTheLink() {
        #expect(MarkdownText.linkified("Go to https://a.io.") == "Go to <https://a.io>.")
        #expect(MarkdownText.linkified("(https://a.io/x)") == "(<https://a.io/x>)")
        #expect(MarkdownText.linkified("https://en.wikipedia.org/wiki/A_(b), ok")
            == "<https://en.wikipedia.org/wiki/A_(b)>, ok")
    }

    @Test func leavesExistingLinksAndCodeAlone() {
        let cases = [
            "[docs](https://a.io/docs)",
            "[https://a.io](https://a.io)",
            "<https://a.io>",
            "run `curl https://a.io`",
            "```https://a.io```",
            "![img](https://a.io/i.png)",
            "\\https://a.io",
        ]
        for text in cases {
            #expect(MarkdownText.linkified(text) == text, "\(text)")
        }
        #expect(MarkdownText.linkified("[x](https://a.io) and https://b.io")
            == "[x](https://a.io) and <https://b.io>")
    }

    @Test func ignoresDisallowedAndEmbeddedSchemes() {
        #expect(MarkdownText.linkified("javascript:alert(1)") == "javascript:alert(1)")
        #expect(MarkdownText.linkified("xhttps://a.io") == "xhttps://a.io")
        #expect(MarkdownText.linkified("https:// nothing") == "https:// nothing")
        #expect(MarkdownText.linkified("") == "")
    }

    @Test func malformedMarkdownIsKeptAsIs() {
        for text in ["[unclosed](https://a.io", "`unclosed code", "<not a link", "[a] (b)", "**bold"] {
            #expect(MarkdownText.linkified(text).replacingOccurrences(of: "<https://a.io>", with: "https://a.io") == text, "\(text)")
        }
        // An unclosed link target is not a link, so its URL becomes one.
        #expect(MarkdownText.linkified("[unclosed](https://a.io") == "[unclosed](<https://a.io>")
    }

    // MARK: blocks

    @Test func emptyTextHasNoBlocks() {
        #expect(MarkdownText.blocks("").isEmpty)
        #expect(MarkdownText.blocks(" \n\n\t").isEmpty)
    }

    @Test func paragraphsKeepTheirLineBreaks() {
        #expect(MarkdownText.blocks("one\ntwo\n\nthree") == [.paragraph("one\ntwo"), .paragraph("three")])
        #expect(MarkdownText.blocks("plain prompt") == [.paragraph("plain prompt")])
    }

    @Test func headingsRulesAndQuotes() {
        #expect(MarkdownText.blocks("# Title\n## Sub ##\n#nope\n---\n> a\n>b\n\nafter") == [
            .heading(level: 1, text: "Title"),
            .heading(level: 2, text: "Sub"),
            .paragraph("#nope"),
            .rule,
            .quote("a\nb"),
            .paragraph("after"),
        ])
    }

    @Test func lists() {
        let md = "- one\n  more\n* two\n  - nested\n1. first\n2) second\n- [ ] todo\n- [x] done"
        #expect(MarkdownText.blocks(md) == [
            .listItem(marker: "•", indent: 0, text: "one\nmore"),
            .listItem(marker: "•", indent: 0, text: "two"),
            .listItem(marker: "•", indent: 1, text: "nested"),
            .listItem(marker: "1.", indent: 0, text: "first"),
            .listItem(marker: "2.", indent: 0, text: "second"),
            .listItem(marker: "☐", indent: 0, text: "todo"),
            .listItem(marker: "☑", indent: 0, text: "done"),
        ])
        #expect(MarkdownText.blocks("-not a list") == [.paragraph("-not a list")])
    }

    @Test func codeBlocksKeepTheirText() {
        #expect(MarkdownText.blocks("```swift\nlet a = 1\n\n# not a heading\n```\nafter") == [
            .code(language: "swift", code: "let a = 1\n\n# not a heading"),
            .paragraph("after"),
        ])
        // Unclosed fences run to the end.
        #expect(MarkdownText.blocks("~~~\nhttps://a.io\n- x") == [.code(language: nil, code: "https://a.io\n- x")])
    }

    @Test func tables() {
        let md = "| Name | Value |\n|:---|---:|\n| a | 1 |\n| b \\| c |\n| d | 2 | extra |\n\nafter"
        #expect(MarkdownText.blocks(md) == [
            .table([["Name", "Value"], ["a", "1"], ["b | c", ""], ["d", "2"]]),
            .paragraph("after"),
        ])
        // Pipes without a delimiter row are plain text.
        #expect(MarkdownText.blocks("a | b\nc | d") == [.paragraph("a | b\nc | d")])
    }

    // MARK: copy

    @Test func copyKeepsTheRawMarkdown() {
        let md = "## Done\n\n- See [PR](https://a.io/pr/1)\n- **ok**"
        #expect(CopyOnTap.text(for: md, field: .summary, editable: false) == md)
        #expect(CopyOnTap.text(for: md, field: .prompt, editable: false) == md)
        #expect(CopyOnTap.text(for: md, field: .prompt, editable: true) == nil)
    }

    @Test func aLinkOpenedByTheSameTapCancelsTheCopy() {
        let tap = Date(timeIntervalSince1970: 1_000)
        #expect(CopyOnTap.shouldCopy(tappedAt: tap, lastLinkOpenedAt: nil))
        #expect(!CopyOnTap.shouldCopy(tappedAt: tap, lastLinkOpenedAt: tap))
        #expect(!CopyOnTap.shouldCopy(tappedAt: tap, lastLinkOpenedAt: tap.addingTimeInterval(0.1)))
        #expect(!CopyOnTap.shouldCopy(tappedAt: tap, lastLinkOpenedAt: tap.addingTimeInterval(-0.1)))
        #expect(CopyOnTap.shouldCopy(tappedAt: tap, lastLinkOpenedAt: tap.addingTimeInterval(-5)))
    }
}
