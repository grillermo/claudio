import Foundation
import Testing
import ClaudioCore

@Test func sidebarFixedRowsComeFirstThenAppsInServerOrder() {
    let apps = ["claudio", "lumen-notes"]
    #expect(SidebarItem.rows(apps: apps) == [.inbox, .completed, .queue, .app("claudio"), .app("lumen-notes")])
}

@Test func commandDigitsPickTheFixedRows() {
    #expect(SidebarItem.forShortcut(1) == .inbox)
    #expect(SidebarItem.forShortcut(2) == .completed)
    #expect(SidebarItem.forShortcut(3) == .queue)
    #expect(SidebarItem.forShortcut(4) == nil)
    #expect(SidebarItem.forShortcut(0) == nil)
}

@Test func appRowsAreTheOnlyOnesWithoutAListColumn() {
    #expect(SidebarItem.inbox.hasListColumn)
    #expect(SidebarItem.completed.hasListColumn)
    #expect(SidebarItem.queue.hasListColumn == false)
    #expect(SidebarItem.app("claudio").hasListColumn == false)
}

@Test func sidebarItemsHaveStableIDs() {
    #expect(SidebarItem.app("x").id == "app:x")
    #expect(SidebarItem.inbox.id == "inbox")
}
