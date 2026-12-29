import Foundation

/// Which done tasks the user has seen, on any device (GET and POST /api/task-views). Marks are
/// only ever added, so a device merges what it gets and sends what the server lacks.
public struct TaskViews: Codable, Equatable, Sendable {
    /// Task ids whose row was on screen, and whose details were opened; oldest first.
    public var viewed: [Int64]
    public var opened: [Int64]
    /// Unix seconds; tasks completed before it start as viewed. The earliest device's wins.
    public var baseline: Int64?
    /// Unix seconds; tasks completed at or before it count as viewed (set by "Mark all as read").
    /// The latest device's wins.
    public var viewedBefore: Int64?

    public init(
        viewed: [Int64] = [],
        opened: [Int64] = [],
        baseline: Int64? = nil,
        viewedBefore: Int64? = nil
    ) {
        self.viewed = viewed
        self.opened = opened
        self.baseline = baseline
        self.viewedBefore = viewedBefore
    }

    public var isEmpty: Bool {
        viewed.isEmpty && opened.isEmpty && baseline == nil && viewedBefore == nil
    }

    /// These marks with `other`'s added, each list capped like SeenTasks.
    public func merging(_ other: TaskViews) -> TaskViews {
        func union(_ a: [Int64], _ b: [Int64]) -> [Int64] {
            let have = Set(a)
            return Array((a + b.filter { !have.contains($0) }).suffix(SeenTasks.defaultCap))
        }
        return TaskViews(
            viewed: union(viewed, other.viewed),
            opened: union(opened, other.opened),
            baseline: [baseline, other.baseline].compactMap(\.self).min(),
            viewedBefore: [viewedBefore, other.viewedBefore].compactMap(\.self).filter { $0 > 0 }.max()
        )
    }

    /// What `server` does not have yet, also marks made offline or before the server kept any.
    /// Only the newest ones: the server returns no more than that.
    public func missing(from server: TaskViews) -> TaskViews {
        let viewed = Set(server.viewed), opened = Set(server.opened)
        let oldest = server.viewed.count >= SeenTasks.defaultCap ? server.viewed.min() ?? 0 : 0
        return TaskViews(
            viewed: self.viewed.filter { $0 > oldest && !viewed.contains($0) },
            opened: self.opened.filter { $0 > oldest && !opened.contains($0) },
            baseline: baseline.flatMap { mine in mine < (server.baseline ?? .max) ? mine : nil },
            viewedBefore: viewedBefore.flatMap { mine in mine > (server.viewedBefore ?? 0) ? mine : nil }
        )
    }
}
