import Foundation
import Testing
import ClaudioCore

private func open(_ id: Int64, _ text: String) -> Question {
    Question(id: id, sessionId: "s\(id)", machine: "pc", cwd: "/c/claudio", app: "claudio",
             question: text, header: "H", options: [], multiSelect: false, summary: "",
             attention: "silent", status: "open", stale: false, answer: nil,
             createdAt: Date(timeIntervalSince1970: 1), answeredAt: nil)
}

@Test func runningLineCountsRunningTasksAcrossApps() {
    #expect(MenuBarSummary.runningLine(apps: []) == "No tasks running")
    #expect(MenuBarSummary.runningLine(apps: [AppSummary(app: "a", running: 1)]) == "1 task running")
    #expect(MenuBarSummary.runningLine(apps: [AppSummary(app: "a", running: 2), AppSummary(app: "b", queued: 4, running: 1)])
        == "3 tasks running")
}

@Test func questionTitleIsOneShortLine() {
    #expect(MenuBarSummary.questionTitle(open(1, "Ship it?")) == "Ship it?")
    #expect(MenuBarSummary.questionTitle(open(1, "  Which\n\n  branch   should I use?  ")) == "Which branch should I use?")
    let long = String(repeating: "word ", count: 20)
    let title = MenuBarSummary.questionTitle(open(1, long), limit: 20)
    #expect(title.count == 20)
    #expect(title.hasSuffix("…"))
    #expect(!title.dropLast().hasSuffix(" "))
}

@Test func menuListsTheFirstFiveOpenQuestions() {
    let qs = (1...7).map { open(Int64($0), "Q\($0)?") }
    #expect(MenuBarSummary.questions(qs).map(\.id) == [1, 2, 3, 4, 5])
    #expect(MenuBarSummary.moreQuestionsLine(qs) == "2 more in the Inbox")
    #expect(MenuBarSummary.moreQuestionsLine(Array(qs.prefix(5))) == nil)
}

@Test func statusIconFillsWhenSomethingWaits() {
    #expect(MenuBarSummary.symbol(badgeCount: 0) == "tray")
    #expect(MenuBarSummary.symbol(badgeCount: 3) == "tray.full.fill")
}
