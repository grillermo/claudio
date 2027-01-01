import Foundation
import Testing
import ClaudioCore

private final class FakeStore: KeyValueStore {
    var values: [String: Any] = [:]
    func object(forKey key: String) -> Any? { values[key] }
    func set(_ value: Any?, forKey key: String) { values[key] = value }
    func removeObject(forKey key: String) { values[key] = nil }
}

private let server = URL(string: "http://192.168.1.3:4610")!

private func withFiles(_ body: (TaskImageFiles) async throws -> Void) async throws {
    let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: root) }
    try await body(TaskImageFiles(root: root))
}

private func attached(_ name: String) -> AttachedTaskImage {
    AttachedTaskImage(image: TaskImage(sha256: "sha-\(name)", format: .png), data: Data(name.utf8))
}

private func source(
    _ width: Int, _ height: Int, format: TaskImageFormat? = nil, bytes: Int = 1000, lossy: Bool = false
) -> TaskImageEncoding.Source {
    .init(width: width, height: height, format: format, byteCount: bytes, isLossy: lossy)
}

// MARK: - Paste

@Test func pasteAttachesAnImageButLeavesTextAlone() {
    #expect(TaskImagePaste.attachesImage(hasImage: true, text: nil))
    #expect(TaskImagePaste.attachesImage(hasImage: true, text: " \n"))
    // Browsers put the image's address next to it.
    #expect(TaskImagePaste.attachesImage(hasImage: true, text: "https://example.com/cat.png"))
    // Copied table cells carry a picture of themselves.
    #expect(!TaskImagePaste.attachesImage(hasImage: true, text: "Name\tPrice"))
    #expect(!TaskImagePaste.attachesImage(hasImage: true, text: "see https://example.com/cat.png"))
    #expect(!TaskImagePaste.attachesImage(hasImage: true, text: "hello"))
    #expect(!TaskImagePaste.attachesImage(hasImage: false, text: nil))
    #expect(!TaskImagePaste.attachesImage(hasImage: false, text: "https://example.com"))
}

// MARK: - Encoding

@Test func formatIsToldByTheFirstBytes() {
    #expect(TaskImageFormat(of: Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0])) == .png)
    #expect(TaskImageFormat(of: Data([0xFF, 0xD8, 0xFF, 0xE0])) == .jpeg)
    #expect(TaskImageFormat(of: Data("II*\0".utf8)) == nil)
    #expect(TaskImageFormat(of: Data()) == nil)
}

@Test func imageWithinTheLimitsIsSentUntouched() throws {
    let data = Data("png".utf8)
    let result = TaskImageEncoding.encode(data, source: source(5000, 5000, format: .png, bytes: 5_242_880)) { _ in
        Issue.record("must not re-encode")
        return nil
    }
    #expect(try #require(result).data == data)
}

@Test func tiffBecomesAFullSizePNG() throws {
    var tried: [TaskImageEncoding.Attempt] = []
    let result = TaskImageEncoding.encode(Data([1]), source: source(2880, 1800)) {
        tried.append($0)
        return Data([2])
    }
    #expect(try #require(result).format == .png)
    #expect(tried.map(\.maxSide) == [2880])
}

@Test func tooManyBytesRecompressesThenShrinks() throws {
    var tried: [TaskImageEncoding.Attempt] = []
    let big = Data(count: TaskImageLimits.maxBytes + 1)
    let result = TaskImageEncoding.encode(big, source: source(4000, 3000, format: .png, bytes: big.count)) {
        tried.append($0)
        return $0.maxSide < 4000 ? Data([1]) : big
    }
    #expect(try #require(result).format == .jpeg)
    #expect(tried.map(\.format) == [.png, .jpeg, .jpeg, .jpeg])
    #expect(tried.last?.maxSide == 3000)
}

