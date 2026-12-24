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

    /// What a tap on an option does. A single-choice tap selects the option and sends; tapping the
    /// selected option again (a retry after a failed send) sends too, it never deselects. A
    /// multiple-choice tap only toggles.
    /// - Parameters:
    ///   - sending: an answer is on its way, so no tap counts.
    ///   - dictating: a mic is still writing into the note or free text; sending now would lose
    ///     the last words, so taps that send wait for it.
    public func tapping(_ label: String, multiSelect: Bool, sending: Bool, dictating: Bool) -> OptionTap {
        if sending { return .ignore }
        var draft = self
        if multiSelect {
            draft.toggle(label, multiSelect: true)
            return .select(draft)
        }
        if dictating { return .ignore }
        draft.selected = [label]
        return .send(draft)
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

/// The outcome of `AnswerDraft.tapping`, with the draft as the tap leaves it.
public enum OptionTap: Equatable {
    case ignore
    case select(AnswerDraft)
    case send(AnswerDraft)
}
