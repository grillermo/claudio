#if os(macOS)
import ClaudioCore
import SwiftUI

/// The task on screen in TaskDetailsView, so the Task menu can act on it.
struct FocusedTaskActions {
    var task: ClaudioTask
    /// Nil when the screen offers no Show in App Graph (the graph's own task sheet).
    var showInGraph: (() -> Void)?
    /// Nil when the task takes no follow-up (FollowUpContext).
    var addFollowUp: (() -> Void)?
    /// Nil unless the server offers approve (a draft).
    var approve: (() -> Void)?
    /// Asks first, with the screen's own confirmation.
    var delete: (() -> Void)?
}

/// The app graph on screen, for the Graph menu.
struct FocusedGraphActions {
    var resetZoom: () -> Void
    var zoomIn: () -> Void
    var zoomOut: () -> Void
    var showDoneTasks: Bool
    /// Nil while only one task's graph is shown, which always has its done tasks.
    var toggleShowDone: (() -> Void)?
    /// Nil in the column layout, which has no direction.
    var toggleDirection: (() -> Void)?
}

extension FocusedValues {
    @Entry var macWindow: MacWindowModel?
    @Entry var focusedTask: FocusedTaskActions?
    @Entry var focusedGraph: FocusedGraphActions?
}
#endif
