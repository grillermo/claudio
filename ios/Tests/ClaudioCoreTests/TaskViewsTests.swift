import Foundation
import Testing
import ClaudioCore

@Test func aTaskReadOnTheMacIsReadOnThePhone() {
    let phone = TaskViews(viewed: [1, 2], opened: [1], baseline: 200)
    let server = TaskViews(viewed: [2, 3], opened: [3], baseline: 100)
    #expect(phone.merging(server) == TaskViews(viewed: [1, 2, 3], opened: [1, 3], baseline: 100))
}

/// Marks made offline, and the ones from before the server kept any.
@Test func onlyWhatTheServerLacksIsSent() {
    let phone = TaskViews(viewed: [1, 2], opened: [1], baseline: 200)
    #expect(phone.missing(from: TaskViews()) == phone)
    #expect(phone.missing(from: TaskViews(viewed: [1, 2], opened: [1], baseline: 100)).isEmpty)
    #expect(phone.missing(from: TaskViews(viewed: [1], baseline: 200)) == TaskViews(viewed: [2], opened: [1]))
}

/// Marks older than the server's page would otherwise be sent on every connection.
@Test func marksOlderThanTheServersPageAreNotSent() {
    let full = TaskViews(viewed: Array(1001...3000))
    #expect(TaskViews(viewed: [5, 3001]).missing(from: full).viewed == [3001])
}

@Test func theViewEventDecodes() throws {
    let e = try JSON.decoder.decode(ServerEvent.self, from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[]}}"#.utf8))
    #expect(e.taskViews == TaskViews(viewed: [4]))
}
