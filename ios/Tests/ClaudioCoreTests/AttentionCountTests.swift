import Foundation
import Testing
import ClaudioCore

/// The number on the Tasks tab (InboxSections.attentionCount).
struct AttentionCountTests {
    private func question(_ id: Int64, task: Int64? = nil, status: String = "open") -> Question {
        Question(id: id, sessionId: "s", taskId: task, machine: "pc", cwd: "/c/a", app: "a",
                 question: "Q?", header: "H", options: [], multiSelect: false, summary: "",
                 attention: "silent", status: status, stale: false, answer: nil,
                 createdAt: Date(timeIntervalSince1970: 1), answeredAt: nil)
    }

    private func task(
        _ id: Int64, _ status: String, display: String? = nil, project: Int64? = 3,
        orchestratorNeeded: Bool = false, actions: [String] = []
    ) -> ClaudioTask {
        ClaudioTask(id: id, app: "a", projectId: project, prompt: "p", status: status,
                    orchestratorNeeded: orchestratorNeeded, displayStatus: display,
                    actions: actions.map { TaskAction(trigger: $0) })
    }

    private func approvable(_ id: Int64, project: Int64? = 3) -> ClaudioTask {
        task(id, "draft", project: project, actions: ["approve", "cancel"])
    }

    private func review(_ id: Int64, _ status: ReviewStatus) throws -> Review {
        var r = try JSON.decoder.decode(Review.self, from: Data(ReviewModelTests.listJSON.utf8))
        r.id = id
        r.status = status
        return r
    }

    private func count(
        open: [Question] = [], tasks: [ClaudioTask] = [], reviews: [Review] = [], failedSends: Int = 0
    ) -> Int {
        InboxSections.group(open: open, tasks: tasks).attentionCount(reviews: reviews, failedSends: failedSends)
    }

    @Test func anEmptyInboxCountsNothing() {
        #expect(count() == 0)
    }

    @Test func aTaskWithOpenQuestionsCountsOnceHoweverManyItHas() {
        let open = [question(1, task: 1), question(2, task: 1), question(3, task: 2)]
        #expect(count(open: open, tasks: [task(1, "running"), task(2, "queued")]) == 2)
        // Also when the task is not in the loaded list.
        #expect(count(open: open) == 2)
        #expect(count(open: [question(1, task: 1, status: "answered")], tasks: [task(1, "running")]) == 0)
    }

    @Test func eachOpenQuestionWithNoTaskCounts() {
        #expect(count(open: [question(1), question(2), question(3, status: "answered")]) == 2)
    }

    @Test func eachTaskThatNeedsReviewCounts() {
        #expect(count(tasks: [task(1, "needs_review"), task(2, "needs_review")]) == 2)
    }

    @Test func onlyOpenReviewsCount() throws {
        let reviews = [
            try review(1, .open), try review(2, .open), try review(3, .revising),
            try review(4, .decided), try review(5, .superseded),
        ]
        #expect(count(reviews: reviews) == 2)
    }

    @Test func eachApprovableDraftCountsNotEachProject() {
        #expect(count(tasks: [approvable(1), approvable(2), approvable(3, project: nil)]) == 3)
    }

    @Test func draftsThatCannotBeApprovedDoNotCount() {
        let tasks = [
            // Still waiting for the orchestrator to place it.
            task(1, "draft", project: nil, orchestratorNeeded: true, actions: ["approve", "cancel"]),
            // The server does not offer approve.
            task(2, "draft", actions: ["cancel"]),
            // Held while it is edited.
            task(3, "on_hold", display: "draft", actions: ["release", "cancel"]),
        ]
        #expect(InboxSections.group(open: [], tasks: tasks).drafts.count == 3)
        #expect(count(tasks: tasks) == 0)
    }

    @Test func eachFailedSendCounts() {
        #expect(count(failedSends: 2) == 2)
    }

    @Test(arguments: ["running", "completing", "queued", "done", "cancelled"])
    func tasksThatNeedNothingDoNotCount(status: String) {
        #expect(count(tasks: [task(1, status)]) == 0)
    }

    @Test func aTaskThatMatchesSeveralRulesCountsOnce() {
        let open = [question(1, task: 1), question(2, task: 2)]
        #expect(count(open: open, tasks: [task(1, "needs_review"), approvable(2)]) == 2)
        // Even if the sections themselves list it more than once.
        let stuck = task(1, "needs_review")
        let sections = InboxSections(
            needsReview: [stuck],
            taskGroups: [InboxTaskGroup(taskId: 1, task: stuck, questions: [question(1, task: 1)])],
            taskless: [],
            drafts: [approvable(1)]
        )
        #expect(sections.attentionCount(reviews: [], failedSends: 0) == 1)
    }

    @Test func everythingAddsUp() throws {
        let tasks = [
            task(1, "running"), task(2, "needs_review"), approvable(3),
            task(4, "running"), task(5, "draft"), task(6, "completing"),
        ]
        let total = count(
            open: [question(1, task: 1), question(2, task: 1), question(3)],
            tasks: tasks,
            reviews: [try review(1, .open), try review(2, .revising)],
            failedSends: 1
        )
        // Task 1, question 3, task 2, draft 3, review 1 and the failed send.
        #expect(total == 6)
    }
}
