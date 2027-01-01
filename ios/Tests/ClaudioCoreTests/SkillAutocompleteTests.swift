import Foundation
import Testing
import ClaudioCore

private let sampleSkills = [
    Skill(name: "adr", description: "Capture architectural decisions"),
    Skill(name: "brainstorming", description: "Creative work before coding"),
    Skill(name: "debug-vvterm", description: "Debug VVTerm rendering"),
    Skill(name: "report", description: "Standalone HTML report"),
    Skill(name: "requesting-code-review", description: "Verify work before merging"),
    Skill(name: "visual-diff", description: "Commit by commit HTML diff"),
]

@Test func skillTokenAtStartAndAfterWhitespace() {
    #expect(SkillAutocomplete.token(in: "/", caretUTF16: 1) == .init(rangeUTF16: 0..<1, query: ""))
    #expect(SkillAutocomplete.token(in: "/rep", caretUTF16: 4) == .init(rangeUTF16: 0..<4, query: "rep"))
    #expect(SkillAutocomplete.token(in: "please /rep", caretUTF16: 11) == .init(rangeUTF16: 7..<11, query: "rep"))
    #expect(SkillAutocomplete.token(in: "line1\n/br", caretUTF16: 9) == .init(rangeUTF16: 6..<9, query: "br"))
    #expect(SkillAutocomplete.token(in: "use /rep for this", caretUTF16: 8) == .init(rangeUTF16: 4..<8, query: "rep"))
    // Caret in the middle of the /skill word still detects the whole token.
    #expect(SkillAutocomplete.token(in: "use /rep for this", caretUTF16: 6) == .init(rangeUTF16: 4..<8, query: "rep"))
}

@Test func skillTokenIgnoresPathsURLsAndCaretBeforeSlash() {
    #expect(SkillAutocomplete.token(in: "https://example.com/report", caretUTF16: 26) == nil)
    #expect(SkillAutocomplete.token(in: "internal/api/api.go", caretUTF16: 19) == nil)
    #expect(SkillAutocomplete.token(in: "~/c/claudio", caretUTF16: 11) == nil)
    #expect(SkillAutocomplete.token(in: "foo/bar", caretUTF16: 7) == nil)
    #expect(SkillAutocomplete.token(in: "/usr/local/bin", caretUTF16: 14) == nil)
    #expect(SkillAutocomplete.token(in: "/api/skills", caretUTF16: 11) == nil)
    #expect(SkillAutocomplete.token(in: "//comment", caretUTF16: 9) == nil)
    #expect(SkillAutocomplete.token(in: "/rep", caretUTF16: 0) == nil)
    #expect(SkillAutocomplete.token(in: "use /rep", caretUTF16: 4) == nil)
    #expect(SkillAutocomplete.token(in: "use /rep ", caretUTF16: 9) == nil)
    #expect(SkillAutocomplete.token(in: "plain text", caretUTF16: 5) == nil)
}

@Test func skillTokenHandlesEmojiUTF16Offsets() {
    // "🚀 " is 3 UTF-16 code units (2 for surrogate pair + 1 for space).
    let text = "🚀 /rep"
    #expect(SkillAutocomplete.token(in: text, caretUTF16: text.utf16.count) == .init(rangeUTF16: 3..<7, query: "rep"))
}

@Test func skillMatchingPrioritizesPrefixThenSubstring() {
    #expect(SkillAutocomplete.matching(sampleSkills, query: "") == sampleSkills)

    let re = SkillAutocomplete.matching(sampleSkills, query: "re")
    #expect(re.map(\.name) == ["report", "requesting-code-review"])

    let caseInsensitive = SkillAutocomplete.matching(sampleSkills, query: "REP")
    #expect(caseInsensitive.map(\.name) == ["report"])

    // Substring match after prefix match.
    let d = SkillAutocomplete.matching(sampleSkills, query: "d")
    #expect(d.map(\.name) == ["debug-vvterm", "adr", "requesting-code-review", "visual-diff"])

    let diff = SkillAutocomplete.matching(sampleSkills, query: "diff")
    #expect(diff.map(\.name) == ["visual-diff"])

    #expect(SkillAutocomplete.matching(sampleSkills, query: "zzzz").isEmpty)
}

