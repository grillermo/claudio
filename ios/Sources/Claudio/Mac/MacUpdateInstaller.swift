#if os(macOS)
import AppKit
import ClaudioCore
import CryptoKit
import Foundation

/// The update banner's Install on the Mac: downloads the release zip, checks its SHA-256
/// against the manifest, unpacks it with ditto, swaps the running app's bundle and relaunches.
/// The app's folder must be writable (/Applications is, for an admin user).
enum MacUpdateInstaller {
    enum Failure: LocalizedError {
        case hashMismatch, unzipFailed, noApp

        var errorDescription: String? {
            switch self {
            case .hashMismatch: "The download does not match the release's checksum."
            case .unzipFailed: "Could not unpack the update."
            case .noApp: "The update has no Claudio.app."
            }
        }
    }

    /// Returns only by throwing: on success the app quits and a new copy opens.
    static func install(_ manifest: MacUpdateManifest) async throws {
        let current = Bundle.main.bundleURL
        let newApp = try await download(manifest, besides: current)
        _ = try FileManager.default.replaceItemAt(current, withItemAt: newApp)
        try relaunch(current)
        await MainActor.run { NSApp.terminate(nil) }
    }

    /// The verified, unpacked Claudio.app, in a scratch folder on the same volume as `current`
    /// so the swap is a rename.
    private static func download(_ manifest: MacUpdateManifest, besides current: URL) async throws -> URL {
        let (data, response) = try await URLSession.shared.data(from: manifest.url)
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            throw URLError(.badServerResponse)
        }
        let digest = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
        guard manifest.matches(digest: digest) else { throw Failure.hashMismatch }

        let work = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask,
                                               appropriateFor: current, create: true)
        let zip = work.appending(path: "Claudio-mac.zip")
        try data.write(to: zip)
        guard try run("/usr/bin/ditto", ["-x", "-k", zip.path, work.path]) == 0 else { throw Failure.unzipFailed }
        let newApp = work.appending(path: "Claudio.app")
        guard FileManager.default.fileExists(atPath: newApp.path) else { throw Failure.noApp }
        return newApp
    }

    /// Opens the new bundle once this process has exited.
    private static func relaunch(_ app: URL) throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = [
            "-c", #"while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; /usr/bin/open "$0""#,
            app.path, String(ProcessInfo.processInfo.processIdentifier),
        ]
        try p.run()
    }

    private static func run(_ tool: String, _ args: [String]) throws -> Int32 {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: tool)
        p.arguments = args
        try p.run()
        p.waitUntilExit()
        return p.terminationStatus
    }
}
#endif
