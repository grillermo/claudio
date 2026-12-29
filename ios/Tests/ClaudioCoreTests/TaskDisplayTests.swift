import Foundation
import Testing
import ClaudioCore

private let boilerplate = #"Final task of the project "App graph: follow-up button" in the app claudio. Every other task of the project is merged into main, and this branch starts from it."#

private func deployTask(prompt: String = boilerplate, status: String = "queued", summary: String? = nil) -> ClaudioTask {
    ClaudioTask(id: 7, app: "claudio", projectId: 3, kind: "deploy", title: "Integrate, deploy and notify",
                prompt: prompt, status: status, summary: summary)
}

@Test func deployTitleUsesTheProjectTitle() {
    #expect(TaskDisplay.title(for: deployTask(), projectTitle: "Voice input") == "Deploy: Voice input")
}

@Test func deployTitleFallsBackToThePromptsProjectName() {
    #expect(TaskDisplay.title(for: deployTask(), projectTitle: nil) == "Deploy: App graph: follow-up button")
    #expect(TaskDisplay.title(for: deployTask(), projectTitle: "  ") == "Deploy: App graph: follow-up button")
}

@Test func promptParseUnescapesGoQuoting() {
    let prompt = #"Final task of the project "Say \"hi\" to C:\\" (in the Claudio iOS app, ...). Your branch starts from main."#
    #expect(TaskDisplay.projectTitleInPrompt(prompt) == #"Say "hi" to C:\"#)
    #expect(TaskDisplay.projectTitleInPrompt("Do something else") == nil)
    #expect(TaskDisplay.projectTitleInPrompt(#"Final task of the project "unterminated"#) == nil)
}

@Test func deployTitleWithNothingToParseKeepsItsOwnTitle() {
    let task = deployTask(prompt: "Ship it.")
    #expect(TaskDisplay.title(for: task, projectTitle: nil) == "Integrate, deploy and notify")
}

@Test func normalTaskKeepsItsTitle() {
    let task = ClaudioTask(id: 1, app: "claudio", projectId: 3, kind: "task", title: "Build API", prompt: boilerplate)
    #expect(TaskDisplay.title(for: task, projectTitle: "Voice input") == "Build API")
    let untitled = ClaudioTask(id: 9, app: "claudio", title: "  ", prompt: "p")
    #expect(TaskDisplay.title(for: untitled, projectTitle: nil) == "Task #9")
}

@Test func subtitleSkipsTheBoilerplateLine() {
    let task = deployTask(prompt: boilerplate + "\n\n1. Run the app's tests and checks. Fix trivial breaks.")
    #expect(TaskDisplay.subtitle(for: task) == "Run the app's tests and checks.")
    #expect(TaskDisplay.subtitle(for: deployTask()) == nil)
}

@Test func doneTaskSubtitleIsTheSummarysFirstSentence() {
    let task = deployTask(status: "done", summary: "## Summary\n\nShipped build 42 to the phone. Tests pass.")
    #expect(TaskDisplay.subtitle(for: task) == "Shipped build 42 to the phone.")
    let plain = deployTask(status: "done", summary: "\nShipped build 42 to the phone. Tests pass.\nMore.")
    #expect(TaskDisplay.subtitle(for: plain) == "Shipped build 42 to the phone.")
}

@Test func summaryIsTruncatedToAbout120Characters() {
    let long = String(repeating: "word ", count: 60)
    let task = deployTask(status: "done", summary: long)
    let sub = try! #require(TaskDisplay.subtitle(for: task))
    #expect(sub.count <= TaskDisplay.subtitleLimit)
    #expect(sub.hasSuffix("word…"))
}

@Test func summaryIsIgnoredUntilTheTaskIsDone() {
    let task = ClaudioTask(id: 2, app: "claudio", title: "Fix login", prompt: "Make login retry on 401.",
                           status: "running", summary: "Half done")
    #expect(TaskDisplay.subtitle(for: task) == "Make login retry on 401.")
}

