/// Where a screen is shown. Task details and questions are both pushed on a tab's stack and
/// opened in sheets, so the screen cannot tell from its own type.
public enum ScreenPresentation: Equatable, Sendable, CaseIterable {
    /// A tab's root, or any screen pushed from it (iOS).
    case tabStack
    /// Inside a sheet, whose navigation bar only holds the sheet's own buttons.
    case sheet

    /// Whether the navigation bar shows the status items: the connection plug and the
    /// three-dot menu.
    public var showsStatusItems: Bool {
        switch self {
        case .tabStack: return true
        case .sheet: return false
        }
    }
}
