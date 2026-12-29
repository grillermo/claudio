#if os(iOS)
import SwiftUI
import UIKit
import ClaudioCore

extension View {
    /// Switches `subtab` when the user swipes inward from the left or right screen edge
    /// (previous or next subtab, without wrapping). Disabled when `isEnabled` is false (for
    /// example while a detail screen is pushed onto the navigation stack) or when there is no
    /// subtab in that edge's direction.
    func tasksSubtabEdgeSwipe(subtab: Binding<TasksSubtab>, isEnabled: Bool) -> some View {
        modifier(TasksSubtabSwipeModifier(subtab: subtab, isEnabled: isEnabled))
    }
}

private struct TasksSubtabSwipeModifier: ViewModifier {
    @Binding var subtab: TasksSubtab
    var isEnabled: Bool
    @State private var switchCount = 0

    func body(content: Content) -> some View {
        let canSwipeLeft = isEnabled && TasksSubtabSwipe.target(from: subtab, edge: .left) != nil
        let canSwipeRight = isEnabled && TasksSubtabSwipe.target(from: subtab, edge: .right) != nil
        content
            .gesture(
                ScreenEdgePan(edge: .left, isEnabled: canSwipeLeft) { translationX, velocityX in
                    handleEnd(edge: .left, translationX: translationX, velocityX: velocityX)
                }
            )
            .gesture(
                ScreenEdgePan(edge: .right, isEnabled: canSwipeRight) { translationX, velocityX in
                    handleEnd(edge: .right, translationX: translationX, velocityX: velocityX)
                }
            )
            .sensoryFeedback(.selection, trigger: switchCount)
    }

    private func handleEnd(edge: TasksSubtabSwipe.Edge, translationX: CGFloat, velocityX: CGFloat) {
        guard let next = TasksSubtabSwipe.destination(
            from: subtab,
            edge: edge,
            translationX: translationX,
            velocityX: velocityX
        ) else { return }
        subtab = next
        switchCount += 1
    }
}

/// A UIKit screen-edge pan that wins over list scrolling and row swipe gestures (both native
/// `.swipeActions` and `ApproveSwipeModifier`'s `UIPanGestureRecognizer`) when a drag starts at
/// the given screen edge and moves mostly horizontally inward.
private struct ScreenEdgePan: UIGestureRecognizerRepresentable {
    var edge: TasksSubtabSwipe.Edge
    var isEnabled: Bool
    var onEnd: (CGFloat, CGFloat) -> Void

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        var edge: TasksSubtabSwipe.Edge

        init(edge: TasksSubtabSwipe.Edge) {
            self.edge = edge
        }

        func gestureRecognizerShouldBegin(_ recognizer: UIGestureRecognizer) -> Bool {
            guard let pan = recognizer as? UIScreenEdgePanGestureRecognizer else { return false }
            let velocity = pan.velocity(in: pan.view)
            let vector = velocity == .zero ? pan.translation(in: pan.view) : velocity
            return TasksSubtabSwipe.claims(edge: edge, dx: vector.x, dy: vector.y)
        }

        /// Require list scrolling and row pan/swipe gestures to wait for this edge pan to fail,
        /// so an inward swipe from the screen edge switches lists instead of starting a row's
        /// approve, force-run or delete swipe. Other screen-edge recognizers (the opposite edge
        /// or the navigation stack's back gesture) are left alone.
        func gestureRecognizer(
            _ gestureRecognizer: UIGestureRecognizer,
            shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer
        ) -> Bool {
            otherGestureRecognizer is UIPanGestureRecognizer
                && !(otherGestureRecognizer is UIScreenEdgePanGestureRecognizer)
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator {
        Coordinator(edge: edge)
    }

    func makeUIGestureRecognizer(context: Context) -> UIScreenEdgePanGestureRecognizer {
        let pan = UIScreenEdgePanGestureRecognizer()
        pan.edges = rectEdge
        pan.maximumNumberOfTouches = 1
        pan.delegate = context.coordinator
        pan.isEnabled = isEnabled
        return pan
    }

    func updateUIGestureRecognizer(_ pan: UIScreenEdgePanGestureRecognizer, context: Context) {
        context.coordinator.edge = edge
        if pan.edges != rectEdge { pan.edges = rectEdge }
        if pan.isEnabled != isEnabled { pan.isEnabled = isEnabled }
    }

    func handleUIGestureRecognizerAction(_ pan: UIScreenEdgePanGestureRecognizer, context: Context) {
        guard pan.state == .ended else { return }
        let translation = pan.translation(in: pan.view)
        let velocity = pan.velocity(in: pan.view)
        onEnd(translation.x, velocity.x)
    }

    private var rectEdge: UIRectEdge {
        switch edge {
        case .left: .left
        case .right: .right
        }
    }
}
#endif
