import Foundation

/// What claudio-server takes as a task's images (`internal/review` and `model.MaxTaskImages`).
public enum TaskImageLimits {
    public static let maxCount = 10
    public static let maxBytes = 5 << 20
    public static let maxPixels = 25_000_000

    public static let tooManyMessage = "A task takes up to \(maxCount) images."
}

/// The two formats the server stores.
public enum TaskImageFormat: String, Codable, Sendable {
    case png, jpeg

    /// The format by the first bytes, the way the server tells; nil for anything else.
    public init?(of data: Data) {
        if data.starts(with: [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]) {
            self = .png
        } else if data.starts(with: [0xFF, 0xD8, 0xFF]) {
            self = .jpeg
        } else {
            return nil
        }
    }

    public var mime: String { "image/\(rawValue)" }
}

/// One image attached to a task, as the draft and the send queue keep it. Its bytes are in a file
/// (`TaskImageFiles`), never in UserDefaults.
public struct TaskImage: Codable, Hashable, Identifiable, Sendable {
    public var id: UUID
    /// The file's SHA-256 in lowercase hex: its address on the server.
    public var sha256: String
    public var format: TaskImageFormat

    public init(id: UUID = UUID(), sha256: String, format: TaskImageFormat) {
        self.id = id
        self.sha256 = sha256
        self.format = format
    }

    var fileName: String { "\(id.uuidString).\(format.rawValue)" }
}

/// An attached image with its bytes, ready to upload.
public struct AttachedTaskImage: Equatable, Identifiable, Sendable {
    public var image: TaskImage
    public var data: Data

    public init(image: TaskImage, data: Data) {
        self.image = image
        self.data = data
    }

    public var id: UUID { image.id }
}

/// What a paste on a sheet that takes images does.
public enum TaskImagePaste {
    /// Whether to attach the clipboard's image rather than let the text field paste as usual.
    ///
    /// Text wins when the clipboard has both (a copied table or paragraph often carries a picture
    /// of itself), unless the text is only an address: browsers put an image's URL next to it.
    public static func attachesImage(hasImage: Bool, text: String?) -> Bool {
        guard hasImage else { return false }
        let text = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty || isAddress(text)
    }

    private static func isAddress(_ text: String) -> Bool {
        guard !text.contains(where: \.isWhitespace),
              let scheme = URL(string: text)?.scheme?.lowercased() else { return false }
        return ["http", "https", "file", "data", "blob"].contains(scheme)
    }
}

/// Turns any pasted image into a PNG or JPEG the server takes.
public enum TaskImageEncoding {
    /// The pasted image, as read from its header.
    public struct Source: Equatable, Sendable {
        public var width: Int
        public var height: Int
        /// Nil when it is neither PNG nor JPEG (a Mac screenshot can be TIFF, a photo HEIC).
        public var format: TaskImageFormat?
        public var byteCount: Int
        /// Came from a lossy format (JPEG, HEIC): a PNG of it would only be bigger.
        public var isLossy: Bool

        public init(width: Int, height: Int, format: TaskImageFormat?, byteCount: Int, isLossy: Bool) {
            self.width = width
            self.height = height
            self.format = format
            self.byteCount = byteCount
            self.isLossy = isLossy
        }
    }

    /// One way to write the image: `maxSide` is its longer side in pixels.
    public struct Attempt: Equatable, Sendable {
        public var format: TaskImageFormat
        public var maxSide: Int
        /// JPEG quality, 0 to 1.
        public var quality: Double
    }

    /// The server takes the file as it is.
    public static func fits(_ source: Source) -> Bool {
        source.format != nil && source.byteCount > 0
            && source.byteCount <= TaskImageLimits.maxBytes
            && pixels(source) <= TaskImageLimits.maxPixels
    }

    /// The ways to write the image, best first: full size as PNG (sharp text in screenshots),
    /// then JPEG, then smaller and smaller JPEGs.
    public static func attempts(for source: Source) -> [Attempt] {
        let longer = max(source.width, source.height)
        guard longer > 0, min(source.width, source.height) > 0 else { return [] }
        var side = longer
        let total = pixels(source)
        if total > TaskImageLimits.maxPixels {
            // Rounding a side up must not pass the limit, hence the margin.
            let scale = (Double(TaskImageLimits.maxPixels) / Double(total)).squareRoot() * 0.999
            side = max(1, Int(Double(longer) * scale))
        }
        var out: [Attempt] = []
        if !source.isLossy { out.append(Attempt(format: .png, maxSide: side, quality: 1)) }
        out.append(Attempt(format: .jpeg, maxSide: side, quality: 0.9))
        out.append(Attempt(format: .jpeg, maxSide: side, quality: 0.75))
        for scale in [0.75, 0.5, 0.35, 0.2] {
            out.append(Attempt(format: .jpeg, maxSide: max(1, Int(Double(side) * scale)), quality: 0.75))
        }
        return out
    }

