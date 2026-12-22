import Foundation
import Testing
import ClaudioCore

@Suite struct ReviewModelTests {
    static let listJSON = """
    {"id":42,"root_review_id":40,"previous_review_id":41,"version":2,"app":"claudio",
     "path":"docs/spec.md","title":"Async review","summary":"Design spec","change_summary":"Cut scope",
     "diff_summary":"+12 -3","attention":"silent","status":"open","annotation_count":3,
     "url":"http://h/r/42","created_at":"2026-12-22T12:00:00.123456789Z","machine":"pc"}
    """

    @Test func decodesAReviewListItem() throws {
        let r = try JSON.decoder.decode(Review.self, from: Data(Self.listJSON.utf8))
        #expect(r.id == 42)
        #expect(r.version == 2)
        #expect(r.previousReviewId == 41)
        #expect(r.status == .open)
        #expect(r.decision == nil)
        #expect(r.annotationCount == 3)
        #expect(r.changeSummary == "Cut scope")
        #expect(r.label == "claudio · pc")
    }

    @Test func decodesADecidedReviewWithAnnotations() throws {
        let json = """
        {"id":7,"version":1,"app":"claudio","title":"T","summary":"","attention":"silent","status":"decided",
         "decision":"changes_requested","note":"see inline","decided_source":"ios","annotation_count":1,
         "url":"u","created_at":"2026-12-22T12:00:00Z","decided_at":"2026-12-22T13:00:00Z","revision_task_id":9,
         "annotations":[{"id":1,"review_id":7,"kind":"comment","start_block":"b1","end_block":"b1",
           "start_offset":0,"end_offset":4,"quote":"word","line_start":3,"line_end":3,"body":"why?",
           "source":"ios","created_at":"2026-12-22T12:30:00Z","updated_at":"2026-12-22T12:30:00Z"}]}
        """
        let r = try JSON.decoder.decode(Review.self, from: Data(json.utf8))
        #expect(r.decision == .changesRequested)
        #expect(r.revisionTaskId == 9)
        #expect(r.decidedAt != nil)
        #expect(r.annotations?.first?.kind == "comment")
        #expect(r.annotations?.first?.quote == "word")
        #expect(r.label == "claudio")
    }

    @Test func unknownStatusAndDecisionDoNotBreakDecoding() throws {
        let json = Self.listJSON
            .replacingOccurrences(of: "\"open\"", with: "\"archived\"")
        let r = try JSON.decoder.decode(Review.self, from: Data(json.utf8))
        #expect(r.status == .unknown)
        #expect(ReviewDecision(rawValue: "approved_with_note") == .approvedWithNote)
    }
}
