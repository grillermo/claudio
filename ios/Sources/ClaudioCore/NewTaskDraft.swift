import Foundation

/// The unsent text of a plain New Task (`VoiceTaskSheet` with no origin), kept on the device so
/// closing, crashing or freezing the app does not lose it. A follow-up or other origin sheet
/// neither reads nor writes it. Writes are throttled (`Throttle`) so a burst of dictation
/// updates coalesces into one write every `throttle`, always the latest text, instead of one
/// per update.
public enum NewTaskDraft {
    /// The `KeyValueStore` key the draft is kept under.
    public static let storageKey = "newTaskDraftText"
    /// How long a burst of updates coalesces before it writes.
    public static let throttle: Duration = .milliseconds(500)

    /// Whether the draft applies to a sheet opened for `origin`: only a plain New Task (nil).
    public static func appliesTo(origin: NewTaskOrigin?) -> Bool { origin == nil }

    /// The saved draft, or "" when there is none.
    public static func restore(from store: KeyValueStore) -> String {
        (store.object(forKey: storageKey) as? String) ?? ""
    }

    /// Saves `text`, or forgets the draft when it is empty.
    public static func write(_ text: String, to store: KeyValueStore) {
        if text.isEmpty {
            store.removeObject(forKey: storageKey)
        } else {
            store.set(text, forKey: storageKey)
        }
    }

    /// Forgets the draft outright (the task was created, or the user cancelled).
    public static func clear(in store: KeyValueStore) {
        store.removeObject(forKey: storageKey)
    }

    /// The `KeyValueStore` key of the draft's image list; their bytes are in `TaskImageFiles`.
    public static let imagesKey = "newTaskDraftImages"

    /// The draft's images in paste order, without any whose file is gone.
    public static func restoreImages(from store: KeyValueStore, files: TaskImageFiles) -> [AttachedTaskImage] {
        guard let data = store.object(forKey: imagesKey) as? Data,
              let images = try? JSONDecoder().decode([TaskImage].self, from: data) else { return [] }
        return images.compactMap { image in
            (try? files.data(of: image, for: .draft)).map { AttachedTaskImage(image: image, data: $0) }
        }
    }

    /// Keeps exactly `images` with the draft. Unlike text it is never throttled: it changes once
    /// per paste or removal.
    public static func writeImages(
        _ images: [AttachedTaskImage], to store: KeyValueStore, files: TaskImageFiles
    ) throws {
        guard !images.isEmpty else {
            clearImages(in: store, files: files)
            return
        }
        try files.keep(images, for: .draft)
        store.set(try JSONEncoder().encode(images.map(\.image)), forKey: imagesKey)
    }

    public static func clearImages(in store: KeyValueStore, files: TaskImageFiles) {
        store.removeObject(forKey: imagesKey)
        files.remove(.draft)
    }

    /// Coalesces a burst of `note`d text into one write. `note` never writes by itself; it
    /// records the latest text and reports whether the caller should schedule a flush (nothing
    /// was already pending). `flush` (via `takePending`) always takes the latest text noted,
    /// whichever it was. `cancelPending` drops it, so a flush already scheduled before a cancel
    /// or a successful send writes nothing when it fires.
    public struct Throttle: Equatable, Sendable {
        public private(set) var pending: String?

        public init() {}

        /// Records `text` as the latest to write. Returns `true` the first time in a burst
        /// (nothing was pending), which is the caller's cue to schedule a flush after
        /// `NewTaskDraft.throttle`; later calls before that flush just update the latest text.
        @discardableResult
        public mutating func note(_ text: String) -> Bool {
            let shouldSchedule = pending == nil
            pending = text
            return shouldSchedule
        }

        /// Takes the pending text to write, if any, clearing it so the same flush can't write
        /// twice.
        public mutating func takePending() -> String? {
            defer { pending = nil }
            return pending
        }

        /// Drops whatever is pending: a scheduled flush that fires afterwards writes nothing.
        public mutating func cancelPending() {
            pending = nil
        }
    }
}
