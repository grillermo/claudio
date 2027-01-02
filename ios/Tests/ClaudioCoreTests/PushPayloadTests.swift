import Foundation
import Testing
import ClaudioCore

@Suite struct PushPayloadTests {
    @Test func parsesQuestionIDFromIntAndInt64AndNSNumber() {
        #expect(PushPayload.questionID(from: ["question_id": 42]) == 42)
        #expect(PushPayload.questionID(from: ["question_id": Int64(99)]) == 99)
        #expect(PushPayload.questionID(from: ["question_id": NSNumber(value: 7)]) == 7)
        #expect(PushPayload.questionID(from: ["question_id": "12"]) == 12)
        #expect(PushPayload.questionID(from: [:]) == nil)
        #expect(PushPayload.questionID(from: ["question_id": "nope"]) == nil)
    }

    @Test func formatsDeviceTokenHexLowercase() {
        let data = Data([0x0A, 0xBC, 0x00, 0xFF])
        #expect(PushPayload.hexToken(from: data) == "0abc00ff")
    }

    @Test func encodesDeviceRegistration() throws {
        let reg = DeviceRegistration(token: "0abc00ff", environment: "production", platform: "ios")
        let data = try JSON.encoder.encode(reg)
        let s = String(decoding: data, as: UTF8.self)
        #expect(s.contains("\"token\":\"0abc00ff\""))
        #expect(s.contains("\"environment\":\"production\""))
        #expect(s.contains("\"platform\":\"ios\""))
    }

    @Test func parsesTaskPushFields() {
        let info: [AnyHashable: Any] = ["task_id": 15, "project_id": NSNumber(value: 7), "event": "merge_failed"]
        #expect(PushPayload.taskID(from: info) == 15)
        #expect(PushPayload.projectID(from: info) == 7)
        #expect(PushPayload.taskEvent(from: info) == .mergeFailed)
        #expect(PushPayload.taskEvent(from: ["event": "bogus"]) == nil)
        #expect(PushPayload.taskEvent(from: [:]) == nil)
    }

    @Test func targetsQuestionTaskOrProject() {
        #expect(PushPayload.target(from: ["question_id": 42]) == .question(42))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "needs_review"]) == .task(15))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "merge_failed"]) == .task(15))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "task_done"]) == .task(15))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "project_done"]) == .project(7))
        #expect(PushPayload.target(from: ["task_id": 15, "event": "project_done"]) == .task(15))
        #expect(PushPayload.target(from: ["aps": ["badge": 3]]) == nil)
    }

    @Test func parsesTaskDoneEvent() {
        #expect(PushPayload.taskEvent(from: ["event": "task_done"]) == .taskDone)
    }

    @Test func routesQuestionAndTaskPushes() {
        #expect(PushPayload.route(from: ["question_id": 42]) == .question(42))
        #expect(PushPayload.route(from: ["question_id": 42, "task_id": 15]) == .question(42))
        #expect(PushPayload.route(from: ["task_id": 15, "event": "task_done"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["task_id": 15, "project_id": 7, "event": "task_done"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["task_id": 15, "project_id": 7, "event": "project_done"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["task_id": 15, "event": "needs_review"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["task_id": 15, "event": "merge_failed"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["task_id": 15, "event": "future_event"]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["aps": ["badge": 3]]) == nil)
    }

    @Test func settingsAndAppsAreNotBottomTabs() {
        // Settings and Orchestrator Queue open from the three-dot menu; Apps was removed from the tab bar.
        #expect(AppTab.allCases == [.newTask, .cards, .tasks, .loops])
    }

    @Test func tasksHasThreeSubtabsStartingWithTheInbox() {
        #expect(TasksSubtab.allCases == [.inbox, .queued, .completed])
        #expect(TasksSubtab.allCases.map(\.title) == ["Inbox", "Queued", "Completed"])
    }

    @Test func loopsComesRightAfterTasks() throws {
        let tabs = AppTab.allCases
        let tasks = try #require(tabs.firstIndex(of: .tasks))
        #expect(tabs[tabs.index(after: tasks)] == .loops)
    }

    @Test func onlyNewTaskIsAnActionItem() {
        #expect(AppTab.allCases.filter(\.isAction) == [.newTask])
    }

    @Test func tappingNewTaskPresentsTheSheetAndKeepsTheSelectedTab() {
        for current in [AppTab.cards, .tasks, .loops] {
            let result = AppTab.selecting(.newTask, from: current)
            #expect(result.selection == current)
            #expect(result.presentsNewTask)
        }
    }