@Test func subtitleNeverRepeatsTheTitle() {
    let task = ClaudioTask(id: 3, app: "claudio", title: "Fix login", prompt: "Fix login.\nRetry on 401 instead of logging out.")
    #expect(TaskDisplay.subtitle(for: task) == "Retry on 401 instead of logging out.")
    let only = ClaudioTask(id: 4, app: "claudio", title: "Fix login", prompt: "fix login")
    #expect(TaskDisplay.subtitle(for: only) == nil)
    let done = deployTask(status: "done", summary: "Deploy: Voice input")
    #expect(TaskDisplay.subtitle(for: done, projectTitle: "Voice input") == nil)
}

@Test func projectNamePrefersTheTasksOwnProjectTitle() {
    let task = ClaudioTask(id: 1, app: "claudio", projectId: 3, projectTitle: "  Voice task sorting ", prompt: "p")
    #expect(TaskDisplay.projectName(for: task, fallback: "Old name") == "Voice task sorting")
}

@Test func projectNameFallsBackToTheStoresTitle() {
    let task = ClaudioTask(id: 1, app: "claudio", projectId: 3, prompt: "p")
    #expect(TaskDisplay.projectName(for: task, fallback: " Inbox badges\n") == "Inbox badges")
    let blank = ClaudioTask(id: 1, app: "claudio", projectId: 3, projectTitle: " \n ", prompt: "p")
    #expect(TaskDisplay.projectName(for: blank, fallback: "Inbox badges") == "Inbox badges")
}

@Test func projectNameIsNilWhenBlankOrMissing() {
    let task = ClaudioTask(id: 1, app: "claudio", prompt: "p")
    #expect(TaskDisplay.projectName(for: task, fallback: nil) == nil)
    #expect(TaskDisplay.projectName(for: task, fallback: "   ") == nil)
    let blank = ClaudioTask(id: 1, app: "claudio", projectTitle: "", prompt: "p")
    #expect(TaskDisplay.projectName(for: blank, fallback: "") == nil)
}

@Test func taskDecodesItsProjectTitle() throws {
    let base = #""id": 5, "app": "claudio", "title": "t", "prompt": "p", "status": "queued", "waiting_for_answer": false, "orchestrator_needed": false, "created_at": "2026-12-21T12:00:00Z""#
    let with = try JSON.decoder.decode(ClaudioTask.self, from: Data("{\(base), \"project_id\": 3, \"project_title\": \"Voice task sorting\"}".utf8))
    #expect(with.projectTitle == "Voice task sorting" && with.projectId == 3)
    let without = try JSON.decoder.decode(ClaudioTask.self, from: Data("{\(base)}".utf8))
    #expect(without.projectTitle == nil)
}

@Test func awaitingOrchestratorOnlyForUnplacedDraftsAndHolds() {
    func task(status: String, needed: Bool, project: Int64?, display: String? = nil) -> ClaudioTask {
        ClaudioTask(id: 1, app: "claudio", projectId: project, prompt: "p", status: status, orchestratorNeeded: needed, displayStatus: display)
    }
    #expect(TaskDisplay.isAwaitingOrchestrator(task(status: "draft", needed: true, project: nil)))
    #expect(TaskDisplay.isAwaitingOrchestrator(task(status: "on_hold", needed: true, project: nil, display: "draft")))
    #expect(!TaskDisplay.isAwaitingOrchestrator(task(status: "draft", needed: false, project: nil)))
    #expect(!TaskDisplay.isAwaitingOrchestrator(task(status: "draft", needed: true, project: 3)))
    #expect(!TaskDisplay.isAwaitingOrchestrator(task(status: "on_hold", needed: true, project: 3, display: "draft")))
    for status in ["queued", "running", "done", "failed", "cancelled", "needs_review"] {
        #expect(!TaskDisplay.isAwaitingOrchestrator(task(status: status, needed: true, project: nil)))
    }
}

