import Foundation

/// The model and effort each launched task uses (GET/PUT /api/settings/models,
/// internal/model ModelSettings). An empty string means unset: the runner falls back to
/// its own flags. Changes apply to the next task the runner launches.
public struct ModelSettings: Codable, Equatable, Sendable {
    public var planModel = ""
    public var planEffort = ""
    public var executeModel = ""
    public var executeEffort = ""
    public var agyPlanModel = ""
    public var agyPlanEffort = ""
    public var agyExecuteModel = ""
    public var agyExecuteEffort = ""
    /// agy's default model, for tasks that are neither plan nor execute.
    public var agyTaskModel = ""
    /// Explainer tasks always run on agy, so there is no Claude pair.
    public var agyExplainerModel = ""
    public var agyExplainerEffort = ""
    /// Whether the server sent the explainer keys. An older one would ignore a saved value, so
    /// Settings hides the controls. Never sent back.
    public private(set) var supportsExplainer = false

    public init() {}

    private enum CodingKeys: String, CodingKey {
        case planModel, planEffort, executeModel, executeEffort
        case agyPlanModel, agyPlanEffort, agyExecuteModel, agyExecuteEffort, agyTaskModel
        case agyExplainerModel, agyExplainerEffort
    }

    /// Missing keys decode as unset, so an older or newer server still loads.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func s(_ k: CodingKeys) throws -> String { try c.decodeIfPresent(String.self, forKey: k) ?? "" }
        planModel = try s(.planModel)
        planEffort = try s(.planEffort)
        executeModel = try s(.executeModel)
        executeEffort = try s(.executeEffort)
        agyPlanModel = try s(.agyPlanModel)
        agyPlanEffort = try s(.agyPlanEffort)
        agyExecuteModel = try s(.agyExecuteModel)
        agyExecuteEffort = try s(.agyExecuteEffort)
        agyTaskModel = try s(.agyTaskModel)
        agyExplainerModel = try s(.agyExplainerModel)
        agyExplainerEffort = try s(.agyExplainerEffort)
        supportsExplainer = c.contains(.agyExplainerModel) && c.contains(.agyExplainerEffort)
    }
}

/// The body of PUT /api/settings/models: only the keys that changed. Nil keys are left out
/// of the JSON, and the server leaves them as they are.
public struct ModelSettingsUpdate: Codable, Equatable, Sendable {
    public var planModel: String?
    public var planEffort: String?
    public var executeModel: String?
    public var executeEffort: String?
    public var agyPlanModel: String?
    public var agyPlanEffort: String?
    public var agyExecuteModel: String?
    public var agyExecuteEffort: String?
    public var agyTaskModel: String?
    public var agyExplainerModel: String?
    public var agyExplainerEffort: String?

    public init() {}

    public var isEmpty: Bool { self == ModelSettingsUpdate() }
}

/// Effort levels the server accepts (internal/store/settings.go). "" means unset.
public enum ModelEffort {
    public static let all = ["", "none", "low", "medium", "high", "xhigh", "max"]

    public static func isValid(_ value: String) -> Bool { all.contains(value) }

    /// The picker's label for a level.
    public static func label(_ value: String) -> String { value.isEmpty ? "Default" : value }
}

public enum ModelSettingsEdit {
    public enum Failure: Error, Equatable, LocalizedError {
        case invalidEffort(field: String, value: String)

        public var errorDescription: String? {
            switch self {
            case let .invalidEffort(field, value):
                "“\(value)” is not an effort level for \(field). Use one of: \(ModelEffort.all.filter { !$0.isEmpty }.joined(separator: ", ")), or leave it unset."
            }
        }
    }

