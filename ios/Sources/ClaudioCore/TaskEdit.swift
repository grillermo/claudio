import Foundation

/// A task's title and prompt while the user edits them: the text in the fields, and the server's
/// text and revision it started from. A field the user has not changed follows the server; only
/// changed fields are sent, so a title typed here and a prompt typed on another device both stay.
public struct TaskEdit: Codable, Equatable, Sendable {
    public enum Field: String, CaseIterable, Identifiable, Sendable {
        case title, prompt
        public var id: String { rawValue }
        public var label: String { self == .title ? "Title" : "Prompt" }
    }

    /// A field changed both here and on the server.
    public struct Conflict: Equatable, Identifiable, Sendable {
        public var field: Field
        public var theirs: String
        public var id: Field { field }
    }

    public var title = ""
    public var prompt = ""
    private var baseTitle = ""
    private var basePrompt = ""
    /// nil when the server is from before revisions: it then saves without checking.
    private var baseRevision: Int64?

    public init() {}

    public init(_ task: ClaudioTask) {
        title = task.title
        prompt = task.prompt
        setBase(task)
    }

    public var changedFields: [Field] { Field.allCases.filter { Self.clean(text($0)) != Self.clean(base($0)) } }
    public var hasChanges: Bool { !changedFields.isEmpty }

    public func text(_ field: Field) -> String { field == .title ? title : prompt }

    /// The changed fields whose text on the server is no longer the one the edit started from.
    public func conflicts(with task: ClaudioTask) -> [Conflict] {
        changedFields.compactMap { field in
            let theirs = Self.text(field, of: task)
            guard Self.clean(theirs) != Self.clean(base(field)), Self.clean(theirs) != Self.clean(text(field)) else { return nil }
            return Conflict(field: field, theirs: theirs)
        }
    }

    public func canSave(over task: ClaudioTask) -> Bool {
        hasChanges && !Self.clean(prompt).isEmpty && conflicts(with: task).isEmpty
    }

    /// The server's task changed: unchanged fields show its new text (one it did not change keeps
    /// what is typed, trailing space included). The base moves along unless a field is in
    /// conflict, which the user resolves first.
    public mutating func follow(_ task: ClaudioTask) {
        let changed = changedFields
        if !changed.contains(.title) {
            if Self.clean(task.title) != Self.clean(baseTitle) { title = task.title }
            baseTitle = task.title
        }
        if !changed.contains(.prompt) {
            if Self.clean(task.prompt) != Self.clean(basePrompt) { prompt = task.prompt }
            basePrompt = task.prompt
        }
        if conflicts(with: task).isEmpty { setBase(task) }
    }

    /// Resolves a conflict: the server's text goes in the field, or this text will replace it.
    public mutating func resolve(_ field: Field, with task: ClaudioTask, keepMine: Bool) {
        let theirs = Self.text(field, of: task)
        switch field {
        case .title:
            baseTitle = theirs
            if !keepMine { title = theirs }
        case .prompt:
            basePrompt = theirs
            if !keepMine { prompt = theirs }
        }
        follow(task)
    }

    /// The PATCH body to save over `task`: only the changed fields. It follows `task` first, so a
    /// conflict cleared by typing does not leave an old revision the server would refuse forever.
    /// Ask `canSave(over:)` before sending it.
    public mutating func request(over task: ClaudioTask) -> UpdateTaskRequest {
        follow(task)
        let changed = changedFields
        return UpdateTaskRequest(
            title: changed.contains(.title) ? Self.clean(title) : nil,
            prompt: changed.contains(.prompt) ? Self.clean(prompt) : nil,
            baseRevision: baseRevision
        )
    }

    /// The server saved `sent` as `task`. Text typed while it was on its way stays unsaved.
    public mutating func saved(_ sent: UpdateTaskRequest, as task: ClaudioTask) {
        if Self.clean(title) == sent.title { title = task.title }
        if Self.clean(prompt) == sent.prompt { prompt = task.prompt }
        // Only what was sent is known to be seen: another field changed elsewhere is followed,
        // or is a conflict if the user has typed in it since.
        if sent.title != nil { baseTitle = task.title }
        if sent.prompt != nil { basePrompt = task.prompt }
        follow(task)
    }

    /// Everything unsaved, for Copy when the task can no longer be edited.
    public var unsavedText: String { changedFields.map { Self.clean(text($0)) }.joined(separator: "\n\n") }

    private mutating func setBase(_ task: ClaudioTask) {
        baseTitle = task.title
        basePrompt = task.prompt
        baseRevision = task.revision
    }

    private func base(_ field: Field) -> String { field == .title ? baseTitle : basePrompt }

    private static func text(_ field: Field, of task: ClaudioTask) -> String { field == .title ? task.title : task.prompt }

    private static func clean(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }
}
