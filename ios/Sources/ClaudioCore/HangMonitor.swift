import Foundation

/// Decides when the main thread is hung, from a background thread's ticks: each tick the watcher
/// asks the main thread to answer, and passes when it last did. Pure; times are seconds of
/// system uptime.
public struct HangMonitor: Sendable {
    public enum Report: Equatable, Sendable {
        /// No answer for `threshold` seconds.
        case began(seconds: Int)
        /// Still none, every `repeatEvery` seconds, so the log shows how long it lasted even when
        /// the app is killed before recovering.
        case still(seconds: Int)
        case ended(seconds: Int)
    }

    private let threshold: Double
    private let repeatEvery: Double
    /// Ticks further apart than this mean the whole process was stopped (suspended in the
    /// background), not that the main thread alone was busy.
    private let maxGap: Double
    private var lastTick: Double?
    /// Silence is counted from here at the earliest.
    private var floor = 0.0
    private var hungSince: Double?
    private var lastReport = 0.0

    public init(threshold: Double = 2, repeatEvery: Double = 5, maxGap: Double = 3) {
        self.threshold = threshold
        self.repeatEvery = repeatEvery
        self.maxGap = maxGap
    }

    public mutating func tick(now: Double, lastPong: Double) -> Report? {
        let resumed = lastTick.map { now - $0 > maxGap } ?? true
        lastTick = now
        if resumed {
            floor = now
            hungSince = nil
            return nil
        }
        let answered = max(lastPong, floor)
        if let since = hungSince {
            if now - answered < threshold {
                hungSince = nil
                return .ended(seconds: Int(answered - since))
            }
            guard now - lastReport >= repeatEvery else { return nil }
            lastReport = now
            return .still(seconds: Int(now - since))
        }
        guard now - answered >= threshold else { return nil }
        hungSince = answered
        lastReport = now
        return .began(seconds: Int(now - answered))
    }
}
