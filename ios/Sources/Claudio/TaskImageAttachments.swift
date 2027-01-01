import ClaudioCore
import SwiftUI

/// The images attached to one New Task or Follow-up sheet: converts what is pasted in the
/// background, and keeps the draft's copy up to date. It holds the bytes too, so another sheet
/// that clears the shared draft can't take this one's images.
@MainActor
@Observable
final class TaskImageAttachments {
    struct Item: Identifiable {
        let id = UUID()
        /// Nil while it is being converted.
        var attached: AttachedTaskImage?
        var thumbnail: CGImage?
    }

    private(set) var items: [Item] = []
    /// What went wrong with the last paste or send, shown under the thumbnails.
    private(set) var error: String?

    /// Keeps the images with the draft after each change.
    @ObservationIgnored var save: ([AttachedTaskImage]) throws -> Void = { _ in }
    @ObservationIgnored private var converting: [UUID: Task<Void, Never>] = [:]
    @ObservationIgnored private var failures = 0
    @ObservationIgnored private var closed = false

    /// In paste order, without those still being converted (`settle` waits for them).
    var ready: [AttachedTaskImage] { items.compactMap(\.attached) }
    var isConverting: Bool { items.contains { $0.attached == nil } }

    func restore(_ saved: [AttachedTaskImage]) {
        for attached in saved {
            let item = Item(attached: attached)
            items.append(item)
            Task { await loadThumbnail(of: attached, for: item.id) }
        }
    }

    func add(_ pasted: [Data]) {
        error = nil
        for data in pasted {
            guard items.count < TaskImageLimits.maxCount else {
                error = TaskImageLimits.tooManyMessage
                return
            }
            let item = Item()
            items.append(item)
            converting[item.id] = Task {
                let attached = await TaskImageCodec.shared.attach(data)
                converted(attached, for: item.id)
                converting[item.id] = nil
                if let attached { await loadThumbnail(of: attached, for: item.id) }
            }
        }
    }

    func remove(_ id: UUID) {
        items.removeAll { $0.id == id }
        error = nil
        keepDraft()
    }

    func report(_ message: String) { error = message }

    /// Waits until nothing is being converted. False when an image turned out unreadable: the
    /// send stops, so the user sees it is missing.
    func settle() async -> Bool {
        let before = failures
        while let task = converting.values.first { await task.value }
        return failures == before
    }

    /// The sheet was sent or cancelled: a conversion still running must not write the draft again.
    func close() { closed = true }

    private func converted(_ attached: AttachedTaskImage?, for id: UUID) {
        guard !closed, let index = items.firstIndex(where: { $0.id == id }) else { return }
        guard let attached else {
            items.remove(at: index)
            failures += 1
            error = "Couldn't read the pasted image."
            return
        }
        // The same image twice counts once on the server.
        if ready.contains(where: { $0.image.sha256 == attached.image.sha256 }) {
            items.remove(at: index)
            return
        }
        items[index].attached = attached
        keepDraft()
    }

    private func keepDraft() {
        guard !closed else { return }
        do {
            try save(ready)
        } catch {
            self.error = "Couldn't save the images on this device: \(error.localizedDescription)"
        }
    }

    private func loadThumbnail(of attached: AttachedTaskImage, for id: UUID) async {
        let side = Int(TaskImageStrip.side) * 3
        let thumbnail = await TaskImageCodec.shared.thumbnail(of: attached.data, maxSide: side)
        guard let index = items.firstIndex(where: { $0.id == id }) else { return }
        items[index].thumbnail = thumbnail
    }
}

/// The attached images in a row, each with a remove button; nothing when there are none.
struct TaskImageStrip: View {
    static let side: CGFloat = 64

    var images: TaskImageAttachments
    var isDisabled: Bool

    var body: some View {
        if !images.items.isEmpty || images.error != nil {
            VStack(alignment: .leading, spacing: 6) {
                if !images.items.isEmpty {
                    ScrollView(.horizontal) {
                        HStack(spacing: 10) {
                            ForEach(Array(images.items.enumerated()), id: \.element.id) { index, item in
                                thumbnail(item, number: index + 1)
                            }
                        }
                        .padding(.top, 6)
                        .padding(.trailing, 6)
                    }
                    .scrollIndicators(.hidden)
                }
                if let error = images.error {
                    Label(error, systemImage: "exclamationmark.triangle")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func thumbnail(_ item: TaskImageAttachments.Item, number: Int) -> some View {
        ZStack {
            RoundedRectangle(cornerRadius: 8).fill(.quaternary)
            if let image = item.thumbnail {
                Image(decorative: image, scale: 1)
                    .resizable()
                    .scaledToFill()
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .frame(width: Self.side, height: Self.side)
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .accessibilityElement()
        .accessibilityLabel("Attached image \(number)")
        .overlay(alignment: .topTrailing) {
            Button {
                images.remove(item.id)
            } label: {
                Image(systemName: "xmark.circle.fill")
                    .symbolRenderingMode(.palette)
                    .foregroundStyle(.white, .black.opacity(0.7))
                    .font(.title3)
                    // A finger-sized target that stays within this thumbnail's corner.
                    .frame(width: 36, height: 36, alignment: .topTrailing)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .offset(x: 6, y: -6)
            .disabled(isDisabled)
            .accessibilityLabel("Remove image \(number)")
        }
    }
}