    /// The bytes to upload: `data` itself when it fits, else the first attempt that `render`
    /// writes within the size limit. Nil when none does.
    public static func encode(
        _ data: Data, source: Source, render: (Attempt) -> Data?
    ) -> (data: Data, format: TaskImageFormat)? {
        if let format = source.format, fits(source) { return (data, format) }
        for attempt in attempts(for: source) {
            if let written = render(attempt), !written.isEmpty, written.count <= TaskImageLimits.maxBytes {
                return (written, attempt.format)
            }
        }
        return nil
    }

    private static func pixels(_ source: Source) -> Int {
        let (product, overflow) = source.width.multipliedReportingOverflow(by: source.height)
        return overflow ? .max : product
    }
}

/// The files of attached images: one folder for the unsent New Task draft and one for each queued
/// send. Each owner has its own copies, so deleting a draft never touches a send.
public struct TaskImageFiles: Sendable {
    public enum Owner: Equatable, Sendable {
        case draft
        case send(UUID)
    }

    public var root: URL

    public init(root: URL) { self.root = root }

    /// Writes the images `owner` has no file for yet and deletes its other files.
    public func keep(_ images: [AttachedTaskImage], for owner: Owner) throws {
        guard !images.isEmpty else {
            remove(owner)
            return
        }
        let folder = folder(of: owner)
        let files = FileManager.default
        try files.createDirectory(at: folder, withIntermediateDirectories: true)
        let wanted = Set(images.map(\.image.fileName))
        for item in images {
            let file = folder.appendingPathComponent(item.image.fileName)
            if !files.fileExists(atPath: file.path) {
                try item.data.write(to: file, options: .atomic)
            }
        }
        for name in (try? files.contentsOfDirectory(atPath: folder.path)) ?? [] where !wanted.contains(name) {
            try? files.removeItem(at: folder.appendingPathComponent(name))
        }
    }

    public func data(of image: TaskImage, for owner: Owner) throws -> Data {
        try Data(contentsOf: folder(of: owner).appendingPathComponent(image.fileName), options: .mappedIfSafe)
    }

    public func remove(_ owner: Owner) {
        try? FileManager.default.removeItem(at: folder(of: owner))
    }

    private func folder(of owner: Owner) -> URL {
        switch owner {
        case .draft: root.appendingPathComponent("draft", isDirectory: true)
        case .send(let id):
            root.appendingPathComponent("sends", isDirectory: true)
                .appendingPathComponent(id.uuidString, isDirectory: true)
        }
    }
}

/// Uploads a send's images and then creates its task.
public enum TaskImageSend {
    public struct Failure: LocalizedError, Equatable {
        public var message: String
        public init(message: String) { self.message = message }
        public var errorDescription: String? { message }
    }

    public static let unsupportedMessage = "This server can't store images yet. Update claudio-server, then retry."
    public static let missingFileMessage = "An attached image is no longer on this device. Copy the text and attach it again."

    /// Uploads every image, in order, before `create`; a failed upload creates nothing. A retry
    /// runs the whole thing again: the server forgets an upload that no task links within a day.
    public static func run<Created>(
        _ send: PendingTaskSend,
        files: TaskImageFiles,
        isolation: isolated (any Actor)? = #isolation,
        upload: (TaskImage, Data) async throws -> Void,
        create: (CreateTaskRequest) async throws -> Created
    ) async throws -> Created {
        for image in send.images ?? [] {
            guard let data = try? files.data(of: image, for: .send(send.id)) else {
                throw Failure(message: missingFileMessage)
            }
            try await upload(image, data)
        }
        return try await create(send.request)
    }

    /// The message for an upload the server refused; nil when it took the image.
    public static func uploadError(statusCode: Int, body: Data) -> String? {
        if (200..<300).contains(statusCode) { return nil }
        // The endpoint itself never answers 404: that is a server without it.
        if ModelSettingsEdit.isMissingEndpoint(statusCode: statusCode) { return unsupportedMessage }
        let reason = (try? JSON.decoder.decode(ErrorBody.self, from: body))?.error
            ?? String(data: body, encoding: .utf8) ?? ""
        return "Couldn't upload an image (server \(statusCode)): \(reason)"
    }

    /// A server that stores review images but is from before task images ignores `images` and
    /// creates the task without them. The message for that, or nil when `reply` has every image.
    public static func droppedImagesError(sent: [String], reply: Data) -> String? {
        guard !sent.isEmpty, let task = try? JSON.decoder.decode(CreatedTask.self, from: reply) else { return nil }
        let linked = Set((task.images ?? []).map(\.sha256))
        guard !Set(sent).isSubset(of: linked) else { return nil }
        return "Task #\(task.id) was created without its images: this server can't attach them yet. "
            + "Update claudio-server, delete that task and send it again."
    }

    private struct ErrorBody: Decodable { var error: String }
    private struct CreatedTask: Decodable {
        struct Image: Decodable { var sha256: String }
        var id: Int64
        var images: [Image]?
    }
}
