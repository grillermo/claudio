import Foundation
import Testing
import ClaudioCore

@Test func digitPicksTheMatchingOption() {
    #expect(OptionShortcut.index(for: "1", optionCount: 3) == 0)
    #expect(OptionShortcut.index(for: "3", optionCount: 3) == 2)
}

@Test func digitPastTheOptionsOrNotADigitPicksNothing() {
    #expect(OptionShortcut.index(for: "4", optionCount: 3) == nil)
    #expect(OptionShortcut.index(for: "0", optionCount: 3) == nil)
    #expect(OptionShortcut.index(for: "a", optionCount: 3) == nil)
    #expect(OptionShortcut.index(for: "12", optionCount: 20) == nil)
    #expect(OptionShortcut.index(for: "", optionCount: 3) == nil)
    #expect(OptionShortcut.index(for: "1", optionCount: 0) == nil)
}

@Test func zoomKeepsTheAnchorPointStill() {
    let anchor = GraphPoint(x: 200, y: 150)
    let offset = GraphPoint(x: -40, y: 30)
    let zoomed = GraphViewport.zoomed(scale: 1, offset: offset, by: 1.25, around: anchor)
    #expect(zoomed.scale == 1.25)
    // The layout point under the anchor before the zoom is still under it after.
    let layoutX = (anchor.x - offset.x) / 1
    let layoutY = (anchor.y - offset.y) / 1
    #expect(abs(layoutX * zoomed.scale + zoomed.offset.x - anchor.x) < 1e-9)
    #expect(abs(layoutY * zoomed.scale + zoomed.offset.y - anchor.y) < 1e-9)
}

@Test func zoomIsClampedToTheGestureRange() {
    let center = GraphPoint(x: 100, y: 100)
    let zoomedIn = GraphViewport.zoomed(scale: 1.9, offset: GraphPoint(x: 0, y: 0), by: 1.25, around: center)
    #expect(zoomedIn.scale == GraphViewport.scaleRange.upperBound)
    let zoomedOut = GraphViewport.zoomed(scale: 0.45, offset: GraphPoint(x: 0, y: 0), by: 0.8, around: center)
    #expect(zoomedOut.scale == GraphViewport.scaleRange.lowerBound)
    #expect(GraphViewport.scaleRange == 0.4...2.0)
}

@Test func zoomAtTheLimitLeavesTheOffsetAlone() {
    let offset = GraphPoint(x: 12, y: -8)
    let zoomed = GraphViewport.zoomed(scale: 2.0, offset: offset, by: 1.25, around: GraphPoint(x: 300, y: 200))
    #expect(zoomed.scale == 2.0)
    #expect(zoomed.offset == offset)
}
