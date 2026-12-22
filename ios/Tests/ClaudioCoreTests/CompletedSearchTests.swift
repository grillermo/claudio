import Foundation
import Testing
import ClaudioCore

private func done(_ id: Int64, title: String = "", at seconds: Double = 0, status: String = "done") -> ClaudioTask {
    ClaudioTask(id: id, app: "claudio", title: title.isEmpty ? "T\(id)" : title, prompt: "p", status: status,
                completedAt: Date(timeIntervalSince1970: seconds))
}

private func page(_ ids: [Int64], cursor: String?, hasMore: Bool) -> TaskPageResponse {
    .page(TaskPage(tasks: ids.map { done($0) }, nextCursor: cursor, hasMore: hasMore))
}

// MARK: routes

@Test func doneTasksPageRouteCarriesAPercentEncodedQuery() {
    let base = URL(string: "http://192.168.1.1:4610")!
    #expect(APIRoutes.doneTasksPage(base, limit: 20, before: nil, query: "  fix bug  ").absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=20&q=fix%20bug")
    #expect(APIRoutes.doneTasksPage(base, limit: 20, before: "s180:1766232000000:42", query: "#203").absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=20&q=%23203&before=s180:1766232000000:42")
    #expect(APIRoutes.doneTasksPage(base, limit: 5, before: nil, query: "a&b=c+d ñ").absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=5&q=a%26b%3Dc%2Bd%20%C3%B1")
    // Blank is the plain page.
    #expect(APIRoutes.doneTasksPage(base, limit: 20, before: nil, query: "   ").absoluteString
        == "http://192.168.1.1:4610/api/tasks?status=done&limit=20")
}

@Test func routeQueryRoundTripsThroughURLComponents() {
    let base = URL(string: "http://h:1")!
    let url = APIRoutes.doneTasksPage(base, limit: 20, before: nil, query: "a&b=c+d ñ")
    let q = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "q" }?.value
    #expect(q == "a&b=c+d ñ")
}

// MARK: debounce / trim decision

@Test func blankQueryMeansTheNormalList() {
    #expect(CompletedSearch.normalizedQuery("") == nil)
    #expect(CompletedSearch.normalizedQuery(" \n\t ") == nil)
    #expect(CompletedSearch.normalizedQuery("  deploy ") == "deploy")
}

@Test func actionSearchesOnlyWhenTheTrimmedQueryChanges() {
    #expect(CompletedSearch.action(forText: "", activeQuery: "") == .none)
    #expect(CompletedSearch.action(forText: "   ", activeQuery: "") == .none)
    #expect(CompletedSearch.action(forText: "de", activeQuery: "") == .search("de"))
    #expect(CompletedSearch.action(forText: "de ", activeQuery: "de") == .none)
    #expect(CompletedSearch.action(forText: "dep", activeQuery: "de") == .search("dep"))
    #expect(CompletedSearch.action(forText: "  ", activeQuery: "de") == .clear)
    #expect(CompletedSearch.action(forText: "", activeQuery: "de") == .clear)
    #expect(CompletedSearch.debounce == .milliseconds(300))
}

@Test func stateIsActiveOnlyWithAQuery() {
    var s = CompletedSearchState()
    #expect(!s.isActive)
    s.query = "x"
    #expect(s.isActive)
}

// MARK: paging

@Test func searchPagesKeepServerOrderAndSkipRepeats() {
    var s = CompletedSearch.apply(page([7, 2, 9], cursor: "s100:0:9", hasMore: true), query: "x",
                                  to: CompletedSearchState(), replacing: true, loaded: [])
    #expect(s.query == "x")
    #expect(s.results.tasks.map(\.id) == [7, 2, 9])
    #expect(s.results.cursor == "s100:0:9")
    #expect(s.results.hasMore)
    #expect(s.results.loaded && !s.results.legacy)
    #expect(CompletedPaging.shouldLoadMore(appeared: 9, feed: s.results))
    #expect(!CompletedPaging.shouldLoadMore(appeared: 2, feed: s.results))

    s = CompletedSearch.apply(page([9, 1], cursor: nil, hasMore: false), query: "x",
                              to: s, replacing: false, loaded: [])
    #expect(s.results.tasks.map(\.id) == [7, 2, 9, 1])
    #expect(s.results.cursor == nil)
    #expect(!s.results.hasMore)
    #expect(!CompletedPaging.shouldLoadMore(appeared: 1, feed: s.results))

    // A fresh first page replaces the list.
    s = CompletedSearch.apply(page([3], cursor: nil, hasMore: false), query: "y",
                              to: s, replacing: true, loaded: [])
    #expect(s.query == "y")
    #expect(s.results.tasks.map(\.id) == [3])
}

@Test func hasMoreWithoutACursorStopsPaging() {
    let s = CompletedSearch.apply(page([1], cursor: nil, hasMore: true), query: "x",
                                  to: CompletedSearchState(), replacing: true, loaded: [])
    #expect(!s.results.hasMore)
    #expect(s.results.cursor == nil)
}

