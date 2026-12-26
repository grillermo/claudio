import Foundation
import Testing
import ClaudioCore

struct CopyableTextTests {
    private func texts(_ source: String) -> [String] { CopyableText.snippets(in: source).map(\.text) }
    private func kinds(_ source: String) -> [CopyableText.Kind] { CopyableText.snippets(in: source).map(\.kind) }

    // MARK: Fenced blocks

    @Test func fencedBlockIsExactlyItsContent() {
        #expect(CopyableText.snippets(in: "Run:\n```bash\nsudo ufw allow 4610\n```\nthen tell me")
            == [.init(kind: .code, text: "sudo ufw allow 4610")])
        #expect(texts("~~~\na\n\n  b\n~~~") == ["a\n\n  b"])
        // A blank last line belongs to the block; the line break before the fence does not.
        #expect(texts("```\na\n\n```") == ["a\n"])
        #expect(texts("```\r\na\r\nb\r\n```") == ["a\nb"])
    }

    @Test func unclosedAndLongerFences() {
        #expect(texts("```sh\nls -la") == ["ls -la"])
        #expect(texts("````md\n```\ninner\n```\n````") == ["```\ninner\n```"])
    }

    @Test func emptyBlocksHaveNothingToCopy() {
        #expect(texts("```\n```").isEmpty)
        #expect(texts("```\n  \n```").isEmpty)
    }

    @Test func fenceInAListLosesItsIndentation() {
        #expect(texts("1. Run\n   ```bash\n   foo \\\n     --bar\n   ```\n2. Done") == ["foo \\\n  --bar"])
        // Four or more spaces, nested under an item, is still a fence.
        #expect(texts("- a\n  - b\n    ```\n    make x\n    ```") == ["make x"])
        #expect(texts("- a\n\n    ```\n    make x\n    ```") == ["make x"])
        // Outside a list it is indented code, not a fence.
        #expect(!kinds("text\n\n    ```\n    x\n    ```").contains(.code))
    }

    @Test func fenceInAQuote() {
        #expect(CopyableText.snippets(in: "> Run\n> ```\n> make x\n> ```\n> and `y`")
            == [.init(kind: .code, text: "make x"), .init(kind: .inlineCode, text: "y")])
        #expect(MarkdownText.blocks("> Run\n> ```\n> make x\n> ```\n> done")
            == [.quote("Run"), .code(language: nil, code: "make x"), .quote("done")])
    }

    // MARK: Inline code

    @Test func inlineCode() {
        #expect(CopyableText.snippets(in: "Set `FOO=1` and `bar`")
            == [.init(kind: .inlineCode, text: "FOO=1"), .init(kind: .inlineCode, text: "bar")])
        #expect(texts("``a ` b``") == ["a ` b"])
        // One space each side is padding, as in CommonMark; a line break is a space.
        #expect(texts("`` `x` ``") == ["`x`"])
        #expect(texts("`git\nstatus`") == ["git status"])
        #expect(texts("an \\`escaped\\` one and an ` open one").isEmpty)
        #expect(texts("` `").isEmpty)
    }

    @Test func inlineCodeInEveryKindOfBlock() {
        #expect(texts("# Use `a`\n- item `b`\n> quote `c`\n\n| h `d` |\n|---|\n| `e` |") == ["a", "b", "c", "d", "e"])
    }

    // MARK: URLs

    @Test func urls() {
        #expect(CopyableText.snippets(in: "Open https://a.io/x?y=1&z=2, then <https://b.io> or [docs](https://c.io/d \"Docs\").")
            == ["https://a.io/x?y=1&z=2", "https://b.io", "https://c.io/d"].map { .init(kind: .url, text: $0) })
        #expect(texts("[a](https://en.wikipedia.org/wiki/A_(b))") == ["https://en.wikipedia.org/wiki/A_(b)"])
        #expect(texts("[a](<https://c.io/x>)") == ["https://c.io/x"])
        #expect(texts("[`cmd`](https://c.io)") == ["cmd", "https://c.io"])
        #expect(texts("[x](javascript:alert) and <br> and [y](#top)").isEmpty)
    }

    // MARK: Command lines

    @Test func theReportedQuestionOffersItsCommands() {
        let question = """
        Please run these on the PC:

        1) sudo ufw allow from 192.168.1.0/24 to any port 4610 proto tcp comment 'claudio-server LAN'

        2) tailscale set --advertise-routes=192.168.1.3/32

        Then at https://login.tailscale.com/admin/machines open pc > Edit route settings and approve \
        192.168.1.3/32 (and choose Disable key expiry). Is it done, and may I cut over?
        """
        #expect(CopyableText.snippets(in: question) == [
            .init(kind: .command, text: "sudo ufw allow from 192.168.1.0/24 to any port 4610 proto tcp comment 'claudio-server LAN'"),
            .init(kind: .command, text: "tailscale set --advertise-routes=192.168.1.3/32"),
            .init(kind: .url, text: "https://login.tailscale.com/admin/machines"),
        ])
    }

    @Test func commandLines() {
        #expect(texts("$ make build") == ["make build"])
        #expect(texts("Run this:\nsudo reboot now\n./deploy --force") == ["sudo reboot now", "./deploy --force"])
        #expect(texts("foo --a \\\n  --b") == ["foo --a \\\n  --b"])
    }

    @Test func proseIsNotACommand() {
        for prose in [
            "Use --force to override", "then run foo --bar", "Is it done, and may I cut over?",
            "sudo is needed here.", "a well-known fact", "it costs $5 - or more", "deploy", "$ 5 off", "",
        ] {
            #expect(texts(prose).isEmpty, "\(prose)")
        }
    }

    /// Half a command must never be offered: a wrapped line could copy a different command.
    @Test func aWrappedCommandIsNotCutShort() {
        #expect(texts("sudo rm -rf /tmp/a\nand then the rest").isEmpty)
        #expect(texts("1. sudo ufw allow from here\n   to there").isEmpty)
    }

    // MARK: Order, duplicates, options

    @Test func inOrderWithoutDuplicates() {
        #expect(texts("`b` https://a.io `a` `b`\n```\nb\n```\n```\nz\n```\nhttps://a.io") == ["b", "https://a.io", "a", "z"])
        #expect(texts("").isEmpty)
    }

    @Test func chipsLeaveOutBlocksThatHaveTheirOwnButton() {
        let source = "```\nx\n```\n`y`\n```\ny\n```"
        #expect(CopyableText.chips(in: source, includingCode: false).map(\.text) == ["y"])
        #expect(CopyableText.chips(in: source, includingCode: true).map(\.text) == ["x", "y"])
        // The inline copy of a block's text keeps its chip.
        #expect(CopyableText.chips(in: "```\nx\n```\n`x`", includingCode: false).map(\.text) == ["x"])
    }

    @Test func chipTitleIsOneLine() {
        #expect(CopyableText.Snippet(kind: .code, text: "\n  foo\nbar").title == "foo …")
        #expect(CopyableText.Snippet(kind: .url, text: "https://a.io").title == "https://a.io")
    }

    @Test func optionText() {
        #expect(CopyableText.text(for: Option(label: "Yes", description: "Run `x`")) == "Yes\n\nRun `x`")
        #expect(CopyableText.text(for: Option(label: "Yes")) == "Yes")
        #expect(CopyableText.text(for: Option(label: "Yes", description: "")) == "Yes")
    }

    @Test func commandLinesStructured() {
        #expect(CopyableText.commandLines(in: "Run this:\n$ make build\nsudo reboot now") == [
            .intro("Run this:"),
            .command(line: "$ make build", command: "make build"),
            .command(line: "sudo reboot now", command: "sudo reboot now"),
        ])
        #expect(CopyableText.commandLines(in: "foo --a \\\n  --b") == [
            .command(line: "foo --a \\\n  --b", command: "foo --a \\\n  --b"),
        ])
        #expect(CopyableText.commandLines(in: "sudo rm -rf /tmp/a\nand then the rest") == nil)
    }

    @Test func stripsInlineButtonArtifactsFromSelectionCopy() {
        #expect(CopyableText.strippingInlineArtifacts("Set FOO=1\u{2060}\u{FFFC} and bar\u{2060}\u{FFFC}") == "Set FOO=1 and bar")
        #expect(CopyableText.strippingInlineArtifacts("plain text") == "plain text")
    }

    @Test func answerTextIsWhatWasAnswered() {
        #expect(AnswerSummary.copyText(Answer(selected: ["A", "B"], note: "n", text: nil, source: "app")) == "A, B\nn")
        #expect(AnswerSummary.copyText(Answer(selected: nil, note: nil, text: "use `x`", source: "app")) == "use `x`")
        #expect(AnswerSummary.copyText(Answer(selected: [], note: nil, text: nil, source: "app")).isEmpty)
    }
}
