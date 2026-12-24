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
    let sent = edit.request(over: theirs)
    #expect(sent == UpdateTaskRequest(title: "new", prompt: nil, baseRevision: 2))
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
    let early = edit.request(over: theirs)
    #expect(early.baseRevision == 1)

    var keep = edit
    keep.resolve(.prompt, with: theirs, keepMine: true)
    #expect(keep.canSave(over: theirs))
    let kept = keep.request(over: theirs)
    #expect(kept == UpdateTaskRequest(prompt: "mine", baseRevision: 2))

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
    let sent = edit.request(over: task("t", "prompt"))
    edit.prompt = "one two"
    let reply = task("t", "one", revision: 2)
    edit.saved(sent, as: reply)
    let next = edit.request(over: reply)
    #expect(next == UpdateTaskRequest(prompt: "one two", baseRevision: 2))
}

/// T1, with the other title arriving first in the save's own reply.
@Test func aSaveDoesNotTakeBackAFieldItDidNotSend() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let sent = edit.request(over: task("t", "prompt"))
    edit.saved(sent, as: task("their title", "mine", revision: 3))
    #expect(edit.title == "their title")
    #expect(!edit.hasChanges)
}

@Test func aFieldTypedDuringASaveStillConflicts() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let sent = edit.request(over: task("t", "prompt"))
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

/// Using their prompt must not mark their title, typed back to the old one, as seen.
@Test func resolvingOneFieldFollowsTheUnchangedOther() {
    var edit = TaskEdit(task("T0", "P0"))
    edit.title = "mine"
    edit.prompt = "mine"
    let theirs = task("T1", "P1", revision: 2)
    edit.follow(theirs)
    edit.title = "T0"
    edit.resolve(.prompt, with: theirs, keepMine: false)
    #expect(edit.title == "T1")
    #expect(!edit.hasChanges)
}

@Test(arguments: [true, false]) func twoConflictsAreResolvedOneAtATime(keepTitle: Bool) {
    var edit = TaskEdit(task("T0", "P0"))
    edit.title = "my title"
    edit.prompt = "my prompt"
    let theirs = task("T1", "P1", revision: 2)
    edit.follow(theirs)
    #expect(edit.conflicts(with: theirs).map(\.field) == [.title, .prompt])

    edit.resolve(.title, with: theirs, keepMine: keepTitle)
    #expect(edit.title == (keepTitle ? "my title" : "T1"))
    #expect(edit.conflicts(with: theirs).map(\.field) == [.prompt])
    #expect(!edit.canSave(over: theirs))

    edit.resolve(.prompt, with: theirs, keepMine: true)
    #expect(edit.canSave(over: theirs))
    let sent = edit.request(over: theirs)
    #expect(sent == UpdateTaskRequest(title: keepTitle ? "my title" : nil, prompt: "my prompt", baseRevision: 2))
}

@Test func aTaskUpdateKeepsTheSpaceJustTyped() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.title = "t "
    edit.prompt = "prompt\n"
    edit.follow(task("t", "prompt", revision: 2))
    #expect(edit.title == "t ")
    #expect(edit.prompt == "prompt\n")
}

@Test func typingTheirTextEndsTheConflictAtTheirRevision() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let theirs = task("t", "theirs", revision: 2)
    edit.follow(theirs)
    edit.prompt = "theirs"
    edit.title = "new"
    let sent = edit.request(over: theirs)
    #expect(sent == UpdateTaskRequest(title: "new", baseRevision: 2))
}

@Test func typingTheOldTextBackEndsTheConflictAtTheirRevision() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.prompt = "mine"
    let theirs = task("t", "theirs", revision: 2)
    edit.follow(theirs)
    edit.prompt = "prompt"
    edit.title = "new"
    let sent = edit.request(over: theirs)
    #expect(sent == UpdateTaskRequest(title: "new", baseRevision: 2))
    #expect(edit.prompt == "theirs")
}

@Test func conflictsAreFoundAndResolvedWithoutRevisions() {
    var edit = TaskEdit(task("t", "prompt", revision: nil))
    edit.prompt = "mine"
    let theirs = task("t", "theirs", revision: nil)
    edit.follow(theirs)
    #expect(edit.conflicts(with: theirs).map(\.field) == [.prompt])
    edit.resolve(.prompt, with: theirs, keepMine: true)
    #expect(edit.canSave(over: theirs))
    let sent = edit.request(over: theirs)
    #expect(sent == UpdateTaskRequest(prompt: "mine"))
}

@Test func unsavedTextHoldsEveryChangedField() {
    var edit = TaskEdit(task("t", "prompt"))
    edit.title = " my title "
    edit.prompt = "my prompt\n"
    #expect(edit.unsavedText == "my title\n\nmy prompt")
}

/// A server from before revisions sends none, and gets none back.
@Test func revisionIsOptional() throws {
    let t = task("t", "p", revision: nil)
    var edit = TaskEdit(t)
    edit.title = "x"
    let sent = edit.request(over: t)
    let body = String(decoding: try JSON.encoder.encode(sent), as: UTF8.self)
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

/// Two screens on one task share one kept entry: a screen only forgets the text it kept itself.
@Test func aScreenForgetsOnlyTheTextItKeptItself() {
    var kept = KeptDrafts<String>()
    kept.update(from: nil, to: "typed in A", for: 1)
    // B has no changes and follows a new revision.
    kept.update(from: nil, to: nil, for: 1)
    #expect(kept[1] == "typed in A")
    // B had other text of its own, which A's has replaced; B cancels.
    kept.update(from: "typed in B", to: nil, for: 1)
    #expect(kept[1] == "typed in A")
    // A types on, then saves, cancels or reverts.
    kept.update(from: "typed in A", to: "typed in A more", for: 1)
    #expect(kept[1] == "typed in A more")
    kept.update(from: "typed in A more", to: nil, for: 1)
    #expect(kept[1] == nil)
}
