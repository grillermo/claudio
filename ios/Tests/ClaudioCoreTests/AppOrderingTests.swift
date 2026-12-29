import Foundation
import Testing
import ClaudioCore

@Suite struct AppOrderingTests {
    private func review(id: Int64, app: String, status: ReviewStatus) -> Review {
        let json = """
        {"id":\(id),"version":1,"app":"\(app)","title":"Review \(id)","summary":"",
         "attention":"silent","status":"\(status.rawValue)","annotation_count":0,
         "url":"http://h/r/\(id)","created_at":"2026-12-22T12:00:00Z"}
        """
        return try! JSON.decoder.decode(Review.self, from: Data(json.utf8))
    }

    @Test func idleAppsStayCaseInsensitiveAlphabetical() {
        let apps = [
            AppSummary(app: "zebra"),
            AppSummary(app: "Beta"),
            AppSummary(app: "alpha"),
        ]
        #expect(AppOrdering.sort(apps).map(\.app) == ["alpha", "Beta", "zebra"])
    }

    @Test func eachSummaryCountPinsAnApp() {
        #expect(!AppOrdering.isPinned(AppSummary(app: "idle")))
        #expect(AppOrdering.isPinned(AppSummary(app: "a", draft: 1)))
        #expect(AppOrdering.isPinned(AppSummary(app: "b", queued: 1)))
        #expect(AppOrdering.isPinned(AppSummary(app: "c", running: 1)))
        #expect(AppOrdering.isPinned(AppSummary(app: "d", waitingForAnswer: 1)))
        #expect(AppOrdering.isPinned(AppSummary(app: "e", needsReview: 1)))
        #expect(AppOrdering.isPinned(AppSummary(app: "f", openQuestions: 1)))
    }

    @Test func pinnedAppsComeFirstAndBothGroupsStayCaseInsensitiveAlphabetical() {
        let apps = [
            AppSummary(app: "alpha"),
            AppSummary(app: "Zebra", running: 1),
            AppSummary(app: "charlie"),
            AppSummary(app: "Bravo", queued: 3),
            AppSummary(app: "delta", draft: 1),
            AppSummary(app: "Echo"),
        ]
        #expect(
            AppOrdering.sort(apps).map(\.app) == [
                "Bravo", "delta", "Zebra",
                "alpha", "charlie", "Echo",
            ]
        )
    }

    @Test func changingCountsWithinPinnedGroupDoesNotReorderRows() {
        let before = [
            AppSummary(app: "beta", running: 1),
            AppSummary(app: "alpha", draft: 1),
        ]
        let after = [
            AppSummary(app: "beta", draft: 5, queued: 2, running: 3, needsReview: 1, openQuestions: 4),
            AppSummary(app: "alpha", openQuestions: 1),
        ]
        #expect(AppOrdering.sort(before).map(\.app) == ["alpha", "beta"])
        #expect(AppOrdering.sort(after).map(\.app) == ["alpha", "beta"])
    }

    @Test func openAndRevisingReviewsPinMatchingAppWithoutAddingUnlistedApps() {
        let apps = [
            AppSummary(app: "alpha"),
            AppSummary(app: "beta"),
            AppSummary(app: "gamma"),
            AppSummary(app: "zebra"),
        ]
        let reviews = [
            review(id: 1, app: "zebra", status: .open),
            review(id: 2, app: " gamma ", status: .revising),
            review(id: 3, app: "beta", status: .decided),
            review(id: 4, app: "beta", status: .superseded),
            review(id: 5, app: "beta", status: .draft),
            review(id: 6, app: "unlisted", status: .open),
        ]
        let sorted = AppOrdering.sort(apps, reviews: reviews)
        #expect(sorted.map(\.app) == ["gamma", "zebra", "alpha", "beta"])
    }

    @Test func decidingOrDeletingLastReviewUnpinsApp() {
        let apps = [
            AppSummary(app: "alpha"),
            AppSummary(app: "zebra"),
        ]
        let openReviews = [review(id: 1, app: "zebra", status: .open)]
        #expect(AppOrdering.sort(apps, reviews: openReviews).map(\.app) == ["zebra", "alpha"])

        let decidedReviews = [review(id: 1, app: "zebra", status: .decided)]
        #expect(AppOrdering.sort(apps, reviews: decidedReviews).map(\.app) == ["alpha", "zebra"])
        #expect(AppOrdering.sort(apps, reviews: []).map(\.app) == ["alpha", "zebra"])
    }

    @Test func completingTaskPinsAppWhileDoneAndCancelledDoNot() {
        let apps = [
            AppSummary(app: "alpha"),
            AppSummary(app: "beta"),
            AppSummary(app: "zebra"),
        ]
        let tasks = [
            ClaudioTask(id: 1, app: "zebra", prompt: "p", status: "completing"),
            ClaudioTask(id: 2, app: "beta", prompt: "p", status: "done"),
            ClaudioTask(id: 3, app: "beta", prompt: "p", status: "cancelled"),
        ]
        #expect(AppOrdering.sort(apps, tasks: tasks).map(\.app) == ["zebra", "alpha", "beta"])

        let finished = [
            ClaudioTask(id: 1, app: "zebra", prompt: "p", status: "done"),
        ]
        #expect(AppOrdering.sort(apps, tasks: finished).map(\.app) == ["alpha", "beta", "zebra"])
    }
}
