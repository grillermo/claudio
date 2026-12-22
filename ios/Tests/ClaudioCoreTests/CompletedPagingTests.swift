import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, at seconds: Double?, status: String = "done") -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", title: "T\(id)", prompt: "p", status: status,
                completedAt: seconds.map { Date(timeIntervalSince1970: $0) })
}

private func loadedFeed(_ tasks: [ClaudioTask], hasMore: Bool = true) -> CompletedFeed {
    var f = CompletedFeed()
    f.tasks = tasks
    f.loaded = true
    f.hasMore = hasMore
    return f
}

@Test func doneTasksPageRouteCarriesStatusLimitAndCursor() {
    let base = URL(string: "http://192.168.1.1:4610")!
    #expect(APIRoutes.doneTasksPage(base, limit: 20, before: nil).absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=20")
    #expect(APIRoutes.doneTasksPage(base, limit: 20, before: "1766232000000:42").absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=20&before=1766232000000:42")
}

@Test func pageResponseDecodesAPageOrAnOldServersPlainList() throws {
    let page = Data(#"{"tasks":[{"id":3,"app":"a","kind":"task","title":"t","prompt":"p","status":"done","waiting_for_answer":false,"orchestrator_needed":false,"created_at":"2026-12-20T12:00:00Z","completed_at":"2026-12-20T13:00:00.5Z"}],"next_cursor":"1797771600500:3","has_more":true}"#.utf8)
    guard case .page(let p) = try TaskPageResponse.decode(page) else {
        Issue.record("want a page"); return
    }
    #expect(p.tasks.map(\.id) == [3])
    #expect(p.nextCursor == "1797771600500:3")
    #expect(p.hasMore)
    #expect(CompletedPaging.cursor(after: p.tasks[0]) == "1797771600500:3")

    let legacy = Data("[]".utf8)
    #expect(try TaskPageResponse.decode(legacy) == .legacy([]))
}

@Test func mergeDedupesByIdKeepsTheNewCopyAndOrdersNewestFirst() {
    let list = [done(5, at: 500), done(4, at: 400)]
    var updated = done(4, at: 400)
    updated.summary = "fresh"
    let page = [updated, done(3, at: 300), done(2, at: 400), done(9, at: nil), done(8, at: 50, status: "running")]
    let merged = CompletedPaging.merge(list, with: page)
    // Tie at 400 broken by id descending; a missing completed_at sorts last; non-done dropped.
    #expect(merged.map(\.id) == [5, 4, 2, 3, 9])
    #expect(merged.first { $0.id == 4 }?.summary == "fresh")
}

@Test func nextCursorPrefersTheServersAndFallsBackToTheOldestTask() {
    let list = [done(5, at: 2), done(4, at: 1)]
    #expect(CompletedPaging.nextCursor(page: TaskPage(tasks: [], nextCursor: "x", hasMore: true), list: list) == "x")
    #expect(CompletedPaging.nextCursor(page: TaskPage(tasks: [], nextCursor: nil, hasMore: true), list: list) == "1000:4")
    #expect(CompletedPaging.nextCursor(page: TaskPage(tasks: [], nextCursor: "x", hasMore: false), list: list) == nil)
}

@Test func loadsMoreOnlyFromTheLastRowWhenIdleAndMoreExist() {
    var feed = loadedFeed([done(2, at: 2), done(1, at: 1)])
    #expect(CompletedPaging.shouldLoadMore(appeared: 1, feed: feed))
    #expect(!CompletedPaging.shouldLoadMore(appeared: 2, feed: feed))
    feed.isLoading = true
    #expect(!CompletedPaging.shouldLoadMore(appeared: 1, feed: feed))
    feed.isLoading = false
    feed.error = "offline"
    #expect(!CompletedPaging.shouldLoadMore(appeared: 1, feed: feed))
    feed.error = nil
    feed.hasMore = false
    #expect(!CompletedPaging.shouldLoadMore(appeared: 1, feed: feed))
    #expect(!CompletedPaging.shouldLoadMore(appeared: 1, feed: CompletedFeed()))
}

@Test func applyingPagesAppendsThenStops() {
    var feed = CompletedFeed()
    feed.isLoading = true
    feed = CompletedPaging.apply(.page(TaskPage(tasks: [done(4, at: 4), done(3, at: 3)], nextCursor: "3000:3", hasMore: true)), to: feed, replacing: true)
    #expect(feed.tasks.map(\.id) == [4, 3])
    #expect(feed.cursor == "3000:3" && feed.hasMore && feed.loaded && !feed.isLoading)
    // The next page overlaps one task: it is not listed twice.
    feed = CompletedPaging.apply(.page(TaskPage(tasks: [done(3, at: 3), done(1, at: 1)], hasMore: false)), to: feed, replacing: false)
    #expect(feed.tasks.map(\.id) == [4, 3, 1])
    #expect(!feed.hasMore && feed.cursor == nil)
    // Pull to refresh replaces the list with the first page.
    feed = CompletedPaging.apply(.page(TaskPage(tasks: [done(6, at: 6)], nextCursor: "6000:6", hasMore: true)), to: feed, replacing: true)
    #expect(feed.tasks.map(\.id) == [6])
    #expect(feed.hasMore)
}

@Test func oldServerFallsBackToTheRecentTen() {
    let now = Date(timeIntervalSince1970: 30 * 24 * 3600)
    let all = (1...15).map { done(Int64($0), at: now.timeIntervalSince1970 - Double($0) * 60) }
        + [done(99, at: now.timeIntervalSince1970 - 8 * 24 * 3600)]
    let feed = CompletedPaging.apply(.legacy(all), to: CompletedFeed(), replacing: true, now: now)
    #expect(feed.legacy && !feed.hasMore && feed.loaded)
    #expect(feed.tasks.map(\.id) == Array(1...10).map(Int64.init))
}

@Test func eventsPutANewlyDoneTaskOnTopAndDropUndoneOrDeletedOnes() {
    let feed = loadedFeed([done(5, at: 5), done(4, at: 4)])
    let added = CompletedPaging.apply(event: done(7, at: 9), deleted: false, to: feed)
    #expect(added.tasks.map(\.id) == [7, 5, 4])
    let undone = CompletedPaging.apply(event: done(5, at: 5, status: "needs_review"), deleted: false, to: added)
    #expect(undone.tasks.map(\.id) == [7, 4])
    let deleted = CompletedPaging.apply(event: done(4, at: 4), deleted: true, to: undone)
    #expect(deleted.tasks.map(\.id) == [7])
    // Before the first page, events wait for it.
    #expect(CompletedPaging.apply(event: done(7, at: 9), deleted: false, to: CompletedFeed()).tasks.isEmpty)
}

@Test func syncWithEveryTaskKeepsTheLoadedRange() {
    let feed = loadedFeed([done(5, at: 50), done(4, at: 40)], hasMore: true)
    let all = [done(5, at: 50), done(8, at: 60), done(2, at: 10), done(3, at: 45, status: "running")]
    // 4 is gone (cancelled or deleted), 8 is new on top, 2 is older than the loaded range.
    #expect(CompletedPaging.apply(allTasks: all, to: feed).tasks.map(\.id) == [8, 5])
    // Once nothing older remains, every done task belongs.
    let end = loadedFeed([done(5, at: 50)], hasMore: false)
    #expect(CompletedPaging.apply(allTasks: all, to: end).tasks.map(\.id) == [8, 5, 2])
    // Before the first page nothing is listed.
    #expect(CompletedPaging.apply(allTasks: all, to: CompletedFeed()).tasks.isEmpty)
}
