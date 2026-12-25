import Testing
import ClaudioCore

struct HangMonitorTests {
    /// Ticks every half second from `from` to `to`, with the main thread last answering at `pong`.
    private func run(_ monitor: inout HangMonitor, from: Double, to: Double, pong: Double? = nil) -> [HangMonitor.Report] {
        stride(from: from, through: to, by: 0.5).compactMap { monitor.tick(now: $0, lastPong: pong ?? $0 - 0.5) }
    }

    @Test func aResponsiveMainThreadReportsNothing() {
        var m = HangMonitor()
        #expect(run(&m, from: 100, to: 130).isEmpty)
    }

    @Test func aStallIsReportedOnceThenRepeatedThenEnded() {
        var m = HangMonitor()
        _ = run(&m, from: 100, to: 102)
        #expect(run(&m, from: 102.5, to: 109, pong: 102) == [.began(seconds: 2), .still(seconds: 7)])
        #expect(run(&m, from: 109.5, to: 111) == [.ended(seconds: 7)])
    }

    @Test func timeSuspendedIsNotAHang() {
        var m = HangMonitor()
        _ = run(&m, from: 100, to: 102)
        // The whole process stopped for a minute; the main thread has not answered yet.
        #expect(m.tick(now: 162, lastPong: 102) == nil)
        #expect(run(&m, from: 162.5, to: 163.5, pong: 102).isEmpty)
        #expect(run(&m, from: 164, to: 164, pong: 102) == [.began(seconds: 2)])
    }
}
