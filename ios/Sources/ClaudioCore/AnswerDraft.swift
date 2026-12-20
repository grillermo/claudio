import Foundation

/// What the user is composing on a card, and the rules for sending it.
/// Matches the server's validation in internal/store/store.go.
public struct AnswerDraft: Equatable {
    public var selected: Set<String> = []
    public var note = ""
    public var text = ""

    public init() {}

    public mutating func toggle(_ label: String, multiSelect: Bool) {
        if selected.contains(label) {
            selected.remove(label)
        } else if multiSelect {
            selected.insert(label)
        } else {
            selected = [label]
        }
    }

    public var canSend: Bool {
        !selected.isEmpty || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// The answer to POST, with options in the card's order.
    public func answer(for question: Question) -> Answer {
        let ordered = question.options.map(\.label).filter(selected.contains)
        func clean(_ s: String) -> String? {
            let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : t
        }
        return Answer(selected: ordered.isEmpty ? nil : ordered, note: clean(note), text: clean(text), source: "app")
    }
}
