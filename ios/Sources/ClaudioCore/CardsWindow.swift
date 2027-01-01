import Foundation

/// How many cards the Cards grid renders: enough whole rows to fill the viewport 1.5 times, plus
/// another such batch each time the user scrolls near the end.
///
/// The count only goes up until `reset()`, so live refreshes, a pushed screen, rotation or a window
/// resize never hide cards already shown.
public struct CardsWindow: Equatable, Sendable {
    /// Viewport heights one batch fills.
    public static let screensPerBatch = 1.5
    /// Viewport heights left below the visible area when the next batch is added.
    static let growthMargin = 0.25
    /// A card's inner slide alone is at least 112 pt, so a smaller height is a layout in progress.
    static let minimumRowHeight = 112.0

    public private(set) var columns = 1
    public private(set) var viewportHeight = 0.0
    /// Cards allowed on screen; 0 until the viewport is known.
    public private(set) var limit = 0
    /// Height of the shortest card measured so far; nil before the first one.
    private var measuredRowHeight: Double?
    /// Used until a card is measured.
    private var estimatedRowHeight = 215.0
    private var spacing = 0.0
    private var isAtTop = true
    /// A reset was made further down, and the scroll to the top has not been seen yet. Until then
    /// the position belongs to the old cards and must not ask for more.
    private var awaitsTop = false

    /// Where the grid is scrolled to, as far as this window cares.
    public struct Reach: Equatable, Sendable {
        /// Cards needed to keep scrolling; 0 while there is no need for more.
        public var needed: Int
        /// Near enough to the top for the first batch to be all that is needed.
        public var isAtTop: Bool
    }

    public init() {}

    private var rowPitch: Double {
        max(Self.minimumRowHeight, measuredRowHeight ?? estimatedRowHeight) + spacing
    }

    /// Cards in one batch: the whole rows that fill the viewport `screensPerBatch` times.
    public var batch: Int {
        cards(toFill: viewportHeight * Self.screensPerBatch)
    }

    private func cards(toFill height: Double) -> Int {
        guard height > 0, height.isFinite else { return 0 }
        return Int((height / rowPitch).rounded(.up)) * columns
    }

    private func cards(toScrollFrom visibleBottom: Double) -> Int {
        cards(toFill: visibleBottom + viewportHeight * Self.growthMargin)
    }

    /// Cards to render out of `total`.
    public func visibleCount(of total: Int) -> Int {
        min(limit, max(0, total))
    }

    /// Takes the viewport and grid in use. Raises the count to the new minimum and to whole rows.
    public mutating func fit(
        viewportHeight: Double,
        columns: Int,
        spacing: Double,
        estimatedRowHeight: Double
    ) {
        // A hidden or not yet laid out screen has no size; keep the last one.
        guard viewportHeight > 0, viewportHeight.isFinite else { return }
        self.viewportHeight = viewportHeight
        self.columns = max(1, columns)
        self.spacing = max(0, spacing)
        self.estimatedRowHeight = estimatedRowHeight
        raise(to: batch)
    }

    /// Takes the real height of a card. The shortest one counts, so the rows never fall short.
    public mutating func measured(rowHeight: Double) {
        guard isNewMinimum(rowHeight) else { return }
        measuredRowHeight = rowHeight
        raise(to: batch)
    }

    /// Whether `measured(rowHeight:)` would change anything.
    public func isNewMinimum(_ rowHeight: Double) -> Bool {
        guard rowHeight.isFinite, rowHeight >= Self.minimumRowHeight else { return false }
        return measuredRowHeight.map { rowHeight < $0 } ?? true
    }

    /// Takes the visible area, in content coordinates.
    public func reach(visibleBottom: Double, total: Int) -> Reach {
        Reach(
            needed: shortfall(visibleBottom: visibleBottom, total: total),
            isAtTop: cards(toScrollFrom: visibleBottom) <= batch
        )
    }

    /// Adds a batch if the scroll is near the last card shown.
    public mutating func scrolled(to reach: Reach) {
        isAtTop = reach.isAtTop
        if isAtTop { awaitsTop = false }
        if !awaitsTop { grow(toCover: reach.needed) }
    }

    /// Whether `scrolled(to:)` would change anything.
    public func isNews(_ reach: Reach) -> Bool {
        reach.isAtTop != isAtTop || (reach.needed > limit && !awaitsTop)
    }

    /// The cards needed when `visibleBottom` is near the last card shown, else 0.
    func shortfall(visibleBottom: Double, total: Int) -> Int {
        guard limit > 0, limit < total else { return 0 }
        let needed = cards(toScrollFrom: visibleBottom)
        return needed > limit ? needed : 0
    }

    /// Adds a batch, or as many as `shortfall` asks for if that is more.
    mutating func grow(toCover needed: Int) {
        guard needed > limit else { return }
        raise(to: max(limit + batch, needed))
    }

    /// Back to the first batch, for a new search or filter. The caller scrolls to the top.
    public mutating func reset() {
        awaitsTop = !isAtTop
        limit = 0
        raise(to: batch)
    }

    private mutating func raise(to count: Int) {
        let wanted = max(limit, count)
        limit = (wanted + columns - 1) / columns * columns
    }

    /// Columns of an adaptive grid in `width`, as SwiftUI's `GridItem(.adaptive(minimum:))` fits them.
    public static func adaptiveColumns(width: Double, minimum: Double, spacing: Double) -> Int {
        guard width.isFinite, minimum + spacing > 0 else { return 1 }
        return max(1, Int((width + spacing) / (minimum + spacing)))
    }
}