@Test func tooManyPixelsScalesUnderTheLimit() throws {
    for (width, height) in [(8064, 6048), (30_000, 1000), (5001, 5000)] {
        let attempts = TaskImageEncoding.attempts(for: source(width, height, format: .jpeg, lossy: true))
        #expect(attempts.allSatisfy { $0.format == .jpeg })
        let scale = Double(try #require(attempts.first).maxSide) / Double(max(width, height))
        let pixels = (Double(width) * scale).rounded(.up) * (Double(height) * scale).rounded(.up)
        #expect(pixels <= Double(TaskImageLimits.maxPixels))
        #expect(pixels > Double(TaskImageLimits.maxPixels) * 0.98)
    }
}

@Test func unreadableImageIsRefused() {
    #expect(TaskImageEncoding.encode(Data(), source: source(0, 0)) { _ in Data([1]) } == nil)
    #expect(TaskImageEncoding.encode(Data([1]), source: source(10, 10)) { _ in nil } == nil)
}

// MARK: - Draft

@Test func draftKeepsImagesAsFilesInPasteOrder() async throws {
    try await withFiles { files in
        let store = FakeStore()
        let a = attached("a"), b = attached("b")
        try NewTaskDraft.writeImages([a, b], to: store, files: files)
        #expect(NewTaskDraft.restoreImages(from: store, files: files) == [a, b])
        let kept = try #require(store.values[NewTaskDraft.imagesKey] as? Data)
        #expect(!String(decoding: kept, as: UTF8.self).contains(b.data.base64EncodedString()))

        try NewTaskDraft.writeImages([b], to: store, files: files)
        #expect(NewTaskDraft.restoreImages(from: store, files: files) == [b])
        #expect(throws: (any Error).self) { try files.data(of: a.image, for: .draft) }

        NewTaskDraft.clearImages(in: store, files: files)
        #expect(store.values.isEmpty)
        #expect(throws: (any Error).self) { try files.data(of: b.image, for: .draft) }
    }
}

@Test func writingTheDraftAgainRestoresFilesAnotherSheetDeleted() async throws {
    try await withFiles { files in
        let store = FakeStore()
        let a = attached("a"), b = attached("b")
        try NewTaskDraft.writeImages([a], to: store, files: files)
        NewTaskDraft.clearImages(in: store, files: files)
        try NewTaskDraft.writeImages([a, b], to: store, files: files)
        #expect(NewTaskDraft.restoreImages(from: store, files: files) == [a, b])
    }
}

// MARK: - Queue

@Test func queuedSendOwnsItsImagesAndSurvivesARelaunch() async throws {
    try await withFiles { files in
        let store = FakeStore()
        let a = attached("a")
        try NewTaskDraft.writeImages([a], to: store, files: files)
        var queue = PendingTaskSends()
        let id = UUID()
        try files.keep([a], for: .send(id))
        let sent = queue.enqueue(app: "claudio", prompt: "Like this", userText: "Like this", images: [a.image], id: id)
        queue.save(for: server, to: store)
        NewTaskDraft.clearImages(in: store, files: files)

        #expect(sent.request.images == ["sha-a"])
        #expect(sent.imagesLabel == "1 image")
        let recovered = try #require(PendingTaskSends.load(for: server, from: store)[id])
        #expect(recovered.isFailed)
        #expect(recovered.images == [a.image])
        #expect(recovered.request == sent.request)
        #expect(try files.data(of: a.image, for: .send(id)) == a.data)
    }
}

@Test func queueOfThePreviousVersionStillDecodes() throws {
    let json = """
    {"items":[{"id":"6F9619FF-8B86-D011-B42D-00CF4FC964FF","userText":"Hi","state":{"failed":{"_0":"offline"}},\
    "request":{"app":"claudio","prompt":"Hi","clientKey":"k1"}}]}
    """
    let send = try #require(PendingTaskSends.decode(Data(json.utf8)).items.first)
    #expect(send.images == nil)
    #expect(send.imagesLabel == nil)
    #expect(send.request.images == nil)
    #expect(send.request.clientKey == "k1")
    #expect(send.errorMessage == "offline")
}

@Test func requestWithoutImagesDoesNotMentionThem() throws {
    var queue = PendingTaskSends()
    let plain = queue.enqueue(app: "a", prompt: "p", userText: "p")
    #expect(!String(decoding: try JSON.encoder.encode(plain.request), as: UTF8.self).contains("images"))
    let image = attached("x").image
    let with = queue.enqueue(app: "a", prompt: "p", userText: "p", images: [image])
    #expect(String(decoding: try JSON.encoder.encode(with.request), as: UTF8.self).contains(#""images":["sha-x"]"#))
}

// MARK: - Sending

@Test func uploadsEveryImageBeforeCreatingAndAgainOnRetry() async throws {
    try await withFiles { files in
        let a = attached("a"), b = attached("b")
        var queue = PendingTaskSends()
        let id = UUID()
        try files.keep([a, b], for: .send(id))
        let first = queue.enqueue(app: "x", prompt: "p", userText: "p", images: [a.image, b.image], id: id)
        var log: [String] = []
        await #expect(throws: TaskImageSend.Failure.self) {
            try await TaskImageSend.run(first, files: files, upload: { image, _ in
                log.append(image.sha256)
                if image.id == b.id { throw TaskImageSend.Failure(message: "offline") }
            }, create: { _ in log.append("create") })
        }
        #expect(log == ["sha-a", "sha-b"])

        queue.markFailed(id: id, error: "offline")
        let begun = queue.beginRetry(id: id)
        let retry = try #require(begun)
        log = []
        let key = try await TaskImageSend.run(retry, files: files, upload: { image, data in
            log.append("\(image.sha256)=\(String(decoding: data, as: UTF8.self))")
        }, create: { request in
            log.append("create")
            return request.clientKey
        })
        #expect(log == ["sha-a=a", "sha-b=b", "create"])
        #expect(key == first.request.clientKey)
    }
}

