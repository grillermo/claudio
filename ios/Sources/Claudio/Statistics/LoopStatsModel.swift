import Foundation
import Observation
import ClaudioCore

/// What one loop used, in the range and filters of the Statistics screen it was opened from.
/// Keeps that screen's clock reading, so its numbers add up to the row that was tapped.
@MainActor @Observable
final class LoopStatsModel {
    enum Phase: Equatable {
        case loading, loaded
        case failed(String)
    }

    let filters: StatsFilters
    let now: Date

    private(set) var phase: Phase = .loading
    private(set) var hasLoadedOnce = false
    private(set) var loop: StatsLoop
    private(set) var unit: StatsUnit
    private(set) var parts: [StatsLoopPartRow] = []
    private(set) var runs: [StatsLoopRun] = []
    private(set) var total = 0
    private(set) var loadingMore = false

    @ObservationIgnored private var generation = 0

    var hasMore: Bool { runs.count < total }

    init(loop: StatsLoop, unit: StatsUnit, filters: StatsFilters, now: Date) {
        self.loop = loop
        self.unit = unit
        self.filters = filters.forLoop(loop.id)
        self.now = now
    }

    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        if !hasLoadedOnce { phase = .loading }
        do {
            async let loopsAnswer = store.statsLoops(filters, now: now)
            async let partsAnswer = store.stats(filters, groupBy: .loopPart, now: now)
            async let runsAnswer = store.statsLoopRuns(loop.id, filters: filters, limit: StatisticsModel.pageSize,
                                                       offset: 0, now: now)
            let (loops, groups, page) = try await (loopsAnswer, partsAnswer, runsAnswer)
            guard gen == generation else { return }
            guard let loops, let groups, let page else {
                phase = .failed("This loop is no longer on the server.")
                return
            }
            // A loop deleted since then, with its usage gone too, leaves the list: keep the last row.
            loop = loops.loops.first { $0.id == loop.id } ?? loop
            unit = StatsUnit(loops.weeklyLimit)
            parts = StatsLoopDisplay.partRows(groups.groups)
            runs = page.runs
            total = page.total
            phase = .loaded
            hasLoadedOnce = true
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    func loadMore(_ store: InboxStore) async {
        guard !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        let gen = generation
        do {
            guard let page = try await store.statsLoopRuns(loop.id, filters: filters, limit: StatisticsModel.pageSize,
                                                           offset: runs.count, now: now),
                  gen == generation else { return }
            let known = Set(runs.map(\.id))
            runs += page.runs.filter { !known.contains($0.id) }
            total = page.total
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }
}
