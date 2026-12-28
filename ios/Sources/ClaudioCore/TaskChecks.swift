import Foundation

/// One test, type check, lint or build command the task's agent ran, summed up over its runs,
/// as GET /api/tasks/{id}/checks lists it. The runner records them when the task merges.
public struct TaskCheck: Decodable, Hashable, Sendable {
    /// How the last run ended. Unknown means it ran but nothing shows how it ended (a pipe hid
    /// its exit status, say), so it must never read as a pass.
    public enum Result: String, Decodable, Hashable, Sendable {
        case passed, failed, unknown

        /// A result this app does not know is unknown, not an error.
        public init(from decoder: any Decoder) throws {
            self = Result(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
        }

        public var label: String {
            switch self {
            case .passed: "Passed"
            case .failed: "Failed"
            case .unknown: "Unknown"
            }
        }
    }

    public var kind: String // test, typecheck, lint or build
    public var command: String
    public var runs: Int
    public var lastResult: Result

    public init(kind: String, command: String, runs: Int, lastResult: Result) {
        self.kind = kind
        self.command = command
        self.runs = runs
        self.lastResult = lastResult
    }

    public var kindLabel: String {
        switch kind {
        case "test": "Test"
        case "typecheck": "Type check"
        case "lint": "Lint"
        case "build": "Build"
        default: kind.capitalized
        }
    }

    /// "3 runs", or nil for a single run.
    public var runsLabel: String? { runs > 1 ? "\(runs) runs" : nil }
}

/// What the task details' Verification section shows.
public struct TaskVerification: Hashable, Sendable {
    /// In the server's order: by kind, then by command.
    public var checks: [TaskCheck]

    /// Nil hides the section: the task is not merged, its agent ran no checks or is not one the
    /// runner reads (agy), or the server does not have the route.
    public init?(checks: [TaskCheck]) {
        guard !checks.isEmpty else { return nil }
        self.checks = checks
    }

    /// Failed when any check failed, and passed only when every one did.
    public var result: TaskCheck.Result {
        if count(.failed) > 0 { return .failed }
        return count(.unknown) > 0 ? .unknown : .passed
    }

    /// "All 3 checks passed", or how many ended each way: "4 checks: 1 failed, 1 passed, 2 unknown".
    public var headline: String {
        let total = checks.count
        let counts = [TaskCheck.Result.failed, .passed, .unknown].filter { count($0) > 0 }
        if counts == [.passed] {
            return total == 1 ? "1 check passed" : "All \(total) checks passed"
        }
        let parts = counts.map { "\(count($0)) \($0.rawValue)" }.joined(separator: ", ")
        return "\(total) \(total == 1 ? "check" : "checks"): \(parts)"
    }

    private func count(_ result: TaskCheck.Result) -> Int {
        checks.count { $0.lastResult == result }
    }
}
