import Foundation

/// The part of UserDefaults that `PerServerKey` needs.
public protocol KeyValueStore: AnyObject {
    func object(forKey key: String) -> Any?
    func set(_ value: Any?, forKey key: String)
    func removeObject(forKey key: String)
}

extension UserDefaults: KeyValueStore {}

/// Keys for what is stored once per server, because task and question ids mean something else
/// on another one.
public enum PerServerKey {
    public static func of(_ name: String, server: URL) -> String { "\(name)@\(server.absoluteString)" }

    /// The seen marks used to be kept under unkeyed names. Moves them to `server`, the one
    /// configured when this first runs, and removes the old names so no other server gets them.
    /// Marks the server already has are kept.
    public static func adoptSeenMarks(server: URL, in store: KeyValueStore) {
        for name in [SeenTasks.storageKey, ViewedTasks.storageKey, ViewedTasks.baselineKey] {
            guard let value = store.object(forKey: name) else { continue }
            let key = of(name, server: server)
            if store.object(forKey: key) == nil { store.set(value, forKey: key) }
            store.removeObject(forKey: name)
        }
    }
}
