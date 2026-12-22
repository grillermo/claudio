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

    public init() {}

    private enum CodingKeys: String, CodingKey {
        case planModel, planEffort, executeModel, executeEffort
        case agyPlanModel, agyPlanEffort, agyExecuteModel, agyExecuteEffort, agyTaskModel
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
        } catch {
            return .failure(error)
        }
        return .success(u)
    }

    /// True for the status a server without the settings endpoint answers (an older build):
    /// Go's mux gives 404 for an unknown path and 405 for a known path with another method.
    public static func isMissingEndpoint(statusCode: Int) -> Bool {
        statusCode == 404 || statusCode == 405
    }
}
