import Testing
import ClaudioCore

@Test func newTaskComposerIsHalfAgainAsTall() {
    #expect(NewTaskLayout.editorLines == 5...15)
    #expect(NewTaskLayout.sheetFraction == 0.75)
    #expect(NewTaskLayout.panelSize.width == 560)
    #expect(NewTaskLayout.panelSize.height == 660)
}

@Test func newTaskSizesNeverShrink() {
    #expect(NewTaskLayout.editorLines.lowerBound >= NewTaskLayout.baseEditorLines.lowerBound)
    #expect(NewTaskLayout.editorLines.upperBound >= NewTaskLayout.baseEditorLines.upperBound)
    #expect(NewTaskLayout.sheetFraction <= 1)
}
