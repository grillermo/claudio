import Foundation

/// What releasing a swipe-right on an Inbox draft row does.
public enum ApproveSwipeAction: Equatable, Sendable {
    /// Too short: the row snaps back and nothing happens.
    case none
    /// Approve that one task.
    case task
    /// Approve the task's whole project.
    case project
}

/// The rules of the two-stage approve swipe: about halfway approves the task, all the way
/// to the right approves its project.
public enum ApproveSwipe {
    /// Share of the row's width from which a release approves the task.
    public static let taskThreshold = 0.3
    /// Share of the row's width from which a release approves the project.
    public static let projectThreshold = 0.7
    /// A drag is the swipe's only when it goes right at least this many times faster than it
    /// goes up or down; anything else is left to the list's scrolling.
    public static let horizontalBias = 1.5

    /// What a release does after dragging `distance` to the right on a row `width` wide. A
    /// task with no project only ever gets the single approval.
    public static func action(distance: Double, width: Double, hasProject: Bool) -> ApproveSwipeAction {
        guard width > 0 else { return .none }
        let share = distance / width
        if share < taskThreshold { return .none }
        return hasProject && share >= projectThreshold ? .project : .task
    }

    /// True when a drag starting with this direction (right and down are positive) is clearly
    /// a rightward swipe.
    public static func claims(dx: Double, dy: Double) -> Bool {
        dx > 0 && dx >= abs(dy) * horizontalBias
    }
}
