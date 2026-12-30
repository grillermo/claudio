import Foundation
import Testing
@testable import ClaudioCore

private final class InMemoryKV: KeyValueStore {
    private var values: [String: Any] = [:]
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values.removeValue(forKey: key) }
}

private func sampleProject(id: Int64 = 42, app: String = "claudio", title: String = "Cards View") -> Project {
    Project(id: id, app: app, title: title, status: "active")
}

private func sampleTask(id: Int64 = 7, app: String = "claudio", projectId: Int64? = 42) -> ClaudioTask {
    ClaudioTask(id: id, app: app, projectId: projectId, title: "Build view", prompt: "Build it", status: "running")
}

// MARK: - Route & Wire Types

@Test func projectFeedbackRouteURL() {
    let base = URL(string: "http://192.168.1.3:4610")!
    #expect(APIRoutes.projectFeedback(base, id: 42).absoluteString == "http://192.168.1.3:4610/api/projects/42/feedback")
}

@Test func projectFeedbackRequestEncodesSnakeCase() throws {
    let req = ProjectFeedbackRequest(text: "Skip the check step", clientKey: "abc-123")
    let data = try JSON.encoder.encode(req)
    let json = try JSONSerialization.jsonObject(with: data) as? [String: Any]
    #expect(json?["text"] as? String == "Skip the check step")
    #expect(json?["client_key"] as? String == "abc-123")
}

@Test func orchestrateJobDecodesOptionalProjectID() throws {
    let withProject = Data(#"{"id":10,"app":"claudio","project_id":42,"summary":"Project feedback","status":"queued","created_at":"2026-12-30T12:00:00Z"}"#.utf8)
    let decoded = try JSON.decoder.decode(OrchestrateJob.self, from: withProject)
    #expect(decoded.id == 10)
    #expect(decoded.projectId == 42)

    let withoutProject = Data(#"{"id":11,"app":"claudio","status":"queued","created_at":"2026-12-30T12:00:00Z"}"#.utf8)
    let older = try JSON.decoder.decode(OrchestrateJob.self, from: withoutProject)
    #expect(older.id == 11)
    #expect(older.projectId == nil)
}

// MARK: - Target & Origin

@Test func projectFeedbackTargetFallsBackWhenTitleIsBlank() {
    let blank = ProjectFeedbackTarget(id: 9, app: "claudio", title: "  \n ")
    #expect(blank.displayTitle == "Project #9")

    let named = ProjectFeedbackTarget(project: sampleProject(id: 42, title: "  Cards View  "))
    #expect(named.displayTitle == "Cards View")
    #expect(named.app == "claudio")
}

@Test func projectFeedbackOriginConfiguresSheetWithoutAppPicker() {
    let target = ProjectFeedbackTarget(project: sampleProject())
    let origin = NewTaskOrigin.projectFeedback(target)

    #expect(origin.sheetTitle == "Project Feedback")
    #expect(origin.showsAppPicker == false)
    #expect(origin.preselectedApp == "claudio")
    #expect(origin.projectFeedbackTarget == target)
    #expect(origin.followUpTask == nil)
    #expect(origin.compose(userText: "Change the order") == "Change the order")
    #expect(NewTaskDraft.appliesTo(origin: origin) == false)
}

@Test func followUpOriginStillShowsAppPicker() {
    let origin = NewTaskOrigin.followUp(sampleTask())
    #expect(origin.showsAppPicker == true)
    #expect(origin.projectFeedbackTarget == nil)
    #expect(origin.followUpTask?.id == 7)
}

// MARK: - Missing Endpoint Detection

@Test func missingEndpointDistinguishesOldServerFromMissingProject() {
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 405, body: Data("Method Not Allowed\n".utf8)) == true)
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 404, body: Data("404 page not found\n".utf8)) == true)
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 404, body: Data()) == true)
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 404, body: Data(#"{"error":""}"#.utf8)) == true)

    // Current server returning a real 404 for a nonexistent project.
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 404, body: Data(#"{"error":"project not found"}"#.utf8)) == false)
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 500, body: Data("boom".utf8)) == false)
    #expect(ProjectFeedbackError.isMissingEndpoint(statusCode: 422, body: Data(#"{"error":"blank text"}"#.utf8)) == false)
}

// MARK: - Per-Project Unsent Drafts

@Test func projectFeedbackDraftPersistsAndIsolatesByProject() {
    let kv = InMemoryKV()
    #expect(ProjectFeedbackDraft.restore(for: 1, from: kv) == "")

    ProjectFeedbackDraft.write("Rework step 2", for: 1, to: kv)
    ProjectFeedbackDraft.write("Add tests", for: 2, to: kv)
    #expect(ProjectFeedbackDraft.restore(for: 1, from: kv) == "Rework step 2")
    #expect(ProjectFeedbackDraft.restore(for: 2, from: kv) == "Add tests")

    ProjectFeedbackDraft.clear(for: 1, in: kv)
    #expect(ProjectFeedbackDraft.restore(for: 1, from: kv) == "")
    #expect(ProjectFeedbackDraft.restore(for: 2, from: kv) == "Add tests")
}

// MARK: - PendingTaskSends Queue