    /// The update that turns `original` into `edited`: model names are trimmed, and only
    /// keys whose value changed are set. Fails when an effort is not one the server accepts.
    public static func update(from original: ModelSettings, to edited: ModelSettings) -> Result<ModelSettingsUpdate, Failure> {
        var u = ModelSettingsUpdate()
        func model(_ old: String, _ new: String) -> String? {
            let t = new.trimmingCharacters(in: .whitespacesAndNewlines)
            return t == old ? nil : t
        }
        func effort(_ field: String, _ old: String, _ new: String) throws(Failure) -> String? {
            let t = new.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard ModelEffort.isValid(t) else { throw .invalidEffort(field: field, value: new) }
            return t == old ? nil : t
        }
        do throws(Failure) {
            u.planModel = model(original.planModel, edited.planModel)
            u.planEffort = try effort("Plan effort", original.planEffort, edited.planEffort)
            u.executeModel = model(original.executeModel, edited.executeModel)
            u.executeEffort = try effort("Execute effort", original.executeEffort, edited.executeEffort)
            u.agyPlanModel = model(original.agyPlanModel, edited.agyPlanModel)
            u.agyPlanEffort = try effort("Plan agy effort", original.agyPlanEffort, edited.agyPlanEffort)
            u.agyExecuteModel = model(original.agyExecuteModel, edited.agyExecuteModel)
            u.agyExecuteEffort = try effort("Execute agy effort", original.agyExecuteEffort, edited.agyExecuteEffort)
            u.agyTaskModel = model(original.agyTaskModel, edited.agyTaskModel)
            u.agyExplainerModel = model(original.agyExplainerModel, edited.agyExplainerModel)
            u.agyExplainerEffort = try effort("Explain agy effort", original.agyExplainerEffort, edited.agyExplainerEffort)
        } catch {
            return .failure(error)
        }
        return .success(u)
    }

    /// The form after the settings changed elsewhere to `saved`: fields the user changed keep
    /// their value, the others follow the server.
    public static func following(_ edited: ModelSettings, from original: ModelSettings, to saved: ModelSettings) -> ModelSettings {
        let fields: [WritableKeyPath<ModelSettings, String>] = [
            \.planModel, \.planEffort, \.executeModel, \.executeEffort, \.agyPlanModel,
            \.agyPlanEffort, \.agyExecuteModel, \.agyExecuteEffort, \.agyTaskModel,
            \.agyExplainerModel, \.agyExplainerEffort,
        ]
        var result = saved
        for field in fields where edited[keyPath: field] != original[keyPath: field] {
            result[keyPath: field] = edited[keyPath: field]
        }
        return result
    }

    /// True for the status a server without the settings endpoint answers (an older build):
    /// Go's mux gives 404 for an unknown path and 405 for a known path with another method.
    public static func isMissingEndpoint(statusCode: Int) -> Bool {
        statusCode == 404 || statusCode == 405
    }
}

/// The --effort levels each agent CLI accepts (internal/model AgentEfforts).
public struct AgentEfforts: Codable, Equatable, Sendable {
    public var claude: [String]
    public var agy: [String]

    public init(claude: [String] = [], agy: [String] = []) {
        self.claude = claude
        self.agy = agy
    }

    private enum CodingKeys: String, CodingKey {
        case claude, agy
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        claude = try c.decodeIfPresent([String].self, forKey: .claude) ?? []
        agy = try c.decodeIfPresent([String].self, forKey: .agy) ?? []
    }
}

/// A configured model that an agent rejected (internal/model ModelWarning).
public struct ModelWarning: Codable, Equatable, Sendable {
    public var agent: String
    public var model: String
    public var fallback: String
    public var taskId: Int64?
    public var message: String
    public var at: Date

    public init(
        agent: String,
        model: String,
        fallback: String = "",
        taskId: Int64? = nil,
        message: String,
        at: Date
    ) {
        self.agent = agent
        self.model = model
        self.fallback = fallback
        self.taskId = taskId
        self.message = message
        self.at = at
    }

    private enum CodingKeys: String, CodingKey {
        case agent, model, fallback, taskId, message, at
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agent = try c.decode(String.self, forKey: .agent)
        model = try c.decode(String.self, forKey: .model)
        fallback = try c.decodeIfPresent(String.self, forKey: .fallback) ?? ""
        taskId = try c.decodeIfPresent(Int64.self, forKey: .taskId)
        message = try c.decodeIfPresent(String.self, forKey: .message) ?? ""
        at = try c.decode(Date.self, forKey: .at)
    }

    /// Human-readable warning text for Settings > Models.
    public var displayText: String {
        let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            return trimmed
        }
        let target = fallback.isEmpty ? "the agent's default" : fallback
        if let taskId, taskId > 0 {
            return "\(agent) rejected model \"\(model)\". Task #\(taskId) launched with \(target) instead; pick another model in Settings."
        }
        return "\(agent) rejected model \"\(model)\". Launched with \(target) instead; pick another model in Settings."
    }
}

