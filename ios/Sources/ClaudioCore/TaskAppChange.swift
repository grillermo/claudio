/// Moving a task to another app from its details, with PATCH /api/tasks/{id}.
public enum TaskAppChange {
    /// Shown when the server is too old to move a task.
    public static let unsupportedText = "The app was not changed: this server is too old to move a task. Update it and try again."

    /// Whether the details screen shows the app as a dropdown: only while the task is an unplaced
    /// draft (model.Task.Unplaced on the server, which refuses any other).
    public static func isOffered(for task: ClaudioTask) -> Bool {
        TaskDisplay.isAwaitingOrchestrator(task)
    }

    /// The PATCH body that moves `task`, as it is on screen, to `app`: nothing but the app, so
    /// unsaved text stays unsaved. Nil when the task is already there.
    public static func request(moving task: ClaudioTask, to app: String) -> UpdateTaskRequest? {
        app == task.app ? nil : UpdateTaskRequest(app: app, baseRevision: task.revision)
    }

    /// True when the server answered a move without doing it: one from before the route ignores
    /// the field and answers 200.
    public static func wasIgnored(moving task: ClaudioTask, reply: ClaudioTask) -> Bool {
        reply.app == task.app
    }
}