@Test func swipeApproveOnlyWhenServerAllowsAndPlaced() {
    func task(
        status: String,
        display: String? = nil,
        needed: Bool = false,
        project: Int64? = 3,
        actions: [String]
    ) -> ClaudioTask {
        ClaudioTask(
            id: 1, app: "claudio", projectId: project, prompt: "p", status: status,
            orchestratorNeeded: needed, displayStatus: display,
            actions: actions.map { TaskAction(trigger: $0) }
        )
    }
    // An approvable draft: the server offers approve and the task is placed.
    #expect(TaskDisplay.canSwipeApprove(task(status: "draft", actions: ["approve", "cancel"])))
    // A held draft: the server offers release, not approve.
    #expect(!TaskDisplay.canSwipeApprove(task(status: "on_hold", display: "draft", actions: ["release", "cancel"])))
    // Awaiting the orchestrator: approve would race its placement, even if the server lists it.
    #expect(!TaskDisplay.canSwipeApprove(task(status: "draft", needed: true, project: nil, actions: ["approve", "cancel"])))
    // A draft whose actions lack approve.
    #expect(!TaskDisplay.canSwipeApprove(task(status: "draft", actions: ["cancel"])))
    #expect(!TaskDisplay.canSwipeApprove(task(status: "draft", actions: [])))
    // A running task.
    #expect(!TaskDisplay.canSwipeApprove(task(status: "running", actions: ["cancel"])))
}

@Test func inboxHeadingSeparatesProjectAndTitle() {
    let task = ClaudioTask(
        id: 12, app: "claudio", projectId: 3, projectTitle: "Tele playback",
        title: "Execute plan 6: downloads", prompt: "p"
    )
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Tele playback", title: "Execute plan 6: downloads")
    )

    let fromStore = ClaudioTask(id: 13, app: "claudio", projectId: 3, title: "Add a month picker", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: fromStore, projectTitle: "  Statistics by month ")
            == TaskDisplay.InboxHeading(project: "Statistics by month", title: "Add a month picker")
    )
}

@Test func inboxHeadingOmitsProjectWhenNoneIsKnown() {
    let task = ClaudioTask(id: 14, app: "claudio", title: "Shake the phone to report a bug", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Shake the phone to report a bug")
    )
    #expect(
        TaskDisplay.inboxHeading(for: task, projectTitle: "  ")
            == TaskDisplay.InboxHeading(project: nil, title: "Shake the phone to report a bug")
    )
}

@Test func inboxHeadingFormatsDeployTasksWithProjectOrFallsBackToOwnTitle() {
    let withTaskProject = ClaudioTask(
        id: 7, app: "media-server", projectId: 3, projectTitle: "Tele playback",
        kind: "deploy", title: "Integrate, deploy and notify", prompt: "Ship it."
    )
    #expect(
        TaskDisplay.inboxHeading(for: withTaskProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Tele playback", title: "Deploy")
    )

    let fromStore = deployTask(prompt: "Ship it.")
    #expect(
        TaskDisplay.inboxHeading(for: fromStore, projectTitle: "Voice input")
            == TaskDisplay.InboxHeading(project: "Voice input", title: "Deploy")
    )

    let fromPrompt = deployTask()
    #expect(
        TaskDisplay.inboxHeading(for: fromPrompt, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "App graph: follow-up button", title: "Deploy")
    )

    let noProject = deployTask(prompt: "Ship it.")
    #expect(
        TaskDisplay.inboxHeading(for: noProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Integrate, deploy and notify")
    )

    let untitledDeploy = ClaudioTask(
        id: 1244, app: "claudio", kind: "deploy", title: "  ", prompt: "Ship it."
    )
    #expect(
        TaskDisplay.inboxHeading(for: untitledDeploy, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Task #1244")
    )
}

@Test func inboxHeadingFallsBackToTaskNumberWhenTitleIsMissing() {
    let untitled = ClaudioTask(id: 1244, app: "claudio", title: " \n ", prompt: "p")
    #expect(
        TaskDisplay.inboxHeading(for: untitled, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: nil, title: "Task #1244")
    )

    let untitledInProject = ClaudioTask(
        id: 1244, app: "claudio", projectId: 3, projectTitle: "Alpha", title: "", prompt: "p"
    )
    #expect(
        TaskDisplay.inboxHeading(for: untitledInProject, projectTitle: nil)
            == TaskDisplay.InboxHeading(project: "Alpha", title: "Task #1244")
    )

    let missingTaskGroup = InboxTaskGroup(taskId: 99, task: nil, questions: [])
    #expect(
        TaskDisplay.inboxHeading(for: missingTaskGroup, projectTitle: "Ignored")
            == TaskDisplay.InboxHeading(project: nil, title: "Task #99")
    )
}
