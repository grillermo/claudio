import ClaudioCore
import UniformTypeIdentifiers
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// The general pasteboard on either platform: UIPasteboard on iOS, NSPasteboard on macOS.
enum Pasteboard {
    /// Replaces the pasteboard's contents with `text`.
    @MainActor static func copy(_ text: String) {
        #if canImport(UIKit)
        UIPasteboard.general.string = text
        #elseif canImport(AppKit)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #endif
    }

    /// The pasteboard's text, or nil when it holds none.
    @MainActor static func string() -> String? {
        #if canImport(UIKit)
        UIPasteboard.general.string
        #elseif canImport(AppKit)
        NSPasteboard.general.string(forType: .string)
        #else
        nil
        #endif
    }

    #if os(iOS)
    /// Whether it holds an image. Unlike reading it, asking this never shows the paste prompt.
    @MainActor static var hasImage: Bool { UIPasteboard.general.hasImages }
    #endif

    /// The images a paste should attach, in any format ImageIO reads, or nil when the paste is not
    /// an image's (`TaskImagePaste`) and belongs to the text field.
    @MainActor static func imagesToAttach() -> [Data]? {
        #if os(iOS)
        let board = UIPasteboard.general
        guard board.hasImages, TaskImagePaste.attachesImage(hasImage: true, text: board.string) else { return nil }
        var found: [Data] = []
        for index in 0..<board.numberOfItems {
            let item = IndexSet(integer: index)
            guard let type = imageType(in: board.types(forItemSet: item)?.first ?? []),
                  let data = board.data(forPasteboardType: type, inItemSet: item)?.first else { continue }
            found.append(data)
        }
        if found.isEmpty { found = (board.images ?? []).compactMap { $0.pngData() } }
        return found.isEmpty ? nil : found
        #else
        let board = NSPasteboard.general
        // Files copied in Finder: their text is the name and their picture only the icon.
        let urls = board.readObjects(
            forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL] ?? []
        if !urls.isEmpty {
            let allImages = urls.allSatisfy {
                UTType(filenameExtension: $0.pathExtension)?.conforms(to: .image) == true
            }
            guard allImages else { return nil }
            let found = urls.compactMap { try? Data(contentsOf: $0) }
            return found.isEmpty ? nil : found
        }
        let items = (board.pasteboardItems ?? []).compactMap { item in
            imageType(in: item.types.map(\.rawValue)).map { (item, NSPasteboard.PasteboardType($0)) }
        }
        guard TaskImagePaste.attachesImage(hasImage: !items.isEmpty, text: string()) else { return nil }
        let found = items.compactMap { item, type in item.data(forType: type) }
        return found.isEmpty ? nil : found
        #endif
    }

    /// The best of an item's types to read an image from: one the server takes as it is, if any.
    private static func imageType(in types: [String]) -> String? {
        for preferred in [UTType.png, .jpeg, .heic, .tiff] where types.contains(preferred.identifier) {
            return preferred.identifier
        }
        return types.first { UTType($0)?.conforms(to: .image) == true }
    }
}
