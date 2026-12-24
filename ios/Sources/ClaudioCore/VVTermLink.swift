import Foundation

/// Opens a task's tmux session in VVTerm, the user's iOS terminal.
///
/// VVTerm has no URL scheme for sessions; it exposes the Shortcuts action
/// "Send Text to Session" (Machine, Session Name, Text, Press Return), which opens a
/// tab with that name on that machine when none is open and types the text into it.
/// So Claudio runs a Shortcut the user builds once, named `shortcutName`, through
/// `shortcuts://run-shortcut`, passing a JSON dictionary as text input:
///
///     {"command":"tmux attach -t 'claudio-38'","machine":"macmini","session":"claudio-38"}
///
/// The Shortcut reads it with Get Dictionary from Input, picks the VVTerm machine
/// whose name matches `machine` (Machine is an entity, so an If per machine), and runs
/// Send Text to Session with Session Name `session` and Text `command`.
public enum VVTermLink {
    /// The Shortcut Claudio runs; the user creates it in the Shortcuts app.
    public static let shortcutName = "Claudio Open in VVTerm"

    /// VVTerm's only registered URL scheme (Cloudflare Access sign-in). Claudio
    /// lists it in LSApplicationQueriesSchemes and checks it with canOpenURL
    /// to tell whether VVTerm is installed.
    public static let appProbeURL = URL(string: "vvterm-cfaccess://")!

    /// The Shortcut input for a session, or nil when either value is missing.
    public static func shortcutInput(machine: String?, tmuxSession: String?) -> String? {
        guard let machine = machine?.trimmingCharacters(in: .whitespacesAndNewlines), !machine.isEmpty,
              let session = tmuxSession?.trimmingCharacters(in: .whitespacesAndNewlines), !session.isEmpty
        else { return nil }
        let payload = [
            "machine": machine,
            "session": session,
            "command": attachCommand(session: session),
        ]
        guard let data = try? JSONSerialization.data(
            withJSONObject: payload,
            options: [.sortedKeys, .withoutEscapingSlashes]
        ) else { return nil }
        return String(decoding: data, as: UTF8.self)
    }

    /// The command the Shortcut types into VVTerm; also what the Mac's "Copy attach
    /// command" button copies.
    public static func attachCommand(session: String) -> String {
        "tmux attach -t \(shellQuoted(session))"
    }

    /// The shortcuts:// URL that opens `tmuxSession` on `machine` in VVTerm, or nil
    /// when the task has no session to open.
    public static func url(machine: String?, tmuxSession: String?) -> URL? {
        guard let input = shortcutInput(machine: machine, tmuxSession: tmuxSession) else { return nil }
        let query = [
            ("name", shortcutName),
            ("input", "text"),
            ("text", input),
        ]
        .map { "\($0.0)=\(percentEncoded($0.1))" }
        .joined(separator: "&")
        return URL(string: "shortcuts://run-shortcut?\(query)")
    }

    /// The URL for a task, from the runner machine and tmux session it records.
    public static func url(for task: ClaudioTask) -> URL? {
        url(machine: task.runnerMachine, tmuxSession: task.tmuxSession)
    }

    private static let unreserved = CharacterSet(
        charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
    )

    private static func percentEncoded(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: unreserved) ?? value
    }

    private static func shellQuoted(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
}
