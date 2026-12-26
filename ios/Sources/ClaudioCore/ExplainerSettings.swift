import Foundation

/// GET/PUT /api/settings/explainer: a few paragraphs about the user that the runner adds to an
/// explainer task's prompt. Personal, so it stays out of ModelSettings and its events.
public struct ExplainerSettings: Codable, Equatable, Sendable {
    public var profile: String

    public init(profile: String = "") {
        self.profile = profile
    }

    private enum CodingKeys: String, CodingKey {
        case profile
    }

    /// A missing key decodes as an empty profile.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = try c.decodeIfPresent(String.self, forKey: .profile) ?? ""
    }
}

/// The rules of the profile editor in Settings. A draft is the text in the editor.
public enum ExplainerProfileEdit {
    /// What Save sends: the draft without blank space around it. Line breaks inside stay.
    public static func update(for draft: String) -> ExplainerSettings {
        ExplainerSettings(profile: trimmed(draft))
    }

    public static func hasChanges(_ draft: String, from saved: ExplainerSettings) -> Bool {
        trimmed(draft) != trimmed(saved.profile)
    }

    /// The draft after the profile was found changed on the server: an edited draft stays, an
    /// untouched one follows.
    public static func following(_ draft: String, from old: ExplainerSettings, to new: ExplainerSettings) -> String {
        hasChanges(draft, from: old) ? draft : new.profile
    }

    private static func trimmed(_ text: String) -> String {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
