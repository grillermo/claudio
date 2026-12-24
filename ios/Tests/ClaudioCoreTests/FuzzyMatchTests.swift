import Testing
import ClaudioCore

@Test func anEmptyQueryMatchesEverythingWithScoreZero() {
    #expect(FuzzyMatch.match("", in: "Inbox") == FuzzyMatch.Result(score: 0, ranges: []))
}

@Test func lettersMustAppearInOrder() {
    #expect(FuzzyMatch.match("nbx", in: "Inbox") != nil)
    #expect(FuzzyMatch.match("xbn", in: "Inbox") == nil)
}

@Test func caseAndAccentsAreIgnored() {
    #expect(FuzzyMatch.match("cafe", in: "Café sync") != nil)
    #expect(FuzzyMatch.match("INBOX", in: "inbox") != nil)
}

@Test func wordStartsAndRunsScoreHigher() {
    let prefix = FuzzyMatch.match("off", in: "Offline sync")!.score
    let inner = FuzzyMatch.match("off", in: "Turn it off")!.score
    let scattered = FuzzyMatch.match("off", in: "Profile buffer")!.score
    #expect(prefix > scattered)
    #expect(inner > scattered)
}

@Test func reportsMatchedRangesAsCharacterOffsets() {
    #expect(FuzzyMatch.match("ns", in: "New sync")!.ranges == [0..<1, 4..<5])
    #expect(FuzzyMatch.match("new", in: "New sync")!.ranges == [0..<3])
}

@Test func multipleWordsMustEachMatch() {
    #expect(FuzzyMatch.match("sync off", in: "Offline sync") != nil)
    #expect(FuzzyMatch.match("sync zebra", in: "Offline sync") == nil)
}

@Test func ranksAListBestFirstAndKeepsTiesInInputOrder() {
    let items = ["Profile buffer", "Offline sync", "Turn it off"]
    #expect(FuzzyMatch.rank(items, query: "off") { $0 } == ["Offline sync", "Turn it off", "Profile buffer"])
}
