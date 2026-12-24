import Testing
import ClaudioCore

@Test func statsFormatTokens() {
    #expect(StatsFormat.tokens(0) == "0")
    #expect(StatsFormat.tokens(56) == "56")
    #expect(StatsFormat.tokens(15_598) == "15.6k")
    #expect(StatsFormat.tokens(85_128) == "85.1k")
    #expect(StatsFormat.tokens(99_960) == "100k")
    #expect(StatsFormat.tokens(262_012) == "262k")
    #expect(StatsFormat.tokens(1_686_771) == "1.69M")
    #expect(StatsFormat.tokens(12_500_000) == "12.5M")
}

@Test func statsFormatWindow() {
    #expect(StatsFormat.window(1_000_000) == "1M")
    #expect(StatsFormat.window(512_000) == "512k")
    #expect(StatsFormat.window(200_000) == "200k")
    #expect(StatsFormat.window(0) == "unknown")
}

@Test func statsFormatCost() {
    #expect(StatsFormat.cost(nil) == "–")
    #expect(StatsFormat.cost(0) == "$0.00")
    #expect(StatsFormat.cost(0.004) == "<$0.01")
    #expect(StatsFormat.cost(1.2312) == "$1.23")
    #expect(StatsFormat.cost(334.13) == "$334.13")
}

@Test func statsFormatDuration() {
    #expect(StatsFormat.duration(milliseconds: 0) == "0 s")
    #expect(StatsFormat.duration(milliseconds: 500) == "0 s")
    #expect(StatsFormat.duration(milliseconds: 42_000) == "42 s")
    #expect(StatsFormat.duration(milliseconds: 452_000) == "7 m 32 s")
    #expect(StatsFormat.duration(milliseconds: 3_900_000) == "1 h 5 m")
}

@Test func statsFormatContextLabelAndFraction() {
    #expect(StatsFormat.contextLabel(peak: 85_128, window: 1_000_000) == "85.1k / 1M (8.5%)")
    #expect(StatsFormat.contextLabel(peak: 85_128, window: 0) == "85.1k (window unknown)")
    #expect(StatsFormat.contextFraction(peak: 500_000, window: 1_000_000) == 0.5)
    #expect(StatsFormat.contextFraction(peak: 2_000_000, window: 1_000_000) == 1)
    #expect(StatsFormat.contextFraction(peak: 10, window: 0) == nil)
}

@Test func statsFormatContextLevelBoundaries() {
    #expect(StatsFormat.contextLevel(peak: 24_999, window: 100_000) == .low)
    #expect(StatsFormat.contextLevel(peak: 25_000, window: 100_000) == .medium)
    #expect(StatsFormat.contextLevel(peak: 59_999, window: 100_000) == .medium)
    #expect(StatsFormat.contextLevel(peak: 60_000, window: 100_000) == .high)
    #expect(StatsFormat.contextLevel(peak: 5, window: 0) == .unknown)
}

@Test func statsFormatAgentNamesAndHeadline() {
    #expect(StatsFormat.agentName("claude") == "Claude")
    #expect(StatsFormat.agentName("agy") == "agy")
    #expect(StatsFormat.agentName("") == "Unknown")
    #expect(StatsFormat.headline(agent: "claude", model: "claude-opus-5-5", effort: "medium") == "Claude · claude-opus-5-5 · medium")
    #expect(StatsFormat.headline(agent: "agy", model: "", effort: "") == "agy")
}

@Test func statsFormatRequestedVersusObserved() {
    #expect(StatsFormat.requestNote(requested: "opus", observed: "claude-opus-5-5") == "asked opus, ran claude-opus-5-5")
    #expect(StatsFormat.requestNote(requested: "", observed: "claude-opus-5-5") == nil)
    #expect(StatsFormat.requestNote(requested: "x", observed: "x") == nil)
    #expect(StatsFormat.requestNote(requested: "opus", observed: "") == nil)
}
