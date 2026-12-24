import Foundation
import Testing
import ClaudioCore

private func question(answer: Answer? = nil) -> Question {
    Question(id: 1, sessionId: "s", machine: "pc", cwd: "/c", app: "a", question: "Which?", header: "H",
             options: [Option(label: "Red", description: nil), Option(label: "Blue", description: nil)],
             multiSelect: false, summary: "", attention: "silent", status: answer == nil ? "open" : "answered",
             stale: false, answer: answer, createdAt: .now, answeredAt: nil)
}

private func draft(_ selected: Set<String> = [], note: String = "", text: String = "") -> AnswerDraft {
    var d = AnswerDraft()
    d.selected = selected
    d.note = note
    d.text = text
    return d
}

/// Q2: another device answered while this one was typing.
@Test func anAnswerFromElsewhereLeavesMyTextToCopy() {
    let theirs = Answer(selected: ["Red"], note: nil, text: nil, source: "app")
    #expect(draft(["Blue"], note: "darker").unsent(for: question(answer: theirs)) == "Blue\n\ndarker")
    #expect(draft().unsent(for: question(answer: theirs)) == nil)
}

/// Q3: the server saved my answer and the reply was lost.
@Test func myOwnStoredAnswerCountsAsSent() {
    let stored = Answer(selected: ["Blue"], note: "darker", text: "", source: "app")
    #expect(draft(["Blue"], note: " darker ").unsent(for: question(answer: stored)) == nil)
}

/// E4: the draft is kept on the device.
@Test func anAnswerDraftSurvivesARestart() {
    var kept = KeptDrafts<AnswerDraft>()
    kept.keep(draft(["Blue"], text: "why"), for: 1)
    #expect(KeptDrafts<AnswerDraft>.decode(kept.encoded())[1] == draft(["Blue"], text: "why"))
}

/// A screen that has nothing typed (or has not loaded the kept draft yet) keeps nothing, so it
/// can't erase what is kept.
@Test func onlyADraftWithSomethingInItIsKept() {
    #expect(draft().kept == nil)
    #expect(draft(note: " \n", text: " ").kept == nil)
    #expect(draft(["Blue"]).kept == draft(["Blue"]))
    #expect(draft(note: "darker").kept == draft(note: "darker"))
    #expect(draft(text: "why").kept == draft(text: "why"))

    var kept = KeptDrafts<AnswerDraft>()
    kept.keep(draft(["Blue"]), for: 1)
    kept.update(from: draft().kept, to: draft().kept, for: 1)
    #expect(kept[1] == draft(["Blue"]))
    kept.update(from: draft(["Blue"]).kept, to: draft().kept, for: 1)
    #expect(kept[1] == nil)
}
