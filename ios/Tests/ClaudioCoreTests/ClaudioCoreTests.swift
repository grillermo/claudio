import Foundation
import Testing
import ClaudioCore

@Test func decodesServerQuestion() throws {
    let json = """
    {"id":3,"session_id":"ab","machine":"pc","cwd":"/home/u/c/claudio","app":"claudio",
     "question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue","description":"calm"}],
     "multi_select":false,"summary":"s","attention":"silent","status":"answered","stale":false,
     "answer":{"selected":["Blue"],"source":"terminal"},
     "created_at":"2026-12-20T12:00:00.123456789-06:00","answered_at":"2026-12-20T12:05:00Z"}
    """
    let q = try JSON.decoder.decode(Question.self, from: Data(json.utf8))
    #expect(q.label == "claudio · pc")
    #expect(q.answer?.selected == ["Blue"])
    #expect(q.options[1].description == "calm")
    #expect(q.answeredAt != nil)
}

@Test func singleSelectReplacesChoice() {
    var d = AnswerDraft()
    d.toggle("Red", multiSelect: false)
    d.toggle("Blue", multiSelect: false)
    #expect(d.selected == ["Blue"])
}

@Test func multiSelectKeepsCardOrderAndTrims() {
    let q = Question(id: 1, sessionId: "s", machine: "pc", cwd: "/c/x", app: "x", question: "?", header: "H",
                     options: [.init(label: "S"), .init(label: "M"), .init(label: "L")], multiSelect: true,
                     summary: "", attention: "silent", status: "open", stale: false, answer: nil,
                     createdAt: .now, answeredAt: nil)
    var d = AnswerDraft()
    d.toggle("L", multiSelect: true)
    d.toggle("S", multiSelect: true)
    d.note = "  "
    let a = d.answer(for: q)
    #expect(a.selected == ["S", "L"])
    #expect(a.note == nil)
    #expect(a.source == "app")
}

@Test func needsAnOptionOrText() {
    var d = AnswerDraft()
    #expect(!d.canSend)
    d.text = "   "
    #expect(!d.canSend)
    d.text = "green"
    #expect(d.canSend)
}

@Test func singleChoiceTapSendsWithNoteAndText() {
    var d = AnswerDraft()
    d.selected = ["Red"]
    d.note = "n"
    d.text = "t"
    var expected = d
    expected.selected = ["Blue"]
    #expect(d.tapping("Blue", multiSelect: false, sending: false, dictating: false) == .send(expected))
}

@Test func retapAfterFailedSendRetries() {
    var d = AnswerDraft()
    d.selected = ["Red"]
    #expect(d.tapping("Red", multiSelect: false, sending: false, dictating: false) == .send(d))
}

@Test func multipleChoiceTapOnlyToggles() {
    var one = AnswerDraft()
    one.selected = ["Red"]
    var two = AnswerDraft()
    two.selected = ["Red", "Blue"]
    #expect(one.tapping("Blue", multiSelect: true, sending: false, dictating: false) == .select(two))
    #expect(two.tapping("Blue", multiSelect: true, sending: false, dictating: false) == .select(one))
    #expect(one.tapping("Blue", multiSelect: true, sending: false, dictating: true) == .select(two))
}

@Test(arguments: [false, true]) func tapWhileSendingIsIgnored(multiSelect: Bool) {
    #expect(AnswerDraft().tapping("Red", multiSelect: multiSelect, sending: true, dictating: false) == .ignore)
}

@Test func singleChoiceTapWaitsForDictation() {
    #expect(AnswerDraft().tapping("Red", multiSelect: false, sending: false, dictating: true) == .ignore)
}

@Test func encodesAnswerSnakeCase() throws {
    let data = try JSON.encoder.encode(Answer(selected: ["A"], note: nil, text: nil, source: "app"))
    let s = String(decoding: data, as: UTF8.self)
    #expect(s.contains("\"selected\""))
    #expect(!s.contains("note"))
}