@Test func pendingProjectFeedbackPreservesClientKeyAcrossRetryAndPersistence() {
    let kv = InMemoryKV()
    let server = URL(string: "http://192.168.1.3:4610")!
    let target = ProjectFeedbackTarget(project: sampleProject(id: 42, title: "Cards View"))

    var queue = PendingTaskSends()
    let sent = queue.enqueueProjectFeedback(project: target, text: "Skip the check task")
    #expect(sent.isProjectFeedback)
    #expect(sent.isSending)
    #expect(sent.userText == "Skip the check task")
    #expect(sent.projectFeedback?.projectId == 42)
    #expect(sent.projectFeedback?.projectTitle == "Cards View")
    #expect(sent.projectFeedback?.request.text == "Skip the check task")
    let key = sent.projectFeedback?.request.clientKey
    #expect(key != nil && !(key ?? "").isEmpty)

    // Save and simulate app crash / restart while in flight.
    queue.save(for: server, to: kv)
    var reloaded = PendingTaskSends.load(for: server, from: kv)
    #expect(reloaded.failed.count == 1)
    let failed = reloaded.failed[0]
    #expect(failed.errorMessage == PendingTaskSends.interruptedMessage)
    #expect(failed.failureHeadline == "Couldn't send feedback for Cards View")
    #expect(failed.copyItemName == "feedback")
    #expect(failed.dismissAccessibilityLabel == "Dismiss failed feedback")

    // Retry keeps the exact same clientKey.
    let retried = reloaded.beginRetry(id: failed.id)
    #expect(retried?.projectFeedback?.request.clientKey == key)
    #expect(retried?.isSending == true)
}

@Test func pendingTaskSendsStillDecodesLegacyTaskEntriesWithoutProjectFeedback() throws {
    var legacy = PendingTaskSends()
    let send = legacy.enqueue(app: "claudio", prompt: "Fix bug", userText: "Fix bug")
    #expect(!send.isProjectFeedback)
    #expect(send.failureHeadline == "Couldn't queue task in claudio")
    #expect(send.copyItemName == "task prompt")
    #expect(send.dismissAccessibilityLabel == "Dismiss failed task")

    let data = try #require(legacy.encoded())
    let decoded = PendingTaskSends.decode(data)
    #expect(decoded.items.count == 1)
    #expect(decoded.items[0].projectFeedback == nil)
}

// MARK: - Entry Point Eligibility (Cards & Inbox)

@Test func projectCardOffersFeedbackOnlyWhenCardHasProject() {
    let page = ProjectCardPage(
        id: "task:7",
        stage: .running,
        title: "Build view",
        cta: .openTask(taskID: 7),
        route: .taskDetail(7)
    )
    let projectCard = ProjectCard(
        id: "project:42",
        appName: "claudio",
        app: "claudio",
        projectId: 42,
        projectTitle: "Cards View",
        pages: [page],
        lastActivityAt: .now,
        sortID: 42
    )
    #expect(projectCard.feedbackTarget == ProjectFeedbackTarget(id: 42, app: "claudio", title: "Cards View"))

    let standaloneCard = ProjectCard(
        id: "task:7",
        appName: "claudio",
        app: "claudio",
        projectId: nil,
        projectTitle: nil,
        pages: [page],
        lastActivityAt: .now,
        sortID: 7
    )
    #expect(standaloneCard.feedbackTarget == nil)
}

@Test func inboxOutlineItemOffersFeedbackOnlyForProjectRows() throws {
    let projectTask = InboxOutlineItem(status: .running, payload: .task(sampleTask(id: 1, projectId: 42), projectTitle: "Cards View"))
    #expect(projectTask.projectFeedbackTarget() == ProjectFeedbackTarget(id: 42, app: "claudio", title: "Cards View"))

    let standaloneTask = InboxOutlineItem(status: .running, payload: .task(sampleTask(id: 2, projectId: nil), projectTitle: nil))
    #expect(standaloneTask.projectFeedbackTarget() == nil)

    let q = Question(
        id: 99, sessionId: "s1", taskId: 1, machine: "pc", cwd: "/tmp", app: "claudio",
        question: "Ready?", header: "Q", options: [], multiSelect: false,
        summary: "", attention: "required", status: "open", stale: false,
        answer: nil, createdAt: .now, answeredAt: nil
    )
    let groupWithProject = InboxOutlineItem(
        status: .waitingForAnswer,
        payload: .taskGroup(InboxTaskGroup(taskId: 1, task: sampleTask(id: 1, projectId: 42), questions: [q]), projectTitle: "Cards View")
    )
    #expect(groupWithProject.projectFeedbackTarget() == ProjectFeedbackTarget(id: 42, app: "claudio", title: "Cards View"))

    let groupWithoutProject = InboxOutlineItem(
        status: .waitingForAnswer,
        payload: .taskGroup(InboxTaskGroup(taskId: 2, task: sampleTask(id: 2, projectId: nil), questions: [q]), projectTitle: nil)
    )
    #expect(groupWithoutProject.projectFeedbackTarget() == nil)

    let tasklessQuestion = InboxOutlineItem(status: .otherQuestions, payload: .question(q))
    #expect(tasklessQuestion.projectFeedbackTarget() == nil)

    let reviewJSON = Data(#"{"id":5,"version":1,"task_id":1,"app":"claudio","title":"Plan","summary":"","attention":"required","status":"open","annotation_count":0,"url":"/r/5","created_at":"2026-12-30T12:00:00Z"}"#.utf8)
    let review = try JSON.decoder.decode(Review.self, from: reviewJSON)
    let reviewItem = InboxOutlineItem(status: .reviews, payload: .review(review))
    let expected = ProjectFeedbackTarget(id: 42, app: "claudio", title: "Cards View")
    #expect(reviewItem.projectFeedbackTarget(projectForTaskID: { $0 == 1 ? expected : nil }) == expected)
    #expect(reviewItem.projectFeedbackTarget(projectForTaskID: { _ in nil }) == nil)
}
