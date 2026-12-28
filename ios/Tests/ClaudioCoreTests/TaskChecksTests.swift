import Foundation
import Testing
import ClaudioCore

@Suite struct TaskChecksTests {
    private func check(_ result: TaskCheck.Result, kind: String = "test", runs: Int = 1) -> TaskCheck {
        TaskCheck(kind: kind, command: "go test ./...", runs: runs, lastResult: result)
    }

    @Test func decodesTheServersList() throws {
        let data = Data("""
        [{"kind":"test","command":"go test ./...","runs":3,"last_result":"passed","last_run_at":"2026-12-20T10:00:00Z"},
         {"kind":"typecheck","command":"tsc","runs":1,"last_result":"failed","last_run_at":"2026-12-20T10:01:00Z"},
         {"kind":"lint","command":"go vet ./...","runs":2,"last_result":"unknown","last_run_at":"2026-12-20T10:02:00.5Z"}]
        """.utf8)
        let checks = try JSON.decoder.decode([TaskCheck].self, from: data)
        #expect(checks.map(\.command) == ["go test ./...", "tsc", "go vet ./..."])
        #expect(checks.map(\.lastResult) == [.passed, .failed, .unknown])
        #expect(checks.map(\.runs) == [3, 1, 2])
    }

    @Test func aNewerServersKindAndResultStillDecode() throws {
        let data = Data("""
        [{"kind":"format","command":"gofmt","runs":1,"last_result":"skipped","last_run_at":"2026-12-20T10:00:00Z"}]
        """.utf8)
        let checks = try JSON.decoder.decode([TaskCheck].self, from: data)
        #expect(checks.first?.lastResult == .unknown)
        #expect(checks.first?.kindLabel == "Format")
    }

    @Test func routeNamesTheTask() {
        let base = URL(string: "http://pc:4610")!
        #expect(APIRoutes.taskChecks(base, id: 1182).absoluteString == "http://pc:4610/api/tasks/1182/checks")
    }

    @Test func labelsKindsAndRepeatedRuns() {
        #expect(["test", "typecheck", "lint", "build"].map { check(.passed, kind: $0).kindLabel }
            == ["Test", "Type check", "Lint", "Build"])
        #expect(check(.passed, runs: 1).runsLabel == nil)
        #expect(check(.passed, runs: 4).runsLabel == "4 runs")
    }

    @Test func noChecksHideTheSection() {
        #expect(TaskVerification(checks: []) == nil)
    }

    @Test(arguments: [
        ([.passed], .passed, "1 check passed"),
        ([.passed, .passed], .passed, "All 2 checks passed"),
        ([.failed], .failed, "1 check: 1 failed"),
        ([.unknown], .unknown, "1 check: 1 unknown"),
        ([.passed, .unknown], .unknown, "2 checks: 1 passed, 1 unknown"),
        ([.unknown, .passed, .failed, .unknown], .failed, "4 checks: 1 failed, 1 passed, 2 unknown"),
    ] as [([TaskCheck.Result], TaskCheck.Result, String)])
    func sumsUpTheResults(results: [TaskCheck.Result], overall: TaskCheck.Result, headline: String) throws {
        let verification = try #require(TaskVerification(checks: results.map { check($0) }))
        #expect(verification.result == overall)
        #expect(verification.headline == headline)
        #expect(verification.checks.map(\.lastResult) == results)
    }
}