/// The model ids and effort levels each agent CLI reports on the runner machine
/// (GET /api/settings/models/available, internal/model AvailableModels).
public struct AvailableModels: Codable, Equatable, Sendable {
    public var claude: [String]
    public var claudeLabels: [String: String]
    public var agy: [String]
    public var efforts: AgentEfforts
    public var sources: [String: String]
    public var fetchedAt: Date?
    public var modelWarning: ModelWarning?

    public init(
        claude: [String] = [],
        claudeLabels: [String: String] = [:],
        agy: [String] = [],
        efforts: AgentEfforts = AgentEfforts(),
        sources: [String: String] = [:],
        fetchedAt: Date? = nil,
        modelWarning: ModelWarning? = nil
    ) {
        self.claude = claude
        self.claudeLabels = claudeLabels
        self.agy = agy
        self.efforts = efforts
        self.sources = sources
        self.fetchedAt = fetchedAt
        self.modelWarning = modelWarning
    }

    private enum CodingKeys: String, CodingKey {
        case claude, claudeLabels, agy, efforts, sources, fetchedAt, modelWarning
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        claude = try c.decodeIfPresent([String].self, forKey: .claude) ?? []
        claudeLabels = try c.decodeIfPresent([String: String].self, forKey: .claudeLabels) ?? [:]
        agy = try c.decodeIfPresent([String].self, forKey: .agy) ?? []
        efforts = try c.decodeIfPresent(AgentEfforts.self, forKey: .efforts) ?? AgentEfforts()
        sources = try c.decodeIfPresent([String: String].self, forKey: .sources) ?? [:]
        fetchedAt = try c.decodeIfPresent(Date.self, forKey: .fetchedAt)
        modelWarning = try c.decodeIfPresent(ModelWarning.self, forKey: .modelWarning)
    }

    /// Warning text to show in Settings > Models when the server recorded a rejected model.
    public var warningText: String? {
        modelWarning?.displayText
    }
}

/// One choice in a model or effort picker.
public struct ModelPickerOption: Equatable, Hashable, Sendable, Identifiable {
    public var value: String
    public var label: String
    public var isStale: Bool

    public var id: String { value }

    public init(value: String, label: String, isStale: Bool = false) {
        self.value = value
        self.label = label
        self.isStale = isStale
    }
}

/// Pure helpers for building model and effort picker options in Settings > Models.
public enum ModelPicker {
    public static let defaultModelLabel = "Default (runner)"
    public static let staleSuffix = "no longer available"

    /// Builds picker options for a model field: the empty default option, every non-empty
    /// model in `available` (deduplicated, preserving order, using `labels[model]` when
    /// provided), plus the currently configured value marked "no longer available" when it
    /// is not in `available`.
    public static func modelOptions(
        available: [String],
        labels: [String: String] = [:],
        current: String
    ) -> [ModelPickerOption] {
        var options = [ModelPickerOption(value: "", label: defaultModelLabel)]
        var seen: Set<String> = [""]
        for model in available where !model.isEmpty && seen.insert(model).inserted {
            let display = labels[model]?.trimmingCharacters(in: .whitespacesAndNewlines)
            let label = (display?.isEmpty == false) ? display! : model
            options.append(ModelPickerOption(value: model, label: label))
        }
        let trimmed = current.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && !seen.contains(trimmed) {
            options.append(ModelPickerOption(
                value: current,
                label: "\(trimmed) (\(staleSuffix))",
                isStale: true
            ))
        }
        return options
    }

    /// Builds picker options for an effort field using the agent's available efforts,
    /// falling back to `ModelEffort.all` when the agent list is empty.
    public static func effortOptions(available: [String], current: String) -> [ModelPickerOption] {
        let levels = available.isEmpty ? ModelEffort.all.filter { !$0.isEmpty } : available
        var options = [ModelPickerOption(value: "", label: ModelEffort.label(""))]
        var seen: Set<String> = [""]
        for level in levels where !level.isEmpty && seen.insert(level).inserted {
            options.append(ModelPickerOption(value: level, label: ModelEffort.label(level)))
        }
        let trimmed = current.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && !seen.contains(trimmed) {
            options.append(ModelPickerOption(
                value: current,
                label: "\(trimmed) (\(staleSuffix))",
                isStale: true
            ))
        }
        return options
    }
}
