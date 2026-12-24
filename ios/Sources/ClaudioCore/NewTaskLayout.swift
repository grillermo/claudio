import Foundation

/// The New Task composer's sizes (VoiceTaskSheet on iOS, NewTaskPanel on the Mac), kept as
/// plain values so the 50%-taller rule is tested. Every size is the old one times `growth`,
/// rounded up.
public enum NewTaskLayout {
    /// How much taller the composer is than its first version.
    public static let growth = 1.5

    /// The first version's sizes, before `growth`.
    public static let baseEditorLines = 3...10
    public static let baseSheetFraction = 0.5
    public static let basePanelSize = (width: 560.0, height: 440.0)

    /// The prompt editor's line range: it starts this tall and scrolls past the upper bound.
    public static var editorLines: ClosedRange<Int> {
        scaled(baseEditorLines.lowerBound)...scaled(baseEditorLines.upperBound)
    }

    /// The iPhone sheet's first detent, as a fraction of the screen (the old .medium is 0.5);
    /// it can still be dragged to .large.
    public static var sheetFraction: Double { min(baseSheetFraction * growth, 1) }

    /// The Mac's floating New Task panel: as wide as before, `growth` times as tall.
    public static var panelSize: (width: Double, height: Double) {
        (basePanelSize.width, (basePanelSize.height * growth).rounded(.up))
    }

    static func scaled(_ value: Int) -> Int {
        Int((Double(value) * growth).rounded(.up))
    }
}
