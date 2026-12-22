import Foundation
import Testing
import ClaudioCore

private func question(_ id: Int64, task: Int64? = nil, status: String = "open", app: String = "claudio") -> Question {
    Question(id: id, sessionId: "s\(id)", taskId: task, machine: "pc", cwd: "/c/\(app)", app: app,
             question: "Q\(id)?", header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: status, stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: Double(id)), answeredAt: nil)
}

@Test func groupsOpenQuestionsByTaskAndKeepsTasklessSeparate() {
    let tasks = [
        ClaudioTask(id: 10, app: "claudio", title: "Build API", prompt: "p", status: "running"),
        ClaudioTask(id: 20, app: "web", title: "Restyle", prompt: "p", status: "queued"),
    ]
    let open = [question(5, task: 20, app: "web"), question(3), question(2, task: 10), question(4, task: 10), question(1)]
    let s = InboxSections.group(open: open, tasks: tasks)
    #expect(s.taskGroups.map(\.taskId) == [10, 20])
    #expect(s.taskGroups[0].questions.map(\.id) == [2, 4])
    #expect(s.taskGroups[0].title == "Build API")
    #expect(s.taskGroups[0].task?.status == "running")
    #expect(s.taskGroups[1].app == "web")
    #expect(s.taskless.map(\.id) == [1, 3])
}

@Test func tasksWithoutOpenQuestionsAreNotListed() {
    let tasks = [
        ClaudioTask(id: 10, app: "claudio", title: "Has none", prompt: "p"),
        ClaudioTask(id: 11, app: "claudio", title: "Only answered", prompt: "p"),
    ]
    let s = InboxSections.group(open: [question(1, task: 11, status: "answered")], tasks: tasks)
    #expect(s.taskGroups.isEmpty)
    #expect(s.taskless.isEmpty)
    #expect(s.isEmpty)
}

@Test func aTaskMissingFromTheListStillGetsAGroupWithAFallbackTitle() {
    let s = InboxSections.group(open: [question(7, task: 99, app: "notes")], tasks: [])
    #expect(s.taskGroups.count == 1)
    #expect(s.taskGroups[0].task == nil)
    #expect(s.taskGroups[0].title == "Task #99")
    #expect(s.taskGroups[0].app == "notes")
}

@Test func anUntitledTaskFallsBackToItsId() {
    let s = InboxSections.group(open: [question(1, task: 3)], tasks: [ClaudioTask(id: 3, app: "claudio", prompt: "p")])
    #expect(s.taskGroups[0].title == "Task #3")
}

@Test func pathToAQuestionGoesThroughItsTask() {
    let nested = question(4, task: 10)
    #expect(InboxRoute.path(to: nested) == [.task(10), .question(nested)])
    let loose = question(5)
    #expect(InboxRoute.path(to: loose) == [.question(loose)])
    let answered = question(6, task: 10, status: "answered")
    #expect(InboxRoute.path(to: answered) == [.question(answered)])
}

@Test func tasksRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.tasks(base).absoluteString == "http://192.168.1.1:4610/api/tasks")
}

@Test func openQuestionsLandInPendingAndOthersInAnswered() {
    #expect(InboxSegment.segment(for: question(1)) == .pending)
    #expect(InboxSegment.segment(for: question(2, task: 5)) == .pending)
    #expect(InboxSegment.segment(for: question(3, status: "answered")) == .answered)
    #expect(InboxSegment.segment(for: question(4, task: 5, status: "answered")) == .answered)
}

@Test func inboxSegmentsAreOrderedPendingFirstWithTitles() {
    #expect(InboxSegment.allCases == [.pending, .answered])
    #expect(InboxSegment.allCases.map(\.title) == ["Pending", "Answered"])
}
