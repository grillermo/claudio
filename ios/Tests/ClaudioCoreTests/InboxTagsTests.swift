import Foundation
import Testing
import ClaudioCore

@Suite struct InboxTagsTests {
    private static let reviewJSON = """
    {"id":42,"version":2,"app":"claudio","title":"Mint wash on deploy rows","summary":"",
     "attention":"silent","status":"open","annotation_count":3,"url":"http://h/r/42",
     "created_at":"2026-12-28T10:00:00Z","machine":"pc"}
    """

    private func makeReview(
        id: Int64 = 42,
        version: Int = 2,
        annotationCount: Int = 0,
        machine: String? = nil,
        status: ReviewStatus = .open,
        revisionTaskId: Int64? = nil
    ) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.version = version
        r.annotationCount = annotationCount
        r.machine = machine
        r.status = status
        r.revisionTaskId = revisionTaskId
        return r
    }

    private func makeQuestion(
        id: Int64 = 1,
        header: String = "Colors",
        machine: String = "pc",
        stale: Bool = false
    ) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: nil, machine: machine, cwd: "/c/vvterm",
            app: "vvterm", question: "Which color scheme?", header: header, options: [],
            multiSelect: false, summary: "", attention: "silent", status: "open",
            stale: stale, answer: nil, createdAt: Date(timeIntervalSince1970: Double(id)),
            answeredAt: nil
        )
    }

    @Test func plainTaskHasNoTags() {
        let task = ClaudioTask(id: 1, app: "claudio", title: "Run", prompt: "p", status: "running")
        #expect(InboxTags.forTask(task).isEmpty)
    }

    @Test func taskTagsFollowExactSpecOrderAndColors() {
        let unplacedHeld = ClaudioTask(
            id: 1, app: "claudio", projectId: nil, title: "Held draft", prompt: "p",
            status: "on_hold", orchestratorNeeded: true, tmuxSession: "claudio-task-1",
            prevStatus: "draft", needsApproval: true, displayStatus: "draft", forced: true
        )
        let tags = InboxTags.forTask(unplacedHeld, questionCount: 2)
        #expect(tags == [
            InboxTag(kind: .questions, text: "2 questions", tone: .orange, icon: .symbol("text.bubble")),
            InboxTag(kind: .needsApproval, text: "Needs approval", tone: .orange, icon: .symbol("hand.raised.fill")),
            InboxTag(kind: .notPlaced, text: "Not placed yet", tone: .gray, icon: .symbol("hourglass")),
            InboxTag(kind: .onHold, text: "On hold while you edit", tone: .gray, icon: .symbol("lock")),
            InboxTag(kind: .forced, text: "Forced", tone: .orange, icon: .symbol("bolt.fill")),
        ])
    }

    @Test func singularQuestionAndBeingPlacedTag() {
        let placing = ClaudioTask(
            id: 2, app: "claudio", projectId: nil, title: "Placing", prompt: "p",
            status: "draft", orchestratorNeeded: true, beingPlaced: true
        )
        let tags = InboxTags.forTask(placing, questionCount: 1)
        #expect(tags == [
            InboxTag(kind: .questions, text: "1 question", tone: .orange, icon: .symbol("text.bubble")),
            InboxTag(kind: .beingPlaced, text: "Being placed", tone: .purple, icon: .symbol("sparkles")),
        ])
    }

    @Test func taskGroupWithMissingTaskStillShowsQuestionCountTag() {
        let group = InboxTaskGroup(taskId: 99, task: nil, questions: [makeQuestion(id: 1), makeQuestion(id: 2)])
        #expect(InboxTags.forTaskGroup(group) == [
            InboxTag(kind: .questions, text: "2 questions", tone: .orange, icon: .symbol("text.bubble")),
        ])
    }

    @Test func noTagEverContainsTheSessionName() {
        let session = "claudio-media-server-42"
        let task = ClaudioTask(
            id: 42, app: "media-server", title: "Work", prompt: "p", status: "running",
            tmuxSession: session, needsApproval: false, forced: true
        )
        let tags = InboxTags.forTask(task, questionCount: 1)
        #expect(tags.map(\.kind) == [.questions, .forced])
        #expect(tags.allSatisfy { !$0.text.contains(session) })
    }

    @Test func documentTagsIncludeVersionCommentsMachineAndRevisingSpinner() {
        let minimal = makeReview(version: 1, annotationCount: 0, machine: "  ", status: .open)
        #expect(InboxTags.forReview(minimal) == [
            InboxTag(kind: .version, text: "Version 1", tone: .gray, icon: .symbol("doc.text")),
        ])

        let oneComment = makeReview(version: 2, annotationCount: 1, machine: "pc", status: .open)
        #expect(InboxTags.forReview(oneComment) == [
            InboxTag(kind: .version, text: "Version 2", tone: .gray, icon: .symbol("doc.text")),
            InboxTag(kind: .comments, text: "1 comment", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "pc", tone: .gray, icon: .symbol("terminal")),
        ])

        let revising = makeReview(
            version: 3, annotationCount: 4, machine: "macmini",
            status: .revising, revisionTaskId: 1250
        )
        #expect(InboxTags.forReview(revising) == [
            InboxTag(kind: .version, text: "Version 3", tone: .gray, icon: .symbol("doc.text")),
            InboxTag(kind: .comments, text: "4 comments", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "macmini", tone: .gray, icon: .symbol("terminal")),
            InboxTag(kind: .revising, text: "Revising · task #1250", tone: .gray, icon: .spinner),
        ])

        let revisingNoTask = makeReview(version: 1, annotationCount: 0, machine: nil, status: .revising, revisionTaskId: nil)
        #expect(InboxTags.forReview(revisingNoTask).last == InboxTag(kind: .revising, text: "Revising", tone: .gray, icon: .spinner))
    }

    @Test func otherQuestionTagsIncludeHeaderMachineAndSessionGone() {
        let fresh = makeQuestion(header: "Colors", machine: "pc", stale: false)
        #expect(InboxTags.forQuestion(fresh) == [
            InboxTag(kind: .header, text: "Colors", tone: .gray, icon: .symbol("text.bubble")),
            InboxTag(kind: .machine, text: "pc", tone: .gray, icon: .symbol("terminal")),
        ])

        let stale = makeQuestion(header: " ", machine: "macmini", stale: true)
        #expect(InboxTags.forQuestion(stale) == [
            InboxTag(kind: .machine, text: "macmini", tone: .gray, icon: .symbol("terminal")),
            InboxTag(kind: .sessionGone, text: "session gone", tone: .orange, icon: .symbol("exclamationmark.triangle")),
        ])
    }

    @Test func loopRunTaskGetsLoopTagAndPlainTaskDoesNot() {
        let loopTask = ClaudioTask(
            id: 50, app: "server", title: "App updates", prompt: "Check apps",
            status: "running", loopId: 1, loopSlug: "app-updates"
        )
        #expect(InboxTags.forTask(loopTask) == [
            InboxTag(kind: .loop, text: "Loop", tone: .gray, icon: .symbol("repeat")),
        ])

        let normalTask = ClaudioTask(
            id: 51, app: "readitsoon", title: "Update readitsoon", prompt: "Update rails",
            status: "running"
        )
        #expect(InboxTags.forTask(normalTask).isEmpty)
    }
}
