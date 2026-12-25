import Foundation
import Testing
import ClaudioCore

@Suite struct PushTapTests {
    /// What the server sends for an agent's notification with a task and a link.
    private let both: [AnyHashable: Any] = ["event": "agent", "task_id": 867, "project_id": 12, "url": "https://files.chiq.me/a.html"]
    private let page = URL(string: "https://files.chiq.me/a.html")!
    private let tapped = "com.apple.UNNotificationDefaultActionIdentifier"

    @Test func tappingOpensTheLinkAndOpenTaskOpensTheTask() {
        #expect(PushPayload.tap(from: both, action: tapped) == .link(page))
        #expect(PushPayload.tap(from: both, action: "OPEN_TASK") == .screen(.taskDetail(867)))
    }

    @Test func aLinkWithNoTaskOpensTheLink() {
        let info: [AnyHashable: Any] = ["event": "agent", "url": "https://files.chiq.me/a.html"]
        #expect(PushPayload.tap(from: info, action: tapped) == .link(page))
        #expect(PushPayload.tap(from: info, action: "OPEN_LINK") == .link(page))
        #expect(PushPayload.tap(from: info, action: "OPEN_TASK") == nil)
    }

    @Test func aTaskWithNoLinkOpensItsDetailsAndNeitherOpensTheApp() {
        #expect(PushPayload.tap(from: ["event": "agent", "task_id": 867], action: tapped) == .screen(.taskDetail(867)))
        #expect(PushPayload.tap(from: ["event": "agent"], action: tapped) == nil)
    }

    @Test func anyEventWithALinkOpensIt() {
        let info: [AnyHashable: Any] = ["event": "project_done", "task_id": 3, "url": "itms-services://?action=download-manifest&url=https://files.chiq.me/m.plist"]
        guard case .link(let url) = PushPayload.tap(from: info, action: tapped) else {
            Issue.record("expected the install link")
            return
        }
        #expect(url.scheme == "itms-services")
        #expect(PushPayload.tap(from: info, action: "OPEN_TASK") == .screen(.taskDetail(3)))
    }

    @Test func readsTheAgentEvent() {
        #expect(PushPayload.taskEvent(from: both) == .agent)
    }

    @Test func otherPushesRouteAsBefore() {
        #expect(PushPayload.tap(from: ["question_id": 4], action: tapped) == .screen(.question(4)))
        #expect(PushPayload.tap(from: ["review_id": 5], action: tapped) == .screen(.review(5)))
    }

    @Test func aLinkTheAppWillNotOpenFallsBackToTheTask() {
        for bad in ["file:///etc/passwd", "tel:5551234", "https://", "not a link", ""] {
            #expect(PushPayload.tap(from: ["task_id": 1, "url": bad], action: tapped) == .screen(.taskDetail(1)), "\(bad)")
        }
    }

    @Test func categoriesMatchTheServerAndCarryTheirAction() {
        #expect(PushCategory.allCases.map(\.rawValue) == ["AGENT_LINK", "AGENT_LINK_TASK"])
        #expect(PushCategory.link.action == .openLink)
        #expect(PushCategory.link.actionTitle == "Open link")
        #expect(PushCategory.linkTask.action == .openTask)
        #expect(PushCategory.linkTask.actionTitle == "Open task")
        #expect(PushAction.openTask.rawValue == "OPEN_TASK")
        #expect(PushAction.openLink.rawValue == "OPEN_LINK")
    }
}
