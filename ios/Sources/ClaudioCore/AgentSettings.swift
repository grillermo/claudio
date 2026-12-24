import Foundation

/// Where the server's agent cap comes from (internal/model AgentCap* consts).
public enum AgentCapSource: Equatable, Sendable {
    /// The max_agents setting saved from Settings > Agents.
    case setting
    /// CLAUDIO_MAX_AGENTS on the server.
    case env
    /// The server's built-in default.
    case `default`
    /// A source a newer server reports that this app doesn't know.
    case other(String)

    public init(_ raw: String) {
        switch raw {
        case "setting": self = .setting
        case "env": self = .env
        case "default": self = .default
        default: self = .other(raw)
        }
    }

    public var label: String {
        switch self {
        case .setting: "this setting"
        case .env: "CLAUDIO_MAX_AGENTS on the server"
        case .default: "the server default"
        case .other(let raw): raw.isEmpty ? "unknown" : raw
        }
    }
}

/// GET/PUT /api/settings/agents (internal/model AgentSettings): the saved max_agents (0 when
/// unset), the cap the server enforces now, and where that cap comes from.
public struct AgentSettings: Codable, Equatable, Sendable {
    public var maxAgents: Int
    public var effective: Int
    public var source: String

    public init(maxAgents: Int = 0, effective: Int = 0, source: String = "") {
        self.maxAgents = maxAgents
        self.effective = effective
        self.source = source
    }

    private enum CodingKeys: String, CodingKey {
        case maxAgents, effective, source
    }

    /// Missing keys decode as unset, so an older or newer server still loads.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        maxAgents = try c.decodeIfPresent(Int.self, forKey: .maxAgents) ?? 0
        effective = try c.decodeIfPresent(Int.self, forKey: .effective) ?? 0
        source = try c.decodeIfPresent(String.self, forKey: .source) ?? ""
    }

    public var capSource: AgentCapSource { AgentCapSource(source) }

    /// True when max_agents is saved on the server (rather than env or default).
    public var isSet: Bool { maxAgents != 0 }

    /// "4 (from CLAUDIO_MAX_AGENTS on the server)" for the Effective row.
    public var effectiveText: String {
        "\(effective) (from \(capSource.label))"
    }
}

/// The body of PUT /api/settings/agents. 0 clears the setting back to env or default.
public struct AgentSettingsUpdate: Codable, Equatable, Sendable {
    public var maxAgents: Int

    public init(maxAgents: Int) {
        self.maxAgents = maxAgents
    }

    /// The update that clears the setting so the server uses CLAUDIO_MAX_AGENTS or its default.
    public static let useServerDefault = AgentSettingsUpdate(maxAgents: 0)
}

/// Pure rules for editing the agent cap in Settings > Agents.
public enum AgentSettingsEdit {
    /// The values the server accepts for max_agents (internal/store settings.go).
    public static let range = 1...32

    public enum Failure: Error, Equatable, LocalizedError {
        case outOfRange(Int)

        public var errorDescription: String? {
            switch self {
            case .outOfRange(let v):
                "\(v) is not a valid agent limit. Pick a number from \(range.lowerBound) to \(range.upperBound)."
            }
        }
    }

    /// `value` pulled into 1...32.
    public static func clamp(_ value: Int) -> Int {
        min(max(value, range.lowerBound), range.upperBound)
    }

    /// The update that saves `value`, or a failure when the server would reject it.
    public static func update(for value: Int) -> Result<AgentSettingsUpdate, Failure> {
        range.contains(value) ? .success(AgentSettingsUpdate(maxAgents: value)) : .failure(.outOfRange(value))
    }

    /// The value the stepper starts at: the saved setting, else the cap in force now.
    public static func initialValue(_ settings: AgentSettings) -> Int {
        clamp(settings.isSet ? settings.maxAgents : settings.effective)
    }

    /// The stepper's value after the saved setting changed elsewhere from `old` to `new`: it
    /// follows the server until the user moves it.
    public static func following(_ value: Int, from old: AgentSettings, to new: AgentSettings) -> Int {
        value == initialValue(old) ? initialValue(new) : value
    }

    /// Save is enabled for a valid value that isn't already the saved setting. With no
    /// setting saved, any valid value can be saved (pinning it even if env gives the same).
    public static func canSave(_ settings: AgentSettings, value: Int, saving: Bool) -> Bool {
        !saving && range.contains(value) && value != settings.maxAgents
    }

    /// "Use server default" is enabled only while a setting is saved.
    public static func canUseServerDefault(_ settings: AgentSettings, saving: Bool) -> Bool {
        !saving && settings.isSet
    }
}
