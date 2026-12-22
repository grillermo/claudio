import Foundation
import Testing
import ClaudioCore

private func question(status: String, header: String = "Task rows") -> Question {
    Question(id: 9, sessionId: "s1", machine: "pc", cwd: "/c/claudio", app: "claudio", question: "Q?",
             header: header, options: [], multiSelect: false, summary: "", attention: "silent",
             status: status, stale: false, answer: status == "open" ? nil : Answer(selected: nil, note: nil, text: "yes", source: "app"),
             createdAt: Date(), answeredAt: status == "open" ? nil : Date())
}

@Test func onlyAnsweredQuestionsCanBeDeleted() {
    #expect(QuestionDeletion.canDelete(question(status: "answered")))
    #expect(!QuestionDeletion.canDelete(question(status: "open")))
}

@Test func questionDeletedEventIsADeletion() {
    let q = question(status: "answered")
    #expect(QuestionDeletion.isDeletion(ServerEvent(type: "question.deleted", question: q)))
    #expect(!QuestionDeletion.isDeletion(ServerEvent(type: "question.updated", question: q)))
    #expect(!QuestionDeletion.isDeletion(ServerEvent(type: "question.deleted")))
}

@Test func confirmTitleNamesTheQuestion() {
    #expect(QuestionDeletion.confirmTitle(question(status: "answered")) == "Delete “Task rows”?")
    #expect(QuestionDeletion.confirmTitle(question(status: "answered", header: "")) == "Delete this question?")
}

@Test func questionRoute() throws {
    let base = try #require(URL(string: "http://192.168.1.1:4610"))
    #expect(APIRoutes.question(base, id: 9).absoluteString == "http://192.168.1.1:4610/api/questions/9")
}
