#if os(macOS)
import ClaudioCore
import Observation
import SwiftUI

/// One per window: the routing state (MacWindowState) plus the sheets it opens.
@MainActor @Observable
final class MacWindowModel {
    var state = MacWindowState()
    var showingNewTask = false
    var showingSettings = false
    /// The ⌘K command palette (CommandPaletteView) over the window.
    var showingPalette = false

    /// Opens the target's app graph; GraphView centers and highlights the node.
    func showInGraph(_ target: GraphFocusTarget, store: InboxStore) {
        store.graphFocus = target
        state.showGraph(app: target.app)
    }

    /// A task was just created (New Task, a follow-up, a fix): show it in its app's graph.
    func showCreated(_ task: ClaudioTask, store: InboxStore) {
        showInGraph(GraphFocusTarget(createdTask: task), store: store)
    }
}
#endif
