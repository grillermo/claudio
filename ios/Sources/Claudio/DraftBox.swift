import ClaudioCore
import Foundation

/// KeptDrafts in UserDefaults: unsent text by item id, for one server.
@MainActor
struct DraftBox<Value: Codable & Equatable & Sendable> {
    private let key: String

    init(_ name: String, server: URL) { key = "\(name)@\(server.absoluteString)" }

    subscript(id: Int64) -> Value? {
        get { read()[id] }
        nonmutating set {
            var kept = read()
            guard kept[id] != newValue else { return }
            kept.keep(newValue, for: id)
            UserDefaults.standard.set(kept.encoded(), forKey: key)
        }
    }

    private func read() -> KeptDrafts<Value> { .decode(UserDefaults.standard.data(forKey: key)) }
}
