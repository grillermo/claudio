import Foundation
import Testing
import ClaudioCore

private func task(_ title: String, _ prompt: String, revision: Int64? = 1) -> ClaudioTask {
    ClaudioTask(id: 1, app: "claudio", title: title, prompt: prompt, revision: revision)
}

/// T1: B types a title while A saves a new prompt.
@Test func anEditOfOneFieldFollowsTheOther() {
    var edit = TaskEdit(task("old", "prompt"))
    edit.title = " new "
    let theirs = task("old", "their prompt", revision: 2)
    edit.follow(theirs)
    #expect(edit.prompt == "their prompt")
    #expect(edit.conflicts(with: theirs).isEmpty)
    #expect(edit.request == UpdateTaskRequest(title: "new", prompt: nil, baseRevision: 2))
}

@Test func theSameFieldChangedTwiceIsAConflict() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let theirs = task("t", "theirs", revision: 2)
    edit.follow(theirs)
    #expect(edit.prompt == "mine")
    #expect(edit.conflicts(with: theirs).map(\.field) == [.prompt])
    #expect(edit.conflicts(with: theirs).map(\.theirs) == ["theirs"])
    #expect(!edit.canSave(over: theirs))
    #expect(edit.request.baseRevision == 1)

    var keep = edit
    keep.resolve(.prompt, with: theirs, keepMine: true)
    #expect(keep.canSave(over: theirs))
    #expect(keep.request == UpdateTaskRequest(prompt: "mine", baseRevision: 2))

    edit.resolve(.prompt, with: theirs, keepMine: false)
    #expect(edit.prompt == "theirs")
    #expect(!edit.hasChanges)
}

@Test func theSameTextOnBothSidesIsNoConflict() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "same"
    let theirs = task("t", "same", revision: 2)
    edit.follow(theirs)
    #expect(!edit.hasChanges)
}

@Test func textTypedDuringASaveStaysUnsaved() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "one"
    let sent = edit.request
    edit.prompt = "one two"
    edit.saved(sent, as: task("t", "one", revision: 2))
    #expect(edit.request == UpdateTaskRequest(prompt: "one two", baseRevision: 2))
}

/// T1, with the other title arriving first in the save's own reply.
@Test func aSaveDoesNotTakeBackAFieldItDidNotSend() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let sent = edit.request
    edit.saved(sent, as: task("their title", "mine", revision: 3))
    #expect(edit.title == "their title")
    #expect(!edit.hasChanges)
}

@Test func aFieldTypedDuringASaveStillConflicts() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let sent = edit.request
    edit.title = "my title"
    let reply = task("their title", "mine", revision: 3)
    edit.saved(sent, as: reply)
    #expect(edit.conflicts(with: reply).map(\.field) == [.title])
    #expect(edit.title == "my title")
}

@Test func anEmptyPromptOrNoChangeCannotBeSaved() {
    let t = task("t ", "prompt\n")
    var edit = TaskEdit(t)
    #expect(!edit.hasChanges)
    edit.prompt = "  "
    #expect(!edit.canSave(over: t))
}

/// A server from before revisions sends none, and gets none back.
@Test func revisionIsOptional() throws {
    var edit = TaskEdit(task("t", "p", revision: nil))
    edit.title = "x"
    let body = String(decoding: try JSON.encoder.encode(edit.request), as: UTF8.self)
    #expect(body == #"{"title":"x"}"#)
}

/// E1 and E4: the text comes back with the version it started from, also in a new process.
@Test func keptEditsSurviveARestart() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    var kept = KeptDrafts<TaskEdit>()
    kept.keep(edit, for: 7)
    let restored = KeptDrafts<TaskEdit>.decode(kept.encoded())
    #expect(restored[7] == edit)
    #expect(restored[7]?.conflicts(with: task("t", "theirs", revision: 2)).count == 1)
    #expect(restored[7]?.unsavedText == "mine")
    #expect(restored[8] == nil)
}

@Test func keptDraftsDropTheOldestAndJunk() {
    var kept = KeptDrafts<String>()
    for id in 1...4 { kept.keep("\(id)", for: Int64(id), cap: 3) }
    kept.keep("2 again", for: 2, cap: 3)
    kept.keep("5", for: 5, cap: 3)
    #expect((1...5).map { kept[$0] } == [nil, "2 again", nil, "4", "5"])
    kept.keep(nil, for: 4)
    #expect(kept[4] == nil)
    #expect(KeptDrafts<String>.decode(Data("junk".utf8)) == KeptDrafts())
}
