import Testing
@testable import ClaudioCore

@Test func statusItemsShowOnEveryScreenOfATabStack() {
    #expect(ScreenPresentation.tabStack.showsStatusItems)
}

@Test func statusItemsStayOutOfSheets() {
    #expect(!ScreenPresentation.sheet.showsStatusItems)
}
