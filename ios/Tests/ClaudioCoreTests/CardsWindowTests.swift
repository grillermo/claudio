import Testing
@testable import ClaudioCore

@Suite struct CardsWindowTests {
    /// 800 pt tall, rows of 200 pt: 1.5 screens are 1200 pt, so 6 rows.
    private func window(height: Double = 800, columns: Int = 2) -> CardsWindow {
        var w = CardsWindow()
        w.fit(viewportHeight: height, columns: columns, spacing: 10, estimatedRowHeight: 190)
        return w
    }

    @Test func showsNothingUntilTheViewportIsKnown() {
        var w = CardsWindow()
        #expect(w.visibleCount(of: 100) == 0)
        #expect(w.shortfall(visibleBottom: 500, total: 100) == 0)
        w.fit(viewportHeight: 0, columns: 2, spacing: 10, estimatedRowHeight: 190)
        #expect(w.limit == 0)
    }

    @Test func firstBatchFillsOneAndAHalfScreensInWholeRows() {
        #expect(window().limit == 12)
        #expect(window(height: 801).limit == 14)
        #expect(window(columns: 5).limit == 30)
        #expect(window().visibleCount(of: 5) == 5)
        #expect(window().visibleCount(of: 300) == 12)
    }

    @Test func measuredCardsReplaceTheEstimateAndTheShortestCounts() {
        var w = window()
        w.measured(rowHeight: 140) // 1200 / 150 = 8 rows
        #expect(w.limit == 16)
        #expect(!w.isNewMinimum(190))
        w.measured(rowHeight: 190)
        #expect(w.batch == 16)
        // A height no card can have comes from a layout in progress.
        w.measured(rowHeight: 20)
        #expect(w.batch == 16)
    }

    @Test func tallerCardsThanEstimatedDoNotHideAnyShown() {
        var w = window()
        w.measured(rowHeight: 290)
        #expect(w.batch == 8)
        #expect(w.limit == 12)
    }

    @Test func growsByABatchOnlyNearTheEnd() {
        var w = window()
        // At the top, and while a quarter screen or more is left below.
        #expect(w.shortfall(visibleBottom: 800, total: 100) == 0)
        #expect(w.shortfall(visibleBottom: 1000, total: 100) == 0)
        let needed = w.shortfall(visibleBottom: 1001, total: 100)
        #expect(needed == 14)
        w.grow(toCover: needed)
        #expect(w.limit == 24)
        #expect(w.shortfall(visibleBottom: 1001, total: 100) == 0)
        // The same request again adds nothing.
        w.grow(toCover: needed)
        #expect(w.limit == 24)
    }

    @Test func aJumpPastABatchIsCoveredAtOnce() {
        var w = window()
        w.grow(toCover: w.shortfall(visibleBottom: 9_800, total: 500))
        #expect(w.limit == 100)
    }

    @Test func scrollingToTheEndReachesEveryCard() {
        // Real rows are taller than the shortest card, as with a badge on some of them.
        for (total, columns, rowHeight) in [(101, 2, 200.0), (500, 2, 260), (77, 5, 230), (13, 1, 200)] {
            var w = window(columns: columns)
            var steps = 0
            while w.visibleCount(of: total) < total, steps < 1_000 {
                let rows = (w.visibleCount(of: total) + columns - 1) / columns
                w.grow(toCover: w.shortfall(visibleBottom: Double(rows) * rowHeight, total: total))
                steps += 1
            }
            #expect(w.visibleCount(of: total) == total)
            #expect(w.shortfall(visibleBottom: 1_000_000, total: total) == 0)
        }
    }

    @Test func aRefreshKeepsTheShownCount() {
        var w = window()
        w.grow(toCover: 14)
        #expect(w.visibleCount(of: 100) == 24)
        #expect(w.visibleCount(of: 20) == 20)
        #expect(w.visibleCount(of: 101) == 24)
        // Coming back from a pushed screen reports the same viewport, or none.
        w.fit(viewportHeight: 800, columns: 2, spacing: 10, estimatedRowHeight: 190)
        w.fit(viewportHeight: 0, columns: 1, spacing: 10, estimatedRowHeight: 190)
        #expect(w.limit == 24)
        #expect(w.columns == 2)
    }

    @Test func rotationAndResizeRaiseTheMinimumWithoutHidingCards() {
        var w = window()
        w.fit(viewportHeight: 400, columns: 5, spacing: 10, estimatedRowHeight: 190)
        #expect(w.batch == 15)
        #expect(w.limit == 15)
        w.fit(viewportHeight: 400, columns: 4, spacing: 10, estimatedRowHeight: 190)
        #expect(w.limit == 16)
        w.fit(viewportHeight: 1600, columns: 4, spacing: 10, estimatedRowHeight: 190)
        #expect(w.limit == 48)
        w.fit(viewportHeight: 300, columns: 4, spacing: 10, estimatedRowHeight: 190)
        #expect(w.limit == 48)
    }

    @Test func resetGoesBackToTheFirstBatchOfTheCurrentViewport() {
        var w = window()
        w.grow(toCover: 90)
        w.reset()
        #expect(w.limit == 12)
        var unknown = CardsWindow()
        unknown.reset()
        #expect(unknown.limit == 0)
    }

    @Test func aResetFarDownWaitsForTheScrollToTheTop() {
        var w = window()
        func scroll(top: Double) {
            let reach = w.reach(visibleBottom: top + 800, total: 500)
            if w.isNews(reach) { w.scrolled(to: reach) }
        }
        scroll(top: 300)
        scroll(top: 2_000)
        #expect(w.limit > 12)
        w.reset()
        // The old position, reported once more before the scroll happens.
        scroll(top: 2_000)
        #expect(w.limit == 12)
        scroll(top: 0)
        #expect(w.limit == 12)
        scroll(top: 300)
        #expect(w.limit == 24)
        // The same less than a screen down.
        w.reset()
        scroll(top: 310)
        #expect(w.limit == 12)
    }

    @Test func aResetAtTheTopGrowsRightAway() {
        var w = window()
        w.reset()
        let reach = w.reach(visibleBottom: 1_100, total: 500)
        w.scrolled(to: reach)
        #expect(w.limit == 24)
    }

    @Test func adaptiveColumnsMatchTheGrid() {
        #expect(CardsWindow.adaptiveColumns(width: 219, minimum: 220, spacing: 12) == 1)
        #expect(CardsWindow.adaptiveColumns(width: 451, minimum: 220, spacing: 12) == 1)
        #expect(CardsWindow.adaptiveColumns(width: 452, minimum: 220, spacing: 12) == 2)
        #expect(CardsWindow.adaptiveColumns(width: 1000, minimum: 175, spacing: 12) == 5)
        #expect(CardsWindow.adaptiveColumns(width: 0, minimum: 175, spacing: 12) == 1)
    }
}
