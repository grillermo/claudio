import Foundation

/// Body of POST /api/devices on claudio-server.
public struct DeviceRegistration: Codable, Hashable, Sendable {
    public var token: String
    public var environment: String // "sandbox" or "production"
    public var platform: String    // "ios" or "macos"

    public init(token: String, environment: String, platform: String) {
        self.token = token
        self.environment = environment
        self.platform = platform
    }
}

/// Pure-Foundation helpers for APNs tokens and notification payloads.
public enum PushPayload {
    public static func hexToken(from data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    public static func questionID(from userInfo: [AnyHashable: Any]) -> Int64? {
        switch userInfo["question_id"] {
        case let id as Int64: return id
        case let id as Int: return Int64(id)
        case let num as NSNumber: return num.int64Value
        case let str as String: return Int64(str)
        default: return nil
        }
    }
}
