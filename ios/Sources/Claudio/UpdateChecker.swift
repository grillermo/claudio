import Foundation
import SwiftUI
import Observation
import ClaudioCore

/// Checks for a newer release and exposes banner state: the pinned OTA manifest.plist on iOS,
/// the JSON manifest ./deploy-mac publishes (MacUpdateManifest) on macOS.
@MainActor @Observable
final class UpdateChecker {
    private static let dismissedVersionKey = "dismissedUpdateVersion"
    private static let throttleInterval: TimeInterval = 5 * 60

    /// What a check found. `unavailable` covers a build with no manifest URL, a check already
    /// running, and network or parse errors.
    enum Outcome { case updateAvailable, upToDate, unavailable }

    var availableVersion: String?
    var installURL: URL?
    #if os(macOS)
    /// The release the banner offers; MacUpdateInstaller installs it.
    var macManifest: MacUpdateManifest?
    #endif

    @ObservationIgnored private var lastCheckAt: Date?
    @ObservationIgnored private var inFlight = false

    func checkIfNeeded(now: Date = Date()) async {
        _ = await check(now: now, throttled: true)
    }

    /// Check for Updates…: skips the throttle and offers a release even if its banner was
    /// dismissed.
    func checkNow() async -> Outcome {
        UserDefaults.standard.removeObject(forKey: Self.dismissedVersionKey)
        return await check(now: Date(), throttled: false)
    }

    private func check(now: Date, throttled: Bool) async -> Outcome {
        #if os(macOS)
        guard let raw = Bundle.main.object(forInfoDictionaryKey: "ClaudioMacManifestURL") as? String,
              let manifestURL = URL(string: raw.trimmingCharacters(in: .whitespaces)),
              let scheme = manifestURL.scheme?.lowercased(), scheme == "https" || scheme == "http",
              let running = AppUpdateCheck.runningVersion(infoDictionary: Bundle.main.infoDictionary) else {
            return .unavailable
        }
        #else
        let info = Bundle.main.infoDictionary
        guard let manifestURL = AppQuickAction.otaManifestURL(infoDictionary: info),
              let installURL = AppQuickAction.installLatest.url(infoDictionary: info),
              let running = AppUpdateCheck.runningVersion(infoDictionary: info) else {
            return .unavailable
        }
        #endif
        if throttled, let lastCheckAt, now.timeIntervalSince(lastCheckAt) < Self.throttleInterval {
            return .unavailable
        }
        guard !inFlight else { return .unavailable }
        inFlight = true
        defer { inFlight = false }
        lastCheckAt = now

        guard let data = await fetch(manifestURL) else { return .unavailable }
        let dismissed = UserDefaults.standard.string(forKey: Self.dismissedVersionKey)
        #if os(macOS)
        guard let manifest = MacUpdateManifest.decode(data) else { return .unavailable }
        if manifest.shouldOffer(running: running, dismissed: dismissed) {
            self.installURL = manifest.url
            self.macManifest = manifest
            self.availableVersion = manifest.version
            return .updateAvailable
        }
        self.macManifest = nil
        self.availableVersion = nil
        return .upToDate
        #else
        guard let published = AppUpdateCheck.manifestVersion(from: data) else {
            return .unavailable
        }
        if AppUpdateCheck.shouldShowBanner(running: running, published: published, dismissed: dismissed) {
            self.installURL = installURL
            self.availableVersion = published
            return .updateAvailable
        }
        self.availableVersion = nil
        return .upToDate
        #endif
    }

    /// The manifest's bytes, or nil on any network error or non-2xx answer; never blocks the app.
    private func fetch(_ url: URL) async -> Data? {
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 10)
        request.httpMethod = "GET"
        guard let (data, response) = try? await URLSession.shared.data(for: request) else { return nil }
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            return nil
        }
        return data
    }

    func dismiss() {
        if let version = availableVersion {
            UserDefaults.standard.set(version, forKey: Self.dismissedVersionKey)
        }
        availableVersion = nil
    }
}

struct UpdateBannerView: View {
    var version: String
    var onInstall: () -> Void
    var onDismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.down.circle.fill")
                .foregroundStyle(.tint)
            Text("Claudio \(version) is available")
                .font(.subheadline.weight(.medium))
                .lineLimit(1)
            Spacer(minLength: 4)
            Button("Install", action: onInstall)
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(4)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss update banner")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(.bar)
        .overlay(alignment: .bottom) {
            Divider()
        }
    }
}

/// Opens the install link for the update banner and quits the app once the user confirms
/// iOS's "Install Claudio?" alert, so iOS can replace the app. The decision lives in
/// `UpdateInstallFlow`; this only feeds it events and acts on the result.
@MainActor
final class UpdateInstaller {
    private var flow = UpdateInstallFlow()
    private var exitScheduled = false

    func install(_ url: URL, using openURL: OpenURLAction) {
        flow.handle(.tapped)
        openURL(url) { [weak self] accepted in
            guard let self else { return }
            self.flow.handle(.openCompleted(success: accepted))
            self.exitIfConfirmed()
        }
    }

    func scenePhaseChanged(_ phase: ScenePhase) {
        switch phase {
        case .active: flow.handle(.sceneActive)
        case .inactive: flow.handle(.sceneInactive)
        case .background: flow.handle(.sceneBackground)
        @unknown default: return
        }
        exitIfConfirmed()
    }

    private func exitIfConfirmed() {
        guard flow.shouldTerminate, !exitScheduled else { return }
        exitScheduled = true
        // A short pause lets iOS finish handing the install off before the process goes away.
        Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(500))
            guard let self else { return }
            self.exitScheduled = false
            // The user may have come straight back; only quit if the install is still confirmed.
            if self.flow.shouldTerminate { exit(0) }
        }
    }
}

/// A short notice from the store (for example, a follow-up that could not be linked) shown
/// over the tabs; it hides itself after a few seconds.
struct NoticeBannerView: View {
    var message: String
    var onDismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
            Text(message)
                .font(.subheadline)
                .lineLimit(2)
            Spacer(minLength: 4)
            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(4)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss notice")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(.bar)
        .overlay(alignment: .bottom) {
            Divider()
        }
        .task(id: message) {
            try? await Task.sleep(for: .seconds(6))
            if !Task.isCancelled { onDismiss() }
        }
    }
}
