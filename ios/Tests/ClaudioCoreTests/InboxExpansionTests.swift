import Foundation
import Testing
import ClaudioCore

private final class FakeKVStore: KeyValueStore {
    var values: [String: Any] = [:]
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values.removeValue(forKey: key) }
}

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

    @Test func allGroupsStartExpandedAcrossEveryStatus() throws {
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
        var e = InboxExpansion()

        for status in InboxStatus.allCases {
            #expect(e.isExpanded(InboxAppKey(status: status, app: "a")))
            #expect(e.isExpanded(InboxAppKey(status: status, app: "b")))
        }

        // visibleItems returns items for open app groups and [] once collapsed.
        let drafts = try #require(outline.group(for: .drafts))
        #expect(e.visibleItems(in: drafts.apps[0]).map(\.id) == ["task-9"])
        #expect(e.visibleItems(in: drafts.apps[1]).map(\.id) == ["task-10"])

        e.toggle(drafts.apps[1].key)
        #expect(e.visibleItems(in: drafts.apps[0]).map(\.id) == ["task-9"])
        #expect(e.visibleItems(in: drafts.apps[1]).isEmpty)
    }

    @Test func togglingOneAppDoesNotAffectAnotherStatusAndOutlivesEmptying() {
        let store = FakeKVStore()
        var e = InboxExpansion(storage: store)

        let draftKey = InboxAppKey(status: .drafts, app: "claudio")
        let reviewKey = InboxAppKey(status: .needsReview, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "claudio")

        // Collapsing claudio in Drafts leaves claudio expanded in Needs review and Running.
        e.toggle(draftKey)
        #expect(!e.isExpanded(draftKey))
        #expect(e.isExpanded(reviewKey))
        #expect(e.isExpanded(runningKey))

        // Choice survives the outline emptying, returning later, and relaunching.
        let empty = build()
        #expect(empty.isEmpty)
        let returned = build(tasks: [
            task(10, app: "claudio", status: "draft", created: 10),
            task(11, app: "claudio", status: "running", created: 11, started: 11),
        ])
        let draftApp = returned.group(for: .drafts)!.apps[0]
        let runningApp = returned.group(for: .running)!.apps[0]
        #expect(e.visibleItems(in: draftApp).isEmpty)
        #expect(e.visibleItems(in: runningApp).map(\.id) == ["task-11"])

        let relaunched = InboxExpansion(storage: store)
        #expect(!relaunched.isExpanded(draftKey))
        #expect(relaunched.isExpanded(runningKey))
    }

    @Test func persistsCollapsedGroupsAcrossRestartsAndRemovesOnExpand() {
        let store = FakeKVStore()
        let draftClaudio = InboxAppKey(status: .drafts, app: "claudio")
        let runningMedia = InboxAppKey(status: .running, app: "media-server")
        let draftNoApp = InboxAppKey(status: .drafts, app: "")
        let reviewClaudio = InboxAppKey(status: .needsReview, app: "claudio")

        var e = InboxExpansion(storage: store)
        e.toggle(draftClaudio)
        e.toggle(runningMedia)
        e.toggle(draftNoApp)

        // Rebuild from the same storage: collapsed groups stay collapsed, others stay expanded.
        var afterRestart = InboxExpansion(storage: store)
        #expect(!afterRestart.isExpanded(draftClaudio))
        #expect(!afterRestart.isExpanded(runningMedia))
        #expect(!afterRestart.isExpanded(draftNoApp))
        #expect(afterRestart.isExpanded(reviewClaudio))

        // Expand one group again: it is removed from storage while the others remain collapsed.
        afterRestart.toggle(draftClaudio)
        let afterExpand = InboxExpansion(storage: store)
        #expect(afterExpand.isExpanded(draftClaudio))
        #expect(!afterExpand.isExpanded(runningMedia))
        #expect(!afterExpand.isExpanded(draftNoApp))

        // Expanding the last collapsed groups removes the storage key completely.
        var clearing = afterExpand
        clearing.toggle(runningMedia)
        clearing.toggle(draftNoApp)
        #expect(store.object(forKey: InboxExpansion.storageKey) == nil)
        let allOpenAgain = InboxExpansion(storage: store)
        #expect(allOpenAgain.isExpanded(draftClaudio))
        #expect(allOpenAgain.isExpanded(runningMedia))
        #expect(allOpenAgain.isExpanded(draftNoApp))
    }

    @Test func resetRevealDoesNotEraseCollapsedChoices() {
        let store = FakeKVStore()
        let outline = build(tasks: [
            task(1, app: "claudio", status: "running", created: 1, started: 1),
            task(2, app: "media-server", status: "draft", created: 2),
        ])
        let draftMedia = InboxAppKey(status: .drafts, app: "media-server")
        var e = InboxExpansion(storage: store)
        e.toggle(draftMedia)
        e.reveal(outline.locate(.taskDetail(1)))

        // Switching servers clears the tracked reveal target without erasing stored choices.
        e.resetReveal()
        #expect(!e.isExpanded(draftMedia))
        #expect(!InboxExpansion(storage: store).isExpanded(draftMedia))
    }

    @Test func corruptOrUnknownStoredEntriesAreIgnoredGracefully() {
        let store = FakeKVStore()
        store.set(Data("not json".utf8), forKey: InboxExpansion.storageKey)
        #expect(InboxExpansion(storage: store).isExpanded(InboxAppKey(status: .drafts, app: "claudio")))

        let mixed = Data("""
        [{"status":"future_status","app":"x"},{"status":"running","app":"claudio"}]
        """.utf8)
        store.set(mixed, forKey: InboxExpansion.storageKey)
        let e = InboxExpansion(storage: store)
        #expect(!e.isExpanded(InboxAppKey(status: .running, app: "claudio")))
        #expect(e.isExpanded(InboxAppKey(status: .drafts, app: "claudio")))
    }

    @Test func revealOpensClosedGroupForTaskQuestionAndDocumentAndRespectsLaterClose() {
        let store = FakeKVStore()
        let q = question(5, task: nil, app: "vvterm")
        let doc = review(42, app: "claudio", created: 1)
        let outline = build(
            open: [q],
            tasks: [task(10, app: "media-server", status: "running", created: 1, started: 1)],
            reviews: [doc]
        )
        var e = InboxExpansion(storage: store)
        let questionKey = InboxAppKey(status: .otherQuestions, app: "vvterm")
        let reviewKey = InboxAppKey(status: .reviews, app: "claudio")
        let runningKey = InboxAppKey(status: .running, app: "media-server")
        e.toggle(runningKey)
        e.toggle(questionKey)
        e.toggle(reviewKey)

        // Reveal task in collapsed Running group opens it and removes it from persisted storage.
        let taskLoc = outline.locate(.taskDetail(10))
        e.reveal(taskLoc)
        #expect(e.isExpanded(runningKey))
        #expect(InboxExpansion(storage: store).isExpanded(runningKey))
        // Closing it afterwards keeps it closed on repeated reveal of the same item.
        e.toggle(runningKey)
        e.reveal(taskLoc)
        #expect(!e.isExpanded(runningKey))
        #expect(!InboxExpansion(storage: store).isExpanded(runningKey))

        // Reveal taskless question.
        e.reveal(outline.locate(.question(q)))
        #expect(e.isExpanded(questionKey))

        // Reveal document.
        e.reveal(outline.locate(.review(42)))
        #expect(e.isExpanded(reviewKey))

        // Reveal a task in Waiting for your answer when opened via .taskDetail (e.g. Command Palette).
        let waitingOutline = build(
            open: [question(8, task: 30, app: "claudio")],
            tasks: [task(30, app: "claudio", status: "running", created: 1, started: 1)]
        )
        let waitingKey = InboxAppKey(status: .waitingForAnswer, app: "claudio")
        e.toggle(waitingKey)
        #expect(!e.isExpanded(waitingKey))
        e.reveal(waitingOutline.locate(.taskDetail(30)))
        #expect(e.isExpanded(waitingKey))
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

        // In an open group, clearing selection clears it.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: outline) == nil)
        #expect(e.selection(from: .review(42), to: nil, in: outline) == nil)
        // Picking another row always takes effect.
        #expect(e.selection(from: .taskDetail(10), to: .review(42), in: outline) == .review(42))
        // After closing the task's group, clearing keeps it open.
        e.toggle(InboxAppKey(status: .running, app: "claudio"))
        #expect(e.selection(from: .taskDetail(10), to: nil, in: outline) == .taskDetail(10))
        // After closing the document's group, clearing keeps it open.
        e.toggle(InboxAppKey(status: .reviews, app: "claudio"))
        #expect(e.selection(from: .review(42), to: nil, in: outline) == .review(42))
        // Same for a taskless question.
        e.toggle(InboxAppKey(status: .otherQuestions, app: "vvterm"))
        #expect(e.selection(from: .question(q), to: nil, in: outline) == .question(q))
        // An item that left the Inbox altogether drops selection as today.
        #expect(e.selection(from: .taskDetail(999), to: nil, in: outline) == nil)
    }

    @Test func taskMovingToAnotherGroupStaysSelectedOpensNewGroupAndRespectsLaterClose() {
        let before = build(tasks: [
            task(10, app: "claudio", status: "running", created: 1, started: 1),
        ])
        let completingKey = InboxAppKey(status: .completing, app: "claudio")
        var e = InboxExpansion()
        e.toggle(completingKey)
        e.reveal(before.locate(.taskDetail(10)))
        #expect(e.isExpanded(InboxAppKey(status: .running, app: "claudio")))

        // Task 10 moves from Running to Completing, where claudio is collapsed.
        let afterMove = build(tasks: [
            task(1, app: "alpha", status: "completing", created: 1, started: 1),
            task(10, app: "claudio", status: "completing", created: 2, started: 2),
        ])
        #expect(!e.isExpanded(completingKey))

        // Before reveal runs, SwiftUI proposing nil must not close the task.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Reveal notices the task's group changed and opens its new app group.
        let movedLoc = afterMove.locate(.taskDetail(10))
        e.reveal(movedLoc)
        #expect(e.isExpanded(completingKey))

        // If the user then closes the new group, it stays closed and the task stays selected.
        e.toggle(completingKey)
        e.reveal(movedLoc)
        #expect(!e.isExpanded(completingKey))
        #expect(e.selection(from: .taskDetail(10), to: nil, in: afterMove) == .taskDetail(10))

        // Moving into Waiting for your answer switches the row route from .taskDetail to .task:
        // selection stays open and updates to the matching row route.
        let inWaiting = build(
            open: [question(9, task: 10, app: "claudio")],
            tasks: [task(10, app: "claudio", status: "completing", created: 2, started: 2)]
        )
        #expect(e.selection(from: .taskDetail(10), to: nil, in: inWaiting) == .task(10))
    }

    @Test func aNewOpenRequestReopensTheSelectedItemsClosedGroup() {
        let outline = build(tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)])
        let key = InboxAppKey(status: .running, app: "claudio")
        let location = outline.locate(.taskDetail(10))
        var e = InboxExpansion()
        e.reveal(location, request: 1)
        e.toggle(key)
        e.reveal(location, request: 1)
        #expect(!e.isExpanded(key))
        e.reveal(location, request: 2)
        #expect(e.isExpanded(key))
    }

    @Test func clearingWhileTheSelectedItemMovesToAnOpenGroupKeepsIt() {
        let before = build(tasks: [task(10, app: "claudio", status: "running", created: 1, started: 1)])
        let after = build(tasks: [task(10, app: "claudio", status: "completing", created: 1, started: 1)])
        var e = InboxExpansion()
        e.reveal(before.locate(.taskDetail(10)))

        // Completing's only app is open, and the List clears before reveal has seen the move.
        #expect(e.selection(from: .taskDetail(10), to: nil, in: after) == .taskDetail(10))
        // Once revealed there, clearing clears.
        e.reveal(after.locate(.taskDetail(10)))
        #expect(e.selection(from: .taskDetail(10), to: nil, in: after) == nil)
    }
}
