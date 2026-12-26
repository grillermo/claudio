import Foundation

/// Builds the Herdr tab Claudio opens for a task's tmux session on macOS. VVTerm (the iOS
/// build's "Open in VVTerm" action) has no Mac app, so the Mac build opens Herdr instead: a new
/// tab, with the attach command typed into it directly rather than copied for pasting.
public enum HerdrLink {
    /// The machine Herdr.app itself runs on. A task's tmux session always lives on its own
    /// runner machine, so reaching it from Herdr needs ssh unless that runner is this machine.
    public static let herdrMachine = "immunemac"

    /// Whether a task has enough recorded to open in Herdr.
    public static func canOpen(machine: String?, tmuxSession: String?) -> Bool {
        trimmed(machine) != nil && trimmed(tmuxSession) != nil
    }

    public static func canOpen(for task: ClaudioTask) -> Bool {
        canOpen(machine: task.runnerMachine, tmuxSession: task.tmuxSession)
    }

    /// The new tab's working directory: the task's own worktree, which only means something
    /// locally, when the runner is the machine Herdr.app runs on. Nil otherwise (the ssh branch
    /// below `cd`s into it on arrival instead).
    public static func cwd(machine: String?, worktreePath: String?) -> String? {
        guard trimmed(machine) == herdrMachine else { return nil }
        return trimmed(worktreePath)
    }

    /// The line Claudio types into the new tab: attaches locally when the task's runner is the
    /// machine Herdr.app runs on, else ssh-es there first and attaches on arrival.
    public static func attachCommand(machine: String, session: String, worktreePath: String?) -> String {
        let tmuxAttach = "tmux attach-session -t \(shellQuoted("=" + session))"
        guard machine != herdrMachine else { return tmuxAttach }
        let cd = "cd \(shellQuoted(worktreePath ?? "~")) 2>/dev/null"
        let remote = "\(cd); exec \"$SHELL\" -lic \(shellQuoted(tmuxAttach))"
        return "ssh -t \(shellQuoted(machine)) \(shellQuoted(remote))"
    }

    /// The line for a task, or nil when it has no runner machine or tmux session.
    public static func attachCommand(for task: ClaudioTask) -> String? {
        guard let machine = trimmed(task.runnerMachine), let session = trimmed(task.tmuxSession) else { return nil }
        return attachCommand(machine: machine, session: session, worktreePath: task.worktreePath)
    }

    private static func trimmed(_ value: String?) -> String? {
        guard let value = value?.trimmingCharacters(in: .whitespacesAndNewlines), !value.isEmpty else { return nil }
        return value
    }

    private static func shellQuoted(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
}
