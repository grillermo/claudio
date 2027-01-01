import ClaudioCore
import CoreGraphics
import CryptoKit
import Foundation
import ImageIO
import UniformTypeIdentifiers

/// Runs `TaskImageEncoding` with ImageIO. An actor so it works off the main thread and on one
/// image at a time: a decoded 48-megapixel photo takes close to 200 MB.
actor TaskImageCodec {
    static let shared = TaskImageCodec()

    /// `data` as a PNG or JPEG the server takes; nil when it is not a readable image.
    func attach(_ data: Data) -> AttachedTaskImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let width = info[kCGImagePropertyPixelWidth] as? Int,
              let height = info[kCGImagePropertyPixelHeight] as? Int else { return nil }
        // A photo stored sideways is written again upright: not every reader follows the flag.
        let upright = (info[kCGImagePropertyOrientation] as? Int ?? 1) == 1
        let type = (CGImageSourceGetType(source) as String?).flatMap { UTType($0) }
        let description = TaskImageEncoding.Source(
            width: width, height: height,
            format: upright ? TaskImageFormat(of: data) : nil,
            byteCount: data.count,
            isLossy: type.map { ![UTType.png, .tiff, .gif, .bmp].contains($0) } ?? false
        )
        var decoded: (side: Int, image: CGImage)?
        let encoded = TaskImageEncoding.encode(data, source: description) { attempt in
            if decoded?.side != attempt.maxSide {
                decoded = Self.scaled(source, maxSide: attempt.maxSide).map { (attempt.maxSide, $0) }
            }
            return decoded.flatMap { Self.write($0.image, as: attempt) }
        }
        guard let encoded else { return nil }
        let hash = SHA256.hash(data: encoded.data).map { String(format: "%02x", $0) }.joined()
        return AttachedTaskImage(image: TaskImage(sha256: hash, format: encoded.format), data: encoded.data)
    }

    func thumbnail(of data: Data, maxSide: Int) -> CGImage? {
        CGImageSourceCreateWithData(data as CFData, nil).flatMap { Self.scaled($0, maxSide: maxSide) }
    }

    /// The image upright, its longer side at most `maxSide` pixels.
    private static func scaled(_ source: CGImageSource, maxSide: Int) -> CGImage? {
        CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxSide,
        ] as CFDictionary)
    }

    private static func write(_ image: CGImage, as attempt: TaskImageEncoding.Attempt) -> Data? {
        let isJPEG = attempt.format == .jpeg
        guard let image = isJPEG ? onWhite(image) : image else { return nil }
        let data = NSMutableData()
        let type = isJPEG ? UTType.jpeg : .png
        guard let out = CGImageDestinationCreateWithData(data, type.identifier as CFString, 1, nil) else { return nil }
        let options = isJPEG ? [kCGImageDestinationLossyCompressionQuality: attempt.quality] : [:]
        CGImageDestinationAddImage(out, image, options as CFDictionary)
        return CGImageDestinationFinalize(out) ? data as Data : nil
    }

    /// JPEG has no transparency, which would come out black.
    private static func onWhite(_ image: CGImage) -> CGImage? {
        switch image.alphaInfo {
        case .none, .noneSkipFirst, .noneSkipLast: return image
        default: break
        }
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let context = CGContext(
                data: nil, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: 0,
                space: space, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        let bounds = CGRect(x: 0, y: 0, width: image.width, height: image.height)
        context.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
        context.fill(bounds)
        context.draw(image, in: bounds)
        return context.makeImage()
    }
}

extension TaskImageFiles {
    /// This app's files, next to nothing else: the draft's and the queued sends' images.
    static let app = TaskImageFiles(
        root: URL.applicationSupportDirectory.appending(path: "Claudio/TaskImages", directoryHint: .isDirectory))
}
