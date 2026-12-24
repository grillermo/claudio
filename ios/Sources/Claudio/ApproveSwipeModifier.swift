#if os(iOS)
import SwiftUI
import UIKit
import ClaudioCore

extension View {
    /// Two-stage swipe right on a list row: a release about halfway calls `onApproveTask`, one
    /// at the far right calls `onApproveProject` (ApproveSwipe.action has the thresholds). The
    /// revealed background names what a release will do. Native swipe actions have only one
    /// full-swipe action, hence the custom drag. A nil `onApproveProject` (a task with no
    /// project) offers only the single approval.
    ///
    /// Put it on a NavigationLink's label, so the row keeps its own tap and chevron.
    func approveSwipe(
        isEnabled: Bool,
        projectName: String?,
        onApproveTask: @escaping () -> Void,
        onApproveProject: (() -> Void)?
    ) -> some View {
        modifier(ApproveSwipeModifier(
            isEnabled: isEnabled,
            projectName: projectName,
            onApproveTask: onApproveTask,
            onApproveProject: onApproveProject
        ))
    }
}

private struct ApproveSwipeModifier: ViewModifier {
    var isEnabled: Bool
    var projectName: String?
    var onApproveTask: () -> Void
    var onApproveProject: (() -> Void)?

    /// The drag as the haptics see it: letting go also changes the action, but must not buzz.
    private struct Drag: Equatable {
        var isActive = false
        var action = ApproveSwipeAction.none
    }

    @State private var drag = Drag()
    @State private var offset: CGFloat = 0
    @State private var width: CGFloat = 0

    func body(content: Content) -> some View {
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .offset(x: offset)
            .background(alignment: .leading) { reveal }
            // Keeps the row's text inside the row while it slides away.
            .clipped()
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            .gesture(RightwardPan(isEnabled: isEnabled, onChange: dragged, onEnd: released))
            .sensoryFeedback(trigger: drag) { old, new in
                guard new.isActive, old.action != new.action else { return nil }
                return .impact(weight: new.action == .project ? .heavy : .medium)
            }
    }

    @ViewBuilder private var reveal: some View {
        if offset > 0 {
            RoundedRectangle(cornerRadius: 10)
                .fill(color)
                .overlay(alignment: .leading) { label.padding(.horizontal, 8) }
                .frame(width: max(0, offset - 6))
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .animation(.easeOut(duration: 0.15), value: drag.action)
                .accessibilityHidden(true)
        }
    }

    private var label: some View {
        HStack(spacing: 6) {
            Image(systemName: drag.action == .project ? "checkmark.rectangle.stack.fill" : "checkmark.circle.fill")
            switch drag.action {
            case .none:
                EmptyView()
            case .task:
                Text("Approve")
            case .project:
                VStack(alignment: .leading, spacing: 0) {
                    Text("Approve project")
                    if let projectName { Text(projectName).font(.caption) }
                }
            }
        }
        .font(.subheadline.weight(.semibold))
        .lineLimit(1)
        .minimumScaleFactor(0.7)
        .foregroundStyle(.white)
    }

    private var color: Color {
        switch drag.action {
        case .none: .gray
        case .task: .green
        case .project: .indigo
        }
    }

    private func action(at distance: CGFloat) -> ApproveSwipeAction {
        ApproveSwipe.action(distance: distance, width: width, hasProject: onApproveProject != nil)
    }

    private func dragged(_ distance: CGFloat) {
        offset = min(max(0, distance), width)
        drag = Drag(isActive: true, action: action(at: distance))
    }

    /// `distance` is nil when the system cancelled the drag: the row only snaps back.
    private func released(_ distance: CGFloat?) {
        let action = distance.map(action(at:)) ?? .none
        // The label keeps naming the action while the row snaps back.
        drag = Drag(isActive: false, action: action)
        withAnimation(.snappy(duration: 0.25)) { offset = 0 }
        switch action {
        case .none: break
        case .task: onApproveTask()
        case .project: onApproveProject?()
        }
    }
}

/// A pan that begins only for clearly rightward drags (ApproveSwipe.claims), so the list keeps
/// every other one. A SwiftUI DragGesture cannot refuse a drag by its direction, and on a row
/// it blocks the list's scrolling.
private struct RightwardPan: UIGestureRecognizerRepresentable {
    var isEnabled: Bool
    var onChange: (CGFloat) -> Void
    /// The distance on release; nil when the drag was cancelled.
    var onEnd: (CGFloat?) -> Void

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizerShouldBegin(_ recognizer: UIGestureRecognizer) -> Bool {
            guard let pan = recognizer as? UIPanGestureRecognizer else { return false }
            let velocity = pan.velocity(in: pan.view)
            return ApproveSwipe.claims(dx: velocity.x, dy: velocity.y)
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
        let pan = UIPanGestureRecognizer()
        pan.maximumNumberOfTouches = 1
        pan.delegate = context.coordinator
        pan.isEnabled = isEnabled
        return pan
    }

    func updateUIGestureRecognizer(_ pan: UIPanGestureRecognizer, context: Context) {
        // Disabling mid-drag cancels it.
        if pan.isEnabled != isEnabled { pan.isEnabled = isEnabled }
    }

    func handleUIGestureRecognizerAction(_ pan: UIPanGestureRecognizer, context: Context) {
        let distance = pan.translation(in: pan.view).x
        switch pan.state {
        case .began, .changed: onChange(distance)
        case .ended: onEnd(distance)
        case .cancelled, .failed: onEnd(nil)
        default: break
        }
    }
}
#endif
