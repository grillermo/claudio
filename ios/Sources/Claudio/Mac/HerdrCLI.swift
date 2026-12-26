#if os(macOS)
import Foundation

/// Talks to the `herdr` CLI's socket API to open a new tab and type a command into it: how the
/// Mac build opens a task's tmux session in Herdr (see HerdrLink for the command itself).
enum HerdrCLI {
    enum Failure: LocalizedError {
        case notInstalled
        case commandFailed(String)
        case unexpectedOutput

        var errorDescription: String? {
            switch self {
            case .notInstalled: "Herdr isn't installed (checked Homebrew and ~/.local/bin)."
            case .commandFailed(let message): message
            case .unexpectedOutput: "Herdr's response didn't include a new pane."
            }
        }
    }

    /// Creates a new tab (`--cwd` when given) and types `command` into its pane.
    static func openTab(label: String, cwd: String?, command: String) throws {
        var createArgs = ["tab", "create", "--label", label, "--focus"]
        if let cwd { createArgs += ["--cwd", cwd] }
        let created = try run(createArgs)
        guard let paneID = paneID(fromTabCreateOutput: created) else { throw Failure.unexpectedOutput }
        _ = try run(["pane", "run", paneID, command])
    }

    private static func paneID(fromTabCreateOutput output: Data) -> String? {
        guard let json = try? JSONSerialization.jsonObject(with: output) as? [String: Any],
              let result = json["result"] as? [String: Any],
              let rootPane = result["root_pane"] as? [String: Any],
              let paneID = rootPane["pane_id"] as? String
        else { return nil }
        return paneID
    }

    /// Mirrors how VVTerm's `hc` probe finds its own CLI: PATH, then the install locations a
    /// GUI app's inherited PATH usually misses.
    private static let candidatePaths = [
        "/opt/homebrew/bin/herdr",
        "/usr/local/bin/herdr",
        NSHomeDirectory() + "/.local/bin/herdr",
    ]

    private static func executableURL() throws -> URL {
        if let onPath = ProcessInfo.processInfo.environment["PATH"]?
            .split(separator: ":")
            .map({ "\($0)/herdr" })
            .first(where: { FileManager.default.isExecutableFile(atPath: $0) }) {
            return URL(fileURLWithPath: onPath)
        }
        for path in candidatePaths where FileManager.default.isExecutableFile(atPath: path) {
            return URL(fileURLWithPath: path)
        }
        throw Failure.notInstalled
    }

    @discardableResult
    private static func run(_ arguments: [String]) throws -> Data {
        let p = Process()
        p.executableURL = try executableURL()
        p.arguments = arguments
        let stdout = Pipe()
        let stderr = Pipe()
        p.standardOutput = stdout
        p.standardError = stderr
        try p.run()
        let output = stdout.fileHandleForReading.readDataToEndOfFile()
        let errorOutput = stderr.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        guard p.terminationStatus == 0 else {
            let message = String(decoding: errorOutput, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw Failure.commandFailed(message.isEmpty ? "herdr exited with status \(p.terminationStatus)" : message)
        }
        return output
    }
}
#endif
