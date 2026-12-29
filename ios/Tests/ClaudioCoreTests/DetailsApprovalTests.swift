import Foundation
import Testing
import ClaudioCore

private func task(_ id: Int64, _ status: String) -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", prompt: "p", status: status, displayStatus: status)
}

private let opened = InboxRoute.taskDetail(1)

private func inbox(
    needsReview: [ClaudioTask] = [],
    running: [ClaudioTask] = [],
    completing: [ClaudioTask] = [],
    drafts: [ClaudioTask] = []
) -> InboxSections {
    InboxSections(
        needsReview: needsReview,
        taskGroups: [],
        taskless: [],
        running: running,
        completing: completing,
        drafts: drafts
    )
}

private func selection(
    _ approval: DetailsApproval, from current: InboxRoute? = opened, to proposed: InboxRoute? = nil,
    tasks: [ClaudioTask], in sections: InboxSections
) -> InboxRoute? {
    approval.selection(from: current, to: proposed, in: tasks, isListed: sections.lists)
}

@Test func approvingFromDetailsKeepsTheTaskOpenAsItsRowComesAndGoes() {
    var a = DetailsApproval()
    a.begin(taskID: 1)
    #expect(selection(a, tasks: [task(1, "queued")], in: inbox()) == opened)
    a.end(taskID: 1)
    #expect(selection(a, tasks: [task(1, "queued")], in: inbox()) == opened)
    // Missing from every list for a moment, and later done.
    #expect(selection(a, tasks: [], in: inbox()) == opened)
    #expect(selection(a, tasks: [task(1, "done")], in: inbox()) == opened)
    // Opened from its open questions.
    #expect(selection(a, from: .task(1), tasks: [task(1, "queued")], in: inbox()) == .task(1))
}

@Test func aRowTheApprovalMovesToAnotherSectionStaysSelected() {
    var a = DetailsApproval()
    let running = task(1, "running")
    a.begin(taskID: 1)
    #expect(selection(a, tasks: [running], in: inbox(running: [running])) == opened)
    a.end(taskID: 1)
    // Afterwards only the user clears a selection whose row is there.
    #expect(selection(a, tasks: [running], in: inbox(running: [running])) == nil)
}

@Test func theUsersOwnSelectionChangesStand() {
    var a = DetailsApproval()
    let draft = task(1, "draft")
    a.begin(taskID: 1)
    #expect(selection(a, to: .taskDetail(2), tasks: [task(1, "queued")], in: inbox()) == .taskDetail(2))
    // Cleared while the row is still an unapproved draft's, or after a refusal.
    #expect(selection(a, tasks: [draft], in: inbox(drafts: [draft])) == nil)
    a.end(taskID: 1)
    #expect(selection(a, tasks: [draft], in: inbox(drafts: [draft])) == nil)
}

@Test func onlyApprovalsFromTheDetailsScreenKeepTheSelection() {
    var a = DetailsApproval()
    #expect(selection(a, tasks: [task(1, "queued")], in: inbox()) == nil)
    a.begin(taskID: 2)
    #expect(selection(a, tasks: [task(1, "queued")], in: inbox()) == nil)
    #expect(selection(a, from: nil, tasks: [], in: inbox()) == nil)
    #expect(selection(a, from: .review(2), tasks: [], in: inbox()) == nil)
}

@Test func inboxSectionsListTheRoutesOfTheirRows() {
    let sections = InboxSections(
        needsReview: [task(1, "needs_review")],
        taskGroups: [InboxTaskGroup(taskId: 4, task: nil, questions: [])],
        taskless: [],
        running: [task(2, "running")],
        completing: [task(5, "completing")],
        drafts: [task(3, "draft")]
    )
    #expect([1, 2, 3, 5].allSatisfy { sections.lists(.taskDetail($0)) })
    #expect(sections.lists(.task(4)))
    #expect(!sections.lists(.taskDetail(4)) && !sections.lists(.task(1)) && !sections.lists(.review(1)))
}
