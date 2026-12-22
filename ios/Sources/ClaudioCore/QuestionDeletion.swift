/// Rules for deleting a question card from the app.
public enum QuestionDeletion {
    /// Only answered questions can be deleted: an open one may still have a session
    /// waiting on it (the server refuses those with 409 too).
    public static func canDelete(_ q: Question) -> Bool { !q.isOpen }

    /// True for the server event that removes a question, so the store drops the card
    /// instead of re-inserting it like a question.updated.
    public static func isDeletion(_ event: ServerEvent) -> Bool {
        event.type == "question.deleted" && event.question != nil
    }

    /// The confirmation dialog's title.
    public static func confirmTitle(_ q: Question) -> String {
        q.header.isEmpty ? "Delete this question?" : "Delete “\(q.header)”?"
    }
}
