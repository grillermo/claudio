import Foundation

/// Subsequence fuzzy matching for the ⌘K palette: every query word's letters must appear in
/// order. A letter at a word start scores 3, one right after the previous match 2, any other 1.
public enum FuzzyMatch {
    public struct Result: Hashable, Sendable {
        public var score: Int
        /// Matched character offsets in the candidate, merged into runs.
        public var ranges: [Range<Int>]
        public init(score: Int, ranges: [Range<Int>]) {
            self.score = score
            self.ranges = ranges
        }
    }

    public static func match(_ query: String, in candidate: String) -> Result? {
        let words = fold(query).split(separator: " ").map(Array.init)
        guard !words.isEmpty else { return Result(score: 0, ranges: []) }
        let text = Array(fold(candidate))
        var score = 0
        var offsets = Set<Int>()
        for word in words {
            guard let (s, hits) = best(word, in: text) else { return nil }
            score += s
            offsets.formUnion(hits)
        }
        return Result(score: score, ranges: runs(offsets.sorted()))
    }

    public static func rank<T>(_ items: [T], query: String, text: (T) -> String) -> [T] {
        items.enumerated()
            .compactMap { i, item in match(query, in: text(item)).map { (i, item, $0.score) } }
            .sorted { $0.2 != $1.2 ? $0.2 > $1.2 : $0.0 < $1.0 }
            .map(\.1)
    }

    private static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }

    /// The best-scoring placement of `word`: tries every start where its first letter occurs,
    /// then matches the rest greedily.
    private static func best(_ word: [Character], in text: [Character]) -> (Int, [Int])? {
        var bestResult: (Int, [Int])?
        for start in text.indices where text[start] == word[0] {
            var hits = [start]
            var score = points(at: start, previous: nil, in: text)
            var i = start + 1
            for ch in word.dropFirst() {
                while i < text.count, text[i] != ch { i += 1 }
                guard i < text.count else { hits = []; break }
                score += points(at: i, previous: hits.last, in: text)
                hits.append(i)
                i += 1
            }
            guard hits.count == word.count else { continue }
            if bestResult == nil || score > bestResult!.0 { bestResult = (score, hits) }
        }
        return bestResult
    }

    private static func points(at i: Int, previous: Int?, in text: [Character]) -> Int {
        if let previous, previous == i - 1 { return 2 }
        if i == 0 || !(text[i - 1].isLetter || text[i - 1].isNumber) { return 3 }
        return 1
    }

    private static func runs(_ offsets: [Int]) -> [Range<Int>] {
        var out: [Range<Int>] = []
        for o in offsets {
            if let last = out.last, last.upperBound == o {
                out[out.count - 1] = last.lowerBound..<(o + 1)
            } else {
                out.append(o..<(o + 1))
            }
        }
        return out
    }
}
