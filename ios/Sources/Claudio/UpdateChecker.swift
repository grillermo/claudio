import Foundation
import SwiftUI
import Observation
import ClaudioCore

/// Checks the pinned OTA manifest for a newer release and exposes banner state.
@MainActor @Observable
final class UpdateChecker {
    private static let dismissedVersionKey = "dismissedUpdateVersion"
    private static let throttleInterval: TimeInterval = 5 * 60

    var availableVersion: String?
    var installURL: URL?

    @ObservationIgnored private var lastCheckAt: Date?
    @ObservationIgnored private var inFlight = false

    func checkIfNeeded(now: Date = Date()) async {
        let info = Bundle.main.infoDictionary
        guard let manifestURL = AppQuickAction.otaManifestURL(infoDictionary: info),
              let installURL = AppQuickAction.installLatest.url(infoDictionary: info),
              let running = AppUpdateCheck.runningVersion(infoDictionary: info) else {
            return
        }
        if let lastCheckAt, now.timeIntervalSince(lastCheckAt) < Self.throttleInterval {
            return
        }
        guard !inFlight else { return }
        inFlight = true
        defer { inFlight = false }
        lastCheckAt = now

        var request = URLRequest(url: manifestURL, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 10)
        request.httpMethod = "GET"

        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                return
            }
            guard let published = AppUpdateCheck.manifestVersion(from: data) else {
                return
            }
            let dismissed = UserDefaults.standard.string(forKey: Self.dismissedVersionKey)
            if AppUpdateCheck.shouldShowBanner(running: running, published: published, dismissed: dismissed) {
                self.installURL = installURL
                self.availableVersion = published
            } else {
                self.availableVersion = nil
            }
        } catch {
            // Silently ignore network or parse errors; never block the app.
        }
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