@Test func skillReplacingAddsSpaceAndKeepsCaretAfterIt() {
    let report = Skill(name: "report", description: "HTML report")

    let end = SkillAutocomplete.replacing(.init(rangeUTF16: 7..<11, query: "rep"), in: "please /rep", with: report)
    #expect(end == .init(text: "please /report ", caretUTF16: 15))

    let only = SkillAutocomplete.replacing(.init(rangeUTF16: 0..<1, query: ""), in: "/", with: report)
    #expect(only == .init(text: "/report ", caretUTF16: 8))

    // Already followed by a space: do not double-space, still place caret after the space.
    let mid = SkillAutocomplete.replacing(.init(rangeUTF16: 4..<8, query: "rep"), in: "use /rep now", with: report)
    #expect(mid == .init(text: "use /report now", caretUTF16: 12))

    // Followed by a newline: insert a space before the newline.
    let beforeNewline = SkillAutocomplete.replacing(.init(rangeUTF16: 0..<4, query: "rep"), in: "/rep\nnext", with: report)
    #expect(beforeNewline == .init(text: "/report \nnext", caretUTF16: 8))

    // Surrogate pair prefix preserves UTF-16 caret offset.
    let emoji = SkillAutocomplete.replacing(.init(rangeUTF16: 3..<7, query: "rep"), in: "🚀 /rep", with: report)
    #expect(emoji == .init(text: "🚀 /report ", caretUTF16: 11))
}

@Test func caretUTF16AfterEditFindsInsertionAndDeletionOffset() {
    #expect(SkillAutocomplete.caretUTF16AfterEdit(old: "", new: "/") == 1)
    #expect(SkillAutocomplete.caretUTF16AfterEdit(old: "hello ", new: "hello /") == 7)
    #expect(SkillAutocomplete.caretUTF16AfterEdit(old: "use /r now", new: "use /re now") == 7)
    #expect(SkillAutocomplete.caretUTF16AfterEdit(old: "use /rep now", new: "use /re now") == 7)
    #expect(SkillAutocomplete.caretUTF16AfterEdit(old: "🚀 /r", new: "🚀 /re") == 6)
}

@Test func moveSelectionClampsWithinMatches() {
    #expect(SkillAutocomplete.moveSelection(current: nil, step: 1, in: sampleSkills) == "adr")
    #expect(SkillAutocomplete.moveSelection(current: "adr", step: 1, in: sampleSkills) == "brainstorming")
    #expect(SkillAutocomplete.moveSelection(current: "adr", step: -1, in: sampleSkills) == "adr")
    #expect(SkillAutocomplete.moveSelection(current: "visual-diff", step: 1, in: sampleSkills) == "visual-diff")
    #expect(SkillAutocomplete.moveSelection(current: "visual-diff", step: -1, in: sampleSkills) == "requesting-code-review")
    #expect(SkillAutocomplete.moveSelection(current: "missing", step: 1, in: sampleSkills) == "adr")
    #expect(SkillAutocomplete.moveSelection(current: nil, step: 1, in: []) == nil)
}

@Test func skillListDecodesServerJSON() throws {
    let data = Data(#"{"skills":[{"name":"adr","description":"Record ADRs"}]}"#.utf8)
    let list = try JSONDecoder().decode(SkillList.self, from: data)
    #expect(list == SkillList(skills: [Skill(name: "adr", description: "Record ADRs")]))
}

@Test func skillCacheNeverMixesAppsOrServers() throws {
    let server = try #require(URL(string: "http://192.168.1.1:4610"))
    let other = try #require(URL(string: "http://192.168.1.3:4610"))
    let global = [Skill(name: "adr", description: "")]
    let local = global + [Skill(name: "start", description: "")]
    var cache = SkillCache()

    cache.store(local, for: .init(server: server, app: "ai-job-search"))
    #expect(cache.skills(for: .init(server: server, app: "ai-job-search")) == local)
    #expect(cache.skills(for: .init(server: server, app: "claudio")).isEmpty)
    #expect(cache.skills(for: .init(server: server, app: nil)).isEmpty)
    #expect(cache.skills(for: .init(server: other, app: "ai-job-search")).isEmpty)

    // An app not fetched yet falls back to the same server's global list.
    cache.store(global, for: .init(server: server, app: nil))
    #expect(cache.skills(for: .init(server: server, app: "claudio")) == global)
    #expect(cache.skills(for: .init(server: server, app: "ai-job-search")) == local)
    #expect(cache.skills(for: .init(server: other, app: "claudio")).isEmpty)
}

@Test func skillCacheKeyTreatsAutomaticAndNewAppAsGlobal() throws {
    let server = try #require(URL(string: "http://192.168.1.1:4610"))
    let global = SkillCache.Key(server: server, app: nil)
    #expect(global == .init(server: server, app: " "))
    #expect(global == .init(server: server, app: VoiceAppAutoPick.newAppName))
    #expect(global != .init(server: server, app: "claudio"))
}
