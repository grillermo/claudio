import Foundation
import Testing
import ClaudioCore

private func task(_ id: Int64, _ title: String, status: String = "running", app: String = "claudio") -> ClaudioTask {
    ClaudioTask(id: id, app: app, title: title, prompt: "p", status: status)
}

@Test func anEmptyQueryShowsCommandsOnly() {
    let groups = Palette.groups(query: "", input: PaletteInput())
    #expect(groups.map(\.kind) == [.commands])
    #expect(groups[0].items.first?.target == .command(.newTask))
}

@Test func aQueryRanksCommandsAppsOpenTasksAndDoneTasks() {
    var input = PaletteInput()
    input.apps = ["claudio", "lumen-notes"]
    input.openTasks = [task(1, "Offline sync")]
    input.doneTasks = [task(2, "Plan offline cache", status: "done")]
    let groups = Palette.groups(query: "off", input: input)
    #expect(groups.map(\.kind) == [.tasks, .done])
    #expect(groups[0].items.map(\.target) == [.task(1)])
    #expect(groups[1].items.map(\.target) == [.task(2)])
}

@Test func appsMatchByName() {
    var input = PaletteInput()
    input.apps = ["claudio", "lumen-notes"]
    let groups = Palette.groups(query: "lumen", input: input)
    #expect(groups.first { $0.kind == .apps }?.items.map(\.target) == [.app("lumen-notes")])
}

@Test func doneTasksKeepTheServersOrder() {
    var input = PaletteInput()
    input.doneTasks = [task(5, "b sync", status: "done"), task(6, "sync a", status: "done")]
    let done = Palette.groups(query: "sync", input: input).first { $0.kind == .done }!
    #expect(done.items.map(\.target) == [.task(5), .task(6)])
}

@Test func commandsMatchTheirTitleAndKeywords() {
    let groups = Palette.groups(query: "prefs", input: PaletteInput())
    #expect(groups.first?.items.first?.target == .command(.settings))
}

@Test func eachGroupShowsAtMostTheLimit() {
    var input = PaletteInput()
    input.openTasks = (1...20).map { task(Int64($0), "sync \($0)") }
    let tasks = Palette.groups(query: "sync", input: input).first { $0.kind == .tasks }!
    #expect(tasks.items.count == Palette.perGroupLimit)
    #expect(tasks.items.first?.target == .task(1))
}

@Test func aMatchOnlyInTheAppStillCountsButHighlightsNothing() {
    var input = PaletteInput()
    input.openTasks = [task(3, "Fix the build", app: "lumen-notes")]
    let tasks = Palette.groups(query: "lumen", input: input).first { $0.kind == .tasks }!
    #expect(tasks.items.map(\.target) == [.task(3)])
    #expect(tasks.items[0].ranges.isEmpty)
}

@Test func doneTasksAreNotCappedSoTheirLastRowCanLoadTheNextPage() {
    var input = PaletteInput()
    input.doneTasks = (1...30).map { task(Int64($0), "sync \($0)", status: "done") }
    let done = Palette.groups(query: "sync", input: input).first { $0.kind == .done }!
    #expect(done.items.count == 30)
}

@Test func cardsQueueAndLoopsCommandsCarryUpdatedShortcuts() {
    #expect(PaletteCommand.cards.shortcut == "⌘4")
    #expect(PaletteCommand.queue.shortcut == "⌘5")
    #expect(PaletteCommand.loops.shortcut == "⌘6")
    let groups = Palette.groups(query: "loops", input: PaletteInput())
    #expect(groups.first?.items.first?.target == .command(.loops))
}