    @Test func tappingARealTabSelectsItWithoutTheSheet() {
        for tapped in [AppTab.cards, .tasks, .loops] {
            let result = AppTab.selecting(tapped, from: .tasks)
            #expect(result.selection == tapped)
            #expect(!result.presentsNewTask)
        }
    }

    @Test func anActionItemNeverStaysSelected() {
        let result = AppTab.selecting(.newTask, from: .newTask)
        #expect(result.selection == .tasks)
        #expect(result.presentsNewTask)
    }

    @Test func questionPushesOpenInInboxAndTaskPushesInCompleted() {
        let tab = { (info: [AnyHashable: Any]) in
            PushPayload.route(from: info).map { PushDestination.resolve($0, question: nil, review: nil).subtab }
        }
        #expect(tab(["question_id": 42, "task_id": 15]) == .inbox)
        #expect(tab(["task_id": 15, "event": "task_done"]) == .completed)
        #expect(tab(["task_id": 15, "project_id": 7, "event": "project_done"]) == .completed)
        #expect(tab(["task_id": 15, "event": "needs_review"]) == .completed)
        #expect(tab(["aps": ["badge": 3]]) == nil)
    }

    @Test func parsesReviewIDFromEveryNumberShape() {
        #expect(PushPayload.reviewID(from: ["review_id": 42]) == 42)
        #expect(PushPayload.reviewID(from: ["review_id": Int64(9)]) == 9)
        #expect(PushPayload.reviewID(from: ["review_id": NSNumber(value: 5)]) == 5)
        #expect(PushPayload.reviewID(from: ["review_id": "12"]) == 12)
        #expect(PushPayload.reviewID(from: [:]) == nil)
        #expect(PushPayload.reviewID(from: ["review_id": "nope"]) == nil)
    }

    @Test func reviewPushRoutesToTheReview() {
        let created: [AnyHashable: Any] = ["review_id": 42, "version": 1, "event": "review_created"]
        let revised: [AnyHashable: Any] = ["review_id": 43, "version": 2, "event": "review_revised"]
        #expect(PushPayload.route(from: created) == .review(42))
        #expect(PushPayload.route(from: revised) == .review(43))
        #expect(PushPayload.target(from: created) == .review(42))
    }

    @Test func reviewWinsOverQuestionAndTaskKeys() {
        let info: [AnyHashable: Any] = ["review_id": 42, "question_id": 1, "task_id": 2]
        #expect(PushPayload.route(from: info) == .review(42))
    }

    @Test func existingRoutesAreUnchanged() {
        #expect(PushPayload.route(from: ["question_id": 42]) == .question(42))
        #expect(PushPayload.route(from: ["task_id": 15]) == .taskDetail(15))
        #expect(PushPayload.route(from: ["aps": ["badge": 3]]) == nil)
    }

    @Test func unknownReviewPushesOpenInTheInbox() {
        #expect(PushDestination.resolve(.review(42), question: nil, review: nil).subtab == .inbox)
        #expect(InboxRoute.review(42) == InboxRoute.review(42))
    }

    @Test func openingGraphAppendsToInboxPathAndReplacesTopGraph() {
        #expect(InboxRoute.path([], openingGraph: "claudio") == [.appGraph("claudio")])
        #expect(
            InboxRoute.path([.taskDetail(7)], openingGraph: "claudio")
                == [.taskDetail(7), .appGraph("claudio")]
        )
        #expect(
            InboxRoute.path([.taskDetail(7), .appGraph("claudio")], openingGraph: "claudio")
                == [.taskDetail(7), .appGraph("claudio")]
        )
        #expect(
            InboxRoute.path([.taskDetail(7), .appGraph("claudio")], openingGraph: "vvterm")
                == [.taskDetail(7), .appGraph("vvterm")]
        )
        #expect(InboxRoute.appGraph("claudio").taskID == nil)
    }

    @Test func openingGraphAppendsToLoopsPathAndReplacesTopGraph() {
        #expect(LoopsRoute.path([], openingGraph: "claudio") == [.appGraph("claudio")])
        #expect(
            LoopsRoute.path([.loop("nightly"), .task(7)], openingGraph: "claudio")
                == [.loop("nightly"), .task(7), .appGraph("claudio")]
        )
        #expect(
            LoopsRoute.path([.loop("nightly"), .task(7), .appGraph("claudio")], openingGraph: "claudio")
                == [.loop("nightly"), .task(7), .appGraph("claudio")]
        )
        #expect(
            LoopsRoute.path([.loop("nightly"), .appGraph("claudio")], openingGraph: "vvterm")
                == [.loop("nightly"), .appGraph("vvterm")]
        )
    }
}
