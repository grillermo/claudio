import Testing
import ClaudioCore

@Test func parsesTheDefault() throws {
    let spec = try #require(HotKeySpec(parsing: "ctrl+opt+space"))
    #expect(spec.keyCode == 49)
    #expect(spec.carbonModifiers == HotKeySpec.controlKey | HotKeySpec.optionKey)
    #expect(spec.display == "⌃⌥Space")
    #expect(HotKeySpec(parsing: HotKeySpec.defaultStored) == spec)
}

@Test func acceptsSymbolsAliasesAnyOrderAndCase() {
    #expect(HotKeySpec(parsing: "⌥⌃Space") == HotKeySpec(parsing: "ctrl+opt+space"))
    #expect(HotKeySpec(parsing: "Option+Control+SPACE") == HotKeySpec(parsing: "ctrl+opt+space"))
    #expect(HotKeySpec(parsing: " ctrl + alt + space ") == HotKeySpec(parsing: "ctrl+opt+space"))
    #expect(HotKeySpec(parsing: "cmd+shift+n")?.keyCode == 45)
    #expect(HotKeySpec(parsing: "⇧⌘N")?.keyCode == 45)
    #expect(HotKeySpec(parsing: "ctrl+opt+1")?.display == "⌃⌥1")
}

@Test func needsAModifierAndOneKnownKey() {
    #expect(HotKeySpec(parsing: "") == nil)
    #expect(HotKeySpec(parsing: "space") == nil)
    #expect(HotKeySpec(parsing: "ctrl+") == nil)
    #expect(HotKeySpec(parsing: "ctrl+opt") == nil)
    #expect(HotKeySpec(parsing: "ctrl+f13") == nil)
    #expect(HotKeySpec(parsing: "ctrl+a+b") == nil)
}

@Test func storedValueRoundTrips() throws {
    let spec = try #require(HotKeySpec(parsing: "cmd+shift+n"))
    #expect(spec.stored == "shift+cmd+n")
    #expect(HotKeySpec(parsing: spec.stored) == spec)
    #expect(spec.display == "⇧⌘N")
}

@Test func displaysEveryModifierInMacOrder() throws {
    let spec = try #require(HotKeySpec(parsing: "cmd+shift+opt+ctrl+return"))
    #expect(spec.display == "⌃⌥⇧⌘Return")
    #expect(spec.stored == "ctrl+opt+shift+cmd+return")
}
