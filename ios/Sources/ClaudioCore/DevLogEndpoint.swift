import Foundation

/// Where DevLog (Sources/Claudio/DevLog.swift) sends its records: claudio-runner's DevLog
/// receiver on the LAN (`-devlog-addr`, port 19480 by default; see docs/devlog.md).
///
/// Two sources, both off by default so a normal build sends nothing:
/// - `ClaudioDevLogURL` in Info.plist, which only `./deploy --devlog` fills in;
/// - the DevLog URL field in Settings, so any build can be pointed at a runner.
public enum DevLogEndpoint {
    public static let infoKey = "ClaudioDevLogURL"
    public static let settingKey = "devLogURL"
    public static let defaultPath = "/api/devlog"

    /// The build's URL wins over the Settings field; nil (off) when neither is usable.
    public static func resolve(infoValue: Any?, setting: String?) -> URL? {
        parse(infoValue as? String) ?? parse(setting)
    }

    /// An http(s) URL with a host, or nil. A bare "host:port" gets `http://`, and a URL with no
    /// path gets `/api/devlog`. An unexpanded build setting ("$(CLAUDIO_DEVLOG_URL)") is nil.
    public static func parse(_ raw: String?) -> URL? {
        guard var text = raw?.trimmingCharacters(in: .whitespacesAndNewlines),
              !text.isEmpty, !text.contains("$(") else { return nil }
        if !text.contains("://") {
            text = "http://" + text
        }
        guard var components = URLComponents(string: text),
              let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty else { return nil }
        if components.path.isEmpty || components.path == "/" {
            components.path = defaultPath
        }
        return components.url
    }
}
