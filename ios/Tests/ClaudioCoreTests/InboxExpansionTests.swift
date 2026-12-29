import Foundation
import Testing
import ClaudioCore

@Suite struct InboxExpansionTests {
    private static let reviewJSON = """
    {"id":1,"version":1,"app":"claudio","title":"Spec","summary":"","attention":"silent",
     "status":"open","annotation_count":0,"url":"http://h/r/1","created_at":"2026-12-28T10:00:00Z"}
    """

    private func task(
        _ id: Int64,
        app: String,
        status: String,
        created: Double = 1,
        started: Double? = nil
    ) -> ClaudioTask {
        ClaudioTask(
            id: id, app: app, title: "T\(id)", prompt: "p", status: status,
            createdAt: Date(timeIntervalSince1970: created),
            startedAt: started.map { Date(timeIntervalSince1970: $0) }
        )
    }

    private func question(_ id: Int64, task: Int64? = nil, app: String, stale: Bool = false) -> Question {
        Question(
            id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)",
            app: app, question: "Q\(id)?", header: "H", options: [], multiSelect: false,
            summary: "", attention: "silent", status: "open", stale: stale, answer: nil,
            createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil
        )
    }

    private func review(_ id: Int64, app: String, created: Double = 1) -> Review {
        var r = try! JSON.decoder.decode(Review.self, from: Data(Self.reviewJSON.utf8))
        r.id = id
        r.app = app
        r.createdAt = Date(timeIntervalSince1970: created)
        return r
    }

    private func build(
        open: [Question] = [],
        tasks: [ClaudioTask] = [],
        reviews: [Review] = []
    ) -> InboxOutline {
        InboxOutline(
            sections: InboxSections.group(open: open, tasks: tasks),
            pendingReviews: reviews,
            projectName: { $0.projectTitle }
        )
    }

    @Test func untouchedAppsFollowStartingRulesPerStatusGroup() throws {
        let outline = build(
            open: [
                question(1, task: 3, app: "a"),
                question(2, task: 4, app: "b"),
                question(3, task: nil, app: "a"),
                question(4, task: nil, app: "b"),
            ],
            tasks: [
                task(1, app: "a", status: "needs_review", created: 1),
                task(2, app: "b", status: "needs_review", created: 2),
                task(3, app: "a", status: "running", created: 1),
                task(4, app: "b", status: "running", created: 2),
                task(5, app: "a", status: "running", created: 1, started: 1),
                task(6, app: "b", status: "running", created: 2, started: 2),
                task(7, app: "a", status: "completing", created: 1, started: 1),
                task(8, app: "b", status: "completing", created: 2, started: 2),
                task(9, app: "a", status: "draft", created: 1),
                task(10, app: "b", status: "draft", created: 2),
            ],
            reviews: [
                review(1, app: "a", created: 1),
                review(2, app: "b", created: 2),
            ]
        )
        let e = InboxExpansion()

        for status in [InboxStatus.needsReview, .reviews, .waitingForAnswer, .otherQuestions] {
            #expect(e.isExpanded(InboxAppKey(status: status, app: "a"), in: outline))
            #expect(e.isExpanded(InboxAppKey(status: status, app: "b"), in: outline))
        }
        #expect(!e.isExpanded(InboxAppKey(status: .running, app: "a"), in: outline))
        #expect(!e.isExpanded(InboxAppKey(status: .running, app: "b"), in: outline))
        for status in [InboxStatus.completing, .drafts] {
            #expect(e.isExpanded(InboxAppKey(status: status, app: "a"), in: outline))
            #expect(!e.isExpanded(InboxAppKey(status: status, app: "b"), in: outline))
        }

        // visibleItems returns items only for open app groups.
        let drafts = try #require(outline.group(for: .drafts))
        #expect(e.visibleItems(in: drafts.apps[0], of: drafts).map(\.id) == ["task-9"])
        #expect(e.visibleItems(in: drafts.apps[1], of: drafts).isEmpty)
    }

    @Test func togglingOneAppDoesNotAffectAnotherStatusAndOutlivesEmptying() {
        let initial = build(tasks: [
            task(1, app: "claudio", status: "needs_review", created: 1),
            task(2, app: "claudio", status: "draft", created: 1),
            task(3, app: "claudio", status: "running", created: 1, started: 1),
        ])
        var e = InboxExpansion()

        // Closing claudio in Drafts leaves claudio open in Needs review.
        let draftKey = InboxAppKey(status: .drafts, app: "claudio")
        let reviewKey = InboxAppKey(status: .needsReview, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "claudio")

        e.toggle(draftKey, in: initial)
        e.toggle(runningKey, in: initial)
        #expect(!e.isExpanded(draftKey, in: initial))
        #expect(e.isExpanded(reviewKey, in: initial))
        #expect(e.isExpanded(runningKey, in: initial))

        // Both choices survive the group emptying and returning later.
        let empty = build()
        #expect(empty.isEmpty)
        let returned = build(tasks: [
            task(10, app: "claudio", status: "draft", created: 10),
            task(11, app: "claudio", status: "running", created: 11, started: 11),
        ])
        #expect(!e.isExpanded(draftKey, in: returned))
        #expect(e.isExpanded(runningKey, in: returned))
    }

    @Test func whenFirstAppInDraftsEmptiesTheNextUntouchedAppOpens() {
        let first = build(tasks: [
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        var e = InboxExpansion()
        let betaKey = InboxAppKey(status: .drafts, app: "beta")
        #expect(!e.isExpanded(betaKey, in: first))

        // Alpha empties -> beta becomes first and opens automatically.
        let afterAlphaEmpties = build(tasks: [
            task(2, app: "beta", status: "draft", created: 2),
        ])
        #expect(e.isExpanded(betaKey, in: afterAlphaEmpties))

        // If the user explicitly closed beta, their choice wins even when beta is first.
        e.toggle(betaKey, in: afterAlphaEmpties)
        #expect(!e.isExpanded(betaKey, in: afterAlphaEmpties))
    }

    @Test func revealOpensClosedGroupForTaskQuestionAndDocumentAndRespectsLaterClose() {
        let q = question(5, task: nil, app: "vvterm")
        let doc = review(42, app: "claudio", created: 1)
        let outline = build(
            open: [q],
            tasks: [task(10, app: "media-server", status: "running", created: 1, started: 1)],
            reviews: [doc]
        )
        var e = InboxExpansion()
        // Close the open-by-default groups so reveal must open them too.
        let questionKey = InboxAppKey(status: .otherQuestions, app: "vvterm")
        let reviewKey = InboxAppKey(status: .reviews, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "media-server")
        e.toggle(questionKey, in: outline)
        e.toggle(reviewKey, in: outline)

        // Reveal task in Running (closed by default).
        let taskLoc = outline.locate(.taskDetail(10))
        e.reveal(taskLoc, in: outline)
        #expect(e.isExpanded(runningKey, in: outline))
        // Closing it afterwards keeps it closed on repeated reveal of the same item.
        e.toggle(runningKey, in: outline)
        e.reveal(taskLoc, in: outline)
        #expect(!e.isExpanded(runningKey, in: outline))

        // Reveal taskless question.
        e.reveal(outline.locate(.question(q)), in: outline)
        #expect(e.isExpanded(questionKey, in: outline))

        // Reveal document.
        e.reveal(outline.locate(.review(42)), in: outline)
        #expect(e.isExpanded(reviewKey, in: outline))

        // Reveal a task in Waiting for your answer when opened via .taskDetail (e.g. Command Palette).
        let waitingOutline = build(
            open: [question(8, task: 30, app: "claudio")],
            tasks: [task(30, app: "claudio", status: "running", created: 1, started: 1)]
        )
        let waitingKey = InboxAppKey(status: .waitingForAnswer, app: "claudio")
        e.toggle(waitingKey, in: waitingOutline)
        #expect(!e.isExpanded(waitingKey, in: waitingOutline))
        e.reveal(waitingOutline.locate(.taskDetail(30)), in: waitingOutline)
        #expect(e.isExpanded(waitingKey, in: waitingOutline))
    }

    @Test func closingAGroupKeepsSelectionAndClearingInOpenGroupClearsIt() {
        let q = question(5, task: nil, app: "vvterm")
        let doc = review(42, app: "claudio", created: 1)
        let outline = build(
            open: [q],
            tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)],
            reviews: [doc]
        )
        var e = InboxExpansion()

        // Running starts closed: List proposing nil keeps the selected task open.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: outline) == .taskDetail(10))
        // Picking another row always takes effect.
        #expect(e.selection(from: .taskDetail(10), to: .review(42), in: outline) == .review(42))
        // In an open group, clearing selection clears it.
        #expect(e.selection(from: .review(42), to: nil, in: outline) == nil)
        // After closing the document's group, clearing keeps it open.
        e.toggle(InboxAppKey(status: .reviews, app: "claudio"), in: outline)
        #expect(e.selection(from: .review(42), to: nil, in: outline) == .review(42))
        // Same for a taskless question.
        e.toggle(InboxAppKey(status: .otherQuestions, app: "vvterm"), in: outline)
        #expect(e.selection(from: .question(q), to: nil, in: outline) == .question(q))
        // An item that left the Inbox altogether drops selection as today.
        #expect(e.selection(from: .taskDetail(999), to: nil, in: outline) == nil)
    }

    @Test func taskMovingToAnotherGroupStaysSelectedOpensNewGroupAndRespectsLaterClose() {
        let before = build(tasks: [
            task(10, app: "claudio", status: "running", created: 1, started: 1),
        ])
        var e = InboxExpansion()
        e.reveal(before.locate(.taskDetail(10)), in: before)
        #expect(e.isExpanded(InboxAppKey(status: .running, app: "claudio"), in: before))

        // Task 10 moves from Running to Completing behind another app so claudio starts closed there.
        let afterMove = build(tasks: [
            task(1, app: "alpha", status: "completing", created: 1, started: 1),
            task(10, app: "claudio", status: "completing", created: 2, started: 2),
        ])
        let completingKey = InboxAppKey(status: .completing, app: "claudio")
        #expect(!e.isExpanded(completingKey, in: afterMove))

        // Before reveal runs, SwiftUI proposing nil must not close the task.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Reveal notices the task's group changed and opens its new app group.
        let movedLoc = afterMove.locate(.taskDetail(10))
        e.reveal(movedLoc, in: afterMove)
        #expect(e.isExpanded(completingKey, in: afterMove))

        // If the user then closes the new group, it stays closed and the task stays selected.
        e.toggle(completingKey, in: afterMove)
        e.reveal(movedLoc, in: afterMove)
        #expect(!e.isExpanded(completingKey, in: afterMove))
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Moving into Waiting for your answer switches the row route from .taskDetail to .task:
        // selection stays open and updates to the matching row route.
        let inWaiting = build(
            open: [question(9, task: 10, app: "claudio")],
            tasks: [task(10, app: "claudio", status: "completing", created: 2, started: 2)]
        )
        #expect(e.selection(from: .taskDetail(10), to: nil, in: inWaiting) == .task(10))
    }

    @Test func revealingAnAlreadyOpenDefaultGroupDoesNotLockItOpen() {
        let initial = build(tasks: [
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        var e = InboxExpansion()
        // Alpha is first (open by default); selecting a task in it must not record a user override.
        e.reveal(initial.locate(.taskDetail(1)), in: initial)

        // Once nothing is selected, an older app arriving ahead of alpha leaves alpha second,
        // following the default (closed).
        e.reveal(nil, in: initial)
        let withOlder = build(tasks: [
            task(0, app: "aardvark", status: "draft", created: 0),
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "beta", status: "draft", created: 2),
        ])
        #expect(!e.isExpanded(InboxAppKey(status: .drafts, app: "alpha"), in: withOlder))
    }

    @Test func selectedItemsAppStaysOpenWhenAnotherAppBecomesFirst() {
        let initial = build(tasks: [task(1, app: "alpha", status: "draft", created: 1)])
        let withOlder = build(tasks: [
            task(0, app: "aardvark", status: "draft", created: 0),
            task(1, app: "alpha", status: "draft", created: 1),
            task(2, app: "alpha", status: "draft", created: 2),
        ])
        let alpha = InboxAppKey(status: .drafts, app: "alpha")
        var e = InboxExpansion()
        e.reveal(initial.locate(.taskDetail(1)), in: initial)
        #expect(e.isExpanded(alpha, in: withOlder))

        // Picking another row of the same app records no choice either.
        e.reveal(withOlder.locate(.taskDetail(2)), in: withOlder)
        #expect(e.isExpanded(alpha, in: withOlder))
        var cleared = e
        cleared.reveal(nil, in: withOlder)
        #expect(!cleared.isExpanded(alpha, in: withOlder))

        // Closing it by hand still wins.
        e.toggle(alpha, in: withOlder)
        #expect(!e.isExpanded(alpha, in: withOlder))
    }

    @Test func aNewOpenRequestReopensTheSelectedItemsClosedGroup() {
        let outline = build(tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)])
        let key = InboxAppKey(status: .running, app: "claudio")
        let location = outline.locate(.taskDetail(10))
        var e = InboxExpansion()
        e.reveal(location, request: 1, in: outline)
        e.toggle(key, in: outline)
        e.reveal(location, request: 1, in: outline)
        #expect(!e.isExpanded(key, in: outline))
        e.reveal(location, request: 2, in: outline)
        #expect(e.isExpanded(key, in: outline))
    }

    @Test func clearingWhileTheSelectedItemMovesToAnOpenGroupKeepsIt() {
        let before = build(tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)])
        let after = build(tasks: [task(10, app: "claudio", status: "completing", created: 1, started: 1)])
        var e = InboxExpansion()
        e.reveal(before.locate(.taskDetail(10)), in: before)

        // Completing's only app is open, and the List clears before reveal has seen the move.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: after) == .taskDetail(10))
        // Once revealed there, clearing clears.
        e.reveal(after.locate(.taskDetail(10)), in: after)
        #expect(e.selection(from: .taskDetail(10), to: nil, in: after) == nil)
    }
}
