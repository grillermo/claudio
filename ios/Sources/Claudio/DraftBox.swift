import ClaudioCore
import Foundation

/// KeptDrafts in UserDefaults: unsent text by item id, for one server.
@MainActor
struct DraftBox<Value: Codable & Equatable & Sendable> {
    private let key: String

    init(_ name: String, server: URL) { key = PerServerKey.of(name, server: server) }

    subscript(id: Int64) -> Value? {
        get { read()[id] }
        nonmutating set { write { $0.keep(newValue, for: id) } }
    }

    /// KeptDrafts.update: what a screen calls as its text changes.
    func update(from old: Value?, to new: Value?, for id: Int64) {
        write { $0.update(from: old, to: new, for: id) }
    }

    private func write(_ change: (inout KeptDrafts<Value>) -> Void) {
        var kept = read()
        let before = kept
        change(&kept)
        if kept != before { UserDefaults.standard.set(kept.encoded(), forKey: key) }
    }

    private func read() -> KeptDrafts<Value> { .decode(UserDefaults.standard.data(forKey: key)) }
}
