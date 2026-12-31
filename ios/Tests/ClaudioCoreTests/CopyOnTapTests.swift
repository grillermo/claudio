import Foundation
import Testing
import ClaudioCore

struct CopyOnTapTests {
    @Test func trimsTheValue() {
        #expect(CopyOnTap.text(for: "  claudio/task-226 \n") == "claudio/task-226")
        #expect(CopyOnTap.text(for: "multi\nline prompt") == "multi\nline prompt")
    }

    @Test func emptyAndMissingValuesCopyNothing() {
        #expect(CopyOnTap.text(for: nil) == nil)
        #expect(CopyOnTap.text(for: "") == nil)
        #expect(CopyOnTap.text(for: " \n\t") == nil)
    }

    @Test func placeholdersCopyNothing() {
        for placeholder in ["-", " — ", "–", "…", "N/A"] {
            #expect(CopyOnTap.text(for: placeholder) == nil)
        }
        #expect(CopyOnTap.text(for: "-x") == "-x")
    }

    @Test func titleAndPromptCopyOnlyWhenReadOnly() {
        for field in [CopyOnTap.Field.title, .prompt] {
            #expect(CopyOnTap.isCopyable(field, editable: false))
            #expect(!CopyOnTap.isCopyable(field, editable: true))
        }
        #expect(CopyOnTap.text(for: "Title", field: .title, editable: true) == nil)
        #expect(CopyOnTap.text(for: " Title ", field: .title, editable: false) == "Title")
    }

    @Test func otherFieldsAlwaysCopy() {
        for field in CopyOnTap.Field.allCases where field != .title && field != .prompt {
            #expect(CopyOnTap.isCopyable(field, editable: true))
            #expect(CopyOnTap.isCopyable(field, editable: false))
        }
        #expect(CopyOnTap.text(for: "main", field: .worktree, editable: true) == "main")
    }

    @Test func timesCopyAsISO8601() throws {
        let date = Date(timeIntervalSince1970: 1_798_578_223) // 2026-12-29T21:03:43Z
        let zone = try #require(TimeZone(secondsFromGMT: -6 * 3600))
        #expect(CopyOnTap.text(for: date, timeZone: zone) == "2026-12-29T15:03:43-06:00")
        #expect(CopyOnTap.text(for: date, timeZone: TimeZone(identifier: "UTC")!) == "2026-12-29T21:03:43Z")
    }

    @Test func runtimeRowsMapToFields() {
        #expect(CopyOnTap.field(for: .tmux) == .tmux)
        #expect(CopyOnTap.field(for: .worktree) == .worktree)
        #expect(CopyOnTap.field(for: .plan) == .plan)
        #expect(CopyOnTap.field(for: .model) == .model)
        #expect(CopyOnTap.field(for: .account) == .account)
    }

    @Test func modelCopiesUnlessItIsNotKnown() {
        #expect(CopyOnTap.text(for: "claude-opus-5-5", field: .model, editable: false) == "claude-opus-5-5")
        #expect(CopyOnTap.text(for: TaskDetails.unknownModel, field: .model, editable: false) == nil)
    }
}
