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

    #if os(iOS)
    private static let promptedVersionKey = "autoPromptedUpdateVersion"
    private var installTapped = false

    /// The server announced the latest published version: shows the banner at once, without
    /// fetching the manifest.
    func received(version: String) {
        let info = Bundle.main.infoDictionary
        guard let installURL = AppQuickAction.installLatest.url(infoDictionary: info),
              let running = AppUpdateCheck.runningVersion(infoDictionary: info),
              AppUpdateCheck.shouldShowBanner(
                  running: running, published: version,
                  dismissed: UserDefaults.standard.string(forKey: Self.dismissedVersionKey)) else { return }
        self.installURL = installURL
        availableVersion = version
    }

    /// A tapped link is installing Claudio: no automatic prompt for the rest of this launch.
    /// The banner stays, for installing by hand.
    func suppressAutoPrompt() {
        installTapped = true
    }

    /// Remembers that the install link of the offered version was opened, so the app does not
    /// open it by itself again.
    func markPrompted() {
        // A tapped notification's link can be opened before any version is known.
        guard let availableVersion else { return }
        UserDefaults.standard.set(availableVersion, forKey: Self.promptedVersionKey)
    }

    /// Whether to open the install link of the offered version now, later or not at all.
    func autoPromptDecision(sceneActive: Bool, installing: Bool, blockers: UpdateBlockers) -> UpdateAutoPrompt.Decision {
        guard let availableVersion,
              let running = AppUpdateCheck.runningVersion(infoDictionary: Bundle.main.infoDictionary) else { return .skip }
        return UpdateAutoPrompt.decide(
            running: running,
            published: availableVersion,
            dismissed: UserDefaults.standard.string(forKey: Self.dismissedVersionKey),
            prompted: UserDefaults.standard.string(forKey: Self.promptedVersionKey),
            sceneActive: sceneActive,
            installing: installing,
            blockers: blockers,
            installTapped: installTapped)
    }
    #endif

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

#if os(iOS)
/// Replaces the update banner after iOS's install alert closed: the app is about to quit, since
/// iOS does not replace an app that is in the foreground.
struct UpdateCountdownView: View {
    var remaining: Int
    /// The user is in the middle of something: the countdown waits for them.
    var held: Bool
    var onKeepOpen: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.down.circle.fill")
                .foregroundStyle(.tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(held ? "Update waiting" : "Closing to install the update")
                    .font(.subheadline.weight(.medium))
                Text(held ? "Claudio closes once you finish what you're doing." : "In \(remaining) s. Open Claudio again when it's done.")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 4)
            Button("Keep open", action: onKeepOpen)
                .buttonStyle(.bordered)
                .controlSize(.small)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(.bar)
        .overlay(alignment: .bottom) {
            Divider()
        }
    }
}

/// Opens an update's install link and quits the app after iOS's "Install Claudio?" alert, so
/// iOS can replace it. The decisions live in `UpdateInstallFlow`; this only feeds it events,
/// runs its clock and acts on the result.
@MainActor @Observable
final class UpdateInstaller {
    /// The Home Screen quick action opened the install link itself and is about to quit.
    static var quickActionInstalling = false

    /// How long iOS gets to fetch the manifest and show its alert.
    private static let alertTimeout: Duration = .seconds(30)

    private var flow = UpdateInstallFlow()
    @ObservationIgnored private var exitScheduled = false
    @ObservationIgnored private var clock: Task<Void, Never>?
    @ObservationIgnored private var timeout: Task<Void, Never>?
    /// Saves what would otherwise be lost; runs right before the app quits.
    @ObservationIgnored var beforeExit: () -> Void = {}

    var isInstalling: Bool { flow.state != .idle || Self.quickActionInstalling }

    /// What the countdown shows; nil when there is none.
    var countdown: (remaining: Int, held: Bool)? {
        switch flow.state {
        case .countingDown(let remaining, let held): (remaining, held)
        // The moment before the exit: Keep open still works.
        case .confirmed: (0, false)
        default: nil
        }
    }

    func install(_ url: URL, using openURL: OpenURLAction) {
        timeout?.cancel()
        handle(.tapped)
        openURL(url) { [weak self] accepted in
            guard let self else { return }
            self.handle(.openCompleted(success: accepted))
            self.timeout = Task { [weak self] in
                try? await Task.sleep(for: Self.alertTimeout)
                if !Task.isCancelled { self?.handle(.alertTimedOut) }
            }
        }
    }

    func keepOpen() { handle(.keepOpen) }

    func scenePhaseChanged(_ phase: ScenePhase) {
        switch phase {
        case .active: handle(.sceneActive)
        case .inactive: handle(.sceneInactive)
        case .background: handle(.sceneBackground)
        @unknown default: return
        }
    }

    private func handle(_ event: UpdateInstallFlow.Event) {
        let before = flow.state
        flow.handle(event)
        if flow.state != before {
            DevLog.event("update.flow", ["event": String(describing: event), "state": String(describing: flow.state)])
        }
        runClock()
        exitIfConfirmed()
    }

    /// One tick a second while the countdown is on.
    private func runClock() {
        guard case .countingDown = flow.state else {
            clock?.cancel()
            clock = nil
            return
        }
        guard clock == nil else { return }
        clock = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                let blockers = await AppActivity.shared.blockers()
                guard !Task.isCancelled, let self else { return }
                self.handle(.tick(busy: !blockers.isEmpty))
            }
        }
    }

    private func exitIfConfirmed() {
        guard flow.shouldTerminate, !exitScheduled else { return }
        exitScheduled = true
        // A short pause lets iOS finish handing the install off before the process goes away.
        Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(500))
            let blockers = await AppActivity.shared.blockers()
            guard let self else { return }
            self.exitScheduled = false
            // The user may have come straight back or tapped Keep open.
            guard self.flow.shouldTerminate else { return }
            guard blockers.isEmpty else {
                self.handle(.exitBlocked)
                return
            }
            self.beforeExit()
            exit(0)
        }
    }
}
#endif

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
