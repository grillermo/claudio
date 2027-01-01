#if os(macOS)
import AppKit
import ClaudioCore

/// Runs `herdr-app`, Herdr.app's CLI, which drives its open window (see HerdrLink for what it is
/// asked to do). Not Homebrew's `herdr`: that is the separate terminal version, with a server of
/// its own that isn't running when the user works in Herdr.app.
enum HerdrCLI {
    enum Failure: LocalizedError {
        case notInstalled
        case commandFailed(String)
        case windowDidNotOpen

        var errorDescription: String? {
            switch self {
            case .notInstalled: "Herdr's herdr-app command isn't installed (checked ~/.local/bin, Homebrew and PATH)."
            case .commandFailed(let message): message
            case .windowDidNotOpen: "Herdr was started, but its window didn't open in time. Try again."
            }
        }
    }

    private static let bundleID = "dev.herdr.app"

    /// Opens the task's tab and brings Herdr to the front, starting Herdr first if it is closed.
    static func openTab(for task: ClaudioTask) async throws {
        let listing = try await listSpaces()
        let here = hostName()
        guard let arguments = try HerdrLink.openArguments(
            for: task, listing: listing, folder: folder(for: task, thisMachine: here), thisMachine: here
        ) else { return }
        _ = try await run(arguments)
        try? await activate()
    }

    /// The worktree if it is on this Mac and still there (Herdr refuses a missing folder), else home.
    private static func folder(for task: ClaudioTask, thisMachine: String) -> String {
        var isDirectory: ObjCBool = false
        if let worktree = HerdrLink.localWorktree(for: task, thisMachine: thisMachine),
           FileManager.default.fileExists(atPath: worktree, isDirectory: &isDirectory), isDirectory.boolValue {
            return worktree
        }
        return NSHomeDirectory()
    }

    /// What the runner calls this Mac, since it uses the same host name. Not
    /// ProcessInfo.hostName, which can wait on DNS.
    private static func hostName() -> String {
        var buffer = [CChar](repeating: 0, count: 256)
        guard gethostname(&buffer, buffer.count - 1) == 0 else { return "" }
        return String(decoding: buffer.prefix { $0 != 0 }.map(UInt8.init(bitPattern:)), as: UTF8.self)
    }

    private static func listSpaces() async throws -> Data {
        do {
            return try await run(["ls"])
        } catch Failure.commandFailed(let message) {
            guard message.contains("no Herdr window") else { throw Failure.commandFailed(message) }
        }
        try await activate()
        for _ in 0..<40 {
            try await Task.sleep(for: .milliseconds(250))
            if let listing = try? await run(["ls"]) { return listing }
        }
        throw Failure.windowDidNotOpen
    }

    /// Opens Herdr, or brings it to the front when it is already open.
    @MainActor
    private static func activate() async throws {
        guard let app = NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundleID) else {
            throw Failure.notInstalled
        }
        _ = try await NSWorkspace.shared.openApplication(at: app, configuration: NSWorkspace.OpenConfiguration())
    }

    /// The usual install locations first: a GUI app's PATH usually misses them.
    private static func executableURL() throws -> URL {
        let path = ProcessInfo.processInfo.environment["PATH"] ?? ""
        let folders = [NSHomeDirectory() + "/.local/bin", "/opt/homebrew/bin", "/usr/local/bin"]
            + path.split(separator: ":").map(String.init)
        guard let found = folders.map({ $0 + "/herdr-app" })
            .first(where: { FileManager.default.isExecutableFile(atPath: $0) })
        else { throw Failure.notInstalled }
        return URL(fileURLWithPath: found)
    }

    /// Off the main actor, since it waits for the command to exit.
    private static func run(_ arguments: [String]) async throws -> Data {
        try await Task.detached {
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
                // `do` prints its error as JSON on stdout, the rest goes to stderr.
                let message = String(decoding: errorOutput.isEmpty ? output : errorOutput, as: UTF8.self)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                throw Failure.commandFailed(message.isEmpty ? "herdr-app exited with status \(p.terminationStatus)" : message)
            }
            return output
        }.value
    }
}
#endif