@Test func missingFileFailsTheSendInsteadOfDroppingTheImage() async throws {
    try await withFiles { files in
        var queue = PendingTaskSends()
        let send = queue.enqueue(app: "x", prompt: "p", userText: "p", images: [attached("a").image])
        await #expect(throws: TaskImageSend.Failure(message: TaskImageSend.missingFileMessage)) {
            try await TaskImageSend.run(send, files: files, upload: { _, _ in }, create: { _ in
                Issue.record("must not create the task")
            })
        }
    }
}

@Test func serverWithoutImagesGetsAClearMessage() {
    #expect(TaskImageSend.uploadError(statusCode: 200, body: Data()) == nil)
    #expect(TaskImageSend.uploadError(statusCode: 404, body: Data("404 page not found".utf8)) == TaskImageSend.unsupportedMessage)
    #expect(TaskImageSend.uploadError(statusCode: 413, body: Data(#"{"error":"image is over 5 MiB"}"#.utf8))
        == "Couldn't upload an image (server 413): image is over 5 MiB")
}

@Test func taskCreatedWithoutItsImagesIsAnError() {
    let old = Data(#"{"id":7,"app":"x"}"#.utf8)
    let new = Data(#"{"id":7,"images":[{"sha256":"a"},{"sha256":"b"}]}"#.utf8)
    #expect(TaskImageSend.droppedImagesError(sent: ["a"], reply: old)?.contains("#7") == true)
    #expect(TaskImageSend.droppedImagesError(sent: ["b", "a", "a"], reply: new) == nil)
    #expect(TaskImageSend.droppedImagesError(sent: [], reply: old) == nil)
}

@Test func imagesAreUploadedToTheirHash() {
    #expect(APIRoutes.taskImage(server, sha256: "ab12").absoluteString
        == "http://192.168.1.3:4610/api/review-images/ab12")
}
