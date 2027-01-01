import Foundation

/// Builds the Herdr tab Claudio opens for a task's tmux session on macOS. VVTerm (the iOS
/// build's "Open in VVTerm" action) has no Mac app, so the Mac build opens Herdr.app instead: a
/// new tab, in one space for every task, whose program is the tmux attach. The Mac target runs
/// what this builds with Herdr.app's own CLI, `herdr-app` (HerdrCLI).
public enum HerdrLink {
    /// The one Herdr space every task's tab goes in, whatever the task's app.
    public static let spaceName = "claudio"

    public enum ListingError: LocalizedError {
        case unreadable

        public var errorDescription: String? { "Couldn't read the list of spaces from herdr-app." }
    }

    /// Whether a task has enough recorded to open in Herdr.
    public static func canOpen(machine: String?, tmuxSession: String?) -> Bool {
        trimmed(machine) != nil && trimmed(tmuxSession) != nil
    }

    public static func canOpen(for task: ClaudioTask) -> Bool {
        canOpen(machine: task.runnerMachine, tmuxSession: task.tmuxSession)
    }

    /// Whether the runner is the Mac the app runs on (`thisMachine`, its host name). Both are
    /// host names, which may differ in case and carry a domain ("immunemac.local").
    public static func isLocal(machine: String?, thisMachine: String) -> Bool {
        guard let machine = trimmed(machine), let here = trimmed(thisMachine) else { return false }
        return shortName(machine) == shortName(here)
    }

    /// The task's worktree when it is on this Mac, else nil: a folder on another machine means
    /// nothing to a tab that starts here.
    public static func localWorktree(for task: ClaudioTask, thisMachine: String) -> String? {
        guard isLocal(machine: task.runnerMachine, thisMachine: thisMachine) else { return nil }
        return trimmed(task.worktreePath)
    }

    /// The new tab's program: attaches here when the runner is this Mac, else over ssh. A shell
    /// follows it, so the tab stays after tmux exits. When the attach fails it waits for Return
    /// first, since what the user's shell prints at startup can push the error off the screen.
    ///
    /// Both sides run tmux from an interactive login shell, since neither Herdr nor a command
    /// given to ssh has Homebrew on its PATH.
    public static func argv(machine: String, session: String, thisMachine: String) -> [String] {
        let attach = "tmux attach-session -t \(shellQuoted("=" + session))"
        let command: String
        if isLocal(machine: machine, thisMachine: thisMachine) {
            command = attach
        } else {
            let remote = "exec \"$SHELL\" -lic \(shellQuoted(attach))"
            command = "ssh -t -- \(shellQuoted(sshHost(machine))) \(shellQuoted(remote))"
        }
        return ["/bin/zsh", "-lic", "\(command) || \(pause); exec /bin/zsh -li"]
    }

    /// zsh's `read` with a prompt.
    private static let pause = "read -r '?Could not attach to the tmux session (see above). Press Return for a shell. '"

    /// The tab's name: app, task id and a short title.
    public static func tabName(for task: ClaudioTask) -> String {
        let limit = 32
        let title = task.title.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        let short = title.count > limit
            ? title.prefix(limit - 1).trimmingCharacters(in: .whitespaces) + "…"
            : title
        return "\(task.app) #\(task.id)" + (short.isEmpty ? "" : " \(short)")
    }

    /// The id of the `claudio` space in `herdr-app ls` output, or nil when there is none. A space
    /// that lives on another machine doesn't count: its tabs start there, not on this Mac.
    public static func spaceID(inListing listing: Data) throws -> String? {
        guard let json = try? JSONSerialization.jsonObject(with: listing) as? [String: Any],
              let spaces = json["spaces"] as? [[String: Any]]
        else { throw ListingError.unreadable }
        return spaces.first { space in
            let machine = space["machine"] ?? NSNull()
            let onThisMac = machine is NSNull || (machine as? String) == ""
            return space["name"] as? String == spaceName && onThisMac
        }?["id"] as? String
    }

    /// The `herdr-app` arguments that open the task's tab, given what `herdr-app ls` printed: a
    /// tab in the `claudio` space, or that space with the tab as its first. Nil when the task has
    /// no runner machine or tmux session.
    public static func openArguments(
        for task: ClaudioTask, listing: Data, folder: String, thisMachine: String
    ) throws -> [String]? {
        guard let machine = trimmed(task.runnerMachine), let session = trimmed(task.tmuxSession) else { return nil }
        let program = argv(machine: machine, session: session, thisMachine: thisMachine)
        let encoder = JSONEncoder()
        encoder.outputFormatting = .withoutEscapingSlashes
        let argvJSON = String(decoding: try encoder.encode(program), as: UTF8.self)
        let target = if let space = try spaceID(inListing: listing) {
            ["tab.new", "--space", space, "--name", tabName(for: task)]
        } else {
            ["space.new", "--name", spaceName, "--tab", tabName(for: task)]
        }
        return ["do"] + target + ["--folder", folder, "--argv", argvJSON]
    }

    /// The name to ssh to. Lowercased because the runner reports its host name as is ("PC") while
    /// ssh config matches `Host` names case-sensitively.
    private static func sshHost(_ machine: String) -> String {
        let name = machine.lowercased()
        return name.hasSuffix(".local") ? String(name.dropLast(".local".count)) : name
    }

    private static func shortName(_ host: String) -> String {
        host.lowercased().split(separator: ".").first.map(String.init) ?? ""
    }

    private static func trimmed(_ value: String?) -> String? {
        guard let value = value?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else { return nil }
        return value
    }

    private static func shellQuoted(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
}
