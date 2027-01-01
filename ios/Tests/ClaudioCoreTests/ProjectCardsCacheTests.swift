import Foundation
import Testing
@testable import ClaudioCore

@Suite struct ProjectCardsCacheTests {
    private func tasks(_ count: Int64) -> [ClaudioTask] {
        (1...count).map {
            ClaudioTask(
                id: $0, app: $0 % 2 == 0 ? "claudio" : "mema", title: "Task \($0)", prompt: "do work",
                status: "done", createdAt: Date(timeIntervalSince1970: Double($0)), displayStatus: "done"
            )
        }
    }

    private func build(_ cache: inout ProjectCardsCache, _ tasks: [ClaudioTask]) -> [ProjectCard] {
        cache.build(projects: [], tasks: tasks, openQuestions: [], reviews: [], projectTitles: [:])
    }

    @Test func rebuildsOnlyWhenAnInputChanges() {
        var cache = ProjectCardsCache()
        var list = tasks(4)
        #expect(build(&cache, list).map(\.id) == ["task:4", "task:3", "task:2", "task:1"])
        _ = build(&cache, list)
        _ = build(&cache, tasks(4)) // refetched, same content
        #expect(cache.builds == 1)

        list[0].title = "Renamed"
        #expect(build(&cache, list).last?.pages.first?.title == "Renamed")
        #expect(cache.builds == 2)

        _ = cache.build(projects: [], tasks: list, openQuestions: [], reviews: [], projectTitles: [1: "P"])
        #expect(cache.builds == 3)
    }

    @Test func filtersAgainOnlyForNewCardsQueryOrApp() {
        var cache = ProjectCardsCache()
        var list = tasks(4)
        var cards = build(&cache, list)
        #expect(cache.filter(cards, query: "", app: "mema").map(\.id) == ["task:3", "task:1"])
        _ = cache.filter(cards, query: "", app: "mema")
        #expect(cache.filters == 1)
        #expect(cache.filter(cards, query: "task 1", app: "mema").map(\.id) == ["task:1"])
        #expect(cache.filter(cards, query: "task 1", app: nil).map(\.id) == ["task:1"])
        #expect(cache.filters == 3)

        list[1].title = "Task 1 too"
        cards = build(&cache, list)
        #expect(cache.filter(cards, query: "task 1", app: nil).map(\.id) == ["task:2", "task:1"])
        #expect(cache.filters == 4)
    }
}
