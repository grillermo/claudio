import Foundation

/// Text the user typed and has not sent, kept on this device by item id so it survives leaving
/// the screen or the app being killed. It is offered back on the item's screen, never sent by
/// itself. The oldest drafts drop off past `cap`.
public struct KeptDrafts<Value: Codable & Equatable & Sendable>: Codable, Equatable, Sendable {
    private struct Entry: Codable, Equatable, Sendable {
        var id: Int64
        var value: Value
    }

    /// Oldest first.
    private var entries: [Entry] = []

    public init() {}

    public subscript(id: Int64) -> Value? { entries.last { $0.id == id }?.value }

    /// Keeps `value` for `id`; nil forgets it.
    public mutating func keep(_ value: Value?, for id: Int64, cap: Int = 100) {
        entries.removeAll { $0.id == id }
        if let value { entries.append(Entry(id: id, value: value)) }
        if entries.count > cap { entries.removeFirst(entries.count - cap) }
    }

    /// The stored form. Data this version cannot read counts as no drafts.
    public static func decode(_ data: Data?) -> KeptDrafts {
        data.flatMap { try? JSONDecoder().decode(KeptDrafts.self, from: $0) } ?? KeptDrafts()
    }

    public func encoded() -> Data? { try? JSONEncoder().encode(self) }
}
