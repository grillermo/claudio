import Foundation

public enum AnswerSummary {
    /// One line for lists: "Blue · note: darker · via app".
    public static func text(_ a: Answer) -> String {
        var parts: [String] = []
        if let s = a.selected, !s.isEmpty { parts.append(s.joined(separator: ", ")) }
        if let t = a.text { parts.append("“\(t)”") }
        if let n = a.note { parts.append("note: \(n)") }
        parts.append("via \(a.source)")
        return parts.joined(separator: " · ")
    }

    /// The answer itself, to copy: the choices, the free text and the note, a line each,
    /// without the labels of `text(_:)`. Empty when there is none.
    public static func copyText(_ a: Answer) -> String {
        [(a.selected ?? []).joined(separator: ", "), a.text ?? "", a.note ?? ""]
            .filter { !$0.isEmpty }
            .joined(separator: "\n")
    }
}
