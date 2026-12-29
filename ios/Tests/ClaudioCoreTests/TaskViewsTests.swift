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

@Test func mergingKeepsMaxViewedBeforeAndIgnoresNilOrZero() {
    let a = TaskViews(viewed: [1], baseline: 200, viewedBefore: 500)
    let b = TaskViews(viewed: [2], baseline: 100, viewedBefore: 800)
    #expect(a.merging(b) == TaskViews(viewed: [1, 2], baseline: 100, viewedBefore: 800))
    #expect(b.merging(a).viewedBefore == 800)
    #expect(TaskViews(viewedBefore: 0).merging(TaskViews(viewedBefore: nil)).viewedBefore == nil)
    #expect(TaskViews(viewedBefore: 0).merging(TaskViews(viewedBefore: 300)).viewedBefore == 300)
}

@Test func missingSendsViewedBeforeOnlyWhenStrictlyNewer() {
    let local = TaskViews(viewedBefore: 500)
    #expect(!local.isEmpty)
    #expect(local.missing(from: TaskViews()) == TaskViews(viewedBefore: 500))
    #expect(local.missing(from: TaskViews(viewedBefore: 400)) == TaskViews(viewedBefore: 500))
    #expect(local.missing(from: TaskViews(viewedBefore: 500)).isEmpty)
    #expect(local.missing(from: TaskViews(viewedBefore: 600)).isEmpty)
}

@Test func viewEventDecodesWithAndWithoutViewedBefore() throws {
    let withWatermark = try JSON.decoder.decode(
        ServerEvent.self,
        from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[],"viewed_before":1700000000}}"#.utf8)
    )
    #expect(withWatermark.taskViews == TaskViews(viewed: [4], viewedBefore: 1_700_000_000))

    let legacy = try JSON.decoder.decode(
        ServerEvent.self,
        from: Data(#"{"type":"task_views.updated","task_views":{"viewed":[4],"opened":[]}}"#.utf8)
    )
    #expect(legacy.taskViews == TaskViews(viewed: [4], viewedBefore: nil))

    let encoded = try JSON.encoder.encode(TaskViews(viewed: [4], viewedBefore: 1_700_000_000))
    let json = String(decoding: encoded, as: UTF8.self)
    #expect(json.contains(#""viewed_before":1700000000"#))
}
