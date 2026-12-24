#if os(macOS)
import SwiftUI

/// The Graph menu: zoom and the graph toolbar's filter and direction, for the app graph on
/// screen (`focusedGraph`, published by GraphView).
struct MacGraphCommands: Commands {
    @FocusedValue(\.focusedGraph) private var graph

    var body: some Commands {
        CommandMenu("Graph") {
            Button("Reset Zoom") { graph?.resetZoom() }
                .keyboardShortcut("0")
                .disabled(graph == nil)
            Button("Zoom In") { graph?.zoomIn() }
                .keyboardShortcut("=")
                .disabled(graph == nil)
            Button("Zoom Out") { graph?.zoomOut() }
                .keyboardShortcut("-")
                .disabled(graph == nil)
            Divider()
            Button(graph?.showDoneTasks == true ? "Hide Done Tasks" : "Show Done Tasks") {
                graph?.toggleShowDone?()
            }
            .disabled(graph?.toggleShowDone == nil)
            Button("Switch Direction") { graph?.toggleDirection?() }
                .disabled(graph?.toggleDirection == nil)
        }
    }
}
#endif