@Test func mergeDropsTasksThatAreNoLongerDone() {
    let merged = CompletedSearch.merge([done(1)], with: [done(2, status: "running"), done(1), done(3)])
    #expect(merged.map(\.id) == [1, 3])
}

@Test func applyClearsAnErrorAndLoading() {
    var st = CompletedSearchState()
    st.results.error = "boom"
    st.results.isLoading = true
    let s = CompletedSearch.apply(page([1], cursor: nil, hasMore: false), query: "x", to: st, replacing: true, loaded: [])
    #expect(s.results.error == nil)
    #expect(!s.results.isLoading)
}

// MARK: server without q

@Test func detectsAServerThatIgnoredQ() {
    #expect(CompletedSearch.ignoredQuery(.legacy([])))
    #expect(CompletedSearch.ignoredQuery(page([1], cursor: "1000:1", hasMore: true)))
    #expect(!CompletedSearch.ignoredQuery(page([1], cursor: "s80:1000:1", hasMore: true)))
    #expect(!CompletedSearch.ignoredQuery(page([], cursor: nil, hasMore: false)))
}

@Test func oldServerFallsBackToFilteringLoadedRows() {
    let loaded = [done(5, title: "Fix login", at: 5), done(4, title: "Graph zoom", at: 4)]
    let answered = TaskPageResponse.page(TaskPage(tasks: [done(6, title: "fix crash", at: 6), done(5, title: "Fix login", at: 5)],
                                                  nextCursor: "5000:5", hasMore: true))
    let s = CompletedSearch.apply(answered, query: "FIX", to: CompletedSearchState(), replacing: true, loaded: loaded)
    #expect(s.results.legacy)
    #expect(s.results.tasks.map(\.id) == [6, 5])
    #expect(!s.results.hasMore)
    #expect(s.results.cursor == nil)

    let legacy = CompletedSearch.apply(.legacy([done(9, title: "fix it", at: 9)]), query: "fix",
                                       to: CompletedSearchState(), replacing: true, loaded: loaded)
    #expect(legacy.results.tasks.map(\.id) == [9, 5])
}

// MARK: local matcher

@Test func localMatcherCoversEveryFieldIgnoringCaseAndAccents() {
    var t = ClaudioTask(id: 203, app: "narratey", title: "Café menu", prompt: "Rewrite the README", status: "done")
    t.tmuxSession = "claudio-task-203"
    t.branch = "claudio/task-203"
    t.summary = "Added search"
    #expect(CompletedSearch.matches(t, query: "cafe"))
    #expect(CompletedSearch.matches(t, query: "NARRATEY"))
    #expect(CompletedSearch.matches(t, query: "readme"))
    #expect(CompletedSearch.matches(t, query: "claudio/task"))
    #expect(CompletedSearch.matches(t, query: "SEARCH"))
    #expect(CompletedSearch.matches(t, query: "203"))
    #expect(CompletedSearch.matches(t, query: "#203"))
    #expect(CompletedSearch.matches(t, query: "landing", projectTitle: "Landing page"))
    #expect(CompletedSearch.matches(t, query: "menu  narratey"))
    #expect(!CompletedSearch.matches(t, query: "menu zebra"))
    #expect(!CompletedSearch.matches(t, query: "#204"))
    #expect(!CompletedSearch.matches(t, query: "  "))
}

@Test func localMatchesKeepsOrderAndUsesProjectTitles() {
    let tasks = [done(3, title: "alpha"), done(2, title: "beta"), done(1, title: "alpha too")]
    #expect(CompletedSearch.localMatches(tasks, query: "ALPHA").map(\.id) == [3, 1])
    let byProject = CompletedSearch.localMatches(tasks, query: "launch") { $0.id == 2 ? "Launch" : nil }
    #expect(byProject.map(\.id) == [2])
}

// MARK: events and scroll

@Test func eventsUpdateOrRemoveListedResultsOnly() {
    var s = CompletedSearchState()
    s.query = "x"
    s.results.loaded = true
    s.results.tasks = [done(1), done(2)]
    var fresh = done(2)
    fresh.summary = "new"
    s = CompletedSearch.apply(event: fresh, deleted: false, to: s)
    #expect(s.results.tasks[1].summary == "new")
    s = CompletedSearch.apply(event: done(9), deleted: false, to: s)
    #expect(s.results.tasks.map(\.id) == [1, 2])
    s = CompletedSearch.apply(event: done(1, status: "queued"), deleted: false, to: s)
    #expect(s.results.tasks.map(\.id) == [2])
    s = CompletedSearch.apply(event: done(2), deleted: true, to: s)
    #expect(s.results.tasks.isEmpty)
}

@Test func topVisibleIsTheFirstVisibleRowInListOrder() {
    let list = [done(5), done(4), done(3)]
    #expect(CompletedSearch.topVisible(in: list, visible: [3, 4]) == 4)
    #expect(CompletedSearch.topVisible(in: list, visible: []) == nil)
}
